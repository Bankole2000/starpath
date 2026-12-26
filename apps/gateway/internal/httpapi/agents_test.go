package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func TestMetaNeedsNoCredential(t *testing.T) {
	a := newAPI(t, Deps{Version: "0.2.1", MinCLIVersion: "0.2.0"})
	resp, body := a.do(t, "GET", "/v1/meta", "/v1/meta", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	m := decodeAs[gen.Meta](t, body)
	manifest, err := contracts.LoadMCPManifest()
	if err != nil {
		t.Fatal(err)
	}
	if m.ApiVersion != "v1" || m.ServerVersion != "0.2.1" || m.MinimumCliVersion != "0.2.0" ||
		m.McpProtocolVersion == nil || *m.McpProtocolVersion != manifest.ProtocolRevision {
		t.Errorf("meta %+v", m)
	}
}

// TC-028: the served contract documents equal the files in packages/contracts (the
// OpenAPI document with its schema references pointing where this gateway serves them).
func TestTheServedContractsEqualTheFiles(t *testing.T) {
	a := newAPI(t, Deps{})
	root := filepath.Join("..", "..", "..", "..", "packages", "contracts")
	file, err := os.ReadFile(filepath.Join(root, "openapi", "gateway.v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	file = bytes.ReplaceAll(file, []byte("\r\n"), []byte("\n")) // a Windows checkout

	resp, served := a.do(t, "GET", "/v1/openapi.yaml", "/v1/openapi.yaml", nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/yaml") {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	// References are quoted; the prose that mentions ../schemas/ stays as written.
	if bytes.Contains(served, []byte(`"../schemas/`)) {
		t.Error("the served document still references ../schemas/")
	}
	if got := bytes.ReplaceAll(served, []byte(`"schemas/`), []byte(`"../schemas/`)); !bytes.Equal(got, file) {
		t.Error("the served document differs from openapi/gateway.v1.yaml beyond its schema references")
	}

	// Every schema it references is served, equal to its file.
	refs := regexp.MustCompile(`"schemas/([^"#]+)`).FindAllSubmatch(served, -1)
	if len(refs) == 0 {
		t.Fatal("no schema references")
	}
	seen := map[string]bool{}
	for _, m := range refs {
		name := string(m[1])
		if seen[name] {
			continue
		}
		seen[name] = true
		resp, got := a.do(t, "GET", "/v1/schemas/"+name, "/v1/schemas/{name}", nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d", name, resp.StatusCode)
			continue
		}
		want, err := os.ReadFile(filepath.Join(root, "schemas", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
			t.Errorf("%s differs from its file", name)
		}
	}
	for _, name := range []string{"nope.v1.json", "..%2Fgo.mod", "status.v1.json.bak"} {
		if resp, body := a.do(t, "GET", "/v1/schemas/"+name, "/v1/schemas/{name}", nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d: %s", name, resp.StatusCode, body)
		}
	}
}

func TestHealthNeedsHealthRead(t *testing.T) {
	report := gen.Status{Deployment: "demo", Healthy: false, Services: []gen.ServiceStatus{{
		Name: "gateway", State: gen.ServiceStateRunning, Health: gen.ServiceHealthUnhealthy,
		Checks: []gen.HealthCheck{{Name: "redis", Ok: false}},
	}}}
	a := newAPI(t, Deps{Health: func(context.Context) gen.Status { return report }})
	resp, body := a.do(t, "GET", "/v1/health", "/v1/health", bearer(goodToken))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if got := decodeAs[gen.Status](t, body); got.Deployment != "demo" || got.Healthy {
		t.Errorf("health %+v", got)
	}
	if resp, _ := a.do(t, "GET", "/v1/health", "/v1/health", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a credential: %d", resp.StatusCode)
	}
	noScope := app
	noScope.Scopes = nil
	b := newAPI(t, Deps{Auth: fixedAuth{noScope}, Health: func(context.Context) gen.Status { return report }})
	if resp, _ := b.do(t, "GET", "/v1/health", "/v1/health", bearer(goodToken)); resp.StatusCode != http.StatusForbidden {
		t.Errorf("without health:read: %d", resp.StatusCode)
	}
}

// fixedAuth authenticates goodToken as p.
type fixedAuth struct{ p authz.Principal }

func (f fixedAuth) Authenticate(_ context.Context, credential string) (authz.Principal, error) {
	if credential != goodToken {
		return authz.Principal{}, errs.New(gen.ErrAuthUnauthenticated)
	}
	return f.p, nil
}

// /mcp: no valid credential, no request to the mcp service (401 with WWW-Authenticate);
// with one, the request goes through with the credential and the request ID, and the
// answer streams.
func TestMCPIsAuthenticatedThenProxied(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+goodToken || r.Header.Get("X-Request-ID") != "req-42" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\"}\n\n"))
		w.(http.Flusher).Flush()
		<-release // the stream stays open: the first event must arrive before it ends
	}))
	t.Cleanup(func() { close(release); upstream.Close() })
	u, err := url.Parse(upstream.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	a := newAPI(t, Deps{MCPUpstream: u})
	gw := httptest.NewServer(a.h)
	t.Cleanup(gw.Close)

	for _, header := range []http.Header{nil, bearer("sp_app_k3x9q2ab_wrong")} {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, gw.URL+"/mcp", strings.NewReader(`{}`))
		for k, v := range header {
			req.Header[k] = v
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("credential %v: status %d, WWW-Authenticate %q", header, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("the mcp service got %d unauthenticated requests", hits.Load())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, gw.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+goodToken)
	req.Header.Set("X-Request-ID", "req-42")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "event: message\n" {
		t.Errorf("first line %q, %v: the stream wasn't passed on as it came", line, err)
	}
}

func TestMCPWithoutTheServiceIsUnavailable(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, body := a.do(t, "POST", "/mcp", "", bearer(goodToken))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("not configured: %d %s", resp.StatusCode, body)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(down.URL + "/mcp")
	down.Close()
	b := newAPI(t, Deps{MCPUpstream: u})
	resp, body = b.do(t, "POST", "/mcp", "", bearer(goodToken))
	var e gen.ErrorBody
	_ = json.Unmarshal(body, &e)
	if resp.StatusCode != http.StatusServiceUnavailable || e.Error.Code != string(gen.ErrDependencyUnavailable) {
		t.Errorf("down: %d %s", resp.StatusCode, body)
	}
}
