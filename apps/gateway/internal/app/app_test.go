package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/apps/gateway/internal/openapitest"
	"github.com/Bankole2000/starpath/apps/gateway/internal/testenv"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// syncBuffer is a log sink the server goroutine writes while the test reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// gateway is a gateway running in-process on a free port, with its database.
type gateway struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	url      string
	operator string // the bootstrap operator credential
	logs     *syncBuffer
	stop     func() int
}

func newOperatorToken(t *testing.T) string {
	t.Helper()
	tok, err := authz.NewToken(authz.Operator)
	if err != nil {
		t.Fatal(err)
	}
	return tok.String()
}

func start(t *testing.T, extra map[string]string) *gateway {
	t.Helper()
	ctx, pool, dbURL := testenv.Database(t)
	redisURL := testenv.RedisURL(t)
	operator := newOperatorToken(t)
	tokenFile := filepath.Join(t.TempDir(), "operator_token")
	if err := os.WriteFile(tokenFile, []byte(operator+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{
		"STARPATH_LISTEN_ADDR":         "127.0.0.1:0",
		"STARPATH_DATABASE_URL":        dbURL,
		"STARPATH_REDIS_URL":           redisURL,
		"STARPATH_OPERATOR_TOKEN_FILE": tokenFile,
		"STARPATH_LOG_LEVEL":           "debug",
	}
	for k, v := range extra {
		vars[k] = v
	}
	g := &gateway{ctx: ctx, pool: pool, operator: operator, logs: &syncBuffer{}}
	runCtx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	exit := make(chan int, 1)
	go func() {
		exit <- Run(runCtx, Env{Stdout: io.Discard, Stderr: g.logs, Getenv: func(k string) string { return vars[k] },
			Version: "test", Ready: func(addr string) { ready <- addr }})
	}()
	select {
	case addr := <-ready:
		g.url = "http://" + addr
	case code := <-exit:
		cancel()
		t.Fatalf("the gateway exited with %d:\n%s", code, g.logs)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("the gateway didn't start:\n%s", g.logs)
	}
	var once sync.Once
	code := 0
	g.stop = func() int {
		once.Do(func() { cancel(); code = <-exit })
		return code
	}
	t.Cleanup(func() { g.stop() })
	return g
}

// reply is a response whose body get has already read and closed.
type reply struct {
	StatusCode int
	Header     http.Header
}

func (g *gateway) get(t *testing.T, route, credential string) (reply, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(g.ctx, http.MethodGet, g.url+route, nil)
	if err != nil {
		t.Fatal(err)
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	openapitest.Check(t, http.MethodGet, route, resp, body)
	return reply{StatusCode: resp.StatusCode, Header: resp.Header}, body
}

// application creates an application (with rateLimit when not nil) and returns a
// credential for it with scopes.
func (g *gateway) application(t *testing.T, name string, rate *gen.RateLimit, scopes ...gen.Scope) gen.IssuedCredential {
	t.Helper()
	op := authz.Principal{Type: authz.Operator, ID: authz.OperatorID, Scopes: authz.AllScopes}
	var out gen.IssuedCredential
	err := store.InOwner(g.ctx, g.pool, func(tx pgx.Tx) error {
		a, err := store.CreateApplication(g.ctx, tx, gen.ApplicationCreate{Name: name, Capabilities: scopes, RateLimit: rate})
		if err != nil {
			return err
		}
		out, err = authz.IssueCredential(g.ctx, tx, op, gen.CredentialCreate{PrincipalType: "application",
			PrincipalID: a.ID, Scopes: scopes}, authz.DefaultSettings, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantUnauthenticated(t *testing.T, name string, resp reply, body []byte) {
	t.Helper()
	var b gen.ErrorBody
	_ = json.Unmarshal(body, &b)
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" || b.Error.Code != "AUTH_UNAUTHENTICATED" {
		t.Errorf("%s: got %d %q %s", name, resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}
}

func TestTheBootstrapOperatorAndApplicationsAuthenticate(t *testing.T) {
	g := start(t, nil)
	resp, body := g.get(t, "/v1/whoami", g.operator)
	var w gen.Whoami
	_ = json.Unmarshal(body, &w)
	if resp.StatusCode != http.StatusOK || w.PrincipalType != "operator" || w.PrincipalID != authz.OperatorID || len(w.Scopes) != len(authz.AllScopes) {
		t.Errorf("operator: %d %s", resp.StatusCode, body)
	}
	cred := g.application(t, "billing", nil, gen.ScopeHealthRead, gen.ScopeAppsRead)
	resp, body = g.get(t, "/v1/whoami", cred.Secret)
	w = gen.Whoami{}
	_ = json.Unmarshal(body, &w)
	if resp.StatusCode != http.StatusOK || w.PrincipalType != "application" || w.Name == nil || *w.Name != "billing" ||
		len(w.Scopes) != 2 || w.Credential.Prefix != cred.Credential.Prefix {
		t.Errorf("application: %d %s", resp.StatusCode, body)
	}
	resp, _ = g.get(t, "/metrics", g.operator)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("operator metrics: %d", resp.StatusCode)
	}
	resp, _ = g.get(t, "/metrics", cred.Secret)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("application metrics without metrics:read: %d", resp.StatusCode)
	}
}

func TestMissingUnknownExpiredAndRevokedCredentialsAre401(t *testing.T) {
	g := start(t, nil)
	expired := g.application(t, "expired", nil, gen.ScopeHealthRead)
	revoked := g.application(t, "revoked", nil, gen.ScopeHealthRead)
	wrong := g.application(t, "wrong", nil, gen.ScopeHealthRead)
	if _, err := g.pool.Exec(g.ctx, "UPDATE credentials SET expires_at = now() - interval '1 minute' WHERE id = $1", expired.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.pool.Exec(g.ctx, "UPDATE credentials SET revoked_at = now() WHERE id = $1", revoked.Credential.ID); err != nil {
		t.Fatal(err)
	}
	unknown, err := authz.NewToken(authz.Application)
	if err != nil {
		t.Fatal(err)
	}
	// The right prefix with another secret.
	wrongSecret := wrong.Secret[:len(wrong.Secret)-4] + "AAAA"
	if wrongSecret == wrong.Secret {
		wrongSecret = wrong.Secret[:len(wrong.Secret)-4] + "BBBB"
	}
	for name, cred := range map[string]string{
		"missing": "", "unknown": unknown.String(), "expired": expired.Secret, "revoked": revoked.Secret, "wrong secret": wrongSecret,
	} {
		resp, body := g.get(t, "/v1/whoami", cred)
		wantUnauthenticated(t, name, resp, body)
	}
}

func TestOverTheRateLimitIs429WithRetryAfter(t *testing.T) {
	g := start(t, nil)
	one, two := 1, 2
	cred := g.application(t, "busy", &gen.RateLimit{Rps: &one, Burst: &two}, gen.ScopeHealthRead)
	var last reply
	var lastBody []byte
	for range 3 {
		last, lastBody = g.get(t, "/v1/whoami", cred.Secret)
	}
	var b gen.ErrorBody
	_ = json.Unmarshal(lastBody, &b)
	if last.StatusCode != http.StatusTooManyRequests || last.Header.Get("Retry-After") == "" || b.Error.Code != "RATE_LIMITED" {
		t.Errorf("third request in a burst of 2: %d Retry-After %q %s", last.StatusCode, last.Header.Get("Retry-After"), lastBody)
	}
	// Other credentials have their own buckets.
	if resp, _ := g.get(t, "/v1/whoami", g.operator); resp.StatusCode != http.StatusOK {
		t.Errorf("the operator was limited too: %d", resp.StatusCode)
	}
}

func TestNoSecretReachesTheLogs(t *testing.T) {
	g := start(t, nil)
	cred := g.application(t, "logged", nil, gen.ScopeHealthRead)
	g.get(t, "/v1/whoami", g.operator)
	g.get(t, "/v1/whoami", cred.Secret)
	g.get(t, "/v1/whoami", cred.Secret[:len(cred.Secret)-1]+"x")
	g.get(t, "/healthz", "")
	if code := g.stop(); code != 0 {
		t.Errorf("shutdown exit code %d", code)
	}
	logs := g.logs.String()
	if !strings.Contains(logs, `"route":"/v1/whoami"`) || !strings.Contains(logs, "shutting down") {
		t.Fatalf("the logs lack the requests or the shutdown:\n%s", logs)
	}
	// A credential is sp_<kind>_<8-character id>_<43-character secret>; the secret is
	// base64url, so it may hold "_" itself.
	secretOf := func(cred string) string { return cred[len(cred)-43:] }
	for _, secret := range []string{g.operator, secretOf(g.operator), cred.Secret, secretOf(cred.Secret), "Bearer", "Authorization"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the logs hold %q", secret)
		}
	}
}

func TestInvalidSettingsExitWithoutLeakingSecrets(t *testing.T) {
	token := newOperatorToken(t)
	tokenFile := filepath.Join(t.TempDir(), "operator_token")
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	code := Run(context.Background(), Env{Stdout: io.Discard, Stderr: &logs, Getenv: func(k string) string {
		return map[string]string{"STARPATH_OPERATOR_TOKEN_FILE": tokenFile, "STARPATH_LISTEN_ADDR": "bad"}[k]
	}})
	if code != 2 {
		t.Errorf("exit code %d, want 2 (CONFIG_INVALID)", code)
	}
	if !strings.Contains(logs.String(), "CONFIG_INVALID") || strings.Contains(logs.String(), token) {
		t.Errorf("logs:\n%s", logs.String())
	}
}

func TestANonOperatorTokenIsRefusedAtStart(t *testing.T) {
	_, _, dbURL := testenv.Database(t)
	tok, err := authz.NewToken(authz.Application)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(t.TempDir(), "operator_token")
	if err := os.WriteFile(tokenFile, []byte(tok.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	code := Run(context.Background(), Env{Stdout: io.Discard, Stderr: &logs, Getenv: func(k string) string {
		return map[string]string{"STARPATH_DATABASE_URL": dbURL, "STARPATH_REDIS_URL": testenv.RedisURL(t),
			"STARPATH_OPERATOR_TOKEN_FILE": tokenFile}[k]
	}})
	if code != 2 || strings.Contains(logs.String(), tok.String()) {
		t.Errorf("exit code %d, want 2; logs:\n%s", code, logs.String())
	}
}

func TestHealthcheck(t *testing.T) {
	g := start(t, nil)
	addr := strings.TrimPrefix(g.url, "http://")
	var out, errOut bytes.Buffer
	env := Env{Args: []string{"healthcheck"}, Stdout: &out, Stderr: &errOut,
		Getenv: func(k string) string { return map[string]string{"STARPATH_LISTEN_ADDR": addr}[k] }}
	if code := Run(context.Background(), env); code != 0 {
		t.Errorf("healthcheck of a running gateway: %d %s", code, errOut.String())
	}
	g.stop()
	if code := Run(context.Background(), env); code != 4 {
		t.Errorf("healthcheck of a stopped gateway: %d, want 4 (SERVICE_UNHEALTHY)", code)
	}
}

func TestUsage(t *testing.T) {
	var errOut bytes.Buffer
	if code := Run(context.Background(), Env{Args: []string{"serve", "now"}, Stderr: &errOut, Getenv: os.Getenv}); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
}
