package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// m2Gateway is a stub gateway for the approvals and MCP commands: whoami and meta, the
// approval endpoints with an operator, an agent and the revocations the agent's requests
// hold, and a stateless /mcp built with the official SDK (as the mcp service is) that lists
// only what the caller's scopes allow. Its answers are checked against the contract.
type m2Gateway struct {
	*httptest.Server
	t          *testing.T
	mu         sync.Mutex
	minCLI     string
	principals map[string]gen.Whoami // by credential
	approvals  map[string]*gen.ApprovalRequest
	order      []string
	revoked    map[string]int // credential ID → times the revocation ran
	requests   []string       // "METHOD path" of every request
	healthErr  *gen.ErrorBody // when set, get_health fails with this error body (isError)
	healthSlow bool           // when set, get_health answers after 3s
}

const (
	m2Operator = "sp_op_operator_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	m2Agent    = "sp_agt_agent001_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	m2Narrow   = "sp_agt_agent002_CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC"
)

func newM2Gateway(t *testing.T) *m2Gateway {
	who := func(kind gen.WhoamiPrincipalType, id, prefix string, scopes ...gen.Scope) gen.Whoami {
		return gen.Whoami{PrincipalType: kind, PrincipalID: id, Scopes: append([]gen.Scope{}, scopes...),
			Credential: gen.WhoamiCredential{ID: "00000000-0000-4000-8000-0000000000" + prefix[len(prefix)-2:], Prefix: prefix}}
	}
	g := &m2Gateway{t: t, minCLI: "0.1.0", approvals: map[string]*gen.ApprovalRequest{}, revoked: map[string]int{},
		principals: map[string]gen.Whoami{
			m2Operator: who("operator", "00000000-0000-4000-8000-000000000001", "operator", gen.ScopeHealthRead, gen.ScopeAuditRead, gen.ScopeApprovalsDecide),
			m2Agent:    who("agent", "00000000-0000-4000-8000-000000000a01", "agent001", gen.ScopeHealthRead, gen.ScopeCredentialsRevoke),
			m2Narrow:   who("agent", "00000000-0000-4000-8000-000000000a02", "agent002"),
		}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/meta", func(w http.ResponseWriter, _ *http.Request) {
		g.reply(w, http.StatusOK, contracts.SchemaMeta, gen.Meta{ApiVersion: "v1", MinimumCliVersion: g.minCLI, ServerVersion: "0.2.0"})
	})
	mux.HandleFunc("GET /v1/whoami", g.authed(func(w http.ResponseWriter, _ *http.Request, who gen.Whoami) {
		g.reply(w, http.StatusOK, contracts.SchemaWhoami, who)
	}))
	mux.HandleFunc("GET /v1/approvals", g.authed(g.listApprovals))
	mux.HandleFunc("GET /v1/approvals/{id}", g.authed(g.getApproval))
	mux.HandleFunc("POST /v1/approvals/{id}/{decision}", g.authed(g.decide))
	mux.HandleFunc("POST /v1/credentials/{id}/revoke", g.authed(g.revoke))
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return g.mcpServer(g.principals[bearer(r)])
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux.Handle("/mcp", g.authed(func(w http.ResponseWriter, r *http.Request, _ gen.Whoami) { mcpHandler.ServeHTTP(w, r) }))
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.requests = append(g.requests, r.Method+" "+r.URL.Path)
		g.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(g.Close)
	return g
}

func bearer(r *http.Request) string {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return tok
}

func (g *m2Gateway) reply(w http.ResponseWriter, status int, schema string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		g.t.Error(err)
	}
	if err := contracts.ValidateJSON(schema, raw); err != nil {
		g.t.Errorf("the stub's answer isn't %s: %v\n%s", schema, err, raw)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (g *m2Gateway) fail(w http.ResponseWriter, status int, code gen.ErrorCode) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	g.reply(w, status, contracts.SchemaError, gen.ErrorBody{Error: gen.ErrorDetail{Code: string(code), Message: "refused"}})
}

func (g *m2Gateway) authed(h func(http.ResponseWriter, *http.Request, gen.Whoami)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, ok := g.principals[bearer(r)]
		if !ok {
			g.fail(w, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)
			return
		}
		h(w, r, who)
	}
}

