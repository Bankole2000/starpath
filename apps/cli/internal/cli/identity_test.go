package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// identityGateway is a small in-memory gateway for the identity endpoints: an operator
// credential, applications with capabilities, their credentials and agents, and an audit
// trail. It answers with the contract's shapes (every answer is checked against its
// schema) and records the requests it gets.
type identityGateway struct {
	*httptest.Server
	t        *testing.T
	mu       sync.Mutex
	n        int
	apps     map[string]*gen.Application
	agents   map[string]*gen.Agent
	creds    map[string]*gen.Credential // by ID
	secrets  map[string]string          // secret → credential ID
	audit    []gen.AuditRecord
	requests []*http.Request
}

const operatorCred = "sp_op_operator_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func newIdentityGateway(t *testing.T) *identityGateway {
	g := &identityGateway{t: t, apps: map[string]*gen.Application{}, agents: map[string]*gen.Agent{},
		creds: map[string]*gen.Credential{}, secrets: map[string]string{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *identityGateway) id() string {
	g.n++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", g.n)
}

// caller is the credential's principal: "operator", or the application it belongs to. A
// revoked or expired credential has none.
func (g *identityGateway) caller(r *http.Request) (string, *gen.Application, bool) {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == operatorCred {
		return "operator", nil, true
	}
	id, ok := g.secrets[tok]
	if !ok || g.creds[id].RevokedAt != nil || (g.creds[id].ExpiresAt != nil && !g.creds[id].ExpiresAt.After(time.Now())) {
		return "", nil, false
	}
	c := g.creds[id]
	return c.PrincipalID, g.apps[c.PrincipalID], true
}

func (g *identityGateway) reply(w http.ResponseWriter, status int, schema string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		g.t.Fatal(err)
	}
	if schema != "" {
		if err := contracts.ValidateJSON(schema, raw); err != nil {
			g.t.Errorf("the fake gateway's answer isn't %s: %v\n%s", schema, err, raw)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (g *identityGateway) fail(w http.ResponseWriter, status int, code gen.ErrorCode) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	g.reply(w, status, contracts.SchemaError, gen.ErrorBody{Error: gen.ErrorDetail{Code: string(code), Message: "refused"}})
}

func (g *identityGateway) record(actorType, actor, action, target string, result gen.AuditRecordResult, appID *string) {
	g.audit = append([]gen.AuditRecord{{ID: len(g.audit) + 1, At: time.Now().UTC(), PrincipalType: gen.AuditRecordPrincipalType(actorType),
		PrincipalID: actor, Interface: "cli", Action: action, Target: &target, Result: result, ApplicationID: appID, Details: gen.AuditRecordDetails{}}}, g.audit...)
}

func (g *identityGateway) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, r.Clone(context.Background()))
	if r.Header.Get("X-Starpath-Interface") != "cli" {
		g.fail(w, http.StatusBadRequest, gen.ErrValidationFailed)
		return
	}
	who, app, ok := g.caller(r)
	if !ok {
		g.fail(w, http.StatusUnauthorized, gen.ErrAuthUnauthenticated)
		return
	}
	operator := who == "operator"
	// As the real gateway does, a credential holds its scopes only while its application
	// still has them as capabilities, so narrowing the application applies at once.
	can := func(s gen.Scope) bool {
		return operator || (slices.Contains(g.creds[g.secretOf(r)].Scopes, s) && slices.Contains(app.Capabilities, s))
	}
	actorType := "operator"
	var appID *string
	if !operator {
		actorType, appID = "application", &app.ID
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	path := r.URL.Path
	// Request bodies must be the contract's, as the real gateway requires.
	if schema := requestSchema(r.Method, path); schema != "" {
		if err := contracts.ValidateJSON(schema, raw); err != nil {
			g.t.Errorf("the CLI sent %s %s a body that isn't %s: %v\n%s", r.Method, path, schema, err, raw)
			g.fail(w, http.StatusBadRequest, gen.ErrValidationFailed)
			return
		}
	}
	switch {
	case r.Method == http.MethodPost && path == "/v1/applications":
		if !operator {
			g.record(actorType, who, "applications.create", "", "denied", appID)
			g.fail(w, http.StatusForbidden, gen.ErrAuthForbidden)
			return
		}
		a := &gen.Application{ID: g.id(), Name: body["name"].(string), Status: "active", CreatedAt: time.Now().UTC(), Capabilities: []gen.Scope{}}
		for _, c := range asList(body["capabilities"]) {
			a.Capabilities = append(a.Capabilities, gen.Scope(c))
		}
		if rl, set := body["rateLimit"].(map[string]any); set {
			a.RateLimit = asRateLimit(rl)
		}
		g.apps[a.ID] = a
		g.record(actorType, who, "applications.create", "application:"+a.ID, "ok", nil)
		g.reply(w, http.StatusCreated, contracts.SchemaApplication, a)
	case r.Method == http.MethodGet && path == "/v1/applications":
		list := gen.ApplicationList{Items: []gen.Application{}}
		for _, a := range g.apps {
			if operator || a.ID == who {
				list.Items = append(list.Items, *a)
			}
		}
		slices.SortFunc(list.Items, func(a, b gen.Application) int { return strings.Compare(a.ID, b.ID) })
		g.reply(w, http.StatusOK, contracts.SchemaApplicationList, list)
	case strings.HasPrefix(path, "/v1/applications/"):
		a, found := g.apps[strings.TrimPrefix(path, "/v1/applications/")]
		if !found || (!operator && a.ID != who) {
			g.fail(w, http.StatusNotFound, gen.ErrNotFound)
			return
		}
		if r.Method == http.MethodPatch {
			if caps, set := body["capabilities"]; set {
				a.Capabilities = []gen.Scope{}
				for _, c := range asList(caps) {
					a.Capabilities = append(a.Capabilities, gen.Scope(c))
				}
			}
			if rl, set := body["rateLimit"].(map[string]any); set { // replaces the whole limit, as the store does
				a.RateLimit = asRateLimit(rl)
			}
			if s, set := body["status"].(string); set {
				a.Status = gen.ApplicationStatus(s)
			}
			g.record(actorType, who, "applications.update", "application:"+a.ID, "ok", nil)
		}
		g.reply(w, http.StatusOK, contracts.SchemaApplication, a)
	case r.Method == http.MethodPost && path == "/v1/credentials":
		pid, _ := body["principalId"].(string)
		c := &gen.Credential{ID: g.id(), Prefix: fmt.Sprintf("k%07d", g.n), PrincipalType: "application", PrincipalID: pid, Scopes: []gen.Scope{}}
		for _, s := range asList(body["scopes"]) {
			c.Scopes = append(c.Scopes, gen.Scope(s))
		}
		if v, ok := body["expiresAt"].(string); ok {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				g.t.Errorf("expiresAt %q: %v", v, err)
			}
			c.ExpiresAt = &t
		}
		secret := "sp_app_" + c.Prefix + "_" + strings.Repeat("S", 43)
		g.creds[c.ID], g.secrets[secret] = c, c.ID
		g.record(actorType, who, "credentials.create", "credential:"+c.ID, "ok", appID)
		g.reply(w, http.StatusCreated, contracts.SchemaIssuedCredential, gen.IssuedCredential{Credential: *c, Secret: secret})
	case r.Method == http.MethodGet && path == "/v1/credentials":
		list := gen.CredentialList{Items: []gen.Credential{}}
		for _, c := range g.creds {
			if c.PrincipalID == r.URL.Query().Get("principalId") {
				list.Items = append(list.Items, *c)
			}
		}
		g.reply(w, http.StatusOK, contracts.SchemaCredentialList, list)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/revoke"):
		c, found := g.creds[strings.TrimSuffix(strings.TrimPrefix(path, "/v1/credentials/"), "/revoke")]
		if !found {
			g.fail(w, http.StatusNotFound, gen.ErrNotFound)
			return
		}
		if !operator && c.PrincipalID != who { // another principal's credential: held for approval
			g.record(actorType, who, "approvals.request", "approval:apr_0123456789abcdef", "pending", appID)
			g.reply(w, http.StatusAccepted, contracts.SchemaApprovalRequest, map[string]any{
				"id": "apr_0123456789abcdef", "status": "pending", "action": "credentials.revoke", "target": "credential:" + c.ID,
				"preview":     map[string]any{"credential": c},
				"requestedBy": map[string]any{"principalType": "application", "principalId": who},
				"createdAt":   "2026-12-26T10:00:00Z", "expiresAt": "2026-12-27T10:00:00Z",
			})
			return
		}
		now := time.Now().UTC()
		c.RevokedAt = &now
		g.record(actorType, who, "credentials.revoke", "credential:"+c.ID, "ok", appID)
		g.reply(w, http.StatusOK, contracts.SchemaCredential, c)
	case r.Method == http.MethodPost && path == "/v1/agents":
		if !can(gen.ScopeAgentsWrite) {
			g.record(actorType, who, "agents.create", "", "denied", appID)
			g.fail(w, http.StatusForbidden, gen.ErrAuthForbidden)
			return
		}
		ag := &gen.Agent{ID: g.id(), Name: body["name"].(string), Scopes: []gen.Scope{}, CreatedAt: time.Now().UTC(), ApprovalPolicy: gen.ApprovalPolicy{Require: []gen.Action{}}}
		if owner, ok := body["ownerApplicationId"].(string); ok {
			ag.OwnerApplicationID = &owner
		} else if !operator {
			ag.OwnerApplicationID = appID
		}
		for _, s := range asList(body["scopes"]) {
			ag.Scopes = append(ag.Scopes, gen.Scope(s))
		}
		if p, ok := body["approvalPolicy"].(map[string]any); ok {
			for _, a := range asList(p["require"]) {
				ag.ApprovalPolicy.Require = append(ag.ApprovalPolicy.Require, gen.Action(a))
			}
		}
		g.agents[ag.ID] = ag
		g.record(actorType, who, "agents.create", "agent:"+ag.ID, "ok", appID)
		g.reply(w, http.StatusCreated, contracts.SchemaAgent, ag)
	case r.Method == http.MethodGet && path == "/v1/agents":
		if !can(gen.ScopeAgentsRead) {
			g.fail(w, http.StatusForbidden, gen.ErrAuthForbidden)
			return
		}
		list := gen.AgentList{Items: []gen.Agent{}}
		for _, a := range g.agents {
			list.Items = append(list.Items, *a)
		}
		g.reply(w, http.StatusOK, contracts.SchemaAgentList, list)
	case strings.HasPrefix(path, "/v1/agents/"):
		ag, found := g.agents[strings.TrimPrefix(path, "/v1/agents/")]
		if !found {
			g.fail(w, http.StatusNotFound, gen.ErrNotFound)
			return
		}
		if r.Method == http.MethodPatch {
			if s, set := body["scopes"]; set {
				ag.Scopes = []gen.Scope{}
				for _, v := range asList(s) {
					ag.Scopes = append(ag.Scopes, gen.Scope(v))
				}
			}
			if p, set := body["approvalPolicy"].(map[string]any); set {
				ag.ApprovalPolicy.Require = []gen.Action{}
				for _, a := range asList(p["require"]) {
					ag.ApprovalPolicy.Require = append(ag.ApprovalPolicy.Require, gen.Action(a))
				}
			}
			g.record(actorType, who, "agents.update", "agent:"+ag.ID, "ok", appID)
		}
		g.reply(w, http.StatusOK, contracts.SchemaAgent, ag)
	case r.Method == http.MethodGet && path == "/v1/audit":
		if !can(gen.ScopeAuditRead) {
			g.fail(w, http.StatusForbidden, gen.ErrAuthForbidden)
			return
		}
		q := r.URL.Query()
		list := gen.AuditRecordList{Items: []gen.AuditRecord{}}
		for _, rec := range g.audit {
			if (q.Get("actor") == "" || rec.PrincipalID == q.Get("actor")) && (q.Get("action") == "" || rec.Action == q.Get("action")) {
				list.Items = append(list.Items, rec)
			}
		}
		g.reply(w, http.StatusOK, contracts.SchemaAuditRecordList, list)
	default:
		g.fail(w, http.StatusNotFound, gen.ErrNotFound)
	}
}

