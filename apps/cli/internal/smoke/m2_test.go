package smoke

// The M2 steps of the smoke suite (TC-020, TC-029), run against the started deployment:
// the published ports; two applications and an agent, each with its own credential, that
// authenticate independently; requests without, with a wrong and with a revoked credential;
// and a coding agent's MCP client calling get_health over stdio (`starpath mcp serve`) and
// Streamable HTTP (the gateway's /mcp). The commands are those of
// docs/runbooks/applications-and-agents.md and docs/runbooks/mcp-clients.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Bankole2000/starpath/packages/contracts"
)

// gatewayURL is the gateway of a deployment `starpath init` made with the defaults
// (network.bindAddress 127.0.0.1, gateway.port 19480).
const gatewayURL = "http://127.0.0.1:19480"

// principal is an application or agent the suite creates, with its credential.
type principal struct {
	kind, id, credentialID, secret string
}

func m2(t *testing.T, bin, dir, project string) {
	publishedPorts(t, project)

	// Two applications, each with a credential (the CLI, as the operator of the deployment
	// folder), and an agent for the first, whose credential the REST API issues.
	appA := application(t, bin, dir, "smoke-app-a")
	appB := application(t, bin, dir, "smoke-app-b")
	agent := ok(t, contracts.SchemaAgent, starpath(t, bin, dir, "agents", "register", "smoke-agent",
		"--app", "smoke-app-a", "--scope", "health:read", "--json", "--non-interactive"))
	operator := operatorToken(t, dir)
	var issued map[string]any
	call(t, http.MethodPost, "/v1/credentials", operator,
		map[string]any{"principalType": "agent", "principalId": agent["id"], "scopes": []string{"health:read"}},
		http.StatusCreated, contracts.SchemaIssuedCredential, &issued)
	agt := principal{kind: "agent", id: agent["id"].(string),
		credentialID: issued["credential"].(map[string]any)["id"].(string), secret: issued["secret"].(string)}

	// Each authenticates as itself only, and reads the deployment's health.
	for _, p := range []principal{appA, appB, agt} {
		var who map[string]any
		call(t, http.MethodGet, "/v1/whoami", p.secret, nil, http.StatusOK, contracts.SchemaWhoami, &who)
		if who["principalType"] != p.kind || who["principalId"] != p.id {
			t.Fatalf("whoami with %s %s's credential: %v", p.kind, p.id, who)
		}
		var status map[string]any
		call(t, http.MethodGet, "/v1/health", p.secret, nil, http.StatusOK, contracts.SchemaStatus, &status)
		gatewayHealthy(t, "GET /v1/health", status)
	}

	// Unauthorized requests fail with their stable codes.
	refused(t, "/v1/whoami", "", http.StatusUnauthorized, "AUTH_UNAUTHENTICATED")
	refused(t, "/v1/whoami", "sp_app_zzzzzzzz_"+strings.Repeat("A", 43), http.StatusUnauthorized, "AUTH_UNAUTHENTICATED")
	refused(t, "/v1/audit", appA.secret, http.StatusForbidden, "AUTH_FORBIDDEN") // no audit:read
	revoked := ok(t, contracts.SchemaCredential, starpath(t, bin, dir, "apps", "keys", "revoke", appB.credentialID,
		"--yes", "--json", "--non-interactive"))
	if revoked["revokedAt"] == nil {
		t.Fatalf("apps keys revoke: not revoked: %v", revoked)
	}
	refused(t, "/v1/whoami", appB.secret, http.StatusUnauthorized, "AUTH_UNAUTHENTICATED")
	var still map[string]any // the other application's credential is untouched
	call(t, http.MethodGet, "/v1/whoami", appA.secret, nil, http.StatusOK, contracts.SchemaWhoami, &still)

	// A coding agent's MCP client: Streamable HTTP with the agent's credential, and stdio
	// through `starpath mcp serve` for the deployment folder.
	httpClient := &http.Client{Transport: bearer{secret: agt.secret}, Timeout: time.Minute}
	mcpHealth(t, "Streamable HTTP", &mcp.StreamableClientTransport{Endpoint: gatewayURL + "/mcp", HTTPClient: httpClient, DisableStandaloneSSE: true})
	serveCtx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	serve := exec.CommandContext(serveCtx, bin, "mcp", "serve", "--config", filepath.Join(dir, "starpath.yaml")) //nolint:gosec // G204: the binary under test
	serve.Stderr = &logWriter{t: t, prefix: "mcp serve: "}
	mcpHealth(t, "stdio", &mcp.CommandTransport{Command: serve})
}