func ref(who gen.Whoami) gen.PrincipalRef {
	return gen.PrincipalRef{PrincipalType: gen.PrincipalRefPrincipalType(who.PrincipalType), PrincipalID: who.PrincipalID}
}

// revoke holds every agent's revocation for approval (another principal's credential) and
// runs the operator's.
func (g *m2Gateway) revoke(w http.ResponseWriter, r *http.Request, who gen.Whoami) {
	g.mu.Lock()
	defer g.mu.Unlock()
	cred := r.PathValue("id")
	preview := gen.ApprovalRequestPreview{"credential": map[string]any{"id": cred, "revokedAt": nil}}
	if who.PrincipalType == "operator" {
		g.revoked[cred]++
		g.reply(w, http.StatusOK, contracts.SchemaCredential, gen.Credential{ID: cred, Prefix: "k0000001", PrincipalType: "application",
			PrincipalID: "00000000-0000-4000-8000-000000000b01", Scopes: []gen.Scope{}, RevokedAt: ptr(time.Now().UTC())})
		return
	}
	id := fmt.Sprintf("apr_%016x", len(g.order)+1)
	now := time.Now().UTC().Truncate(time.Second)
	a := &gen.ApprovalRequest{ID: id, Status: "pending", Action: "credentials.revoke", Target: "credential:" + cred, Preview: preview,
		RequestedBy: ref(who), CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)}
	g.approvals[id] = a
	g.order = append([]string{id}, g.order...)
	g.reply(w, http.StatusAccepted, contracts.SchemaApprovalRequest, a)
}

func ptr[T any](v T) *T { return &v }

func (g *m2Gateway) listApprovals(w http.ResponseWriter, r *http.Request, who gen.Whoami) {
	g.mu.Lock()
	defer g.mu.Unlock()
	list := gen.ApprovalRequestList{Items: []gen.ApprovalRequest{}}
	for _, id := range g.order {
		a := g.approvals[id]
		mine := who.PrincipalType == "operator" || a.RequestedBy.PrincipalID == who.PrincipalID
		if mine && (r.URL.Query().Get("status") == "" || string(a.Status) == r.URL.Query().Get("status")) {
			list.Items = append(list.Items, *a)
		}
	}
	g.reply(w, http.StatusOK, contracts.SchemaApprovalRequestList, list)
}

func (g *m2Gateway) getApproval(w http.ResponseWriter, r *http.Request, who gen.Whoami) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a, ok := g.approvals[r.PathValue("id")]
	if !ok || (who.PrincipalType != "operator" && a.RequestedBy.PrincipalID != who.PrincipalID) {
		g.fail(w, http.StatusNotFound, gen.ErrNotFound)
		return
	}
	g.reply(w, http.StatusOK, contracts.SchemaApprovalRequest, a)
}

func (g *m2Gateway) decide(w http.ResponseWriter, r *http.Request, who gen.Whoami) {
	g.mu.Lock()
	defer g.mu.Unlock()
	decision := r.PathValue("decision")
	if decision != "approve" && decision != "decline" {
		g.fail(w, http.StatusNotFound, gen.ErrNotFound)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		if err := contracts.ValidateJSON(contracts.SchemaApprovalDecision, raw); err != nil {
			g.t.Errorf("decision body: %v\n%s", err, raw)
		}
	}
	if !slices.Contains(who.Scopes, gen.ScopeApprovalsDecide) {
		g.fail(w, http.StatusForbidden, gen.ErrAuthForbidden)
		return
	}
	a, ok := g.approvals[r.PathValue("id")]
	if !ok {
		g.fail(w, http.StatusNotFound, gen.ErrNotFound)
		return
	}
	if a.Status != "pending" {
		g.fail(w, http.StatusConflict, gen.ErrApprovalAlreadyDecided)
		return
	}
	var body gen.ApprovalDecision
	_ = json.Unmarshal(raw, &body)
	now := time.Now().UTC().Truncate(time.Second)
	a.DecidedBy, a.DecidedAt, a.Reason = ptr(ref(who)), &now, body.Reason
	if decision == "approve" {
		cred := strings.TrimPrefix(a.Target, "credential:")
		g.revoked[cred]++ // the stored operation runs, once
		a.Status = "approved"
		a.Result = gen.ApprovalRequestResult{"credential": map[string]any{"id": cred, "revokedAt": now.Format(time.RFC3339)}}
	} else {
		a.Status = "declined"
	}
	g.reply(w, http.StatusOK, contracts.SchemaApprovalRequest, a)
}

