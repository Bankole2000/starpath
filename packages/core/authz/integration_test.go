package authz_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/internal/testdb"
	"github.com/Bankole2000/starpath/packages/core/store"
)

var operator = authz.Principal{Type: authz.Operator, ID: authz.OperatorID, Scopes: authz.AllScopes}

// world is two applications, each with an agent and credentials, set up as the operator.
type world struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	auth     *authz.Authenticator
	apps     [2]gen.Application
	agents   [2]gen.Agent
	appCreds [2]gen.IssuedCredential
	agtCreds [2]gen.IssuedCredential
}

var appCaps = []gen.Scope{gen.ScopeAppsRead, gen.ScopeAgentsRead, gen.ScopeAgentsWrite, gen.ScopeCredentialsWrite,
	gen.ScopeCredentialsRevoke, gen.ScopeAuditRead}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx, pool := testdb.Migrated(t)
	w := &world{ctx: ctx, pool: pool, auth: authz.NewAuthenticator(pool, authz.DefaultSettings)}
	for i, name := range []string{"alpha", "beta"} {
		err := authz.Audited(ctx, pool, operator, authz.Action{Name: audit.ApplicationsCreate}, func(tx pgx.Tx) (string, error) {
			if err := authz.CheckCapabilities(operator, appCaps); err != nil {
				return "", err
			}
			a, err := store.CreateApplication(ctx, tx, gen.ApplicationCreate{Name: name, Capabilities: appCaps})
			w.apps[i] = a
			return a.ID, err
		})
		if err != nil {
			t.Fatalf("create application %s: %v", name, err)
		}
		owner := w.apps[i].ID
		err = authz.InScope(ctx, pool, operator, func(tx pgx.Tx) error {
			ag, err := store.CreateAgent(ctx, tx, gen.AgentCreate{Name: "bot", OwnerApplicationID: &owner,
				Scopes: []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead}})
			w.agents[i] = ag
			return err
		})
		if err != nil {
			t.Fatalf("create agent: %v", err)
		}
		w.appCreds[i] = w.issue(t, operator, gen.CredentialCreate{PrincipalType: "application", PrincipalID: owner, Scopes: appCaps})
		w.agtCreds[i] = w.issue(t, operator, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[i].ID,
			Scopes: []gen.Scope{gen.ScopeAppsRead, gen.ScopeAuditRead}})
	}
	return w
}

func (w *world) issue(t *testing.T, issuer authz.Principal, in gen.CredentialCreate) gen.IssuedCredential {
	t.Helper()
	var out gen.IssuedCredential
	err := authz.InScope(w.ctx, w.pool, issuer, func(tx pgx.Tx) error {
		var err error
		out, err = authz.IssueCredential(w.ctx, tx, issuer, in, authz.DefaultSettings, time.Now())
		return err
	})
	if err != nil {
		t.Fatalf("issue credential: %v", err)
	}
	return out
}

func (w *world) login(t *testing.T, c gen.IssuedCredential) authz.Principal {
	t.Helper()
	p, err := w.auth.Authenticate(w.ctx, c.Secret)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return p
}

