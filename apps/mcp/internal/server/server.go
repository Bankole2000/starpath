// Package server is Starpath's MCP server (docs/TECHNICAL.md, Components: mcp
// internal/server; M2 wave contract, MCP): the tools, resources and prompt of
// packages/contracts mcp/tools.v1.json over Streamable HTTP.
//
// Each HTTP request is served statelessly by a server made for its caller: the service
// asks the gateway who the bearer credential belongs to (GET /v1/whoami) and lists only what
// that principal's scopes allow. Every tool calls the gateway with the same credential, so
// the gateway authorizes and audits each call as the caller's own; this service holds no
// credential and makes no authorization decision beyond hiding what the caller can't use.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Bankole2000/starpath/apps/mcp/internal/gateway"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// Deps are what the server needs.
type Deps struct {
	Gateway *gateway.Client
	Log     *slog.Logger
	Version string
}

// tool is a manifest tool ready to serve: its MCP definition with bundled schemas.
type tool struct {
	def   *mcp.Tool
	scope gen.Scope
}

type service struct {
	d         Deps
	manifest  *contracts.MCPManifest
	tools     []tool
	streaming *mcp.StreamableHTTPHandler
}

type serverKey struct{}

// New returns the service's HTTP handler: GET /healthz (liveness) and /mcp.
func New(d Deps) (http.Handler, error) {
	m, err := contracts.LoadMCPManifest()
	if err != nil {
		return nil, err
	}
	s := &service{d: d, manifest: m}
	for _, t := range m.Tools {
		in, err := Bundle(t.InputSchema)
		if err != nil {
			return nil, err
		}
		out, err := Bundle(t.OutputSchema)
		if err != nil {
			return nil, err
		}
		destructive, openWorld := t.Annotations.DestructiveHint, t.Annotations.OpenWorldHint
		s.tools = append(s.tools, tool{scope: t.RequiredScope, def: &mcp.Tool{
			Name: t.Name, Title: t.Title, Description: t.Description,
			InputSchema: in, OutputSchema: out,
			Annotations: &mcp.ToolAnnotations{
				Title: t.Title, ReadOnlyHint: t.Annotations.ReadOnlyHint, IdempotentHint: t.Annotations.IdempotentHint,
				DestructiveHint: &destructive, OpenWorldHint: &openWorld,
			},
		}})
	}
	s.streaming = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		srv, _ := r.Context().Value(serverKey{}).(*mcp.Server)
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: d.Log})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/mcp", s.serveMCP)
	return mux, nil
}

var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// serveMCP authenticates the request with the gateway, then serves it with a server that
// has only what the caller may use. A missing or refused credential is 401 with
// WWW-Authenticate: Bearer; an unreachable gateway is 503.
func (s *service) serveMCP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Request-ID")
	if !safeRequestID.MatchString(id) {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
	}
	ctx := log.WithRequestID(r.Context(), id)
	w.Header().Set("X-Request-ID", id)

	cred, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(cred) == "" {
		writeError(w, errs.New(gen.ErrAuthUnauthenticated))
		return
	}
	who, err := s.d.Gateway.Whoami(ctx, cred)
	if err != nil {
		writeError(w, err)
		return
	}
	srv := s.serverFor(id, cred, who)
	s.streaming.ServeHTTP(w, r.WithContext(context.WithValue(ctx, serverKey{}, srv)))
}

// serverFor is an MCP server with the tools, resources and prompts who's scopes allow, each
// calling the gateway as cred.
func (s *service) serverFor(requestID, cred string, who gen.Whoami) *mcp.Server {
	has := func(scope gen.Scope) bool { return scope == "" || slices.Contains(who.Scopes, scope) }
	srv := mcp.NewServer(&mcp.Implementation{Name: s.manifest.Server.Name, Title: s.manifest.Server.Title, Version: orDev(s.d.Version)},
		&mcp.ServerOptions{
			Logger:                    s.d.Log,
			SupportedProtocolVersions: []string{s.manifest.ProtocolRevision},
			// Every caller may list all three, even when its scopes leave a list empty.
			Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Resources: &mcp.ResourceCapabilities{}, Prompts: &mcp.PromptCapabilities{}},
		})
	c := caller{gw: s.d.Gateway, cred: cred, requestID: requestID, log: s.d.Log}
	for _, t := range s.tools {
		if has(t.scope) {
			srv.AddTool(t.def, c.tool(t.def.Name))
		}
	}
	for _, r := range s.manifest.Resources {
		if has(r.RequiredScope) {
			srv.AddResource(&mcp.Resource{URI: r.URI, Name: r.Name, Title: r.Title, Description: r.Description, MIMEType: r.MIMEType},
				c.resource(r.URI, r.MIMEType))
		}
	}
	for _, p := range s.manifest.Prompts {
		if !has(p.RequiredScope) {
			continue
		}
		args := make([]*mcp.PromptArgument, 0, len(p.Arguments))
		for _, a := range p.Arguments {
			args = append(args, &mcp.PromptArgument{Name: a.Name, Description: a.Description, Required: a.Required})
		}
		srv.AddPrompt(&mcp.Prompt{Name: p.Name, Title: p.Title, Description: p.Description, Arguments: args},
			diagnosePrompt(has(gen.ScopeAuditRead)))
	}
	return srv
}

// writeError writes err as an error body (error.v1.json) with the HTTP status of its code.
func writeError(w http.ResponseWriter, err error) {
	e := errs.From(err)
	status := gen.Errors[e.Code].HTTPStatus
	if status == 0 {
		e, status = errs.Wrap(gen.ErrInternal, e), http.StatusInternalServerError
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errs.Body(e))
}

func orDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}