func (g *m2Gateway) healthDoc() map[string]any {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "examples", "status.v1", "valid-healthy.json"))
	if err != nil {
		g.t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		g.t.Fatal(err)
	}
	return doc
}

// mcpServer is what the mcp service serves the caller: whoami always, get_health with
// health:read, the status resource and the diagnose prompt.
func (g *m2Gateway) mcpServer(who gen.Whoami) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "starpath", Title: "Starpath", Version: "0.2.0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Resources: &mcp.ResourceCapabilities{}, Prompts: &mcp.PromptCapabilities{}},
	})
	structured := func(v any) *mcp.CallToolResult {
		raw, _ := json.Marshal(v)
		return &mcp.CallToolResult{StructuredContent: v, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
	}
	object := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}}
	s.AddTool(&mcp.Tool{Name: "whoami", Title: "Who am I", Description: "The caller's identity.", InputSchema: object,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return structured(who), nil })
	if slices.Contains(who.Scopes, gen.ScopeHealthRead) {
		s.AddTool(&mcp.Tool{Name: "get_health", Title: "Get deployment health", Description: "Each service's status.", InputSchema: object,
			OutputSchema: map[string]any{"type": "object", "required": []any{"deployment", "healthy", "services"}},
			Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}},
			func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				g.mu.Lock()
				failure, slow := g.healthErr, g.healthSlow
				g.mu.Unlock()
				if slow { // past the CLI's --timeout; the stub can't rely on seeing it hang up
					select {
					case <-ctx.Done():
					case <-time.After(3 * time.Second):
					}
					return structured(g.healthDoc()), nil
				}
				if failure != nil {
					res := structured(failure)
					res.IsError = true
					return res, nil
				}
				return structured(g.healthDoc()), nil
			})
		s.AddResource(&mcp.Resource{URI: "starpath://status", Name: "status", MIMEType: "application/json"},
			func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				raw, _ := json.Marshal(g.healthDoc())
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: string(raw)}}}, nil
			})
	}
	s.AddPrompt(&mcp.Prompt{Name: "diagnose_deployment", Description: "Find why the deployment is unhealthy.",
		Arguments: []*mcp.PromptArgument{{Name: "service"}}},
		func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "Diagnose " + req.Params.Arguments["service"]}}}}, nil
		})
	return s
}

// m2Env is a CLI environment with profiles for the stub: "ops" (operator), "agent" and
// "narrow" (an agent without health:read).
type m2Env struct {
	profileEnv
	gw *m2Gateway
}

func newM2Env(t *testing.T) m2Env {
	e := m2Env{profileEnv: newProfileEnv(t), gw: newM2Gateway(t)}
	for name, cred := range map[string]string{"ops": m2Operator, "agent": m2Agent, "narrow": m2Narrow, "bad": "sp_agt_unknown1_DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD"} {
		e.addProfileAt(t, name, e.gw.URL, cred)
	}
	return e
}

func (p profileEnv) addProfileAt(t *testing.T, name, url, cred string) {
	t.Helper()
	p.store[name] = cred
	path, err := remote.UserConfigPath(func(k string) string { return map[string]string{remote.UserConfigVar: p.userConfig}[k] })
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := remote.LoadProfiles(path)
	if err != nil {
		t.Fatal(err)
	}
	profiles.Profiles[name] = remote.ProfileEntry{URL: url}
	if err := profiles.Save(path); err != nil {
		t.Fatal(err)
	}
}

func (e m2Env) as(t *testing.T, profile, stdin string, args ...string) result {
	t.Helper()
	return e.run(t, stdin, append(args, "--profile", profile)...)
}