// requestSchema is the contract schema of a request body the fake gateway takes.
func requestSchema(method, path string) string {
	switch {
	case method == http.MethodPost && path == "/v1/applications":
		return contracts.SchemaApplicationCreate
	case method == http.MethodPatch && strings.HasPrefix(path, "/v1/applications/"):
		return contracts.SchemaApplicationUpdate
	case method == http.MethodPost && path == "/v1/credentials":
		return contracts.SchemaCredentialCreate
	case method == http.MethodPost && path == "/v1/agents":
		return contracts.SchemaAgentCreate
	case method == http.MethodPatch && strings.HasPrefix(path, "/v1/agents/"):
		return contracts.SchemaAgentUpdate
	}
	return ""
}

func asRateLimit(m map[string]any) *gen.RateLimit {
	rl := &gen.RateLimit{}
	if v, ok := m["rps"].(float64); ok {
		n := int(v)
		rl.Rps = &n
	}
	if v, ok := m["burst"].(float64); ok {
		n := int(v)
		rl.Burst = &n
	}
	return rl
}

func (g *identityGateway) secretOf(r *http.Request) string {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return g.secrets[tok]
}

func (g *identityGateway) lastQuery(path string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := len(g.requests) - 1; i >= 0; i-- {
		if g.requests[i].URL.Path == path {
			return g.requests[i].URL.RawQuery
		}
	}
	return ""
}