func TestEachApplicationSeesOnlyItsOwnIdentityData(t *testing.T) {
	w := newWorld(t)
	// Each application writes one audited action of its own.
	for i := range 2 {
		p := w.login(t, w.appCreds[i])
		err := authz.Audited(w.ctx, w.pool, p, authz.Action{Name: audit.CredentialsCreate}, func(tx pgx.Tx) (string, error) {
			c, err := authz.IssueCredential(w.ctx, tx, p, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[i].ID,
				Scopes: []gen.Scope{gen.ScopeAppsRead}}, authz.DefaultSettings, time.Now())
			return c.Credential.ID, err
		})
		if err != nil {
			t.Fatalf("application %d issues for its agent: %v", i, err)
		}
	}
	for i, creds := range [][2]gen.IssuedCredential{w.appCreds, w.agtCreds} {
		for me := range 2 {
			other := 1 - me
			p := w.login(t, creds[me])
			err := authz.InScope(w.ctx, w.pool, p, func(tx pgx.Tx) error {
				apps, err := store.ListApplications(w.ctx, tx, store.Page{}, 50)
				if err != nil || len(apps.Items) != 1 || apps.Items[0].ID != w.apps[me].ID {
					t.Errorf("caller %d/%d: applications %+v %v", i, me, apps.Items, err)
				}
				if _, err := store.GetApplication(w.ctx, tx, w.apps[other].ID); !errs.Is(err, gen.ErrNotFound) {
					t.Errorf("caller %d/%d: another application: %v", i, me, err)
				}
				agents, err := store.ListAgents(w.ctx, tx, store.AgentFilter{}, store.Page{}, 50)
				if err != nil || len(agents.Items) != 1 || agents.Items[0].ID != w.agents[me].ID {
					t.Errorf("caller %d/%d: agents %+v %v", i, me, agents.Items, err)
				}
				if _, err := store.GetAgent(w.ctx, tx, w.agents[other].ID); !errs.Is(err, gen.ErrNotFound) {
					t.Errorf("caller %d/%d: another agent: %v", i, me, err)
				}
				creds, err := store.ListCredentials(w.ctx, tx, store.CredentialFilter{}, store.Page{}, 50)
				if err != nil || len(creds.Items) != 3 {
					t.Errorf("caller %d/%d: want its 3 credentials, got %d %v", i, me, len(creds.Items), err)
				}
				for _, c := range creds.Items {
					if c.PrincipalID != w.apps[me].ID && c.PrincipalID != w.agents[me].ID {
						t.Errorf("caller %d/%d sees credential of %s", i, me, c.PrincipalID)
					}
				}
				if _, err := store.GetCredential(w.ctx, tx, w.appCreds[other].Credential.ID); !errs.Is(err, gen.ErrNotFound) {
					t.Errorf("caller %d/%d: another credential: %v", i, me, err)
				}
				records, err := audit.Search(w.ctx, tx, audit.Filter{}, store.Page{}, 50)
				if err != nil || len(records.Items) != 1 || *records.Items[0].ApplicationID != w.apps[me].ID {
					t.Errorf("caller %d/%d: audit records %+v %v", i, me, records.Items, err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// The operator sees everything.
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		apps, _ := store.ListApplications(w.ctx, tx, store.Page{}, 50)
		records, _ := audit.Search(w.ctx, tx, audit.Filter{}, store.Page{}, 50)
		if len(apps.Items) != 2 || len(records.Items) != 4 {
			t.Errorf("operator: %d applications, %d records", len(apps.Items), len(records.Items))
		}
		return nil
	})
}

func TestAnApplicationCannotReachAnotherApplicationsPrincipals(t *testing.T) {
	w := newWorld(t)
	p := w.login(t, w.appCreds[0])
	err := authz.InScope(w.ctx, w.pool, p, func(tx pgx.Tx) error {
		_, err := authz.IssueCredential(w.ctx, tx, p, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[1].ID,
			Scopes: []gen.Scope{gen.ScopeAppsRead}}, authz.DefaultSettings, time.Now())
		return err
	})
	if !errs.Is(err, gen.ErrNotFound) {
		t.Fatalf("issuing for another application's agent: want NOT_FOUND, got %v", err)
	}
	other := w.apps[1].ID
	err = authz.InScope(w.ctx, w.pool, p, func(tx pgx.Tx) error {
		_, err := store.CreateAgent(w.ctx, tx, gen.AgentCreate{Name: "intruder", OwnerApplicationID: &other})
		return err
	})
	if !errs.Is(err, gen.ErrNotFound) {
		t.Fatalf("creating an agent for another application: want NOT_FOUND, got %v", err)
	}
	err = authz.InScope(w.ctx, w.pool, p, func(tx pgx.Tx) error {
		_, err := store.RevokeCredential(w.ctx, tx, w.appCreds[1].Credential.ID)
		return err
	})
	if !errs.Is(err, gen.ErrNotFound) {
		t.Fatalf("revoking another application's credential: want NOT_FOUND, got %v", err)
	}
	// The other application's credential still works.
	w.login(t, w.appCreds[1])
}

func TestTheApplicationRoleCannotRewriteCredentialsOrMoveAgents(t *testing.T) {
	w := newWorld(t)
	for _, stmt := range []string{
		"UPDATE credentials SET scopes = '{approvals:decide}'",
		"UPDATE credentials SET expires_at = NULL",
		"UPDATE credentials SET secret_hash = 'x'",
		"UPDATE agents SET owner_application_id = NULL",
		"UPDATE applications SET capabilities = '{apps:write}'",
	} {
		err := store.InApplication(w.ctx, w.pool, w.apps[0].ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(w.ctx, stmt)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: want permission denied, got %v", stmt, err)
		}
	}
	err := store.InApplication(w.ctx, w.pool, w.apps[0].ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, "UPDATE agents SET scopes = '{apps:read}'")
		return err
	})
	if err != nil {
		t.Fatalf("an application changes its agents' scopes: %v", err)
	}
}

