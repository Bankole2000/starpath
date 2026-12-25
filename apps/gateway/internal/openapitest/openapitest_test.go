package openapitest

import (
	"net/http"
	"testing"
)

type fake struct {
	status int
	header http.Header
}

func response(status int, contentType string, header ...string) fake {
	h := http.Header{"X-Request-Id": {"r1"}}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return fake{status: status, header: h}
}

func TestValidateAcceptsWhatTheContractDeclares(t *testing.T) {
	for name, tc := range map[string]struct {
		method, route string
		resp          fake
		body          string
	}{
		"healthz":   {"GET", "/healthz", response(200, "application/json"), `{"status":"ok"}`},
		"401":       {"GET", "/v1/whoami", response(401, "application/json", "WWW-Authenticate", "Bearer"), `{"error":{"code":"AUTH_UNAUTHENTICATED","message":"m"}}`},
		"429":       {"GET", "/v1/whoami", response(429, "application/json; charset=utf-8", "Retry-After", "2"), `{"error":{"code":"RATE_LIMITED","message":"m"}}`},
		"metrics":   {"GET", "/metrics", response(200, "text/plain; version=0.0.4"), "x 1\n"},
		"no header": {"GET", "/v1/whoami", response(503, "application/json"), `{"error":{"code":"DEPENDENCY_UNAVAILABLE","message":"m"}}`},
	} {
		if err := Validate(tc.method, tc.route, tc.resp.status, tc.resp.header, []byte(tc.body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidateRejectsWhatTheContractDoesNot(t *testing.T) {
	for name, tc := range map[string]struct {
		method, route string
		resp          fake
		body          string
	}{
		"unknown operation":   {"DELETE", "/healthz", response(200, "application/json"), `{"status":"ok"}`},
		"undeclared status":   {"GET", "/healthz", response(418, "application/json"), `{}`},
		"wrong inline body":   {"GET", "/healthz", response(200, "application/json"), `{"status":"fine"}`},
		"wrong schema body":   {"GET", "/v1/whoami", response(401, "application/json", "WWW-Authenticate", "Bearer"), `{"code":"AUTH_UNAUTHENTICATED"}`},
		"wrong header const":  {"GET", "/v1/whoami", response(401, "application/json", "WWW-Authenticate", "Basic"), `{"error":{"code":"AUTH_UNAUTHENTICATED","message":"m"}}`},
		"header below min":    {"GET", "/v1/whoami", response(429, "application/json", "Retry-After", "0"), `{"error":{"code":"RATE_LIMITED","message":"m"}}`},
		"undeclared media":    {"GET", "/healthz", response(200, "text/html"), `<p>ok</p>`},
		"not json":            {"GET", "/healthz", response(200, "application/json"), `ok`},
		"missing contenttype": {"GET", "/healthz", response(200, ""), `{"status":"ok"}`},
	} {
		if err := Validate(tc.method, tc.route, tc.resp.status, tc.resp.header, []byte(tc.body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