func asList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, i := range items {
		out = append(out, fmt.Sprint(i))
	}
	return out
}

// remoteEnv is a CLI environment with profiles for the fake gateway: "ops" (the operator)
// and any added with addProfile.
type remoteEnv struct {
	profileEnv
	gw *identityGateway
}

func newRemoteEnv(t *testing.T) remoteEnv {
	e := remoteEnv{profileEnv: newProfileEnv(t), gw: newIdentityGateway(t)}
	e.addProfile(t, "ops", operatorCred)
	return e
}

func (e remoteEnv) addProfile(t *testing.T, name, cred string) {
	t.Helper()
	e.store[name] = cred
	path, err := remote.UserConfigPath(func(k string) string { return map[string]string{remote.UserConfigVar: e.userConfig}[k] })
	if err != nil {
		t.Fatal(err)
	}
	p, err := remote.LoadProfiles(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Profiles[name] = remote.ProfileEntry{URL: e.gw.URL}
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
}

// as runs the CLI with --profile name (and --json when asked by the caller's args).
func (e remoteEnv) as(t *testing.T, name, stdin string, args ...string) result {
	t.Helper()
	return e.run(t, stdin, append(args, "--profile", name)...)
}

func jsonAs(t *testing.T, schema string, r result) map[string]any {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
	}
	return validProfileDoc(t, schema, r)
}

