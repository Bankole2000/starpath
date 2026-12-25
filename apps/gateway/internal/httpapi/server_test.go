package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/gateway/internal/openapitest"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// A well-formed application credential, and the principal the fake authenticator gives it.
const goodToken = "sp_app_k3x9q2ab_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

var app = authz.Principal{
	Type: authz.Application, ID: "2b0f3c5e-8d7a-4e1f-9c6b-1a2d3e4f5a6b", Name: "billing",
	ApplicationID: "2b0f3c5e-8d7a-4e1f-9c6b-1a2d3e4f5a6b", Scopes: []gen.Scope{gen.ScopeHealthRead},
	Credential: gen.WhoamiCredential{ID: "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d", Prefix: "k3x9q2ab"},
}

type fakeAuth struct{ err error }

func (f fakeAuth) Authenticate(_ context.Context, credential string) (authz.Principal, error) {
	if f.err != nil {
		return authz.Principal{}, f.err
	}
	if credential != goodToken {
		return authz.Principal{}, errs.New(gen.ErrAuthUnauthenticated)
	}
	return app, nil
}

type fakeLimiter struct{ err error }

func (f fakeLimiter) Allow(context.Context, authz.Principal) error { return f.err }

type api struct {
	h    http.Handler
	logs *bytes.Buffer
}

func newAPI(t *testing.T, d Deps) api {
	t.Helper()
	var logs bytes.Buffer
	if d.Auth == nil {
		d.Auth = fakeAuth{}
	}
	if d.Limiter == nil {
		d.Limiter = fakeLimiter{}
	}
	d.Log = log.New(&logs, log.Options{Service: "gateway", Level: "debug", CoordinateDecimals: -1})
	return api{h: New(d), logs: &logs}
}

// reply is the status and headers of a response.
type reply struct {
	StatusCode int
	Header     http.Header
}

// do sends a request and checks the response against the contract for route.
func (a api) do(t *testing.T, method, path, route string, header http.Header) (reply, []byte) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, req)
	resp := reply{StatusCode: w.Code, Header: w.Header()}
	body := w.Body.Bytes()
	if resp.Header.Get("X-Request-ID") == "" {
		t.Errorf("%s %s: no X-Request-ID", method, path)
	}
	if route != "" {
		if err := openapitest.Validate(method, route, resp.StatusCode, resp.Header, body); err != nil {
			t.Errorf("%s %s answered %d, which doesn't match gateway.v1.yaml: %v\nbody: %s", method, path, resp.StatusCode, err, body)
		}
	}
	return resp, body
}

func bearer(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var b gen.ErrorBody
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatalf("not an error body: %s", body)
	}
	return b.Error.Code
}