// serve runs `starpath mcp serve` on pipes and returns an SDK client session over them, as
// a local MCP client (a coding agent) would run it.
func (e m2Env) serve(t *testing.T, profile string) (*mcp.ClientSession, func() (int, string)) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		env := Env{
			Args: []string{"mcp", "serve", "--profile", profile}, Stdin: inR, Stdout: outW, Stderr: &stderr, Build: testBuild,
			Credentials: e.store, Getenv: func(k string) string { return map[string]string{remote.UserConfigVar: e.userConfig}[k] },
		}
		code := run(context.Background(), env, nil)
		_ = outW.Close()
		done <- code
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "coding-agent", Version: "1.0.0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cs, err := client.Connect(ctx, &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		_ = inW.Close()
		t.Fatalf("connect over stdio: %v\nstderr: %s", err, stderr.String())
	}
	return cs, func() (int, string) {
		_ = cs.Close()
		_ = inW.Close()
		select {
		case code := <-done:
			return code, stderr.String()
		case <-time.After(10 * time.Second):
			t.Fatal("mcp serve didn't stop when stdin closed")
			return -1, ""
		}
	}
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// TC-026 over stdio: through `starpath mcp serve` a client lists the tools, resources and
// prompts the credential allows, with their schemas, and calls get_health, whose structured
// content is a status.v1.json document; an agent without health:read doesn't see the tool.
func TestMCPServeRelaysOverStdio(t *testing.T) {
	e := newM2Env(t)
	cs, stop := e.serve(t, "agent")
	if got := toolNames(t, cs); !slices.Equal(got, []string{"get_health", "whoami"}) {
		t.Errorf("tools %v", got)
	}
	tools, _ := cs.ListTools(context.Background(), nil)
	for _, tool := range tools.Tools {
		if tool.InputSchema == nil || (tool.Name == "get_health" && tool.OutputSchema == nil) {
			t.Errorf("%s lost its schemas: %+v", tool.Name, tool)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_health"})
	if err != nil || res.IsError {
		t.Fatalf("get_health: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := contracts.ValidateJSON(contracts.SchemaStatus, raw); err != nil {
		t.Errorf("get_health's structured content: %v\n%s", err, raw)
	}
	who, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "whoami", Arguments: map[string]any{}})
	if err != nil || !strings.Contains(fmt.Sprint(who.StructuredContent), "agent001") {
		t.Errorf("whoami: %v %+v", err, who)
	}
	resources, err := cs.ListResources(context.Background(), nil)
	if err != nil || len(resources.Resources) != 1 {
		t.Fatalf("resources: %v %+v", err, resources)
	}
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "starpath://status"})
	if err != nil || len(read.Contents) != 1 || !strings.Contains(read.Contents[0].Text, `"healthy"`) {
		t.Errorf("read: %v %+v", err, read)
	}
	prompt, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "diagnose_deployment", Arguments: map[string]string{"service": "redis"}})
	if err != nil || len(prompt.Messages) != 1 || !strings.Contains(prompt.Messages[0].Content.(*mcp.TextContent).Text, "redis") {
		t.Errorf("prompt: %v %+v", err, prompt)
	}
	if code, stderr := stop(); code != 0 || !strings.Contains(stderr, "Serving MCP on stdio for agent") {
		t.Errorf("serve: exit %d\n%s", code, stderr)
	}

	// Without health:read the relay neither lists nor reaches get_health.
	cs, stop = e.serve(t, "narrow")
	if got := toolNames(t, cs); !slices.Equal(got, []string{"whoami"}) {
		t.Errorf("narrow tools %v", got)
	}
	if res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_health"}); err == nil && !res.IsError {
		t.Error("the hidden tool ran")
	}
	stop()
}

