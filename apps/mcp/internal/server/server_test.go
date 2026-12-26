package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Bankole2000/starpath/apps/mcp/internal/gateway"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// Credentials the fake gateway knows, and their scopes.
const (
	fullAgent   = "sp_agt_fullfull_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	narrowAgent = "sp_agt_narrowww_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

var scopesOf = map[string][]gen.Scope{
	fullAgent:   {gen.ScopeHealthRead, gen.ScopeAuditRead, gen.ScopeCredentialsRevoke},
	narrowAgent: {gen.ScopeAgentsRead},
}

// The credential IDs the fake gateway revokes directly, or holds for approval.
const (
	ownCredential   = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	otherCredential = "0b9d2a64-6f3e-4c1a-9e7d-2f6b8c1d3e5a"
)

func example(t *testing.T, schema, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "examples", schema, file))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeGateway answers like the gateway, with documents from the contract's examples, and
// records every request it gets.
type fakeGateway struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
}

func (f *fakeGateway) seen(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == method && r.URL.Path == path {
			n++
		}
	}
	return n
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	f := &fakeGateway{}
	health := example(t, "status.v1", "valid-unhealthy.json")
	audit := example(t, "audit-record-list.v1", "valid-page.json")
	pending := example(t, "approval-request.v1", "valid-pending.json")
	credential := example(t, "credential.v1", "valid-revoked.json")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Clone(context.Background()))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		cred, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		scopes, known := scopesOf[cred]
		if !known || r.Header.Get("X-Starpath-Interface") != "mcp" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"AUTH_UNAUTHENTICATED","message":"The request has no valid credential."}}`))
			return
		}
		need := map[string]gen.Scope{"/v1/health": gen.ScopeHealthRead, "/v1/audit": gen.ScopeAuditRead}[r.URL.Path]
		if strings.HasSuffix(r.URL.Path, "/revoke") {
			need = gen.ScopeCredentialsRevoke
		}
		if need != "" && !slices.Contains(scopes, need) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"AUTH_FORBIDDEN","message":"The credential lacks a scope.","details":{"scope":"` + string(need) + `"}}}`))
			return
		}
		switch {
		case r.URL.Path == "/v1/whoami":
			_ = json.NewEncoder(w).Encode(gen.Whoami{
				PrincipalType: "agent", PrincipalID: "5e6f7a8b-9c0d-4e1f-a2b3-c4d5e6f7a8b9", Scopes: scopes,
				Credential: gen.WhoamiCredential{ID: ownCredential, Prefix: "k3x9q2ab"},
			})
		case r.URL.Path == "/v1/health":
			_, _ = w.Write(health)
		case r.URL.Path == "/v1/audit":
			_, _ = w.Write(audit)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/credentials/"+ownCredential+"/revoke":
			_, _ = w.Write(credential)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/credentials/"+otherCredential+"/revoke":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write(pending)
		case strings.HasPrefix(r.URL.Path, "/v1/approvals/apr_"):
			_, _ = w.Write(pending)
		case r.URL.Path == "/v1/openapi.yaml":
			w.Header().Set("Content-Type", "application/yaml")
			doc, _ := contracts.OpenAPI(contracts.OpenAPIGateway)
			_, _ = w.Write(doc)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","message":"Not found."}}`))
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// mcpServer is the service in front of gw.
func mcpServer(t *testing.T, gwURL string) *httptest.Server {
	t.Helper()
	h, err := New(Deps{Gateway: gateway.New(gwURL, "test", 5*time.Second), Log: slog.New(slog.DiscardHandler), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// connect opens an MCP SDK client session as token.
func connect(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
		raw, _ := json.Marshal([]any{tl.InputSchema, tl.OutputSchema})
		if bytes.Contains(raw, []byte("../schemas/")) {
			t.Errorf("%s: its schemas reference ../schemas/; they must be self-contained", tl.Name)
		}
	}
	slices.Sort(names)
	return names
}

// structured returns a successful result's structured content, re-decoded as plain JSON.
func structured(t *testing.T, res *mcp.CallToolResult) any {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// TC-026 (Streamable HTTP): an MCP SDK client lists the tools and calls get_health, which
// returns status.v1.json as structured content; every tool result matches its schema.
func TestAClientListsToolsAndCallsGetHealth(t *testing.T) {
	gw := newFakeGateway(t)
	cs := connect(t, mcpServer(t, gw.URL).URL+"/mcp", fullAgent)
	if got := toolNames(t, cs); !slices.Equal(got, []string{"get_approval", "get_health", "revoke_credential", "search_audit", "whoami"}) {
		t.Errorf("tools %v", got)
	}
	res := call(t, cs, "get_health", nil)
	if res.IsError {
		t.Fatalf("get_health failed: %+v", res.StructuredContent)
	}
	if err := contracts.Validate(contracts.SchemaStatus, structured(t, res)); err != nil {
		t.Errorf("get_health's structured content isn't status.v1.json: %v", err)
	}
	if len(res.Content) != 1 {
		t.Errorf("content %v", res.Content)
	}

	for name, args := range map[string]map[string]any{
		"whoami":            nil,
		"get_health":        nil,
		"search_audit":      {"action": "credentials.revoke", "limit": 10},
		"revoke_credential": {"credentialId": ownCredential},
		"get_approval":      {"approvalId": "apr_3f9c2a7b1e4d8c06"},
	} {
		res := call(t, cs, name, args)
		if res.IsError {
			t.Errorf("%s failed: %+v", name, res.StructuredContent)
			continue
		}
		if err := contracts.ValidateToolOutput(name, structured(t, res)); err != nil {
			t.Errorf("%s: the result doesn't match mcp/tools.v1.json: %v", name, err)
		}
	}
	// Every call went to the gateway as the caller, from the mcp interface.
	gw.mu.Lock()
	defer gw.mu.Unlock()
	for _, r := range gw.requests {
		if r.Header.Get("Authorization") != "Bearer "+fullAgent || r.Header.Get("X-Starpath-Interface") != "mcp" || r.Header.Get("X-Request-ID") == "" {
			t.Errorf("%s %s: headers %v", r.Method, r.URL, r.Header)
		}
	}
}

// An agent without health:read neither sees get_health (nor the status resource and the
// diagnose prompt) nor can call it; the gateway is never asked for the health.
func TestToolsOutsideTheScopesAreHiddenAndRefused(t *testing.T) {
	gw := newFakeGateway(t)
	cs := connect(t, mcpServer(t, gw.URL).URL+"/mcp", narrowAgent)
	if got := toolNames(t, cs); !slices.Equal(got, []string{"get_approval", "whoami"}) {
		t.Errorf("tools %v", got)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_health"})
	if err == nil && !res.IsError {
		t.Error("the hidden tool ran")
	}
	if n := gw.seen(http.MethodGet, "/v1/health"); n != 0 {
		t.Errorf("the gateway was asked for the health %d times", n)
	}
	resources, err := cs.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range resources.Resources {
		if r.URI == "starpath://status" {
			t.Error("the status resource is listed")
		}
	}
	prompts, err := cs.ListPrompts(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(prompts.Prompts) != 0 {
		t.Errorf("prompts %v", prompts.Prompts)
	}
}

// TC-027 (MCP): revoking another principal's credential returns the pending approval
// request; nothing is revoked (the gateway held it).
func TestRevokingAnothersCredentialReturnsThePendingRequest(t *testing.T) {
	gw := newFakeGateway(t)
	cs := connect(t, mcpServer(t, gw.URL).URL+"/mcp", fullAgent)
	res := call(t, cs, "revoke_credential", map[string]any{"credentialId": otherCredential})
	if res.IsError {
		t.Fatalf("failed: %+v", res.StructuredContent)
	}
	out, _ := structured(t, res).(map[string]any)
	req, ok := out["approvalRequest"].(map[string]any)
	if !ok || req["status"] != "pending" || out["credential"] != nil {
		t.Errorf("result %v, want only the pending approval request", out)
	}
	if err := contracts.ValidateToolOutput("revoke_credential", out); err != nil {
		t.Error(err)
	}
	if n := gw.seen(http.MethodPost, "/v1/credentials/"+otherCredential+"/revoke"); n != 1 {
		t.Errorf("revoke requests: %d", n)
	}
}

// Failed calls are isError with the error body as structured content: a gateway refusal,
// and arguments that break the input schema (which never reach the gateway).
func TestFailedCallsReturnTheErrorBody(t *testing.T) {
	gw := newFakeGateway(t)
	cs := connect(t, mcpServer(t, gw.URL).URL+"/mcp", fullAgent)
	for _, c := range []struct {
		name string
		args map[string]any
		code gen.ErrorCode
	}{
		{"get_approval", map[string]any{"approvalId": "not-an-id"}, gen.ErrValidationFailed},
		{"search_audit", map[string]any{"limit": 0}, gen.ErrValidationFailed},
		{"revoke_credential", map[string]any{"credentialId": "11111111-2222-4333-8444-555555555555"}, gen.ErrNotFound},
	} {
		res := call(t, cs, c.name, c.args)
		if !res.IsError {
			t.Errorf("%s: not an error", c.name)
			continue
		}
		body := structured(t, res)
		if err := contracts.Validate(contracts.SchemaError, body); err != nil {
			t.Errorf("%s: the structured content isn't error.v1.json: %v", c.name, err)
		}
		if code, _ := body.(map[string]any)["error"].(map[string]any)["code"].(string); code != string(c.code) {
			t.Errorf("%s: code %s, want %s", c.name, code, c.code)
		}
	}
	if n := gw.seen(http.MethodGet, "/v1/approvals/not-an-id"); n != 0 {
		t.Error("invalid arguments reached the gateway")
	}
}

// A request without a valid credential is 401 with WWW-Authenticate: Bearer; an
// unreachable gateway is 503.
func TestRequestsAreAuthenticatedWithTheGateway(t *testing.T) {
	gw := newFakeGateway(t)
	srv := mcpServer(t, gw.URL)
	for _, header := range []string{"", "Bearer ", "Bearer sp_agt_unknownn_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "Basic abc"} {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{}`))
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%q: %d %q", header, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
		if err := contracts.ValidateJSON(contracts.SchemaError, body); err != nil {
			t.Errorf("%q: %v", header, err)
		}
	}
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, mcpServer(t, downURL).URL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+fullAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("gateway down: %d", resp.StatusCode)
	}
}

func TestResourcesAndThePrompt(t *testing.T) {
	gw := newFakeGateway(t)
	cs := connect(t, mcpServer(t, gw.URL).URL+"/mcp", fullAgent)
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "starpath://status"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Contents) != 1 || contracts.ValidateJSON(contracts.SchemaStatus, []byte(res.Contents[0].Text)) != nil {
		t.Errorf("status resource %+v", res.Contents)
	}
	res, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "starpath://openapi/gateway.v1"})
	if err != nil || len(res.Contents) != 1 || !strings.HasPrefix(res.Contents[0].Text, "openapi: ") || res.Contents[0].MIMEType != "application/yaml" {
		t.Errorf("openapi resource: %v", err)
	}
	p, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "diagnose_deployment", Arguments: map[string]string{"service": "postgres"}})
	if err != nil {
		t.Fatal(err)
	}
	text := p.Messages[0].Content.(*mcp.TextContent).Text
	for _, want := range []string{"get_health", "search_audit", "postgres", "starpath status"} {
		if !strings.Contains(text, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, text)
		}
	}
	if _, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "diagnose_deployment", Arguments: map[string]string{"service": "a\nb"}}); err == nil {
		t.Error("a bad service name was accepted")
	}
	if n := gw.seen(http.MethodPost, "/v1/credentials/"+ownCredential+"/revoke"); n != 0 {
		t.Error("reading changed something")
	}
}

func TestLiveness(t *testing.T) {
	resp, err := http.Get(mcpServer(t, "http://127.0.0.1:9").URL + "/healthz") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status %d", resp.StatusCode)
	}
}
