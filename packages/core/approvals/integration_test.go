package approvals_test

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/internal/testdb"
	"github.com/Bankole2000/starpath/packages/core/store"
)

var operator = authz.Principal{Type: authz.Operator, ID: authz.OperatorID, Scopes: authz.AllScopes}

// world is two applications, each with an agent whose credential can be revoked, and an
// approvals service with a revoke handler that counts its runs.
type world struct {
	ctx    context.Context
	pool   *pgxpool.Pool
	svc    *approvals.Service
	apps   [2]authz.Principal
	agents [2]authz.Principal
	creds  [2]gen.IssuedCredential
	runs   atomic.Int32
}

type revokeParams struct {
	CredentialID string `json:"credentialId"`
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx, pool := testdb.Migrated(t)
	w := &world{ctx: ctx, pool: pool, svc: approvals.New(pool, approvals.DefaultSettings, 50)}
	caps := []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAgentsWrite, gen.ScopeCredentialsWrite, gen.ScopeCredentialsRevoke}
	for i, name := range []string{"alpha", "beta"} {
		err := store.InOwner(ctx, pool, func(tx pgx.Tx) error {
			app, err := store.CreateApplication(ctx, tx, gen.ApplicationCreate{Name: name, Capabilities: caps})
			if err != nil {
				return err
			}
			ag, err := store.CreateAgent(ctx, tx, gen.AgentCreate{Name: "bot", OwnerApplicationID: &app.ID,
				Scopes:         []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAgentsWrite},
				ApprovalPolicy: &gen.ApprovalPolicy{Require: []gen.Action{"agents.update"}}})
			if err != nil {
				return err
			}
			w.apps[i] = authz.Principal{Type: authz.Application, ID: app.ID, Name: name, ApplicationID: app.ID, Scopes: caps}
			w.agents[i] = authz.Principal{Type: authz.Agent, ID: ag.ID, Name: "bot", ApplicationID: app.ID, Scopes: ag.Scopes}
			w.creds[i], err = authz.IssueCredential(ctx, tx, operator, gen.CredentialCreate{PrincipalType: "agent",
				PrincipalID: ag.ID, Scopes: []gen.Scope{gen.ScopeAgentsRead}}, authz.DefaultSettings, time.Now())
			return err
		})
		if err != nil {
			t.Fatalf("set up %s: %v", name, err)
		}
	}
	w.svc.Register(audit.CredentialsRevoke, approvals.Handler{
		Preview: func(ctx context.Context, tx pgx.Tx, _ authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var p revokeParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			c, err := store.GetCredential(ctx, tx, p.CredentialID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"credential": map[string]any{"id": c.ID, "prefix": c.Prefix}, "revoke": true}, nil
		},
		Run: func(ctx context.Context, tx pgx.Tx, _ authz.Principal, raw json.RawMessage) (map[string]any, error) {
			w.runs.Add(1)
			var p revokeParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			c, err := store.RevokeCredential(ctx, tx, p.CredentialID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": c.ID, "revokedAt": c.RevokedAt}, nil
		},
	})
	// agents.update renames the agent and then fails, to show a failed operation rolls back.
	w.svc.Register(audit.AgentsUpdate, approvals.Handler{
		Preview: func(context.Context, pgx.Tx, authz.Principal, json.RawMessage) (map[string]any, error) {
			return map[string]any{"name": "renamed"}, nil
		},
		Run: func(ctx context.Context, tx pgx.Tx, req authz.Principal, _ json.RawMessage) (map[string]any, error) {
			if _, err := tx.Exec(ctx, "UPDATE agents SET name = 'renamed' WHERE id = $1", req.ID); err != nil {
				return nil, err
			}
			return nil, errs.New(gen.ErrConflict, errs.WithMessage("An agent with this name already exists."))
		},
	})
	return w
}