func TestRevokedExpiredAndNarrowedCredentials(t *testing.T) {
	w := newWorld(t)
	p := w.login(t, w.appCreds[0])
	if !slices.Equal(p.Scopes, appCaps) || p.Type != authz.Application || p.ApplicationID != w.apps[0].ID || p.Name != "alpha" {
		t.Fatalf("principal %+v", p)
	}
	who := p.Whoami()
	if err := validateAs(contracts.SchemaWhoami, who); err != nil {
		t.Fatal(err)
	}

	// Narrowing the application's capabilities applies from the next request.
	narrow := []gen.Scope{gen.ScopeAppsRead}
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		_, err := store.UpdateApplication(w.ctx, tx, w.apps[0].ID, gen.ApplicationUpdate{Capabilities: narrow})
		return err
	})
	if p = w.login(t, w.appCreds[0]); !slices.Equal(p.Scopes, narrow) {
		t.Fatalf("after narrowing: %v", p.Scopes)
	}
	if p = w.login(t, w.agtCreds[0]); !slices.Equal(p.Scopes, narrow) {
		t.Fatalf("the agent's scopes are narrowed with its application's: %v", p.Scopes)
	}

	// Revocation applies from the next request, even though verification is cached.
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		_, err := store.RevokeCredential(w.ctx, tx, w.appCreds[0].Credential.ID)
		return err
	})
	if _, err := w.auth.Authenticate(w.ctx, w.appCreds[0].Secret); !errs.Is(err, gen.ErrAuthUnauthenticated) {
		t.Fatalf("revoked: %v", err)
	}

	// An expired credential is refused.
	short := w.issue(t, operator, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[1].ID,
		Scopes: []gen.Scope{gen.ScopeAppsRead}, ExpiresAt: ptr(time.Now().Add(time.Hour))})
	w.login(t, short)
	if _, err := w.pool.Exec(w.ctx, "UPDATE credentials SET expires_at = now() - interval '1 second' WHERE id = $1", short.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.auth.Authenticate(w.ctx, short.Secret); !errs.Is(err, gen.ErrAuthUnauthenticated) {
		t.Fatalf("expired: %v", err)
	}

	// A suspended application's credentials and its agents' are refused.
	st := gen.ApplicationUpdateStatusSuspended
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		_, err := store.UpdateApplication(w.ctx, tx, w.apps[1].ID, gen.ApplicationUpdate{Status: &st})
		return err
	})
	for _, c := range []gen.IssuedCredential{w.appCreds[1], w.agtCreds[1]} {
		if _, err := w.auth.Authenticate(w.ctx, c.Secret); !errs.Is(err, gen.ErrAuthUnauthenticated) {
			t.Fatalf("suspended application: %v", err)
		}
	}

	// A wrong secret with a real prefix, and an unknown prefix, are refused alike.
	tok, _ := authz.ParseToken(w.agtCreds[0].Secret)
	forged, _ := authz.NewToken(authz.Agent)
	forged.Prefix = tok.Prefix
	unknown, _ := authz.NewToken(authz.Agent)
	for _, s := range []string{forged.String(), unknown.String(), "nonsense"} {
		if _, err := w.auth.Authenticate(w.ctx, s); !errs.Is(err, gen.ErrAuthUnauthenticated) {
			t.Fatalf("%q: %v", s, err)
		}
	}
}