// A bad credential never starts the relay: it exits 1 with AUTH_UNAUTHENTICATED on stderr,
// and /mcp itself answers 401 with WWW-Authenticate: Bearer.
func TestMCPServeRefusesABadCredential(t *testing.T) {
	e := newM2Env(t)
	r := e.as(t, "bad", "", "mcp", "serve")
	if r.code != 1 || !strings.Contains(r.stderr, "AUTH_UNAUTHENTICATED") || r.stdout != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %s", r.code, r.stdout, r.stderr)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.gw.URL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer sp_agt_unknown1_x")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("/mcp: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}

// mcp tools list and describe show what the credential may use, as contract documents.
func TestMCPToolsListAndDescribe(t *testing.T) {
	e := newM2Env(t)
	list := jsonAs(t, contracts.SchemaMCPToolList, e.as(t, "agent", "", "mcp", "tools", "list", "--json"))
	if n := len(list["tools"].([]any)); n != 2 {
		t.Errorf("tools %d", n)
	}
	narrow := jsonAs(t, contracts.SchemaMCPToolList, e.as(t, "narrow", "", "mcp", "tools", "list", "--json"))
	if n := len(narrow["tools"].([]any)); n != 1 {
		t.Errorf("narrow tools %d", n)
	}
	if r := e.as(t, "agent", "", "mcp", "tools", "list"); r.code != 0 || !strings.Contains(r.stdout, "get_health") || !strings.Contains(r.stdout, "read-only") {
		t.Errorf("table:\n%s", r.stdout)
	}
	tool := jsonAs(t, contracts.SchemaMCPTool, e.as(t, "agent", "", "mcp", "tools", "describe", "get_health", "--json"))
	if tool["outputSchema"] == nil {
		t.Errorf("describe: %v", tool)
	}
	if r := e.as(t, "agent", "", "mcp", "tools", "describe", "get_health"); r.code != 0 || !strings.Contains(r.stdout, "Output schema") {
		t.Errorf("describe table:\n%s", r.stdout)
	}
	if r := e.as(t, "narrow", "", "mcp", "tools", "describe", "get_health", "--json"); r.code != 1 || !strings.Contains(r.stdout, "NOT_FOUND") {
		t.Errorf("hidden tool: exit %d %s", r.code, r.stdout)
	}
}

// mcp test connects and calls get_health; without health:read it is AUTH_FORBIDDEN.
func TestMCPTest(t *testing.T) {
	e := newM2Env(t)
	doc := jsonAs(t, contracts.SchemaMCPTestResult, e.as(t, "agent", "", "mcp", "test", "--json"))
	if doc["url"] != e.gw.URL+"/mcp" || doc["protocolVersion"] == "" || doc["health"].(map[string]any)["healthy"] != true {
		t.Errorf("test: %v", doc)
	}
	if r := e.as(t, "agent", "", "mcp", "test"); r.code != 0 || !strings.Contains(r.stdout, "get_health: healthy") {
		t.Errorf("human:\n%s\n%s", r.stdout, r.stderr)
	}
	if r := e.as(t, "narrow", "", "mcp", "test", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_FORBIDDEN") {
		t.Errorf("narrow: exit %d %s", r.code, r.stdout)
	}
	if r := e.as(t, "bad", "", "mcp", "test", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_UNAUTHENTICATED") {
		t.Errorf("bad: exit %d %s", r.code, r.stdout)
	}

	// A failed get_health is the error in its body, hint and details included; a code this
	// CLI doesn't know is INTERNAL with the server's code in the details, not a crash.
	e.gw.mu.Lock()
	e.gw.healthErr = &gen.ErrorBody{Error: gen.ErrorDetail{Code: string(gen.ErrDependencyUnavailable), Message: "Redis is down.",
		Hint: ptr("Start redis."), Details: gen.ErrorBodyErrorDetails{"service": "redis"}}}
	e.gw.mu.Unlock()
	r := e.as(t, "agent", "", "mcp", "test", "--json")
	body := validProfileDoc(t, contracts.SchemaError, r)["error"].(map[string]any)
	if r.code != 4 || body["code"] != "DEPENDENCY_UNAVAILABLE" || body["hint"] != "Start redis." || body["details"].(map[string]any)["service"] != "redis" {
		t.Errorf("failed get_health: exit %d %v", r.code, body)
	}
	e.gw.mu.Lock()
	e.gw.healthErr = &gen.ErrorBody{Error: gen.ErrorDetail{Code: "SOMETHING_NEW", Message: "A newer error."}}
	e.gw.mu.Unlock()
	r = e.as(t, "agent", "", "mcp", "test", "--json")
	body = validProfileDoc(t, contracts.SchemaError, r)["error"].(map[string]any)
	if r.code != 1 || body["code"] != "INTERNAL" || body["details"].(map[string]any)["gatewayCode"] != "SOMETHING_NEW" {
		t.Errorf("unknown code: exit %d %v", r.code, body)
	}

	// Running out of time during a call is TIMEOUT (exit 6), not DEPENDENCY_UNAVAILABLE.
	e.gw.mu.Lock()
	e.gw.healthErr, e.gw.healthSlow = nil, true
	e.gw.mu.Unlock()
	for _, args := range [][]string{{"mcp", "test", "--json", "--timeout", "1s"}} {
		if r := e.as(t, "agent", "", args...); r.code != 6 || !strings.Contains(r.stdout, "TIMEOUT") {
			t.Errorf("%v: exit %d %s", args, r.code, r.stdout)
		}
	}

	e.gw.Close() // an unreachable gateway is exit 4
	if r := e.as(t, "agent", "", "mcp", "test", "--json"); r.code != 4 {
		t.Errorf("unreachable: exit %d %s", r.code, r.stdout)
	}
}

// mcp config prints both transports' configuration and never the credential.
func TestMCPConfig(t *testing.T) {
	e := newM2Env(t)
	r := e.as(t, "agent", "", "mcp", "config", "--json")
	doc := jsonAs(t, contracts.SchemaMCPClientConfig, r)
	stdio := doc["stdio"].(map[string]any)
	if fmt.Sprint(stdio["args"]) != "[mcp serve --profile agent]" || doc["streamableHttp"].(map[string]any)["url"] != e.gw.URL+"/mcp" {
		t.Errorf("config: %v", doc)
	}
	human := e.as(t, "agent", "", "mcp", "config")
	for _, out := range []string{r.stdout, human.stdout} {
		if strings.Contains(out, m2Agent) {
			t.Error("mcp config printed the credential")
		}
	}
	if !strings.Contains(human.stdout, `"mcpServers"`) || !strings.Contains(human.stdout, "<agent credential>") {
		t.Errorf("human:\n%s", human.stdout)
	}
	e.gw.mu.Lock()
	n := len(e.gw.requests)
	e.gw.mu.Unlock()
	if n != 0 {
		t.Errorf("mcp config called the gateway %d times", n)
	}
}

// The CLI warns when /v1/meta says it is older than the gateway supports, and not otherwise.
func TestMinimumVersionWarning(t *testing.T) {
	e := newM2Env(t)
	if r := e.as(t, "ops", "", "approvals", "list"); r.code != 0 || strings.Contains(r.stderr, "older than") {
		t.Errorf("supported: exit %d\n%s", r.code, r.stderr)
	}
	e.gw.mu.Lock()
	e.gw.minCLI = "9.0.0"
	e.gw.mu.Unlock()
	r := e.as(t, "ops", "", "approvals", "list", "--json")
	if r.code != 0 || !strings.Contains(r.stderr, "This CLI (1.2.3) is older than the gateway supports (9.0.0 or later)") {
		t.Errorf("too old: exit %d\n%s", r.code, r.stderr)
	}
	jsonAs(t, contracts.SchemaApprovalRequestList, r) // the warning never reaches stdout
}

// Every MCP request (listing, calls) fails with the command's own reason when its context
// ended: Ctrl+C is INTERRUPTED (exit 130), --timeout is TIMEOUT (exit 6); otherwise the
// server is unavailable (exit 4).
func TestMCPErrorKeepsTheContextsReason(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithTimeout(context.Background(), -time.Second)
	defer cancel2()
	for _, c := range []struct {
		ctx  context.Context
		exit int
	}{{cancelled, 130}, {expired, 6}, {context.Background(), 4}} {
		if got := errs.ExitCode(mcpError(c.ctx, errors.New("connection reset"), "list its tools")); got != c.exit {
			t.Errorf("exit %d, want %d", got, c.exit)
		}
	}
}