// TC-021 through the CLI: create an application, issue its credential (the secret shown
// once, with a warning), register an agent, narrow the capabilities and see the next
// request refused. TC-022: within its capabilities it works, outside them it is 403, and
// after revocation 401.
func TestAppsKeysAndAgentsThroughTheCLI(t *testing.T) {
	e := newRemoteEnv(t)
	app := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "acme",
		"--capability", "agents:read,agents:write", "--capability", "audit:read", "--json"))
	appID := app["id"].(string)

	r := e.as(t, "ops", "", "apps", "keys", "create", "acme")
	if r.code != 0 || !strings.Contains(r.stdout, "sp_app_") || !strings.Contains(r.stderr, "shown only once") {
		t.Fatalf("keys create: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	issued := jsonAs(t, contracts.SchemaIssuedCredential, e.as(t, "ops", "", "apps", "keys", "create", appID, "--scope", "agents:read,agents:write", "--json"))
	secret := issued["secret"].(string)
	keyID := issued["credential"].(map[string]any)["id"].(string)
	e.addProfile(t, "acme", secret)

	keys := jsonAs(t, contracts.SchemaCredentialList, e.as(t, "ops", "", "apps", "keys", "list", "acme", "--json"))
	if n := len(keys["items"].([]any)); n != 2 {
		t.Errorf("keys: %d", n)
	}
	if strings.Contains(e.as(t, "ops", "", "apps", "keys", "list", "acme").stdout, secret) {
		t.Error("the key list shows a secret")
	}

	// The application registers an agent with a policy; the operator narrows it.
	agent := jsonAs(t, contracts.SchemaAgent, e.as(t, "acme", "", "agents", "register", "bot", "--scope", "agents:read", "--require", "credentials.revoke", "--json"))
	if agent["ownerApplicationId"] != appID {
		t.Errorf("owner %v, want the application", agent["ownerApplicationId"])
	}
	listed := jsonAs(t, contracts.SchemaAgentList, e.as(t, "acme", "", "agents", "list", "--json"))
	if n := len(listed["items"].([]any)); n != 1 {
		t.Errorf("agents: %d", n)
	}
	// FT-016: the list shows its owner, scopes and approval policy.
	if r := e.as(t, "acme", "", "agents", "list"); r.code != 0 || !strings.Contains(r.stdout, "NEEDS APPROVAL") ||
		!strings.Contains(r.stdout, "credentials.revoke") || !strings.Contains(r.stdout, appID) {
		t.Errorf("agents list:\n%s", r.stdout)
	}
	changed := jsonAs(t, contracts.SchemaAgent, e.as(t, "ops", "", "agents", "permissions", "bot", "--set-scopes", "", "--require", "", "--json"))
	// An empty policy is {} (require is left out when empty).
	require, _ := changed["approvalPolicy"].(map[string]any)["require"].([]any)
	if scopes, _ := changed["scopes"].([]any); len(scopes) != 0 || len(require) != 0 {
		t.Errorf("cleared: %v", changed)
	}
	shown := jsonAs(t, contracts.SchemaAgent, e.as(t, "ops", "", "agents", "permissions", agent["id"].(string), "--json"))
	if shown["id"] != agent["id"] {
		t.Errorf("show: %v", shown)
	}

	// Before the narrowing, its credential registers agents (agents:write).
	jsonAs(t, contracts.SchemaAgent, e.as(t, "acme", "", "agents", "register", "bot2", "--json"))

	// The operator narrows the capabilities and changes the rate limit, and the status shows them.
	narrowed := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--set-capabilities", "agents:read", "--rps", "5", "--json"))
	if len(narrowed["capabilities"].([]any)) != 1 || narrowed["rateLimit"] == nil {
		t.Errorf("narrowed: %v", narrowed)
	}
	if r := e.as(t, "ops", "", "apps", "list"); r.code != 0 || !strings.Contains(r.stdout, "acme") || !strings.Contains(r.stdout, "5/s") {
		t.Errorf("apps list:\n%s", r.stdout)
	}
	if apps := jsonAs(t, contracts.SchemaApplicationList, e.as(t, "ops", "", "apps", "list", "--json")); len(apps["items"].([]any)) != 1 {
		t.Errorf("apps list --json: %v", apps)
	}
	// TC-021: the next request that needs the removed capability is refused, though the
	// credential's own scopes still list it; what is left still works.
	if r := e.as(t, "acme", "", "agents", "register", "bot3", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_FORBIDDEN") {
		t.Errorf("agents:write after the narrowing: exit %d %s", r.code, r.stdout)
	}
	jsonAs(t, contracts.SchemaAgentList, e.as(t, "acme", "", "agents", "list", "--json"))
	// Outside its credential's scopes: 403 (exit 1). Only operators create applications.
	if r := e.as(t, "acme", "", "agents", "audit", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_FORBIDDEN") {
		t.Errorf("audit without audit:read: exit %d %s", r.code, r.stdout)
	}
	if r := e.as(t, "acme", "", "apps", "create", "other", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_FORBIDDEN") {
		t.Errorf("an application creates one: exit %d %s", r.code, r.stdout)
	}

	// The operator revokes the application's key: the next request is 401.
	revoked := jsonAs(t, contracts.SchemaCredential, e.as(t, "ops", "", "apps", "keys", "revoke", keyID, "--yes", "--json"))
	if revoked["revokedAt"] == nil {
		t.Errorf("revoked: %v", revoked)
	}
	if r := e.as(t, "acme", "", "agents", "list", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_UNAUTHENTICATED") {
		t.Errorf("after revocation: exit %d %s", r.code, r.stdout)
	}
}

// A revocation the gateway holds for approval exits 5 with the pending request, and
// revoking always needs confirmation (--yes when it can't ask).
func TestRevokingNeedsConfirmationAndMayWaitForApproval(t *testing.T) {
	e := newRemoteEnv(t)
	jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "acme", "--capability", "credentials:revoke", "--json"))
	a := jsonAs(t, contracts.SchemaIssuedCredential, e.as(t, "ops", "", "apps", "keys", "create", "acme", "--json"))
	b := jsonAs(t, contracts.SchemaIssuedCredential, e.as(t, "ops", "", "apps", "keys", "create", "acme", "--json"))
	e.addProfile(t, "acme", a["secret"].(string))
	other := b["credential"].(map[string]any)["id"].(string)

	if r := e.as(t, "acme", "", "apps", "keys", "revoke", other, "--json"); r.code != 2 {
		t.Errorf("without --yes and no terminal: exit %d %s", r.code, r.stdout)
	}
	if r := e.as(t, "acme", "", "apps", "keys", "revoke", other, "--dry-run"); r.code != 0 || !strings.Contains(r.stdout, "Would revoke") {
		t.Errorf("dry run: exit %d %s", r.code, r.stdout)
	}
	// Its own credential is revoked directly; a credential of another principal (here the
	// fake gateway's rule: any credential not its own) waits for approval: exit 5.
	e.gw.mu.Lock()
	e.gw.creds[other].PrincipalID = "00000000-0000-4000-8000-999999999999"
	e.gw.mu.Unlock()
	r := e.as(t, "acme", "", "apps", "keys", "revoke", other, "--yes", "--json")
	if r.code != 5 {
		t.Fatalf("held: exit %d %s", r.code, r.stdout)
	}
	doc := oneJSONDocument(t, r.stdout).(map[string]any)
	if code := doc["error"].(map[string]any)["code"]; code != "APPROVAL_REQUIRED" {
		t.Errorf("code %v", code)
	}
	if err := contracts.Validate(contracts.SchemaError, doc); err != nil {
		t.Error(err)
	}
	if e.gw.creds[other].RevokedAt != nil {
		t.Error("a held revocation revoked the credential")
	}

	// On a terminal it asks; only y or yes confirms.
	for answer, wantCode := range map[string]int{"n\n": 130, "yes\n": 0} {
		var out, errOut bytes.Buffer
		env := Env{
			Args:  []string{"apps", "keys", "revoke", a["credential"].(map[string]any)["id"].(string), "--profile", "ops"},
			Stdin: strings.NewReader(answer), Stdout: &out, Stderr: &errOut, StdinTTY: true, StdoutTTY: true, Build: testBuild,
			Credentials: e.store, Getenv: func(k string) string { return map[string]string{remote.UserConfigVar: e.userConfig}[k] },
		}
		if code := run(context.Background(), env, nil); code != wantCode || !strings.Contains(errOut.String(), "[y/N]") {
			t.Errorf("answer %q: exit %d, want %d\n%s", answer, code, wantCode, errOut.String())
		}
	}
}