func TestCredentialsAreHashedAndShownOnce(t *testing.T) {
	w := newWorld(t)
	c := w.appCreds[0]
	tok, err := authz.ParseToken(c.Secret)
	if err != nil || tok.Prefix != c.Credential.Prefix || tok.Type != authz.Application {
		t.Fatalf("issued %+v: %v", c, err)
	}
	if c.Credential.ExpiresAt == nil || c.Credential.ExpiresAt.Sub(time.Now()) < 89*24*time.Hour {
		t.Fatalf("default expiry: %v", c.Credential.ExpiresAt)
	}
	var hash string
	if err := w.pool.QueryRow(w.ctx, "SELECT secret_hash FROM credentials WHERE id = $1", c.Credential.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !authz.VerifySecret(tok.Secret, hash) || hash == tok.Secret || len(hash) < 50 {
		t.Fatalf("stored hash %q", hash)
	}
	if err := validateAs(contracts.SchemaIssuedCredential, c); err != nil {
		t.Fatal(err)
	}
}

func TestIssueRules(t *testing.T) {
	w := newWorld(t)
	app := w.login(t, w.appCreds[0])
	agentOnly := w.login(t, w.agtCreds[0])
	cases := []struct {
		name   string
		issuer authz.Principal
		in     gen.CredentialCreate
		want   gen.ErrorCode
	}{
		{"without credentials:write", agentOnly, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[0].ID, Scopes: nil}, gen.ErrAuthForbidden},
		{"beyond the agent's scopes", app, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: w.agents[0].ID, Scopes: []gen.Scope{gen.ScopeAgentsWrite}}, gen.ErrValidationFailed},
		{"beyond the capabilities", operator, gen.CredentialCreate{PrincipalType: "application", PrincipalID: w.apps[0].ID, Scopes: []gen.Scope{gen.ScopeMetricsRead}}, gen.ErrValidationFailed},
		{"approvals:decide", operator, gen.CredentialCreate{PrincipalType: "application", PrincipalID: w.apps[0].ID, Scopes: []gen.Scope{gen.ScopeApprovalsDecide}}, gen.ErrValidationFailed},
		{"operator credentials", operator, gen.CredentialCreate{PrincipalType: "operator", PrincipalID: authz.OperatorID}, gen.ErrValidationFailed},
		{"expiry in the past", operator, gen.CredentialCreate{PrincipalType: "application", PrincipalID: w.apps[0].ID, ExpiresAt: ptr(time.Now().Add(-time.Hour))}, gen.ErrValidationFailed},
		{"unknown principal", operator, gen.CredentialCreate{PrincipalType: "agent", PrincipalID: store.NewID()}, gen.ErrNotFound},
	}
	for _, c := range cases {
		err := authz.InScope(w.ctx, w.pool, c.issuer, func(tx pgx.Tx) error {
			_, err := authz.IssueCredential(w.ctx, tx, c.issuer, c.in, authz.DefaultSettings, time.Now())
			return err
		})
		if !errs.Is(err, c.want) {
			t.Errorf("%s: want %s, got %v", c.name, c.want, err)
		}
	}
}

