package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/apps/gateway/internal/openapitest"
	"github.com/Bankole2000/starpath/apps/gateway/internal/testenv"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/log"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// identity is the API on a migrated test database and the test Redis, with the real
// authenticator and rate limiter, and the bootstrap operator's credential.
type identity struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	h        http.Handler
	operator string
}

func newIdentity(t *testing.T) *identity {
	t.Helper()
	ctx, pool, _ := testenv.Database(t)
	rdb := testenv.Redis(t)
	tok, err := authz.NewToken(authz.Operator)
	if err != nil {
		t.Fatal(err)
	}
	if err := authz.EnsureOperator(ctx, pool, tok.String()); err != nil {
		t.Fatal(err)
	}
	s := authz.DefaultSettings
	var logs bytes.Buffer
	h := New(Deps{
		Auth: authz.NewAuthenticator(pool, s), Limiter: &authz.Limiter{Redis: rdb},
		Log:  log.New(&logs, log.Options{Service: "gateway", CoordinateDecimals: -1}),
		Pool: pool, Settings: s, Approvals: approvals.New(pool, approvals.DefaultSettings, s.SearchMaxResults),
	})
	return &identity{t: t, ctx: ctx, pool: pool, h: h, operator: tok.String()}
}

// call sends a request as cred (none when "") and checks the answer against the contract's
// operation at route.
func (id *identity) call(method, path, route, cred string, body any) (reply, []byte) {
	t := id.t
	t.Helper()
	var reader *bytes.Reader
	switch b := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequestWithContext(id.ctx, method, path, reader)
	if cred != "" {
		req.Header.Set("Authorization", "Bearer "+cred)
	}
	req.Header.Set("X-Starpath-Interface", "cli")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	id.h.ServeHTTP(w, req)
	resp := reply{StatusCode: w.Code, Header: w.Header()}
	out := w.Body.Bytes()
	if err := openapitest.Validate(method, route, resp.StatusCode, resp.Header, out); err != nil {
		t.Errorf("%s %s answered %d, which doesn't match gateway.v1.yaml: %v\nbody: %s", method, path, resp.StatusCode, err, out)
	}
	return resp, out
}

// want fails unless the answer has status (and, for errors, code).
func (id *identity) want(what string, resp reply, body []byte, status int, code ...gen.ErrorCode) {
	id.t.Helper()
	if resp.StatusCode != status {
		id.t.Errorf("%s: status %d, want %d: %s", what, resp.StatusCode, status, body)
		return
	}
	if len(code) > 0 {
		var b gen.ErrorBody
		_ = json.Unmarshal(body, &b)
		if b.Error.Code != string(code[0]) {
			id.t.Errorf("%s: code %s, want %s", what, b.Error.Code, code[0])
		}
	}
}

