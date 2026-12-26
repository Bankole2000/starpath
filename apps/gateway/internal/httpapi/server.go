// Package httpapi is the gateway's HTTP API: REST /v1 as packages/contracts
// openapi/gateway.v1.yaml defines it, with the middleware every request passes through
// (request IDs, logs, CORS, authentication, rate limits, error mapping; docs/ROADMAP.md, M2
// wave contract). Authorization is packages/core/authz's; handlers never check scopes or
// application IDs by hand.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// Authenticator turns a bearer credential into a principal (authz.Authenticator).
type Authenticator interface {
	Authenticate(ctx context.Context, credential string) (authz.Principal, error)
}

// Limiter takes one request from a principal's rate limit (authz.Limiter).
type Limiter interface {
	Allow(ctx context.Context, p authz.Principal) error
}

// Deps are what the API needs.
type Deps struct {
	Auth    Authenticator
	Limiter Limiter
	Log     *slog.Logger
	Metrics *Metrics
	// CORSOrigins are the browser origins allowed to call the API (GATEWAY_CORS_ORIGINS).
	CORSOrigins []string

	// Pool is the database, for the identity endpoints.
	Pool *pgxpool.Pool
	// Settings are the authorization settings (credential expiry, SEARCH_MAX_RESULTS).
	Settings authz.Settings
	// Approvals holds sensitive actions for an operator's decision; its handlers are
	// RegisterApprovalHandlers'.
	Approvals *approvals.Service
	// MaxBodyBytes bounds a request body (GATEWAY_MAX_BODY_BYTES); 0 means DefaultMaxBodyBytes.
	MaxBodyBytes int64

	// Version is the gateway's version (/v1/meta serverVersion).
	Version string
	// MinCLIVersion is the oldest supported CLI (CLI_MIN_VERSION).
	MinCLIVersion string
	// Health reports the deployment's health for /v1/health; nil answers 503.
	Health func(ctx context.Context) gen.Status
	// MCPUpstream is the mcp service's endpoint (STARPATH_MCP_URL); nil makes /mcp answer 503.
	MCPUpstream *url.URL
}

// New returns the gateway's handler.
func New(d Deps) http.Handler {
	if d.Metrics == nil {
		d.Metrics = NewMetrics()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /v1/meta", d.meta)
	mux.HandleFunc("GET /v1/openapi.yaml", openAPI)
	mux.HandleFunc("GET /v1/schemas/{name}", schema)
	mux.Handle("GET /v1/whoami", d.authed(whoami))
	mux.Handle("GET /v1/health", d.authed(d.health, gen.ScopeHealthRead))
	mux.Handle("GET /metrics", d.authed(d.metrics, gen.ScopeMetricsRead))

	// MCP (Streamable HTTP, every method): authenticated here, then the mcp service's.
	mux.Handle("/mcp", d.authed(d.mcpProxy()))

	// Identity (TASK-020). Reads require their scope here; privileged actions check theirs
	// inside authz.Audited, so a refused one is audited too.
	mux.Handle("GET /v1/applications", d.authed(d.listApplications, gen.ScopeAppsRead))
	mux.Handle("POST /v1/applications", d.authed(d.createApplication))
	mux.Handle("GET /v1/applications/{id}", d.authed(d.getApplication, gen.ScopeAppsRead))
	mux.Handle("PATCH /v1/applications/{id}", d.authed(d.updateApplication))
	mux.Handle("GET /v1/agents", d.authed(d.listAgents, gen.ScopeAgentsRead))
	mux.Handle("POST /v1/agents", d.authed(d.createAgent))
	mux.Handle("GET /v1/agents/{id}", d.authed(d.getAgent, gen.ScopeAgentsRead))
	mux.Handle("PATCH /v1/agents/{id}", d.authed(d.updateAgent))
	mux.Handle("GET /v1/credentials", d.authed(d.listCredentials, gen.ScopeCredentialsWrite))
	mux.Handle("POST /v1/credentials", d.authed(d.createCredential))
	mux.Handle("POST /v1/credentials/{id}/revoke", d.authed(d.revokeCredential))
	mux.Handle("GET /v1/audit", d.authed(d.searchAudit, gen.ScopeAuditRead))

	// Approvals (TASK-021). Anyone may read their own requests; core/approvals allows only
	// operators with approvals:decide to decide, and audits every refusal.
	if d.Approvals != nil {
		mux.Handle("GET /v1/approvals", d.authed(d.listApprovals))
		mux.Handle("GET /v1/approvals/{id}", d.authed(d.getApproval))
		mux.Handle("POST /v1/approvals/{id}/approve", d.authed(d.decideApproval(true)))
		mux.Handle("POST /v1/approvals/{id}/decline", d.authed(d.decideApproval(false)))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, errs.New(gen.ErrNotFound, errs.WithMessage("No endpoint has this path and method.")))
	})
	return d.outer(mux)
}

