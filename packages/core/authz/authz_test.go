package authz

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// fastHash keeps unit tests quick; production uses DefaultHashParams.
var fastHash = HashParams{Memory: 64, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

func TestAllScopesMatchTheContract(t *testing.T) {
	for _, s := range AllScopes {
		if err := contracts.Validate(contracts.SchemaScope, string(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	if err := contracts.Validate(contracts.SchemaScope, "route:read"); err == nil {
		t.Fatal("the scope schema accepts a scope AllScopes doesn't list; add it here")
	}
}

func TestNewTokenHasTheCredentialFormat(t *testing.T) {
	format := regexp.MustCompile(`^sp_(op|app|agt)_[a-z0-9]{8}_[A-Za-z0-9_-]{43}$`)
	seen := map[string]bool{}
	for _, pt := range []PrincipalType{Operator, Application, Agent} {
		for range 50 {
			tok, err := NewToken(pt)
			if err != nil {
				t.Fatal(err)
			}
			s := tok.String()
			if !format.MatchString(s) || !strings.HasPrefix(s, "sp_"+kinds[pt]+"_") {
				t.Fatalf("%s: %q is not a credential", pt, s)
			}
			if seen[s] {
				t.Fatalf("duplicate credential %q", s)
			}
			seen[s] = true
			back, err := ParseToken(s)
			if err != nil || back != tok {
				t.Fatalf("ParseToken(%q) = %+v, %v; want %+v", s, back, err, tok)
			}
		}
	}
	if _, err := NewToken("robot"); !errs.Is(err, gen.ErrInternal) {
		t.Fatalf("unknown type: %v", err)
	}
}

func TestParseTokenRefusesAnythingElse(t *testing.T) {
	good, _ := NewToken(Application)
	for _, s := range []string{
		"", "Bearer " + good.String(), good.String() + "x", strings.Replace(good.String(), "sp_app_", "sp_usr_", 1),
		strings.Replace(good.String(), "sp_app_", "SP_APP_", 1), "sp_app_ABCDEFGH_" + good.Secret,
		"sp_app_abc_" + good.Secret, "sp_app_" + good.Prefix + "_short",
	} {
		if _, err := ParseToken(s); !errs.Is(err, gen.ErrAuthUnauthenticated) {
			t.Errorf("ParseToken(%q) = %v, want AUTH_UNAUTHENTICATED", s, err)
		}
	}
}

func TestBearerToken(t *testing.T) {
	tok, _ := NewToken(Agent)
	for _, h := range []string{"Bearer " + tok.String(), "bearer  " + tok.String()} {
		if got, err := BearerToken(h); err != nil || got != tok {
			t.Errorf("BearerToken(%q) = %v, %v", h, got, err)
		}
	}
	for _, h := range []string{"", tok.String(), "Basic " + tok.String(), "Bearer"} {
		if _, err := BearerToken(h); !errs.Is(err, gen.ErrAuthUnauthenticated) {
			t.Errorf("BearerToken(%q) = %v", h, err)
		}
	}
}

func TestHashAndVerify(t *testing.T) {
	tok, _ := NewToken(Application)
	hash, err := HashSecret(tok.Secret, DefaultHashParams)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(hash, tok.Secret) {
		t.Fatalf("hash %q", hash)
	}
	if !VerifySecret(tok.Secret, hash) {
		t.Fatal("the secret doesn't verify against its own hash")
	}
	other, _ := NewToken(Application)
	if VerifySecret(other.Secret, hash) {
		t.Fatal("another secret verifies")
	}
	again, _ := HashSecret(tok.Secret, DefaultHashParams)
	if again == hash {
		t.Fatal("hashes are not salted")
	}
	for _, bad := range []string{"", "hash", "$argon2i$v=19$m=64,t=1,p=1$c2FsdA$aGFzaA", "$argon2id$v=19$m=x$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=1,p=1$c2FsdA$aGFzaA", "$argon2id$v=19$m=64,t=1,p=1$!!$aGFzaA"} {
		if VerifySecret(tok.Secret, bad) {
			t.Errorf("malformed hash %q verifies", bad)
		}
	}
}

func TestVerifyCacheRemembersOnlySuccesses(t *testing.T) {
	c := newVerifyCache(2)
	hash, _ := HashSecret("right", fastHash)
	if c.verify("wrong", hash) || len(c.seen) != 0 {
		t.Fatal("a failure was cached")
	}
	if !c.verify("right", hash) || len(c.seen) != 1 {
		t.Fatal("a success was not cached")
	}
	if !c.verify("right", hash) {
		t.Fatal("a cached success doesn't verify")
	}
	h2, _ := HashSecret("b", fastHash)
	h3, _ := HashSecret("c", fastHash)
	c.verify("b", h2)
	c.verify("c", h3)
	if len(c.seen) > 2 {
		t.Fatalf("cache grew past its size: %d", len(c.seen))
	}
}

func TestRequireAndHas(t *testing.T) {
	p := Principal{Type: Application, Scopes: []gen.Scope{gen.ScopeAppsRead}}
	if err := p.Require(gen.ScopeAppsRead); err != nil {
		t.Fatal(err)
	}
	err := p.Require(gen.ScopeAppsRead, gen.ScopeAuditRead)
	if !errs.Is(err, gen.ErrAuthForbidden) {
		t.Fatalf("want AUTH_FORBIDDEN, got %v", err)
	}
	if !errs.Is(p.RequireOperator(), gen.ErrAuthForbidden) || (Principal{Type: Operator}).RequireOperator() != nil {
		t.Fatal("RequireOperator")
	}
}

func TestCheckGrant(t *testing.T) {
	op := Principal{Type: Operator, Scopes: AllScopes}
	app := Principal{Type: Application, Scopes: []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead}}
	caps := []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead, gen.ScopeHealthRead}
	cases := []struct {
		name    string
		granter Principal
		scopes  []gen.Scope
		limit   []gen.Scope
		want    gen.ErrorCode
	}{
		{"within the limit", app, []gen.Scope{gen.ScopeAppsRead}, caps, ""},
		{"empty", app, nil, caps, ""},
		{"outside the limit", op, []gen.Scope{gen.ScopeAgentsWrite}, caps, gen.ErrValidationFailed},
		{"unknown scope", op, []gen.Scope{"route:read"}, nil, gen.ErrValidationFailed},
		{"operator-only, even by an operator", op, []gen.Scope{gen.ScopeApprovalsDecide}, nil, gen.ErrValidationFailed},
		{"more than the granter holds", app, []gen.Scope{gen.ScopeHealthRead}, caps, gen.ErrAuthForbidden},
		{"no limit for operators", op, []gen.Scope{gen.ScopeMetricsRead}, nil, ""},
	}
	for _, c := range cases {
		err := CheckGrant(c.granter, "/scopes", c.scopes, c.limit)
		if c.want == "" && err != nil || c.want != "" && !errs.Is(err, c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	err := CheckGrant(op, "/scopes", []gen.Scope{"x:y", gen.ScopeApprovalsDecide}, nil)
	var e *errs.Error
	if !errors.As(err, &e) || len(e.Details["problems"].([]map[string]string)) != 2 {
		t.Fatalf("every problem must be listed: %v", err)
	}
}

func TestCapabilitiesAndAgentOwners(t *testing.T) {
	op := Principal{Type: Operator, Scopes: AllScopes}
	app := Principal{Type: Application, ApplicationID: "a", Scopes: AllScopes[:9]}
	if err := CheckCapabilities(app, []gen.Scope{gen.ScopeAppsRead}); !errs.Is(err, gen.ErrAuthForbidden) {
		t.Fatalf("applications set capabilities: %v", err)
	}
	if err := CheckCapabilities(op, []gen.Scope{gen.ScopeApprovalsDecide}); !errs.Is(err, gen.ErrValidationFailed) {
		t.Fatalf("approvals:decide as a capability: %v", err)
	}
	other, own := "b", "a"
	if got, err := AgentOwner(app, nil); err != nil || *got != "a" {
		t.Fatalf("default owner: %v %v", got, err)
	}
	if got, err := AgentOwner(app, &own); err != nil || *got != "a" {
		t.Fatalf("own owner: %v %v", got, err)
	}
	if _, err := AgentOwner(app, &other); !errs.Is(err, gen.ErrNotFound) {
		t.Fatalf("another application must be NOT_FOUND: %v", err)
	}
	if got, err := AgentOwner(op, &other); err != nil || *got != "b" {
		t.Fatalf("operator: %v %v", got, err)
	}
	if got, err := AgentOwner(op, nil); err != nil || got != nil {
		t.Fatalf("operator-owned: %v %v", got, err)
	}
	opAgent := Principal{Type: Agent}
	if _, err := AgentOwner(opAgent, &other); !errs.Is(err, gen.ErrNotFound) {
		t.Fatalf("an operator-owned agent names an application: %v", err)
	}
}

func TestPrincipalRules(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a := &Authenticator{settings: DefaultSettings}
	past, future := now.Add(-time.Second), now.Add(time.Hour)
	rps := 5
	base := func(pt string) store.CredentialLookup {
		return store.CredentialLookup{
			ID: "c", PrincipalType: pt, PrincipalID: "p", Prefix: "abcdefgh",
			Scopes:        []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead, gen.ScopeApprovalsDecide},
			ApplicationID: "app", ApplicationStatus: "active",
			ApplicationCapabilities: []gen.Scope{gen.ScopeAppsRead, gen.ScopeApprovalsDecide},
			ApplicationRateLimit:    &gen.RateLimit{Rps: &rps},
			AgentFound:              true, AgentScopes: []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead},
		}
	}
	tok := func(pt PrincipalType) Token { return Token{Type: pt, Prefix: "abcdefgh"} }

	p, ok := a.principal(tok(Application), base("application"))
	if !ok || !slices.Equal(p.Scopes, []gen.Scope{gen.ScopeAppsRead}) || p.ApplicationID != "app" {
		t.Fatalf("application: %+v %v (scopes are the credential's within the capabilities, never approvals:decide)", p, ok)
	}
	if p.Limit != (Limit{RPS: 5, Burst: 100}) {
		t.Fatalf("the application's rate limit overrides only what it sets: %+v", p.Limit)
	}
	p, ok = a.principal(tok(Agent), base("agent"))
	if !ok || !slices.Equal(p.Scopes, []gen.Scope{gen.ScopeAppsRead}) {
		t.Fatalf("agent: %+v %v", p, ok)
	}
	l := base("agent")
	l.ApplicationID = ""
	p, ok = a.principal(tok(Agent), l)
	if !ok || !slices.Equal(p.Scopes, []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead}) || p.Limit != DefaultSettings.DefaultLimit {
		t.Fatalf("operator-owned agent: %+v %v", p, ok)
	}
	p, ok = a.principal(tok(Operator), store.CredentialLookup{PrincipalType: "operator"})
	if !ok || !slices.Equal(p.Scopes, AllScopes) {
		t.Fatalf("operator: %+v %v", p, ok)
	}

	refused := map[string]func(*store.CredentialLookup){
		"revoked":               func(l *store.CredentialLookup) { l.RevokedAt = &past },
		"expired":               func(l *store.CredentialLookup) { l.ExpiresAt = &past; l.Expired = true },
		"suspended application": func(l *store.CredentialLookup) { l.ApplicationStatus = "suspended" },
		"retired application":   func(l *store.CredentialLookup) { l.ApplicationStatus = "retired" },
		"kind mismatch":         func(l *store.CredentialLookup) { l.PrincipalType = "agent" },
		"no application":        func(l *store.CredentialLookup) { l.ApplicationID = "" },
	}
	for name, change := range refused {
		l := base("application")
		change(&l)
		if _, ok := a.principal(tok(Application), l); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	l = base("application")
	l.ExpiresAt = &future
	if _, ok := a.principal(tok(Application), l); !ok {
		t.Error("a credential that expires later is refused")
	}
	l = base("agent")
	l.AgentFound = false
	if _, ok := a.principal(tok(Agent), l); ok {
		t.Error("an agent that no longer exists is accepted")
	}
}

func TestLoadSettings(t *testing.T) {
	s, err := LoadSettings(func(string) string { return "" })
	if err != nil || s != DefaultSettings {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	env := map[string]string{"CREDENTIAL_DEFAULT_TTL_DAYS": "7", "RATE_LIMIT_DEFAULT_RPS": "10", "RATE_LIMIT_DEFAULT_BURST": "20",
		"SEARCH_MAX_RESULTS": "200", "CREDENTIAL_VERIFY_CACHE_SIZE": "0"}
	s, err = LoadSettings(func(k string) string { return env[k] })
	if err != nil || s.CredentialTTL != 7*24*time.Hour || s.DefaultLimit != (Limit{10, 20}) || s.SearchMaxResults != 200 || s.VerifyCacheSize != 0 {
		t.Fatalf("overrides: %+v %v", s, err)
	}
	bad := map[string]string{"RATE_LIMIT_DEFAULT_RPS": "0", "SEARCH_MAX_RESULTS": "lots"}
	_, err = LoadSettings(func(k string) string { return bad[k] })
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != gen.ErrConfigInvalid || len(e.Details["problems"].([]map[string]string)) != 2 {
		t.Fatalf("invalid settings: %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	if s, ok := RetryAfter(errs.New(gen.ErrRateLimited, errs.WithDetail("retryAfterSeconds", 3))); !ok || s != 3 {
		t.Fatalf("got %d %v", s, ok)
	}
	if _, ok := RetryAfter(errs.New(gen.ErrInternal)); ok {
		t.Fatal("not a rate limit")
	}
}

func TestKeysOfApplicationDataStartWithTheApplication(t *testing.T) {
	p := Principal{ApplicationID: "a1", Credential: gen.WhoamiCredential{ID: "c1"}}
	if got := Key(p); got != "app:a1:ratelimit:c1" {
		t.Fatal(got)
	}
	if got := Key(Principal{Credential: gen.WhoamiCredential{ID: "c2"}}); got != "ratelimit:c2" {
		t.Fatal(got)
	}
}

func TestAgentsCantSetApprovalPolicies(t *testing.T) {
	policy := &gen.ApprovalPolicy{Require: []gen.Action{"credentials.revoke"}}
	for _, p := range []Principal{{Type: Operator}, {Type: Application, ApplicationID: "a"}} {
		if err := CheckApprovalPolicy(p, policy); err != nil {
			t.Errorf("%s: %v", p.Type, err)
		}
	}
	agent := Principal{Type: Agent, ApplicationID: "a"}
	if err := CheckApprovalPolicy(agent, policy); !errs.Is(err, gen.ErrAuthForbidden) {
		t.Errorf("an agent setting a policy: %v", err)
	}
	if err := CheckApprovalPolicy(agent, &gen.ApprovalPolicy{}); !errs.Is(err, gen.ErrAuthForbidden) {
		t.Errorf("an agent clearing a policy: %v", err)
	}
	if err := CheckApprovalPolicy(agent, nil); err != nil {
		t.Errorf("an agent leaving the policy alone: %v", err)
	}
}
