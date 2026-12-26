package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/audit"
)

// agentWithCredential registers an agent of the application whose credential is appCred,
// and issues the agent a credential.
func (id *identity) agentWithCredential(appCred, name string, scopes ...gen.Scope) (gen.Agent, gen.IssuedCredential) {
	id.t.Helper()
	resp, body := id.call("POST", "/v1/agents", "/v1/agents", appCred, gen.AgentCreate{Name: name, Scopes: scopes})
	id.want("register "+name, resp, body, http.StatusCreated)
	ag := decodeAs[gen.Agent](id.t, body)
	resp, body = id.call("POST", "/v1/credentials", "/v1/credentials", appCred,
		gen.CredentialCreate{PrincipalType: "agent", PrincipalID: ag.ID, Scopes: scopes})
	id.want("issue for "+name, resp, body, http.StatusCreated)
	return ag, decodeAs[gen.IssuedCredential](id.t, body)
}

func (id *identity) revokedAt(credentialID string) *time.Time {
	id.t.Helper()
	var at *time.Time
	if err := id.pool.QueryRow(id.ctx, "SELECT revoked_at FROM credentials WHERE id = $1", credentialID).Scan(&at); err != nil {
		id.t.Fatal(err)
	}
	return at
}

// pending checks a 202 answer: the pending request, its Location, and what it is for.
func (id *identity) pending(what string, resp reply, body []byte, action, target string) gen.ApprovalRequest {
	id.t.Helper()
	id.want(what, resp, body, http.StatusAccepted)
	req := decodeAs[gen.ApprovalRequest](id.t, body)
	if req.Status != gen.ApprovalRequestStatusPending || req.Action != action || req.Target != target {
		id.t.Errorf("%s: %s %s %s, want pending %s %s", what, req.Status, req.Action, req.Target, action, target)
	}
	if resp.Header.Get("Location") != "/v1/approvals/"+req.ID {
		id.t.Errorf("%s: Location %q", what, resp.Header.Get("Location"))
	}
	return req
}