// healthz answers while the process runs, with no internal detail (API-006).
func healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// whoami describes the caller (whoami.v1.json).
func whoami(w http.ResponseWriter, _ *http.Request, p authz.Principal) {
	writeJSON(w, http.StatusOK, p.Whoami())
}

// metrics writes the request metrics in the Prometheus text format, for metrics:read.
func (d Deps) metrics(w http.ResponseWriter, _ *http.Request, _ authz.Principal) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = d.Metrics.Write(w) // the client may have gone
}

// authed authenticates the bearer credential, applies its rate limit and requires scopes,
// then runs h with the principal. Every refusal is an error body: 401 AUTH_UNAUTHENTICATED
// (missing, malformed, unknown, wrong, expired or revoked credential), 429 RATE_LIMITED,
// 403 AUTH_FORBIDDEN, or 503 DEPENDENCY_UNAVAILABLE when the database or Redis can't answer.
func (d Deps) authed(h func(http.ResponseWriter, *http.Request, authz.Principal), scopes ...gen.Scope) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if header == "" {
			writeError(w, errs.New(gen.ErrAuthUnauthenticated))
			return
		}
		tok, err := authz.BearerToken(header)
		if err != nil {
			writeError(w, err)
			return
		}
		p, err := d.Auth.Authenticate(r.Context(), tok.String())
		if err != nil {
			writeError(w, err)
			return
		}
		if rec, ok := w.(*recorder); ok {
			rec.principal = &p
		}
		if err := d.Limiter.Allow(r.Context(), p); err != nil {
			writeError(w, err)
			return
		}
		if err := p.Require(scopes...); err != nil {
			writeError(w, err)
			return
		}
		h(w, r, p)
	})
}

// outer is the middleware every request passes through: a request ID (X-Request-ID, taken
// from the client when it is a safe value), CORS, panic recovery, one log line and the
// metrics. Logs never hold headers, the query string or bodies, so credentials can't reach
// them.
func (d Deps) outer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := requestID(r.Header.Get("X-Request-ID"))
		ctx := log.WithRequestID(r.Context(), id)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", id)
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		func() {
			defer func() {
				if v := recover(); v != nil {
					d.Log.ErrorContext(ctx, "panic", slog.Any("panic", v))
					if !rec.wrote {
						writeError(rec, errs.New(gen.ErrInternal))
					}
					rec.code = string(gen.ErrInternal)
				}
			}()
			if d.cors(rec, r) {
				return
			}
			next.ServeHTTP(rec, r)
		}()
		route := routeOf(r.Pattern)
		elapsed := time.Since(start)
		d.Metrics.observe(r.Method, route, rec.status, rec.code, elapsed)
		attrs := []slog.Attr{
			slog.String("method", r.Method), slog.String("route", route), slog.String("path", r.URL.Path),
			slog.Int("status", rec.status), slog.Float64("durationMs", float64(elapsed.Microseconds())/1000),
		}
		if rec.principal != nil {
			attrs = append(attrs, slog.String("principalType", string(rec.principal.Type)), slog.String("principalId", rec.principal.ID))
		}
		level := slog.LevelInfo
		if rec.code != "" {
			attrs = append(attrs, slog.String("code", rec.code))
		}
		if rec.status >= http.StatusInternalServerError {
			level = slog.LevelError
			if rec.err != nil {
				// The cause stays in the logs, scrubbed of registered secrets; never in the body.
				attrs = append(attrs, slog.String("error", rec.err.Error()))
			}
		}
		d.Log.LogAttrs(ctx, level, "request", attrs...)
	})
}

// cors adds the CORS headers for an allowed Origin and answers its preflight requests
// (returning true). Other origins get no CORS headers, so browsers refuse the response.
func (d Deps) cors(w http.ResponseWriter, r *http.Request) bool {
	if len(d.CORSOrigins) == 0 {
		return false
	}
	h := w.Header()
	h.Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	if origin == "" || !slices.Contains(d.CORSOrigins, origin) {
		return false
	}
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After, Location, WWW-Authenticate")
	if r.Method != http.MethodOptions || r.Header.Get("Access-Control-Request-Method") == "" {
		return false
	}
	h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID, X-Starpath-Interface")
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return true
}

// safeRequestID is a client-supplied request ID the gateway keeps: short, and only
// characters that can't forge log lines or headers.
var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func requestID(fromClient string) string {
	if safeRequestID.MatchString(fromClient) {
		return fromClient
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand never fails on supported platforms
	return hex.EncodeToString(b)
}

// routeOf is the path of a ServeMux pattern ("GET /v1/whoami" → "/v1/whoami"), or
// "unmatched" for requests no route took.
func routeOf(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	if pattern == "" || pattern == "/" {
		return "unmatched"
	}
	return pattern
}

// recorder keeps what the logs and metrics need about a response.
type recorder struct {
	http.ResponseWriter
	status    int
	wrote     bool
	code      string // the error code, for an error response
	err       error  // the error, for logs
	principal *authz.Principal
}

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection (flushing, deadlines).
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