// requestRevoke has application i ask to revoke its agent's credential.
func (w *world) requestRevoke(t *testing.T, i int) gen.ApprovalRequest {
	t.Helper()
	r, err := w.svc.Request(w.ctx, w.apps[i], approvals.NewRequest{
		Action: audit.CredentialsRevoke, Target: "credential:" + w.creds[i].Credential.ID,
		Params: revokeParams{CredentialID: w.creds[i].Credential.ID}, Interface: gen.AuditRecordInterfaceCli, RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	return r
}

func (w *world) revokedAt(t *testing.T, i int) *time.Time {
	t.Helper()
	var at *time.Time
	if err := w.pool.QueryRow(w.ctx, "SELECT revoked_at FROM credentials WHERE id = $1", w.creds[i].Credential.ID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func wantCode(t *testing.T, err error, code gen.ErrorCode) {
	t.Helper()
	if !errs.Is(err, code) {
		t.Fatalf("got %v, want %s", err, code)
	}
}

func TestARequestRunsNothingAndMatchesTheContract(t *testing.T) {
	w := newWorld(t)
	r := w.requestRevoke(t, 0)
	if r.Status != gen.ApprovalRequestStatusPending || r.DecidedBy != nil || r.Result != nil {
		t.Errorf("new request: %+v", r)
	}
	if r.RequestedBy.PrincipalID != w.apps[0].ID || r.RequestedBy.Name == nil || *r.RequestedBy.Name != "alpha" {
		t.Errorf("requestedBy: %+v", r.RequestedBy)
	}
	if r.ApplicationID == nil || *r.ApplicationID != w.apps[0].ID || r.Interface == nil || *r.Interface != "cli" {
		t.Errorf("application or interface: %+v", r)
	}
	if got := r.ExpiresAt.Sub(r.CreatedAt); got != 24*time.Hour {
		t.Errorf("expires %v after creation, want 24h", got)
	}
	if r.Preview["revoke"] != true {
		t.Errorf("preview: %v", r.Preview)
	}
	if w.runs.Load() != 0 || w.revokedAt(t, 0) != nil {
		t.Error("the operation ran before approval")
	}
	if err := validate(r); err != nil {
		t.Errorf("approval-request.v1.json: %v", err)
	}
}

func TestARequestForAMissingTargetIsNotStored(t *testing.T) {
	w := newWorld(t)
	_, err := w.svc.Request(w.ctx, w.apps[0], approvals.NewRequest{Action: audit.CredentialsRevoke,
		Target: "credential:x", Params: revokeParams{CredentialID: w.creds[1].Credential.ID}}) // application B's
	wantCode(t, err, gen.ErrNotFound)
	_, err = w.svc.Request(w.ctx, w.apps[0], approvals.NewRequest{Action: "datasets.delete", Target: "x"})
	wantCode(t, err, gen.ErrInternal)
	list, err := w.svc.List(w.ctx, operator, "", store.Page{})
	if err != nil || len(list.Items) != 0 {
		t.Errorf("stored %d requests, %v", len(list.Items), err)
	}
}

func TestApproveRunsOnceAndASecondDecisionIsRefused(t *testing.T) {
	w := newWorld(t)
	r := w.requestRevoke(t, 0)
	reason := "Rotating the bot's credential."
	got, err := w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{Reason: &reason})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != gen.ApprovalRequestStatusApproved || got.DecidedBy == nil || got.DecidedBy.PrincipalID != operator.ID ||
		got.DecidedAt == nil || got.Reason == nil || *got.Reason != reason || got.Result["id"] != w.creds[0].Credential.ID {
		t.Errorf("approved: %+v", got)
	}
	if err := validate(got); err != nil {
		t.Errorf("approval-request.v1.json: %v", err)
	}
	if w.revokedAt(t, 0) == nil {
		t.Error("the credential wasn't revoked")
	}

	_, err = w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)
	_, err = w.svc.Decline(w.ctx, operator, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)
	if n := w.runs.Load(); n != 1 {
		t.Errorf("the operation ran %d times, want 1", n)
	}
	after, err := w.svc.Get(w.ctx, operator, r.ID)
	if err != nil || after.Status != gen.ApprovalRequestStatusApproved {
		t.Errorf("after the refused decisions: %+v, %v", after, err)
	}
}

func TestDeclinedAndExpiredRequestsNeverRun(t *testing.T) {
	w := newWorld(t)
	declined := w.requestRevoke(t, 0)
	got, err := w.svc.Decline(w.ctx, operator, declined.ID, approvals.Decision{})
	if err != nil || got.Status != gen.ApprovalRequestStatusDeclined || got.Result != nil || got.DecidedBy == nil {
		t.Fatalf("declined: %+v, %v", got, err)
	}
	if err := validate(got); err != nil {
		t.Errorf("approval-request.v1.json: %v", err)
	}
	_, err = w.svc.Approve(w.ctx, operator, declined.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)

	expired := w.requestRevoke(t, 1)
	if _, err := w.pool.Exec(w.ctx, "UPDATE approval_requests SET created_at = now() - interval '2 days', expires_at = now() - interval '1 day' WHERE id = $1", expired.ID); err != nil {
		t.Fatal(err)
	}
	shown, err := w.svc.Get(w.ctx, w.apps[1], expired.ID)
	if err != nil || shown.Status != gen.ApprovalRequestStatusExpired || shown.DecidedBy != nil {
		t.Errorf("past its expiry: %+v, %v", shown, err)
	}
	if err := validate(shown); err != nil {
		t.Errorf("approval-request.v1.json: %v", err)
	}
	_, err = w.svc.Approve(w.ctx, operator, expired.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)

	if n, err := w.svc.ExpireDue(w.ctx); err != nil || n != 1 {
		t.Errorf("ExpireDue marked %d, %v; want 1", n, err)
	}
	if n, err := w.svc.ExpireDue(w.ctx); err != nil || n != 0 {
		t.Errorf("ExpireDue again marked %d, %v; want 0", n, err)
	}
	if w.runs.Load() != 0 || w.revokedAt(t, 0) != nil || w.revokedAt(t, 1) != nil {
		t.Error("a declined or expired request ran")
	}
}

func TestConcurrentApprovalsRunTheOperationOnce(t *testing.T) {
	w := newWorld(t)
	r := w.requestRevoke(t, 0)
	const n = 8
	var wg sync.WaitGroup
	var approved, refused atomic.Int32
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{})
			switch {
			case err == nil:
				approved.Add(1)
			case errs.Is(err, gen.ErrApprovalAlreadyDecided):
				refused.Add(1)
			default:
				t.Errorf("approve: %v", err)
			}
		}()
	}
	wg.Wait()
	if approved.Load() != 1 || refused.Load() != n-1 || w.runs.Load() != 1 {
		t.Errorf("%d approved, %d refused, %d runs; want 1, %d, 1", approved.Load(), refused.Load(), w.runs.Load(), n-1)
	}
}