func TestAnAuditRecordAndItsActionCommitOrRollBackTogether(t *testing.T) {
	w := newWorld(t)
	count := func(sql string, args ...any) int {
		var n int
		if err := w.pool.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	p := w.login(t, w.appCreds[0])
	base := count("SELECT count(*) FROM audit_records")

	// Success: the agent and its record both commit.
	err := authz.Audited(w.ctx, w.pool, p, authz.Action{Name: audit.AgentsCreate, Interface: audit.Interface("cli"), RequestID: "req_1"},
		func(tx pgx.Tx) (string, error) {
			owner, err := authz.AgentOwner(p, nil)
			if err != nil {
				return "", err
			}
			if err := authz.CheckAgentScopes(w.ctx, tx, p, owner, []gen.Scope{gen.ScopeAppsRead}); err != nil {
				return "", err
			}
			a, err := store.CreateAgent(w.ctx, tx, gen.AgentCreate{Name: "helper", OwnerApplicationID: owner, Scopes: []gen.Scope{gen.ScopeAppsRead}})
			return a.ID, err
		})
	if err != nil {
		t.Fatal(err)
	}
	if count("SELECT count(*) FROM agents WHERE name = 'helper'") != 1 ||
		count("SELECT count(*) FROM audit_records WHERE action = 'agents.create' AND result = 'ok' AND interface = 'cli' AND request_id = 'req_1' AND target IS NOT NULL") != 1 {
		t.Fatal("the action and its record were not both written")
	}

	// Refused: nothing the action wrote stays, and the refusal is recorded.
	err = authz.Audited(w.ctx, w.pool, p, authz.Action{Name: audit.AgentsCreate, Target: "greedy"}, func(tx pgx.Tx) (string, error) {
		if _, err := store.CreateAgent(w.ctx, tx, gen.AgentCreate{Name: "greedy", OwnerApplicationID: &w.apps[0].ID}); err != nil {
			return "", err
		}
		return "", authz.CheckAgentScopes(w.ctx, tx, p, &w.apps[0].ID, []gen.Scope{gen.ScopeMetricsRead})
	})
	if !errs.Is(err, gen.ErrValidationFailed) {
		t.Fatalf("want VALIDATION_FAILED, got %v", err)
	}
	if count("SELECT count(*) FROM agents WHERE name = 'greedy'") != 0 ||
		count("SELECT count(*) FROM audit_records WHERE action = 'agents.create' AND result = 'failed' AND target = 'greedy' AND details->>'error' = 'VALIDATION_FAILED'") != 1 {
		t.Fatal("a refused action left its writes, or wasn't recorded")
	}
	err = authz.Audited(w.ctx, w.pool, p, authz.Action{Name: audit.CredentialsRevoke}, func(tx pgx.Tx) (string, error) {
		_, err := store.RevokeCredential(w.ctx, tx, w.appCreds[1].Credential.ID)
		return "", err
	})
	if !errs.Is(err, gen.ErrNotFound) || count("SELECT count(*) FROM audit_records WHERE action = 'credentials.revoke' AND result = 'denied' AND application_id = $1", w.apps[0].ID) != 1 {
		t.Fatalf("a denied action must be recorded as denied: %v", err)
	}

	// The record fails: the action rolls back with it.
	bad := operator
	bad.Type = "nobody" // audit_records accepts only real principal types
	err = authz.Audited(w.ctx, w.pool, bad, authz.Action{Name: audit.ApplicationsCreate}, func(tx pgx.Tx) (string, error) {
		a, err := store.CreateApplication(w.ctx, tx, gen.ApplicationCreate{Name: "ghost"})
		return a.ID, err
	})
	if err == nil || count("SELECT count(*) FROM applications WHERE name = 'ghost'") != 0 {
		t.Fatalf("an action whose record failed was kept: %v", err)
	}
	if got := count("SELECT count(*) FROM audit_records"); got != base+3 {
		t.Fatalf("want %d records, got %d", base+3, got)
	}
}

func TestAuditSearchFiltersAndPages(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		err := authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
			action := audit.AgentsUpdate
			if i%2 == 0 {
				action = audit.CredentialsRevoke
			}
			return audit.Write(w.ctx, tx, audit.Record{PrincipalType: "operator", PrincipalID: authz.OperatorID, Action: action, Result: "ok"})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		page1, err := audit.Search(w.ctx, tx, audit.Filter{Actor: authz.OperatorID, Action: audit.CredentialsRevoke}, store.Page{Limit: 2}, 50)
		if err != nil || len(page1.Items) != 2 || page1.NextCursor == nil || page1.Items[0].ID < page1.Items[1].ID {
			t.Fatalf("page 1: %+v %v", page1, err)
		}
		page2, err := audit.Search(w.ctx, tx, audit.Filter{Actor: authz.OperatorID, Action: audit.CredentialsRevoke}, store.Page{Limit: 2, Cursor: *page1.NextCursor}, 50)
		if err != nil || len(page2.Items) != 1 || page2.NextCursor != nil {
			t.Fatalf("page 2: %+v %v", page2, err)
		}
		future := time.Now().Add(time.Hour)
		none, _ := audit.Search(w.ctx, tx, audit.Filter{Since: &future}, store.Page{}, 50)
		if len(none.Items) != 0 {
			t.Fatalf("since: %+v", none)
		}
		capped, _ := audit.Search(w.ctx, tx, audit.Filter{}, store.Page{Limit: 500}, 3)
		if len(capped.Items) != 3 {
			t.Fatalf("SEARCH_MAX_RESULTS caps the page: %d", len(capped.Items))
		}
		if _, err := audit.Search(w.ctx, tx, audit.Filter{}, store.Page{Cursor: "!!"}, 50); !errs.Is(err, gen.ErrValidationFailed) {
			t.Fatalf("bad cursor: %v", err)
		}
		if err := validateAs(contracts.SchemaAuditRecordList, page1); err != nil {
			t.Fatal(err)
		}
		return nil
	})
}

func TestListsPageInCreationOrder(t *testing.T) {
	w := newWorld(t)
	_ = authz.InScope(w.ctx, w.pool, operator, func(tx pgx.Tx) error {
		first, err := store.ListApplications(w.ctx, tx, store.Page{Limit: 1}, 50)
		if err != nil || len(first.Items) != 1 || first.Items[0].Name != "alpha" || first.NextCursor == nil {
			t.Fatalf("first page: %+v %v", first, err)
		}
		second, err := store.ListApplications(w.ctx, tx, store.Page{Limit: 1, Cursor: *first.NextCursor}, 50)
		if err != nil || len(second.Items) != 1 || second.Items[0].Name != "beta" || second.NextCursor != nil {
			t.Fatalf("second page: %+v %v", second, err)
		}
		if _, err := store.ListApplications(w.ctx, tx, store.Page{Cursor: "bm90LWEtdXVpZA"}, 50); !errs.Is(err, gen.ErrValidationFailed) {
			t.Fatalf("a cursor that isn't one: %v", err)
		}
		if _, err := store.CreateApplication(w.ctx, tx, gen.ApplicationCreate{Name: "alpha"}); !errs.Is(err, gen.ErrConflict) {
			t.Fatalf("a taken name: %v", err)
		}
		return nil
	})
}