func decodeAs[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

// app creates an application with caps as the operator and issues it a credential.
func (id *identity) app(name string, caps ...gen.Scope) (gen.Application, gen.IssuedCredential) {
	id.t.Helper()
	resp, body := id.call("POST", "/v1/applications", "/v1/applications", id.operator, gen.ApplicationCreate{Name: name, Capabilities: caps})
	id.want("create "+name, resp, body, http.StatusCreated)
	a := decodeAs[gen.Application](id.t, body)
	if resp.Header.Get("Location") != "/v1/applications/"+a.ID {
		id.t.Errorf("Location %q", resp.Header.Get("Location"))
	}
	resp, body = id.call("POST", "/v1/credentials", "/v1/credentials", id.operator,
		gen.CredentialCreate{PrincipalType: "application", PrincipalID: a.ID, Scopes: caps})
	id.want("issue for "+name, resp, body, http.StatusCreated)
	if resp.Header.Get("Cache-Control") != "no-store" {
		id.t.Errorf("Cache-Control %q", resp.Header.Get("Cache-Control"))
	}
	return a, decodeAs[gen.IssuedCredential](id.t, body)
}

var allAppCaps = []gen.Scope{gen.ScopeHealthRead, gen.ScopeAppsRead, gen.ScopeAgentsRead, gen.ScopeAgentsWrite,
	gen.ScopeCredentialsWrite, gen.ScopeCredentialsRevoke, gen.ScopeAuditRead}

// TC-021: applications, credentials and agents; secrets shown once and stored hashed; a
// narrowed capability is refused from the next request.
func TestApplicationsAgentsAndCredentials(t *testing.T) {
	id := newIdentity(t)
	a, cred := id.app("billing", allAppCaps...)
	if !strings.HasPrefix(cred.Secret, "sp_app_") || cred.Credential.ExpiresAt == nil {
		t.Errorf("issued %+v", cred.Credential)
	}
	var hash string
	if err := id.pool.QueryRow(id.ctx, "SELECT secret_hash FROM credentials WHERE id = $1", cred.Credential.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, cred.Secret[strings.LastIndex(cred.Secret, "_")+1:]) {
		t.Errorf("stored %q", hash)
	}

	// The application registers an agent; the owner defaults to the application.
	resp, body := id.call("POST", "/v1/agents", "/v1/agents", cred.Secret, gen.AgentCreate{Name: "bot",
		Scopes: []gen.Scope{gen.ScopeAgentsRead}, ApprovalPolicy: &gen.ApprovalPolicy{Require: []gen.Action{"agents.update"}}})
	id.want("register agent", resp, body, http.StatusCreated)
	ag := decodeAs[gen.Agent](t, body)
	if ag.OwnerApplicationID == nil || *ag.OwnerApplicationID != a.ID || resp.Header.Get("Location") != "/v1/agents/"+ag.ID {
		t.Errorf("agent %+v, Location %q", ag, resp.Header.Get("Location"))
	}
	resp, body = id.call("GET", "/v1/agents", "/v1/agents", cred.Secret, nil)
	id.want("list agents", resp, body, http.StatusOK)
	agents := decodeAs[gen.AgentList](t, body)
	if len(agents.Items) != 1 || len(agents.Items[0].ApprovalPolicy.Require) != 1 || len(agents.Items[0].Scopes) != 1 {
		t.Errorf("agents %+v", agents)
	}
	resp, body = id.call("GET", "/v1/credentials?principalType=application&principalId="+a.ID, "/v1/credentials", cred.Secret, nil)
	id.want("list credentials", resp, body, http.StatusOK)
	if strings.Contains(string(body), cred.Secret) || strings.Contains(string(body), "argon2") ||
		len(decodeAs[gen.CredentialList](t, body).Items) != 1 {
		t.Errorf("credential list %s", body)
	}

	// Narrow the application's capabilities: its next request needing agents:read is refused.
	narrowed := []gen.Scope{gen.ScopeHealthRead, gen.ScopeAppsRead}
	resp, body = id.call("PATCH", "/v1/applications/"+a.ID, "/v1/applications/{id}", id.operator, gen.ApplicationUpdate{Capabilities: narrowed})
	id.want("narrow", resp, body, http.StatusOK)
	resp, body = id.call("GET", "/v1/agents", "/v1/agents", cred.Secret, nil)
	id.want("after narrowing", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	resp, body = id.call("GET", "/v1/applications/"+a.ID, "/v1/applications/{id}", cred.Secret, nil)
	id.want("still within the capabilities", resp, body, http.StatusOK)
}

// TC-022: calls within the capabilities succeed, others are forbidden; revoked and
// expired credentials are refused from the next request.
func TestRevokedAndExpiredCredentialsAreRefusedFromTheNextRequest(t *testing.T) {
	id := newIdentity(t)
	_, cred := id.app("orders", gen.ScopeAppsRead)
	resp, body := id.call("GET", "/v1/applications", "/v1/applications", cred.Secret, nil)
	id.want("within", resp, body, http.StatusOK)
	resp, body = id.call("GET", "/v1/audit", "/v1/audit", cred.Secret, nil)
	id.want("outside", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)

	resp, body = id.call("POST", "/v1/credentials/"+cred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", id.operator, nil)
	id.want("revoke", resp, body, http.StatusOK)
	if decodeAs[gen.Credential](t, body).RevokedAt == nil {
		t.Errorf("revoked %s", body)
	}
	resp, body = id.call("GET", "/v1/applications", "/v1/applications", cred.Secret, nil)
	id.want("after revocation", resp, body, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)

	_, cred2 := id.app("expiring", gen.ScopeAppsRead)
	if _, err := id.pool.Exec(id.ctx, "UPDATE credentials SET expires_at = now() - interval '1 second' WHERE id = $1", cred2.Credential.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = id.call("GET", "/v1/applications", "/v1/applications", cred2.Secret, nil)
	id.want("expired", resp, body, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)
}

func TestAChangedRateLimitAppliesFromTheNextRequest(t *testing.T) {
	id := newIdentity(t)
	a, cred := id.app("bursty", gen.ScopeAppsRead)
	one := 1
	resp, body := id.call("PATCH", "/v1/applications/"+a.ID, "/v1/applications/{id}", id.operator,
		gen.ApplicationUpdate{RateLimit: &gen.RateLimit{Rps: &one, Burst: &one}})
	id.want("set the rate limit", resp, body, http.StatusOK)
	id.call("GET", "/v1/applications", "/v1/applications", cred.Secret, nil)
	resp, body = id.call("GET", "/v1/applications", "/v1/applications", cred.Secret, nil)
	id.want("over the new limit", resp, body, http.StatusTooManyRequests, gen.ErrRateLimited)
	if resp.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}

	// Suspending the application stops its credentials from the next request too.
	suspended := gen.ApplicationUpdateStatus("suspended")
	resp, body = id.call("PATCH", "/v1/applications/"+a.ID, "/v1/applications/{id}", id.operator, gen.ApplicationUpdate{Status: &suspended})
	id.want("suspend", resp, body, http.StatusOK)
	time.Sleep(1100 * time.Millisecond) // let the bucket refill, so the answer is about the status
	resp, body = id.call("GET", "/v1/applications", "/v1/applications", cred.Secret, nil)
	id.want("suspended", resp, body, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)
}

// TC-023: another application's resources don't exist for an application; missing and
// out-of-scope credentials are refused on every identity endpoint.
func TestAnApplicationCannotReachAnotherApplicationsResources(t *testing.T) {
	id := newIdentity(t)
	a, credA := id.app("alpha", allAppCaps...)
	_, credB := id.app("beta", allAppCaps...)
	resp, body := id.call("POST", "/v1/agents", "/v1/agents", credA.Secret, gen.AgentCreate{Name: "bot", Scopes: []gen.Scope{gen.ScopeAgentsRead}})
	id.want("alpha's agent", resp, body, http.StatusCreated)
	agentA := decodeAs[gen.Agent](t, body)

	for _, c := range []struct {
		what, method, path, route string
		body                      any
	}{
		{"get alpha", "GET", "/v1/applications/" + a.ID, "/v1/applications/{id}", nil},
		{"get alpha's agent", "GET", "/v1/agents/" + agentA.ID, "/v1/agents/{id}", nil},
		{"update alpha's agent", "PATCH", "/v1/agents/" + agentA.ID, "/v1/agents/{id}", gen.AgentUpdate{Scopes: []gen.Scope{gen.ScopeAgentsRead}}},
		{"revoke alpha's credential", "POST", "/v1/credentials/" + credA.Credential.ID + "/revoke", "/v1/credentials/{id}/revoke", nil},
		{"issue for alpha", "POST", "/v1/credentials", "/v1/credentials", gen.CredentialCreate{PrincipalType: "application", PrincipalID: a.ID, Scopes: []gen.Scope{}}},
		{"register an agent for alpha", "POST", "/v1/agents", "/v1/agents", gen.AgentCreate{Name: "sneaky", OwnerApplicationID: &a.ID, Scopes: []gen.Scope{}}},
	} {
		resp, body := id.call(c.method, c.path, c.route, credB.Secret, c.body)
		id.want("beta: "+c.what, resp, body, http.StatusNotFound, gen.ErrNotFound)
		if strings.Contains(string(body), "alpha") {
			t.Errorf("beta: %s: the error names alpha: %s", c.what, body)
		}
	}
	// Lists show only beta's own rows.
	for _, c := range []struct{ path, route string }{
		{"/v1/applications", "/v1/applications"}, {"/v1/agents", "/v1/agents"},
		{"/v1/credentials", "/v1/credentials"}, {"/v1/audit", "/v1/audit"},
	} {
		resp, body := id.call("GET", c.path, c.route, credB.Secret, nil)
		id.want("beta lists "+c.path, resp, body, http.StatusOK)
		if strings.Contains(string(body), a.ID) || strings.Contains(string(body), agentA.ID) || strings.Contains(string(body), credA.Credential.ID) {
			t.Errorf("beta's %s shows alpha's rows: %s", c.path, body)
		}
	}
	// No credential, and a credential without the scope, on every endpoint.
	_, weak := id.app("weak", gen.ScopeHealthRead)
	for _, c := range []struct{ method, path, route string }{
		{"GET", "/v1/applications", "/v1/applications"}, {"POST", "/v1/applications", "/v1/applications"},
		{"GET", "/v1/applications/" + a.ID, "/v1/applications/{id}"}, {"PATCH", "/v1/applications/" + a.ID, "/v1/applications/{id}"},
		{"GET", "/v1/agents", "/v1/agents"}, {"POST", "/v1/agents", "/v1/agents"},
		{"GET", "/v1/agents/" + agentA.ID, "/v1/agents/{id}"}, {"PATCH", "/v1/agents/" + agentA.ID, "/v1/agents/{id}"},
		{"GET", "/v1/credentials", "/v1/credentials"}, {"POST", "/v1/credentials", "/v1/credentials"},
		{"POST", "/v1/credentials/" + credA.Credential.ID + "/revoke", "/v1/credentials/{id}/revoke"},
		{"GET", "/v1/audit", "/v1/audit"},
	} {
		resp, body := id.call(c.method, c.path, c.route, "", nil)
		id.want("no credential: "+c.method+" "+c.path, resp, body, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)
		resp, body = id.call(c.method, c.path, c.route, weak.Secret, nil)
		id.want("out of scope: "+c.method+" "+c.path, resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	}
}

func TestOnlyOperatorsManageApplicationsAndAgentsNeverSetPolicies(t *testing.T) {
	id := newIdentity(t)
	a, cred := id.app("acme", allAppCaps...)
	withDecide := append([]gen.Scope{gen.ScopeApprovalsDecide}, allAppCaps...)
	resp, body := id.call("PATCH", "/v1/applications/"+a.ID, "/v1/applications/{id}", id.operator, gen.ApplicationUpdate{Capabilities: withDecide})
	id.want("the operator grants approvals:decide", resp, body, http.StatusBadRequest, gen.ErrValidationFailed) // operator-only, never granted

	resp, body = id.call("POST", "/v1/applications", "/v1/applications", cred.Secret, gen.ApplicationCreate{Name: "other"})
	id.want("an application creates one", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)

	// An agent with agents:write can't set approval policies, its own or another's.
	resp, body = id.call("POST", "/v1/agents", "/v1/agents", cred.Secret, gen.AgentCreate{Name: "admin-bot",
		Scopes:         []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAgentsWrite, gen.ScopeCredentialsWrite},
		ApprovalPolicy: &gen.ApprovalPolicy{Require: []gen.Action{"credentials.revoke"}}})
	id.want("register admin-bot", resp, body, http.StatusCreated)
	bot := decodeAs[gen.Agent](t, body)
	resp, body = id.call("POST", "/v1/credentials", "/v1/credentials", cred.Secret,
		gen.CredentialCreate{PrincipalType: "agent", PrincipalID: bot.ID, Scopes: bot.Scopes})
	id.want("issue for admin-bot", resp, body, http.StatusCreated)
	botCred := decodeAs[gen.IssuedCredential](t, body)
	resp, body = id.call("PATCH", "/v1/agents/"+bot.ID, "/v1/agents/{id}", botCred.Secret, gen.AgentUpdate{ApprovalPolicy: &gen.ApprovalPolicy{}})
	id.want("admin-bot lifts its own policy", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	_, body = id.call("GET", "/v1/agents/"+bot.ID, "/v1/agents/{id}", cred.Secret, nil)
	if got := decodeAs[gen.Agent](t, body); len(got.ApprovalPolicy.Require) != 1 {
		t.Errorf("the policy changed: %+v", got.ApprovalPolicy)
	}
	// Nor can it grant itself a scope it doesn't hold.
	resp, body = id.call("PATCH", "/v1/agents/"+bot.ID, "/v1/agents/{id}", botCred.Secret,
		gen.AgentUpdate{Scopes: []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAgentsWrite, gen.ScopeCredentialsWrite, gen.ScopeAuditRead}})
	id.want("admin-bot widens its scopes", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
}

// Sensitive actions (APPROVAL_REQUIRED_ACTIONS, an agent's approval policy) are refused and
// never run until the gateway takes approval requests (TASK-021).
func TestSensitiveActionsAreRefusedNotRun(t *testing.T) {
	id := newIdentity(t)
	_, cred := id.app("acme", allAppCaps...)
	resp, body := id.call("POST", "/v1/agents", "/v1/agents", cred.Secret, gen.AgentCreate{Name: "bot", Scopes: []gen.Scope{gen.ScopeAgentsRead}})
	id.want("register", resp, body, http.StatusCreated)
	bot := decodeAs[gen.Agent](t, body)
	resp, body = id.call("POST", "/v1/credentials", "/v1/credentials", cred.Secret,
		gen.CredentialCreate{PrincipalType: "agent", PrincipalID: bot.ID, Scopes: bot.Scopes})
	id.want("issue", resp, body, http.StatusCreated)
	botCred := decodeAs[gen.IssuedCredential](t, body)

	// Revoking another principal's credential (its agent's) needs approval by default.
	resp, body = id.call("POST", "/v1/credentials/"+botCred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)
	id.want("revoke the agent's credential", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	var revoked *time.Time
	if err := id.pool.QueryRow(id.ctx, "SELECT revoked_at FROM credentials WHERE id = $1", botCred.Credential.ID).Scan(&revoked); err != nil || revoked != nil {
		t.Errorf("the credential was revoked: %v, %v", revoked, err)
	}
	// Its own credential: no approval needed. An operator: never.
	resp, body = id.call("POST", "/v1/credentials/"+cred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)
	id.want("revoke its own", resp, body, http.StatusOK)
	resp, body = id.call("POST", "/v1/credentials/"+botCred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", id.operator, nil)
	id.want("the operator revokes", resp, body, http.StatusOK)
}

// TC-024: every privileged action, allowed or refused, writes exactly one audit record; the
// search filters return only matching records; the application role can't change them.
func TestEveryPrivilegedActionIsAuditedOnce(t *testing.T) {
	id := newIdentity(t)
	a, cred := id.app("audited", allAppCaps...)                                                                                       // applications.create, credentials.create
	id.call("POST", "/v1/applications", "/v1/applications", cred.Secret, gen.ApplicationCreate{Name: "nope"})                         // applications.create, denied
	id.call("PATCH", "/v1/applications/"+a.ID, "/v1/applications/{id}", id.operator, gen.ApplicationUpdate{Capabilities: allAppCaps}) // applications.update
	id.call("POST", "/v1/agents", "/v1/agents", cred.Secret, `{"name": "bot", "scopes": [], "unknown": 1}`)                           // agents.create, failed (validation)
	id.call("POST", "/v1/credentials/"+cred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)                 // credentials.revoke

	type row struct{ actor, action, result string }
	records := func(query string) []row {
		t.Helper()
		resp, body := id.call("GET", "/v1/audit"+query, "/v1/audit", id.operator, nil)
		id.want("audit search", resp, body, http.StatusOK)
		var out []row
		for _, r := range decodeAs[gen.AuditRecordList](t, body).Items {
			if r.Interface != "cli" {
				t.Errorf("record %d: interface %s, want cli", r.ID, r.Interface)
			}
			if r.RequestID == nil || *r.RequestID == "" {
				t.Errorf("record %d has no request ID", r.ID)
			}
			out = append(out, row{string(r.PrincipalType), r.Action, string(r.Result)})
		}
		return out
	}
	all := records("")
	want := []row{ // newest first
		{"application", "credentials.revoke", "ok"},
		{"application", "agents.create", "failed"},
		{"operator", "applications.update", "ok"},
		{"application", "applications.create", "denied"},
		{"operator", "credentials.create", "ok"},
		{"operator", "applications.create", "ok"},
	}
	if len(all) != len(want) {
		t.Fatalf("records %v, want %v", all, want)
	}
	for i := range want {
		if all[i] != want[i] {
			t.Errorf("record %d: %v, want %v", i, all[i], want[i])
		}
	}
	if got := records("?actor=" + a.ID + "&action=credentials.revoke&since=" + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)); len(got) != 1 {
		t.Errorf("filtered: %v", got)
	}
	if got := records("?until=" + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)); len(got) != 0 {
		t.Errorf("until an hour ago: %v", got)
	}
	resp, body := id.call("GET", "/v1/audit?since=yesterday", "/v1/audit", id.operator, nil)
	id.want("a bad since", resp, body, http.StatusBadRequest, gen.ErrValidationFailed)

	for _, stmt := range []string{"UPDATE audit_records SET result = 'ok'", "DELETE FROM audit_records"} {
		err := store.InApplication(id.ctx, id.pool, a.ID, func(tx pgx.Tx) error { _, err := tx.Exec(id.ctx, stmt); return err })
		if err == nil {
			t.Errorf("the application role ran %q", stmt)
		}
	}
}

func TestRequestBodiesAndParametersAreValidated(t *testing.T) {
	id := newIdentity(t)
	for name, c := range map[string]struct {
		method, path, route string
		body                any
	}{
		"no body":          {"POST", "/v1/applications", "/v1/applications", nil},
		"not JSON":         {"POST", "/v1/applications", "/v1/applications", "{name"},
		"an unknown field": {"POST", "/v1/applications", "/v1/applications", `{"name": "x", "extra": true}`},
		"a bad name":       {"POST", "/v1/applications", "/v1/applications", `{"name": "Not Valid"}`},
		"too large":        {"POST", "/v1/applications", "/v1/applications", `{"name": "` + strings.Repeat("a", DefaultMaxBodyBytes) + `"}`},
		"a bad limit":      {"GET", "/v1/applications?limit=0", "/v1/applications", nil},
		"a bad cursor":     {"GET", "/v1/agents?cursor=bm90LWEtdXVpZA", "/v1/agents", nil},
		"a bad type":       {"GET", "/v1/credentials?principalType=robot", "/v1/credentials", nil},
		"a bad principal":  {"GET", "/v1/credentials?principalId=42", "/v1/credentials", nil},
		"a bad action":     {"GET", "/v1/audit?action=Revoke", "/v1/audit", nil},
	} {
		resp, body := id.call(c.method, c.path, c.route, id.operator, c.body)
		id.want(name, resp, body, http.StatusBadRequest, gen.ErrValidationFailed)
	}
	resp, body := id.call("POST", "/v1/applications", "/v1/applications", id.operator, gen.ApplicationCreate{Name: "twice"})
	id.want("first", resp, body, http.StatusCreated)
	resp, body = id.call("POST", "/v1/applications", "/v1/applications", id.operator, gen.ApplicationCreate{Name: "twice"})
	id.want("a taken name", resp, body, http.StatusConflict, gen.ErrConflict)
	resp, body = id.call("GET", "/v1/applications/not-a-uuid", "/v1/applications/{id}", id.operator, nil)
	id.want("a malformed ID", resp, body, http.StatusNotFound, gen.ErrNotFound)
}

func TestListsPage(t *testing.T) {
	id := newIdentity(t)
	for _, n := range []string{"one", "two", "three"} {
		id.app(n, gen.ScopeHealthRead)
	}
	var seen []string
	path := "/v1/applications?limit=2"
	for range 5 {
		resp, body := id.call("GET", path, "/v1/applications", id.operator, nil)
		id.want("page", resp, body, http.StatusOK)
		l := decodeAs[gen.ApplicationList](t, body)
		for _, a := range l.Items {
			seen = append(seen, a.Name)
		}
		if l.NextCursor == nil {
			break
		}
		path = "/v1/applications?limit=2&cursor=" + *l.NextCursor
	}
	if strings.Join(seen, ",") != "one,two,three" {
		t.Errorf("pages: %v", seen)
	}
}