func TestAFailedOperationRollsBackAndIsRecorded(t *testing.T) {
	w := newWorld(t)
	r, err := w.svc.Request(w.ctx, w.agents[0], approvals.NewRequest{Action: audit.AgentsUpdate, Target: "agent:" + w.agents[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := got.Result["error"].(map[string]any)
	if got.Status != gen.ApprovalRequestStatusFailed || body["code"] != string(gen.ErrConflict) || got.DecidedBy == nil {
		t.Errorf("failed: %+v", got)
	}
	if err := validate(got); err != nil {
		t.Errorf("approval-request.v1.json: %v", err)
	}
	var name string
	if err := w.pool.QueryRow(w.ctx, "SELECT name FROM agents WHERE id = $1", w.agents[0].ID).Scan(&name); err != nil || name != "bot" {
		t.Errorf("the failed operation's change stayed: name %q, %v", name, err)
	}
	_, err = w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)
}

func TestAnApplicationSeesOnlyItsOwnApprovalRequests(t *testing.T) {
	w := newWorld(t)
	mine := w.requestRevoke(t, 0)
	theirs := w.requestRevoke(t, 1)
	byAgent, err := w.svc.Request(w.ctx, w.agents[0], approvals.NewRequest{Action: audit.AgentsUpdate, Target: "agent:" + w.agents[0].ID})
	if err != nil {
		t.Fatal(err)
	}

	ids := func(p authz.Principal) []string {
		t.Helper()
		l, err := w.svc.List(w.ctx, p, "", store.Page{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range l.Items {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(w.apps[0]); len(got) != 1 || got[0] != mine.ID {
		t.Errorf("application A lists %v, want only %s", got, mine.ID)
	}
	if got := ids(w.agents[0]); len(got) != 1 || got[0] != byAgent.ID {
		t.Errorf("agent A lists %v, want only %s", got, byAgent.ID)
	}
	if got := ids(operator); len(got) != 3 {
		t.Errorf("the operator lists %v, want all 3", got)
	}
	for _, p := range []authz.Principal{w.apps[0], w.agents[1]} {
		_, err := w.svc.Get(w.ctx, p, theirs.ID)
		wantCode(t, err, gen.ErrNotFound)
	}
	if _, err := w.svc.Get(w.ctx, w.apps[1], theirs.ID); err != nil {
		t.Errorf("application B can't read its own request: %v", err)
	}
}

func TestOnlyOperatorsDecideAndRefusalsAreAudited(t *testing.T) {
	w := newWorld(t)
	r := w.requestRevoke(t, 0)
	// Even holding the scope, an application can't decide (approvals:decide is operator-only).
	withScope := w.apps[0]
	withScope.Scopes = append(withScope.Scopes, gen.ScopeApprovalsDecide)
	_, err := w.svc.Approve(w.ctx, withScope, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrAuthForbidden)
	noScope := authz.Principal{Type: authz.Operator, ID: authz.OperatorID, Scopes: []gen.Scope{gen.ScopeHealthRead}}
	_, err = w.svc.Decline(w.ctx, noScope, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrAuthForbidden)
	_, err = w.svc.Approve(w.ctx, operator, "apr_0000000000000000", approvals.Decision{})
	wantCode(t, err, gen.ErrNotFound)
	empty := ""
	_, err = w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{Reason: &empty})
	wantCode(t, err, gen.ErrValidationFailed)
	if w.runs.Load() != 0 {
		t.Error("a refused decision ran the operation")
	}
	if _, err := w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{RequestID: "req-2"}); err != nil {
		t.Fatal(err)
	}
	_, err = w.svc.Approve(w.ctx, operator, r.ID, approvals.Decision{})
	wantCode(t, err, gen.ErrApprovalAlreadyDecided)

	type row struct{ actor, action, result, app, errCode string }
	var got []row
	err = store.InOwner(w.ctx, w.pool, func(tx pgx.Tx) error {
		l, err := audit.Search(w.ctx, tx, audit.Filter{}, store.Page{Limit: 50}, 50)
		for i := len(l.Items) - 1; i >= 0; i-- { // oldest first
			rec := l.Items[i]
			app := ""
			if rec.ApplicationID != nil {
				app = *rec.ApplicationID
			}
			code, _ := rec.Details["error"].(string)
			got = append(got, row{string(rec.PrincipalType), rec.Action, string(rec.Result), app, code})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	a := w.apps[0].ID
	want := []row{
		{"application", audit.ApprovalsRequest, "pending", a, ""},
		{"application", audit.ApprovalsApprove, "denied", a, "AUTH_FORBIDDEN"},
		{"operator", audit.ApprovalsDecline, "denied", "", "AUTH_FORBIDDEN"},
		{"operator", audit.ApprovalsApprove, "denied", "", "NOT_FOUND"},
		{"operator", audit.ApprovalsApprove, "failed", "", "VALIDATION_FAILED"},
		{"operator", audit.ApprovalsApprove, "ok", a, ""},
		{"operator", audit.ApprovalsApprove, "failed", a, "APPROVAL_ALREADY_DECIDED"},
	}
	if len(got) != len(want) {
		t.Fatalf("audit records:\n got %v\nwant %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

func TestIsSensitiveReadsTheAgentsPolicy(t *testing.T) {
	w := newWorld(t)
	err := authz.InScope(w.ctx, w.pool, w.agents[0], func(tx pgx.Tx) error {
		for action, want := range map[string]bool{"agents.update": true, "agents.create": false} {
			got, err := w.svc.IsSensitive(w.ctx, tx, w.agents[0], action, w.agents[0].ID)
			if err != nil {
				return err
			}
			if got != want {
				t.Errorf("%s: got %v, want %v", action, got, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListFiltersByStatusAndPages(t *testing.T) {
	w := newWorld(t)
	var made []gen.ApprovalRequest
	for range 3 {
		made = append(made, w.requestRevoke(t, 0))
	}
	if _, err := w.svc.Decline(w.ctx, operator, made[1].ID, approvals.Decision{}); err != nil {
		t.Fatal(err)
	}
	l, err := w.svc.List(w.ctx, w.apps[0], "declined", store.Page{})
	if err != nil || len(l.Items) != 1 || l.Items[0].ID != made[1].ID {
		t.Errorf("declined: %+v, %v", l, err)
	}
	_, err = w.svc.List(w.ctx, w.apps[0], "maybe", store.Page{})
	wantCode(t, err, gen.ErrValidationFailed)
	_, err = w.svc.List(w.ctx, w.apps[0], "", store.Page{Cursor: "not-a-cursor"})
	wantCode(t, err, gen.ErrValidationFailed)

	var seen []string
	page := store.Page{Limit: 2}
	for {
		l, err := w.svc.List(w.ctx, w.apps[0], "", page)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range l.Items {
			seen = append(seen, r.ID)
		}
		if err := validateAs(contracts.SchemaApprovalRequestList, l); err != nil {
			t.Errorf("approval-request-list.v1.json: %v", err)
		}
		if l.NextCursor == nil {
			break
		}
		page.Cursor = *l.NextCursor
	}
	if len(seen) != 3 || seen[0] != made[2].ID || seen[2] != made[0].ID {
		t.Errorf("pages: %v, want newest first %s, %s, %s", seen, made[2].ID, made[1].ID, made[0].ID)
	}
}

func validate(r gen.ApprovalRequest) error { return validateAs(contracts.SchemaApprovalRequest, r) }

func validateAs(schema string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return contracts.ValidateJSON(schema, b)
}