// publishedPorts is TC-029: only the gateway publishes a port, on 127.0.0.1:19480.
func publishedPorts(t *testing.T, project string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project="+project, //nolint:gosec // G204: a fixed command
		"--format", `{{.Label "com.docker.compose.service"}}|{{.Ports}}`).Output()
	if err != nil {
		t.Fatalf("docker ps: %v", err)
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		service, ports, _ := strings.Cut(line, "|")
		seen[service] = true
		var published []string
		for p := range strings.SplitSeq(ports, ",") {
			if p = strings.TrimSpace(p); strings.Contains(p, "->") {
				published = append(published, p)
			}
		}
		want := []string(nil)
		if service == "gateway" {
			want = []string{"127.0.0.1:19480->19480/tcp"}
		}
		if !slices.Equal(published, want) {
			t.Fatalf("TC-029: %s publishes %v, want %v (docker ps: %q)", service, published, want, ports)
		}
	}
	for _, s := range []string{"postgres", "redis", "gateway", "mcp"} {
		if !seen[s] {
			t.Fatalf("TC-029: no running %s container in %q", s, out)
		}
	}
	t.Logf("TC-029: published ports: %q", out)
}

// application creates an application with health:read and issues it a credential.
func application(t *testing.T, bin, dir, name string) principal {
	t.Helper()
	app := ok(t, contracts.SchemaApplication, starpath(t, bin, dir, "apps", "create", name,
		"--capability", "health:read", "--json", "--non-interactive"))
	key := ok(t, contracts.SchemaIssuedCredential, starpath(t, bin, dir, "apps", "keys", "create", name,
		"--json", "--non-interactive"))
	return principal{kind: "application", id: app["id"].(string),
		credentialID: key["credential"].(map[string]any)["id"].(string), secret: key["secret"].(string)}
}

// operatorToken is the deployment's bootstrap operator credential, which `starpath init`
// wrote to secrets/operator_token.
func operatorToken(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "secrets", "operator_token"))
	if err != nil {
		t.Fatalf("operator token: %v", err)
	}
	return strings.TrimSpace(string(raw))
}

// call sends a request to the gateway and decodes its answer, which must have the status
// and validate against schema.
func call(t *testing.T, method, path, secret string, body any, status int, schema string, out *map[string]any) {
	t.Helper()
	code, raw := request(t, method, path, secret, body)
	if code != status {
		t.Fatalf("%s %s: %d, want %d\n%s", method, path, code, status, raw)
	}
	if err := contracts.ValidateJSON(schema, raw); err != nil {
		t.Fatalf("%s %s: not a %s document: %v\n%s", method, path, schema, err, raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

// refused checks that a GET fails with the status and the error code.
func refused(t *testing.T, path, secret string, status int, code string) {
	t.Helper()
	var body map[string]any
	call(t, http.MethodGet, path, secret, nil, status, contracts.SchemaError, &body)
	if got := body["error"].(map[string]any)["code"]; got != code {
		t.Fatalf("GET %s: %v, want %s", path, got, code)
	}
}

func request(t *testing.T, method, path, secret string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, gatewayURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp.StatusCode, raw
}

// gatewayHealthy checks the gateway's view of the deployment: healthy, with its checks of
// PostgreSQL, PostGIS, Redis and the mcp service all passing.
func gatewayHealthy(t *testing.T, step string, status map[string]any) {
	t.Helper()
	healthy(t, step, status)
	checks := map[string]bool{}
	for _, s := range status["services"].([]any) {
		for _, c := range s.(map[string]any)["checks"].([]any) {
			check := c.(map[string]any)
			checks[check["name"].(string)] = check["ok"] == true
		}
	}
	for _, name := range []string{"postgres", "postgis-extension", "redis", "mcp"} {
		if !checks[name] {
			t.Fatalf("%s: check %s is missing or failing: %v", step, name, status)
		}
	}
}

// mcpHealth connects an MCP client, checks that get_health is listed and calls it: its
// structured content is the deployment's status (status.v1.json), every service healthy.
func mcpHealth(t *testing.T, how string, transport mcp.Transport) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "starpath-smoke", Version: "dev"}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("MCP over %s: connect: %v", how, err)
	}
	defer func() { _ = cs.Close() }()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("MCP over %s: tools/list: %v", how, err)
	}
	if !slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "get_health" }) {
		t.Fatalf("MCP over %s: get_health is not listed", how)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_health"})
	if err != nil || res.IsError {
		t.Fatalf("MCP over %s: get_health: %v %+v", how, err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := contracts.ValidateJSON(contracts.SchemaStatus, raw); err != nil {
		t.Fatalf("MCP over %s: get_health's structured content: %v\n%s", how, err, raw)
	}
	var status map[string]any
	_ = json.Unmarshal(raw, &status)
	gatewayHealthy(t, "get_health over "+how, status)
	t.Logf("MCP over %s: %d tools, get_health healthy", how, len(tools.Tools))
}

// bearer sends the credential with every request, and the interface header the CLI and
// coding agents send.
type bearer struct{ secret string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.secret)
	r.Header.Set("X-Starpath-Interface", "mcp")
	return http.DefaultTransport.RoundTrip(r)
}

// logWriter sends a child process's stderr to the test log.
type logWriter struct {
	t      *testing.T
	prefix string
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s%s", w.prefix, strings.TrimRight(string(p), "\n"))
	return len(p), nil
}