// TC-027 through REST: revoking another principal's credential returns a pending request
// with a preview and changes nothing; the approved one runs exactly once (a second approval
// is APPROVAL_ALREADY_DECIDED); the declined one never runs; everything is audited.
func TestSensitiveActionsWaitForAnOperator(t *testing.T) {
	id := newIdentity(t)
	_, cred := id.app("acme", allAppCaps...)
	_, first := id.agentWithCredential(cred.Secret, "first", gen.ScopeAgentsRead)
	_, second := id.agentWithCredential(cred.Secret, "second", gen.ScopeAgentsRead)

	// The application revokes its agents' credentials: both wait.
	resp, body := id.call("POST", "/v1/credentials/"+first.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)
	approve := id.pending("revoke the first", resp, body, audit.CredentialsRevoke, "credential:"+first.Credential.ID)
	if c, ok := approve.Preview["credential"].(map[string]any); !ok || c["id"] != first.Credential.ID {
		t.Errorf("preview %v", approve.Preview)
	}
	resp, body = id.call("POST", "/v1/credentials/"+second.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)
	decline := id.pending("revoke the second", resp, body, audit.CredentialsRevoke, "credential:"+second.Credential.ID)
	if id.revokedAt(first.Credential.ID) != nil || id.revokedAt(second.Credential.ID) != nil {
		t.Fatal("a pending request revoked a credential")
	}

	// The requester sees its own requests, and can't decide them.
	resp, body = id.call("GET", "/v1/approvals/"+approve.ID, "/v1/approvals/{id}", cred.Secret, nil)
	id.want("the requester reads its request", resp, body, http.StatusOK)
	resp, body = id.call("GET", "/v1/approvals?status=pending", "/v1/approvals", cred.Secret, nil)
	id.want("the requester lists its requests", resp, body, http.StatusOK)
	if n := len(decodeAs[gen.ApprovalRequestList](t, body).Items); n != 2 {
		t.Errorf("pending requests: %d, want 2", n)
	}
	resp, body = id.call("POST", "/v1/approvals/"+approve.ID+"/approve", "/v1/approvals/{id}/approve", cred.Secret, nil)
	id.want("the requester approves", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)

	// The operator approves one, twice, and declines the other.
	resp, body = id.call("POST", "/v1/approvals/"+approve.ID+"/approve", "/v1/approvals/{id}/approve", id.operator, nil)
	id.want("approve", resp, body, http.StatusOK)
	approved := decodeAs[gen.ApprovalRequest](t, body)
	if approved.Status != gen.ApprovalRequestStatusApproved || approved.Result == nil {
		t.Errorf("approved: %s, result %v", approved.Status, approved.Result)
	}
	revoked := id.revokedAt(first.Credential.ID)
	if revoked == nil {
		t.Fatal("the approved revocation didn't run")
	}
	resp, body = id.call("POST", "/v1/approvals/"+approve.ID+"/approve", "/v1/approvals/{id}/approve", id.operator, nil)
	id.want("approve again", resp, body, http.StatusConflict, gen.ErrApprovalAlreadyDecided)
	if again := id.revokedAt(first.Credential.ID); again == nil || !again.Equal(*revoked) {
		t.Error("the second approval ran the operation again")
	}
	resp, body = id.call("POST", "/v1/approvals/"+decline.ID+"/decline", "/v1/approvals/{id}/decline", id.operator, map[string]string{"reason": "still needed"})
	id.want("decline", resp, body, http.StatusOK)
	if d := decodeAs[gen.ApprovalRequest](t, body); d.Status != gen.ApprovalRequestStatusDeclined {
		t.Errorf("declined: %s", d.Status)
	}
	if id.revokedAt(second.Credential.ID) != nil {
		t.Error("the declined revocation ran")
	}
	resp, body = id.call("POST", "/v1/approvals/"+decline.ID+"/approve", "/v1/approvals/{id}/approve", id.operator, nil)
	id.want("approve the declined one", resp, body, http.StatusConflict, gen.ErrApprovalAlreadyDecided)
	if id.revokedAt(second.Credential.ID) != nil {
		t.Error("approving a declined request ran it")
	}

	// Audited: two requests (pending), one approval, one decline, and the refused decisions.
	count := func(action, result string) int {
		t.Helper()
		resp, body := id.call("GET", "/v1/audit?action="+action, "/v1/audit", id.operator, nil)
		id.want("audit "+action, resp, body, http.StatusOK)
		n := 0
		for _, r := range decodeAs[gen.AuditRecordList](t, body).Items {
			if string(r.Result) == result {
				n++
			}
		}
		return n
	}
	for _, c := range []struct {
		action, result string
		want           int
	}{
		{audit.ApprovalsRequest, "pending", 2},
		{audit.ApprovalsApprove, "ok", 1},
		{audit.ApprovalsApprove, "denied", 1}, // the requester's own attempt
		{audit.ApprovalsDecline, "ok", 1},
		{audit.CredentialsRevoke, "ok", 0}, // nothing was revoked on the direct path
	} {
		if got := count(c.action, c.result); got != c.want {
			t.Errorf("%s %s: %d records, want %d", c.action, c.result, got, c.want)
		}
	}

	// Operators' own actions and an application's own credential run directly.
	resp, body = id.call("POST", "/v1/credentials/"+cred.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", cred.Secret, nil)
	id.want("revoke its own", resp, body, http.StatusOK)
	resp, body = id.call("POST", "/v1/credentials/"+second.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", id.operator, nil)
	id.want("the operator revokes", resp, body, http.StatusOK)
}

// An agent's approval policy holds the actions it lists; approving runs them with the
// agent's own grant checks.
func TestAnAgentsPolicyHoldsItsActions(t *testing.T) {
	id := newIdentity(t)
	_, cred := id.app("acme", allAppCaps...)
	admin, adminCred := id.agentWithCredential(cred.Secret, "admin", gen.ScopeAgentsRead, gen.ScopeAgentsWrite)
	resp, body := id.call("PATCH", "/v1/agents/"+admin.ID, "/v1/agents/{id}", id.operator,
		gen.AgentUpdate{ApprovalPolicy: &gen.ApprovalPolicy{Require: []gen.Action{audit.AgentsCreate, audit.AgentsUpdate}}})
	id.want("the operator sets the policy", resp, body, http.StatusOK)

	resp, body = id.call("POST", "/v1/agents", "/v1/agents", adminCred.Secret, gen.AgentCreate{Name: "helper", Scopes: []gen.Scope{gen.ScopeAgentsRead}})
	req := id.pending("the agent registers one", resp, body, audit.AgentsCreate, "application:"+deref(admin.OwnerApplicationID))
	var n int
	if err := id.pool.QueryRow(id.ctx, "SELECT count(*) FROM agents WHERE name = 'helper'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("a pending request created the agent (%d, %v)", n, err)
	}
	resp, body = id.call("POST", "/v1/approvals/"+req.ID+"/approve", "/v1/approvals/{id}/approve", id.operator, nil)
	id.want("approve", resp, body, http.StatusOK)
	if got := decodeAs[gen.ApprovalRequest](t, body); got.Status != gen.ApprovalRequestStatusApproved {
		t.Fatalf("status %s, result %v", got.Status, got.Result)
	}
	if err := id.pool.QueryRow(id.ctx, "SELECT count(*) FROM agents WHERE name = 'helper' AND owner_application_id = $1", *admin.OwnerApplicationID).Scan(&n); err != nil || n != 1 {
		t.Errorf("the approved agent: %d, %v", n, err)
	}

	// An update the agent couldn't run anyway (a scope it lacks) isn't held: it is refused.
	resp, body = id.call("PATCH", "/v1/agents/"+admin.ID, "/v1/agents/{id}", adminCred.Secret,
		gen.AgentUpdate{Scopes: []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAuditRead}})
	id.want("widen its own scopes", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	resp, body = id.call("PATCH", "/v1/agents/"+admin.ID, "/v1/agents/{id}", adminCred.Secret,
		gen.AgentUpdate{Scopes: []gen.Scope{gen.ScopeAgentsRead, gen.ScopeAgentsWrite}})
	id.pending("an update it may ask for", resp, body, audit.AgentsUpdate, "agent:"+admin.ID)
}

// credentials.create can't be held (its result is the secret), so when it is sensitive it
// is refused and nothing is issued.
func TestAHeldCredentialIssueIsRefused(t *testing.T) {
	as := approvals.DefaultSettings
	as.RequiredActions = append(as.RequiredActions, audit.CredentialsCreate)
	id := newIdentityWith(t, as)
	_, cred := id.app("acme", allAppCaps...)
	resp, body := id.call("POST", "/v1/agents", "/v1/agents", cred.Secret, gen.AgentCreate{Name: "bot", Scopes: []gen.Scope{gen.ScopeAgentsRead}})
	id.want("register", resp, body, http.StatusCreated)
	bot := decodeAs[gen.Agent](t, body)
	resp, body = id.call("POST", "/v1/credentials", "/v1/credentials", cred.Secret,
		gen.CredentialCreate{PrincipalType: "agent", PrincipalID: bot.ID, Scopes: bot.Scopes})
	id.want("issue", resp, body, http.StatusForbidden, gen.ErrAuthForbidden)
	var n int
	if err := id.pool.QueryRow(id.ctx, "SELECT count(*) FROM credentials WHERE principal_id = $1", bot.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("credentials issued: %d, %v", n, err)
	}
}

func TestApprovalEndpointsValidateAndHideOthersRequests(t *testing.T) {
	id := newIdentity(t)
	_, acme := id.app("acme", allAppCaps...)
	_, other := id.app("other", allAppCaps...)
	_, bot := id.agentWithCredential(acme.Secret, "bot", gen.ScopeAgentsRead)
	resp, body := id.call("POST", "/v1/credentials/"+bot.Credential.ID+"/revoke", "/v1/credentials/{id}/revoke", acme.Secret, nil)
	req := id.pending("revoke", resp, body, audit.CredentialsRevoke, "credential:"+bot.Credential.ID)

	resp, body = id.call("GET", "/v1/approvals/"+req.ID, "/v1/approvals/{id}", other.Secret, nil)
	id.want("another application reads it", resp, body, http.StatusNotFound, gen.ErrNotFound)
	resp, body = id.call("GET", "/v1/approvals", "/v1/approvals", other.Secret, nil)
	id.want("another application lists", resp, body, http.StatusOK)
	if n := len(decodeAs[gen.ApprovalRequestList](t, body).Items); n != 0 {
		t.Errorf("another application sees %d requests", n)
	}
	resp, body = id.call("GET", "/v1/approvals?status=maybe", "/v1/approvals", id.operator, nil)
	id.want("a bad status", resp, body, http.StatusBadRequest, gen.ErrValidationFailed)
	resp, body = id.call("POST", "/v1/approvals/"+req.ID+"/decline", "/v1/approvals/{id}/decline", id.operator, `{"reason": ""}`)
	id.want("an empty reason", resp, body, http.StatusBadRequest, gen.ErrValidationFailed)
	resp, body = id.call("GET", "/v1/approvals/apr_0000000000000000", "/v1/approvals/{id}", id.operator, nil)
	id.want("an unknown request", resp, body, http.StatusNotFound, gen.ErrNotFound)
}
