package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// recording is one gateway answer kept in testdata/recorded: what the gateway sends for a
// request, as gateway.v1.yaml defines it.
type recording struct {
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Status   int               `json:"status"`
	Schema   string            `json:"schema"`
	Headers  map[string]string `json:"headers"`
	Body     json.RawMessage   `json:"body"`
	WantCode string            `json:"wantCode"`
	WantExit int               `json:"wantExit"`
}

func recordings(t *testing.T) map[string]recording {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "recorded", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recordings: %v", err)
	}
	out := map[string]recording{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var r recording
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[filepath.Base(f)] = r
	}
	return out
}

// replay serves one recording and keeps the request it got.
func replay(t *testing.T, r recording) (*httptest.Server, *http.Request) {
	t.Helper()
	got := new(http.Request)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		*got = *req.Clone(context.Background())
		if req.Method != r.Method || req.URL.Path != r.Path {
			t.Errorf("request %s %s, recording is for %s %s", req.Method, req.URL.Path, r.Method, r.Path)
		}
		for k, v := range r.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(r.Status)
		_, _ = w.Write(r.Body)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// typeFor is the generated type each recorded body decodes into.
var typeFor = map[string]func() any{
	contracts.SchemaWhoami:          func() any { return new(gen.Whoami) },
	contracts.SchemaMeta:            func() any { return new(gen.Meta) },
	contracts.SchemaError:           func() any { return new(gen.ErrorBody) },
	contracts.SchemaApprovalRequest: func() any { return new(gen.ApprovalRequest) },
}

// TestRecordedResponsesDecodeWithTheGeneratedTypes is the contract test: every recorded
// body is valid against its schema and decodes into its generated type with no field left
// over.
func TestRecordedResponsesDecodeWithTheGeneratedTypes(t *testing.T) {
	for name, r := range recordings(t) {
		if err := contracts.ValidateJSON(r.Schema, r.Body); err != nil {
			t.Errorf("%s: not a %s document: %v", name, r.Schema, err)
		}
		newT, ok := typeFor[r.Schema]
		if !ok {
			t.Errorf("%s: no generated type for %s", name, r.Schema)
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(r.Body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(newT()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheClientDecodesSuccessesAndSendsItsHeaders(t *testing.T) {
	recs := recordings(t)
	srv, got := replay(t, recs["whoami-200-agent.json"])
	c := &Client{BaseURL: srv.URL + "/", Credential: "sp_agt_m4p7r1zz_" + strings.Repeat("A", 43), Version: "1.2.3"}
	w, err := c.Whoami(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if w.PrincipalType != "agent" || w.Name == nil || *w.Name != "ops-assistant" || w.Credential.ExpiresAt == nil {
		t.Errorf("whoami: %+v", w)
	}
	if got.Header.Get("Authorization") != "Bearer "+c.Credential || got.Header.Get("X-Starpath-Interface") != "cli" ||
		!strings.HasPrefix(got.Header.Get("X-Request-ID"), "req_") || got.Header.Get("User-Agent") != "starpath-cli/1.2.3" {
		t.Errorf("request headers: %v", got.Header)
	}

	srv, _ = replay(t, recs["meta-200.json"])
	m, err := (&Client{BaseURL: srv.URL}).Meta(context.Background())
	if err != nil || m.ApiVersion != "v1" || m.MinimumCliVersion != "0.2.0" {
		t.Errorf("meta: %+v, %v", m, err)
	}
}

func TestGatewayErrorsBecomeTheirCodesAndExitCodes(t *testing.T) {
	for name, r := range recordings(t) {
		if r.WantCode == "" {
			continue
		}
		srv, _ := replay(t, r)
		c := &Client{BaseURL: srv.URL, Credential: "sp_app_k3x9q2ab_" + strings.Repeat("B", 43)}
		err := c.Do(context.Background(), r.Method, r.Path, nil, &struct{}{})
		var e *errs.Error
		if !errors.As(err, &e) || string(e.Code) != r.WantCode || errs.ExitCode(err) != r.WantExit {
			t.Errorf("%s: got %v (exit %d), want %s (exit %d)", name, err, errs.ExitCode(err), r.WantCode, r.WantExit)
			continue
		}
		if e.Details["requestId"] == nil && r.WantCode != string(gen.ErrApprovalRequired) {
			t.Errorf("%s: no requestId in details: %v", name, e.Details)
		}
		switch r.WantCode {
		case string(gen.ErrRateLimited):
			if e.Details["retryAfterSeconds"] != 2 {
				t.Errorf("%s: retryAfterSeconds %v", name, e.Details["retryAfterSeconds"])
			}
		case string(gen.ErrApprovalRequired):
			pending, ok := e.Details["approvalRequest"].(gen.ApprovalRequest)
			if !ok || pending.ID != "apr_3f9a1c2b4d5e6f70" || pending.Status != gen.ApprovalRequestStatusPending {
				t.Errorf("%s: approvalRequest %v", name, e.Details["approvalRequest"])
			}
		}
	}
}

func TestUnknownCodesAndBodilessErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   gen.ErrorCode
	}{
		"a code this CLI doesn't know": {400, `{"error":{"code":"ROUTE_TOO_LONG","message":"Too long."}}`, gen.ErrInternal},
		"a proxy's 502":                {502, `<html>Bad Gateway</html>`, gen.ErrDependencyUnavailable},
		"a 500 without a body":         {500, ``, gen.ErrInternal},
		"a 200 that isn't JSON":        {200, `not json`, gen.ErrInternal},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		var out gen.Whoami
		err := (&Client{BaseURL: srv.URL}).Do(context.Background(), "GET", "/v1/whoami", nil, &out)
		srv.Close()
		if !errs.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %s", name, err, tc.want)
		}
	}
}

func TestAnUnreachableGatewayIsDependencyUnavailable(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there now
	_, err = (&Client{BaseURL: "http://" + addr}).Whoami(context.Background())
	if !errs.Is(err, gen.ErrDependencyUnavailable) || errs.ExitCode(err) != 4 {
		t.Errorf("got %v (exit %d), want DEPENDENCY_UNAVAILABLE (exit 4)", err, errs.ExitCode(err))
	}
	if _, err := (&Client{BaseURL: "ftp://x"}).Whoami(context.Background()); !errs.Is(err, gen.ErrConfigInvalid) {
		t.Errorf("bad URL: %v", err)
	}
}

func TestCheckVersion(t *testing.T) {
	m := gen.Meta{MinimumCliVersion: "0.3.0"}
	for cli, warn := range map[string]bool{"0.2.9": true, "v0.2.0": true, "0.3.0": false, "1.0.0": false, "0.3.0-rc.1": false, "dev": false, "": false, "nonsense": false} {
		if got := CheckVersion(cli, m) != ""; got != warn {
			t.Errorf("CheckVersion(%q): warns %v, want %v", cli, got, warn)
		}
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var listed bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			listed = true
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	err := (&Client{BaseURL: srv.URL, Credential: "sp_x"}).Do(context.Background(), http.MethodPost, "/v1/applications", map[string]string{"name": "a"}, &map[string]any{})
	if !errs.Is(err, gen.ErrDependencyUnavailable) {
		t.Fatalf("got %v, want DEPENDENCY_UNAVAILABLE", err)
	}
	if listed {
		t.Error("the client followed the redirect")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Details["location"] != "/elsewhere" {
		t.Errorf("details %v", e)
	}
}

func TestTheDefaultTimeoutAppliesOnlyWithoutADeadline(t *testing.T) {
	c := &Client{}
	if got := c.httpClient(context.Background()).Timeout; got != DefaultRequestTimeout {
		t.Errorf("without a deadline: timeout %v, want %v", got, DefaultRequestTimeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if got := c.httpClient(ctx).Timeout; got != 0 {
		t.Errorf("with --timeout's deadline: timeout %v, want none (the deadline rules)", got)
	}
}

func TestAnUnreachableGatewayKeepsTheCause(t *testing.T) {
	_, err := (&Client{BaseURL: "http://starpath.invalid"}).Whoami(context.Background())
	var e *errs.Error
	if !errors.As(err, &e) || e.Cause == nil || e.Details["cause"] == nil {
		t.Errorf("got %#v, want the underlying error kept", err)
	}
}