// TC-024 through the CLI: the audit filters reach the gateway, and the records are shown.
func TestAgentsAuditFilters(t *testing.T) {
	e := newRemoteEnv(t)
	app := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "acme", "--json"))
	list := jsonAs(t, contracts.SchemaAuditRecordList, e.as(t, "ops", "", "agents", "audit", "--action", "applications.create", "--json"))
	if n := len(list["items"].([]any)); n != 1 {
		t.Errorf("records %d", n)
	}
	r := e.as(t, "ops", "", "agents", "audit", "--actor", "operator", "--action", "applications.create", "--since", "1h", "--until", "2030-01-01T00:00:00Z", "--limit", "10")
	if r.code != 0 || !strings.Contains(r.stdout, "applications.create") || !strings.Contains(r.stdout, "application:"+app["id"].(string)) {
		t.Errorf("table:\n%s\n%s", r.stdout, r.stderr)
	}
	q := e.gw.lastQuery("/v1/audit")
	for _, want := range []string{"actor=operator", "action=applications.create", "since=", "until=2030-01-01T00%3A00%3A00Z", "limit=10"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	if r := e.as(t, "ops", "", "agents", "audit", "--since", "yesterday"); r.code != 2 {
		t.Errorf("a bad --since: exit %d", r.code)
	}
}

