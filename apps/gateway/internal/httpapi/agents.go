package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httputil"
	"regexp"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// What agents and clients need besides identity (TASK-021): version metadata, the published
// contracts, the deployment's health and the authenticated MCP endpoint.

// APIVersion is the REST API version, the path prefix without its slash.
const APIVersion = "v1"

// meta is the gateway's versions (meta.v1.json), unauthenticated.
func (d Deps) meta(w http.ResponseWriter, _ *http.Request) {
	m := gen.Meta{ApiVersion: APIVersion, ServerVersion: orDev(d.Version), MinimumCliVersion: d.MinCLIVersion}
	if manifest, err := contracts.LoadMCPManifest(); err == nil {
		m.McpProtocolVersion = &manifest.ProtocolRevision
	}
	writeJSON(w, http.StatusOK, m)
}

func orDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

// openAPI serves gateway.v1.yaml with its schema references pointing to schemas/<name>
// (relative to /v1/), where this gateway serves them.
func openAPI(w http.ResponseWriter, _ *http.Request) {
	doc, err := contracts.OpenAPI(contracts.OpenAPIGateway)
	if err != nil {
		writeError(w, errs.Wrap(gen.ErrInternal, err))
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ServedOpenAPI(doc))
}

// ServedOpenAPI is the OpenAPI document as /v1/openapi.yaml serves it: ../schemas/<name>
// references become schemas/<name>.
func ServedOpenAPI(doc []byte) []byte {
	return bytes.ReplaceAll(doc, []byte(`"../schemas/`), []byte(`"schemas/`))
}

var schemaName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*\.v[1-9][0-9]*\.json$`)

// schema serves one embedded JSON Schema as packages/contracts holds it.
func schema(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var doc []byte
	var err error
	if schemaName.MatchString(name) {
		doc, err = contracts.SchemaJSON(name)
	}
	if doc == nil || err != nil {
		writeError(w, errs.New(gen.ErrNotFound, errs.WithMessage("There is no schema named %q.", name)))
		return
	}
	w.Header().Set("Content-Type", "application/schema+json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(doc) //nolint:gosec // an embedded contract file picked by a validated name, served as application/schema+json
}

// health reports the deployment's health (status.v1.json) as the gateway sees it, for
// health:read. It answers 200 with healthy false when a dependency is down.
func (d Deps) health(w http.ResponseWriter, r *http.Request, _ authz.Principal) {
	if d.Health == nil {
		writeError(w, errs.New(gen.ErrDependencyUnavailable, errs.WithMessage("This gateway has no health checks configured.")))
		return
	}
	writeJSON(w, http.StatusOK, d.Health(r.Context()))
}

// mcpProxy passes an authenticated request to the mcp service (Streamable HTTP), streaming
// its answer: the caller's credential goes along, since the mcp service calls the gateway
// with it, and so does the request ID. Requests without a valid credential never reach it
// (authed answers 401 first).
func (d Deps) mcpProxy() func(http.ResponseWriter, *http.Request, authz.Principal) {
	if d.MCPUpstream == nil {
		return func(w http.ResponseWriter, _ *http.Request, _ authz.Principal) {
			writeError(w, errs.New(gen.ErrDependencyUnavailable, errs.WithMessage("This gateway has no MCP service configured.")))
		}
	}
	up := *d.MCPUpstream
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			out := pr.Out.URL
			out.Scheme, out.Host, out.Path, out.RawPath = up.Scheme, up.Host, up.Path, up.RawPath
			pr.Out.Host = up.Host
			pr.Out.Header.Set("X-Request-ID", log.RequestID(pr.In.Context()))
		},
		// Streamable HTTP answers may be event streams: pass every chunk on at once.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // the client went away
			}
			writeError(w, errs.Wrap(gen.ErrDependencyUnavailable, err, errs.WithMessage("The MCP service doesn't answer.")))
		},
	}
	return func(w http.ResponseWriter, r *http.Request, _ authz.Principal) {
		proxy.ServeHTTP(w, r)
	}
}