func TestHealthzNeedsNoCredential(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, body := a.do(t, "GET", "/healthz", "/healthz", nil)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"status":"ok"}` {
		t.Errorf("got %d %s", resp.StatusCode, body)
	}
}

func TestWhoamiReturnsTheCallersPrincipalAndScopes(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, body := a.do(t, "GET", "/v1/whoami", "/v1/whoami", bearer(goodToken))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d %s", resp.StatusCode, body)
	}
	var w gen.Whoami
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatal(err)
	}
	if w.PrincipalID != app.ID || w.PrincipalType != "application" || len(w.Scopes) != 1 || w.Scopes[0] != gen.ScopeHealthRead {
		t.Errorf("whoami: %+v", w)
	}
}

func TestUnauthenticatedRequestsAre401WithWWWAuthenticate(t *testing.T) {
	a := newAPI(t, Deps{})
	for name, h := range map[string]http.Header{
		"no credential":     nil,
		"not bearer":        {"Authorization": {"Basic dXNlcjpwYXNz"}},
		"malformed":         bearer("not-a-credential"),
		"unknown":           bearer("sp_app_zzzzzzzz_" + strings.Repeat("B", 43)),
		"bearer and spaces": {"Authorization": {"Bearer "}},
	} {
		resp, body := a.do(t, "GET", "/v1/whoami", "/v1/whoami", h)
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" ||
			errorCode(t, body) != string(gen.ErrAuthUnauthenticated) {
			t.Errorf("%s: got %d %q %s", name, resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
		}
	}
}

func TestOverTheRateLimitIs429WithRetryAfter(t *testing.T) {
	limited := errs.New(gen.ErrRateLimited, errs.WithDetail("retryAfterSeconds", 3))
	a := newAPI(t, Deps{Limiter: fakeLimiter{err: limited}})
	resp, body := a.do(t, "GET", "/v1/whoami", "/v1/whoami", bearer(goodToken))
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "3" ||
		errorCode(t, body) != string(gen.ErrRateLimited) {
		t.Errorf("got %d Retry-After %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
}

func TestUnreachableDependenciesAre503WithoutTheirCause(t *testing.T) {
	cause := errors.New("dial tcp 10.0.0.5:5432: connection refused")
	for name, d := range map[string]Deps{
		"database": {Auth: fakeAuth{err: errs.Wrap(gen.ErrDatabaseUnavailable, cause)}},
		"redis":    {Limiter: fakeLimiter{err: errs.Wrap(gen.ErrDependencyUnavailable, cause)}},
	} {
		a := newAPI(t, d)
		resp, body := a.do(t, "GET", "/v1/whoami", "/v1/whoami", bearer(goodToken))
		if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, body) != string(gen.ErrDependencyUnavailable) {
			t.Errorf("%s: got %d %s", name, resp.StatusCode, body)
		}
		if bytes.Contains(body, []byte("10.0.0.5")) {
			t.Errorf("%s: the body shows the cause: %s", name, body)
		}
	}
}

func TestErrorsWithoutAnHTTPMeaningAre500Internal(t *testing.T) {
	a := newAPI(t, Deps{Auth: fakeAuth{err: errs.New(gen.ErrMigrationFailed)}})
	resp, body := a.do(t, "GET", "/v1/whoami", "/v1/whoami", bearer(goodToken))
	if resp.StatusCode != http.StatusInternalServerError || errorCode(t, body) != string(gen.ErrInternal) {
		t.Errorf("got %d %s", resp.StatusCode, body)
	}
}

func TestMetricsNeedMetricsRead(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, body := a.do(t, "GET", "/metrics", "/metrics", bearer(goodToken))
	if resp.StatusCode != http.StatusForbidden || errorCode(t, body) != string(gen.ErrAuthForbidden) {
		t.Errorf("without metrics:read: got %d %s", resp.StatusCode, body)
	}

	withScope := app
	withScope.Scopes = []gen.Scope{gen.ScopeMetricsRead}
	a = newAPI(t, Deps{Auth: principalAuth{withScope}})
	a.do(t, "GET", "/v1/whoami", "/v1/whoami", bearer(goodToken))
	a.do(t, "GET", "/v1/whoami", "/v1/whoami", nil)
	resp, body = a.do(t, "GET", "/metrics", "/metrics", bearer(goodToken))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with metrics:read: got %d %s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`starpath_gateway_http_requests_total{method="GET",route="/v1/whoami",status="200"} 1`,
		`starpath_gateway_http_requests_total{method="GET",route="/v1/whoami",status="401"} 1`,
		`starpath_gateway_http_errors_total{code="AUTH_UNAUTHENTICATED"} 1`,
		`starpath_gateway_http_request_duration_seconds_count{method="GET",route="/v1/whoami"} 2`,
		`starpath_gateway_http_request_duration_seconds_bucket{method="GET",route="/v1/whoami",le="+Inf"} 2`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics lack %s:\n%s", want, body)
		}
	}
}

type principalAuth struct{ p authz.Principal }

func (a principalAuth) Authenticate(context.Context, string) (authz.Principal, error) {
	return a.p, nil
}

func TestUnknownPathsAreNotFoundErrorBodies(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, body := a.do(t, "GET", "/v1/nowhere", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != string(gen.ErrNotFound) {
		t.Errorf("got %d %s", resp.StatusCode, body)
	}
}

func TestRequestIDsAreKeptWhenSafeAndGeneratedOtherwise(t *testing.T) {
	a := newAPI(t, Deps{})
	resp, _ := a.do(t, "GET", "/healthz", "/healthz", http.Header{"X-Request-ID": {"client-123.abc"}})
	if got := resp.Header.Get("X-Request-ID"); got != "client-123.abc" {
		t.Errorf("kept: %q", got)
	}
	resp, _ = a.do(t, "GET", "/healthz", "/healthz", http.Header{"X-Request-ID": {"bad id\nforged=log"}})
	if got := resp.Header.Get("X-Request-ID"); len(got) != 32 || strings.ContainsAny(got, " \n=") {
		t.Errorf("replaced: %q", got)
	}
	if !strings.Contains(a.logs.String(), `"request_id":"client-123.abc"`) && !strings.Contains(a.logs.String(), `"requestId":"client-123.abc"`) {
		t.Errorf("the log line lacks the request ID:\n%s", a.logs)
	}
}

func TestCORSAllowsOnlyTheConfiguredOrigins(t *testing.T) {
	a := newAPI(t, Deps{CORSOrigins: []string{"http://127.0.0.1:19483"}})
	pre := http.Header{"Origin": {"http://127.0.0.1:19483"}, "Access-Control-Request-Method": {"GET"}}
	resp, _ := a.do(t, "OPTIONS", "/v1/whoami", "", pre)
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "http://127.0.0.1:19483" ||
		!strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("allowed preflight: %d %v", resp.StatusCode, resp.Header)
	}
	h := bearer(goodToken)
	h.Set("Origin", "http://127.0.0.1:19483")
	resp, _ = a.do(t, "GET", "/v1/whoami", "/v1/whoami", h)
	if resp.Header.Get("Access-Control-Allow-Origin") != "http://127.0.0.1:19483" || !strings.Contains(resp.Header.Get("Access-Control-Expose-Headers"), "X-Request-ID") {
		t.Errorf("allowed request: %v", resp.Header)
	}
	evil := http.Header{"Origin": {"https://evil.example"}, "Access-Control-Request-Method": {"GET"}}
	resp, _ = a.do(t, "OPTIONS", "/v1/whoami", "", evil)
	if resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.StatusCode == http.StatusNoContent {
		t.Errorf("another origin's preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestAPanicIs500AndTheServerKeepsServing(t *testing.T) {
	var logs bytes.Buffer
	d := Deps{Log: log.New(&logs, log.Options{Service: "gateway", CoordinateDecimals: -1}), Metrics: NewMetrics()}
	h := d.outer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), "GET", "/v1/whoami", nil))
	if w.Code != http.StatusInternalServerError || errorCode(t, w.Body.Bytes()) != string(gen.ErrInternal) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), "panic") {
		t.Errorf("the panic isn't logged:\n%s", logs.String())
	}
}

func TestLogsNeverHoldCredentialsOrHeaders(t *testing.T) {
	a := newAPI(t, Deps{})
	secretQuery := "sp_agt_qqqqqqqq_" + strings.Repeat("C", 43)
	h := bearer(goodToken)
	h.Set("Cookie", "session=cookie-secret-value")
	a.do(t, "GET", "/v1/whoami", "/v1/whoami", h)
	a.do(t, "GET", "/v1/whoami?token="+secretQuery, "/v1/whoami", bearer("sp_app_zzzzzzzz_"+strings.Repeat("D", 43)))
	a.do(t, "GET", "/metrics", "/metrics", h)
	logs := a.logs.String()
	if logs == "" {
		t.Fatal("no logs")
	}
	for _, secret := range []string{goodToken, strings.Repeat("D", 43), secretQuery, "cookie-secret-value", "Bearer", "Authorization"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the logs hold %q:\n%s", secret, logs)
		}
	}
}