// The identity commands refuse unknown names and bad flags as usage errors, and take
// --profile (unlike the local commands).
func TestIdentityCommandUsage(t *testing.T) {
	e := newRemoteEnv(t)
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"apps", "permissions", "nope"}, 1},                 // NOT_FOUND
		{[]string{"apps", "permissions", "x", "--status", "zzz"}, 2}, // flags are checked before the lookup
		{[]string{"apps", "permissions", "x", "--rps", "-1"}, 2},
		{[]string{"apps", "create", "x", "--burst", "-1"}, 2},
		{[]string{"apps", "keys", "revoke", "not-a-uuid", "--yes"}, 2},
		{[]string{"apps", "keys", "create", "acme", "--expires-at", "soon"}, 2},
		{[]string{"agents", "permissions", "ghost"}, 1},
		{[]string{"apps", "list", "--limit", "-1"}, 2},
		{[]string{"agents", "audit", "--limit", "-5"}, 2},
	} {
		if r := e.as(t, "ops", "", c.args...); r.code != c.code {
			t.Errorf("%v: exit %d, want %d: %s %s", c.args, r.code, c.code, r.stdout, r.stderr)
		}
	}
}

// Changing one rate limit value keeps the other; 0 means the deployment default (the value
// is left out, as the contract allows no 0); --dry-run shows the change without making it.
func TestAppsRateLimitAndDryRun(t *testing.T) {
	e := newRemoteEnv(t)
	jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "acme", "--rps", "20", "--burst", "40", "--json"))
	limit := func(doc map[string]any) (rps, burst any) {
		rl, _ := doc["rateLimit"].(map[string]any)
		return rl["rps"], rl["burst"]
	}
	got := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--rps", "5", "--json"))
	if rps, burst := limit(got); rps != 5.0 || burst != 40.0 {
		t.Errorf("--rps 5: rps %v burst %v, want 5 and 40", rps, burst)
	}
	got = jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--burst", "10", "--json"))
	if rps, burst := limit(got); rps != 5.0 || burst != 10.0 {
		t.Errorf("--burst 10: rps %v burst %v, want 5 and 10", rps, burst)
	}
	got = jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--rps", "0", "--json"))
	if rps, burst := limit(got); rps != nil || burst != 10.0 {
		t.Errorf("--rps 0: rps %v burst %v, want the default and 10", rps, burst)
	}
	got = jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--burst", "0", "--json"))
	if rps, burst := limit(got); rps != nil || burst != nil {
		t.Errorf("--burst 0: rps %v burst %v, want both defaults", rps, burst)
	}
	created := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "zero", "--rps", "0", "--json"))
	if rps, burst := limit(created); rps != nil || burst != nil {
		t.Errorf("create --rps 0: %v", created)
	}

	// --dry-run: --json prints the change, the table the result, and nothing changes.
	r := e.as(t, "ops", "", "apps", "permissions", "acme", "--status", "suspended", "--rps", "7", "--dry-run", "--json")
	if r.code != 0 {
		t.Fatalf("dry run: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	patch := oneJSONDocument(t, r.stdout).(map[string]any)
	if err := contracts.Validate(contracts.SchemaApplicationUpdate, patch); err != nil || patch["status"] != "suspended" {
		t.Errorf("dry-run change %v: %v", patch, err)
	}
	if r := e.as(t, "ops", "", "apps", "permissions", "acme", "--status", "suspended", "--dry-run"); !strings.Contains(r.stdout, "Would change") ||
		!strings.Contains(r.stdout, "suspended") {
		t.Errorf("dry-run table:\n%s", r.stdout)
	}
	shown := jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "permissions", "acme", "--json"))
	if shown["status"] != "active" {
		t.Errorf("a dry run changed the application: %v", shown)
	}

	jsonAs(t, contracts.SchemaAgent, e.as(t, "ops", "", "agents", "register", "bot", "--json"))
	r = e.as(t, "ops", "", "agents", "permissions", "bot", "--require", "credentials.revoke", "--dry-run", "--json")
	patch = oneJSONDocument(t, r.stdout).(map[string]any)
	if err := contracts.Validate(contracts.SchemaAgentUpdate, patch); err != nil || patch["approvalPolicy"] == nil {
		t.Errorf("agent dry-run change %v: %v", patch, err)
	}
	if r := e.as(t, "ops", "", "agents", "permissions", "bot", "--require", "credentials.revoke", "--dry-run"); !strings.Contains(r.stdout, "Would change") ||
		!strings.Contains(r.stdout, "credentials.revoke") {
		t.Errorf("agent dry-run table:\n%s", r.stdout)
	}
	if ag := jsonAs(t, contracts.SchemaAgent, e.as(t, "ops", "", "agents", "permissions", "bot", "--json")); needsApproval(policyOf(ag)) != "-" {
		t.Errorf("a dry run changed the agent: %v", ag)
	}
}