func TestEnsureOperator(t *testing.T) {
	ctx, pool := testdb.Migrated(t)
	auth := authz.NewAuthenticator(pool, authz.DefaultSettings)
	first, _ := authz.NewToken(authz.Operator)
	for range 2 { // idempotent
		if err := authz.EnsureOperator(ctx, pool, first.String()); err != nil {
			t.Fatal(err)
		}
	}
	p, err := auth.Authenticate(ctx, first.String())
	if err != nil || p.Type != authz.Operator || !slices.Equal(p.Scopes, authz.AllScopes) || p.Credential.ExpiresAt != nil {
		t.Fatalf("operator: %+v %v", p, err)
	}
	second, _ := authz.NewToken(authz.Operator)
	if err := authz.EnsureOperator(ctx, pool, second.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(ctx, first.String()); !errs.Is(err, gen.ErrAuthUnauthenticated) {
		t.Fatalf("the replaced operator credential still works: %v", err)
	}
	if _, err := auth.Authenticate(ctx, second.String()); err != nil {
		t.Fatal(err)
	}
	// Changing the file back works too: the old revoked row moves aside.
	if err := authz.EnsureOperator(ctx, pool, first.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(ctx, first.String()); err != nil {
		t.Fatalf("restored operator credential: %v", err)
	}
	var active int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM credentials WHERE principal_type = 'operator' AND revoked_at IS NULL").Scan(&active)
	if active != 1 {
		t.Fatalf("want one active operator credential, got %d", active)
	}
	app, _ := authz.NewToken(authz.Application)
	if err := authz.EnsureOperator(ctx, pool, app.String()); !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("an application credential as operator_token: %v", err)
	}
}

func TestRateLimitRefusesBeyondTheBucket(t *testing.T) {
	rdb := testdb.Redis(t)
	ctx := context.Background()
	lim := &authz.Limiter{Redis: rdb}
	p := authz.Principal{ApplicationID: store.NewID(), Credential: gen.WhoamiCredential{ID: store.NewID()}, Limit: authz.Limit{RPS: 1, Burst: 3}}
	t.Cleanup(func() { rdb.Del(context.Background(), authz.Key(p)) })
	for i := range 3 {
		if err := lim.Allow(ctx, p); err != nil {
			t.Fatalf("request %d within the burst: %v", i+1, err)
		}
	}
	err := lim.Allow(ctx, p)
	secs, ok := authz.RetryAfter(err)
	if !errs.Is(err, gen.ErrRateLimited) || !ok || secs < 1 || secs > 1 {
		t.Fatalf("beyond the burst: %v (retry after %d)", err, secs)
	}
	// Another credential has its own bucket.
	q := p
	q.Credential.ID = store.NewID()
	t.Cleanup(func() { rdb.Del(context.Background(), authz.Key(q)) })
	if err := lim.Allow(ctx, q); err != nil {
		t.Fatalf("another credential: %v", err)
	}
	// The bucket refills.
	time.Sleep(1100 * time.Millisecond)
	if err := lim.Allow(ctx, p); err != nil {
		t.Fatalf("after refilling: %v", err)
	}
	ttl := rdb.PTTL(ctx, authz.Key(p)).Val()
	if ttl <= 0 || ttl > 5*time.Second {
		t.Fatalf("the bucket key must expire: %v", ttl)
	}
}

func TestRateLimitWithoutRedisIsDependencyUnavailable(t *testing.T) {
	rdb := testdb.Redis(t)
	_ = rdb.Close()
	err := (&authz.Limiter{Redis: rdb}).Allow(context.Background(), authz.Principal{Credential: gen.WhoamiCredential{ID: "c"}})
	if !errs.Is(err, gen.ErrDependencyUnavailable) {
		t.Fatalf("want DEPENDENCY_UNAVAILABLE, got %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

// validateAs checks v, as JSON, against a contract schema.
func validateAs(schema string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return contracts.ValidateJSON(schema, b)
}