func policyOf(doc map[string]any) gen.ApprovalPolicy {
	p := gen.ApprovalPolicy{}
	m, _ := doc["approvalPolicy"].(map[string]any)
	for _, a := range asList(m["require"]) {
		p.Require = append(p.Require, gen.Action(a))
	}
	return p
}

// TC-022: --expires-at reaches the gateway, and once the credential has expired the next
// request is 401.
func TestExpiredKeyIsRefused(t *testing.T) {
	e := newRemoteEnv(t)
	jsonAs(t, contracts.SchemaApplication, e.as(t, "ops", "", "apps", "create", "acme", "--capability", "agents:read", "--json"))
	issued := jsonAs(t, contracts.SchemaIssuedCredential, e.as(t, "ops", "", "apps", "keys", "create", "acme", "--expires-at", "2030-03-01T00:00:00Z", "--json"))
	cred := issued["credential"].(map[string]any)
	if cred["expiresAt"] != "2030-03-01T00:00:00Z" {
		t.Errorf("expiresAt %v", cred["expiresAt"])
	}
	e.addProfile(t, "acme", issued["secret"].(string))
	jsonAs(t, contracts.SchemaAgentList, e.as(t, "acme", "", "agents", "list", "--json"))

	past := time.Now().Add(-time.Minute)
	e.gw.mu.Lock()
	e.gw.creds[cred["id"].(string)].ExpiresAt = &past
	e.gw.mu.Unlock()
	if r := e.as(t, "acme", "", "agents", "list", "--json"); r.code != 1 || !strings.Contains(r.stdout, "AUTH_UNAUTHENTICATED") {
		t.Errorf("expired: exit %d %s", r.code, r.stdout)
	}
}
