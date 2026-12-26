package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// The identity endpoints (M2 wave contract: applications, agents, credentials and audit;
// openapi/gateway.v1.yaml). Every handler runs in the caller's scope (authz.InScope), so
// another application's rows don't exist for it and answer 404. Privileged actions run
// through authz.Audited, which writes one audit record whether they succeed or are refused;
// their scope is checked inside it, so a refusal is recorded too.

// audited runs a privileged action for p and audits it as action.
func (d Deps) audited(r *http.Request, p authz.Principal, action string, fn func(pgx.Tx) (string, error)) error {
	ctx := r.Context()
	return authz.Audited(ctx, d.Pool, p, authz.Action{
		Name:      action,
		Interface: audit.Interface(r.Header.Get("X-Starpath-Interface")),
		RequestID: log.RequestID(ctx),
	}, fn)
}

// inScope runs a read for p (authz.InScope).
func (d Deps) inScope(ctx context.Context, p authz.Principal, fn func(pgx.Tx) error) error {
	return authz.InScope(ctx, d.Pool, p, fn)
}

// notYetApprovable refuses a sensitive action: until the gateway takes approval requests
// (TASK-021), an action that needs an operator's approval is refused, never run.
func (d Deps) notYetApprovable(ctx context.Context, tx pgx.Tx, p authz.Principal, action, targetOwner string) error {
	if d.Approvals == nil {
		return nil
	}
	sensitive, err := d.Approvals.IsSensitive(ctx, tx, p, action, targetOwner)
	if err != nil || !sensitive {
		return err
	}
	return errs.New(gen.ErrAuthForbidden,
		errs.WithMessage("This action needs an operator's approval, and this gateway can't take approval requests yet."),
		errs.WithHint("Ask an operator to do it, or wait for a gateway that accepts approval requests."),
		errs.WithDetail("action", action))
}

func target(kind, id string) string {
	if id == "" {
		return ""
	}
	return kind + ":" + id
}

// ----- Applications -----

func (d Deps) listApplications(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	pg, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var out gen.ApplicationList
	err = d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		out, err = store.ListApplications(r.Context(), tx, pg, d.Settings.SearchMaxResults)
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (d Deps) getApplication(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	var out gen.Application
	err := d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		var err error
		out, err = store.GetApplication(r.Context(), tx, r.PathValue("id"))
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// createApplication registers an application: operators only (authz.CheckCapabilities).
func (d Deps) createApplication(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	var out gen.Application
	err := d.audited(r, p, audit.ApplicationsCreate, func(tx pgx.Tx) (string, error) {
		if err := p.Require(gen.ScopeAppsWrite); err != nil {
			return "", err
		}
		var in gen.ApplicationCreate
		if err := d.decode(r, contracts.SchemaApplicationCreate, &in); err != nil {
			return "", err
		}
		if err := authz.CheckCapabilities(p, in.Capabilities); err != nil {
			return "", err
		}
		var err error
		out, err = store.CreateApplication(r.Context(), tx, in)
		return target("application", out.ID), err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Location", "/v1/applications/"+out.ID)
	writeJSON(w, http.StatusCreated, out)
}

// updateApplication changes capabilities, rate limit or status: operators only. It applies
// from the next request, since every request reads the credential's application.
func (d Deps) updateApplication(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	id := r.PathValue("id")
	var out gen.Application
	err := d.audited(r, p, audit.ApplicationsUpdate, func(tx pgx.Tx) (string, error) {
		if err := p.Require(gen.ScopeAppsWrite); err != nil {
			return target("application", id), err
		}
		if err := p.RequireOperator(); err != nil {
			return target("application", id), err
		}
		var in gen.ApplicationUpdate
		if err := d.decode(r, contracts.SchemaApplicationUpdate, &in); err != nil {
			return target("application", id), err
		}
		if in.Capabilities != nil {
			if err := authz.CheckCapabilities(p, in.Capabilities); err != nil {
				return target("application", id), err
			}
		}
		var err error
		out, err = store.UpdateApplication(r.Context(), tx, id, in)
		return target("application", id), err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ----- Agents -----

func (d Deps) listAgents(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	pg, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var out gen.AgentList
	err = d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		out, err = store.ListAgents(r.Context(), tx, store.AgentFilter{}, pg, d.Settings.SearchMaxResults)
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (d Deps) getAgent(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	var out gen.Agent
	err := d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		var err error
		out, err = store.GetAgent(r.Context(), tx, r.PathValue("id"))
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// createAgent registers an agent for the caller's application (or, for operators, any
// application or none), with scopes within the owner's capabilities that the caller holds.
func (d Deps) createAgent(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	var out gen.Agent
	err := d.audited(r, p, audit.AgentsCreate, func(tx pgx.Tx) (string, error) {
		if err := p.Require(gen.ScopeAgentsWrite); err != nil {
			return "", err
		}
		var in gen.AgentCreate
		if err := d.decode(r, contracts.SchemaAgentCreate, &in); err != nil {
			return "", err
		}
		owner, err := authz.AgentOwner(p, in.OwnerApplicationID)
		if err != nil {
			return "", err
		}
		if err := authz.CheckAgentScopes(r.Context(), tx, p, owner, in.Scopes); err != nil {
			return "", err
		}
		if err := authz.CheckApprovalPolicy(p, in.ApprovalPolicy); err != nil {
			return "", err
		}
		if err := d.notYetApprovable(r.Context(), tx, p, audit.AgentsCreate, ""); err != nil {
			return "", err
		}
		in.OwnerApplicationID = owner
		out, err = store.CreateAgent(r.Context(), tx, in)
		return target("agent", out.ID), err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Location", "/v1/agents/"+out.ID)
	writeJSON(w, http.StatusCreated, out)
}

// updateAgent changes an agent's scopes (within its owner's capabilities and the caller's
// scopes) or approval policy (never by an agent). It applies from the next request.
func (d Deps) updateAgent(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	id := r.PathValue("id")
	var out gen.Agent
	err := d.audited(r, p, audit.AgentsUpdate, func(tx pgx.Tx) (string, error) {
		t := target("agent", id)
		if err := p.Require(gen.ScopeAgentsWrite); err != nil {
			return t, err
		}
		var in gen.AgentUpdate
		if err := d.decode(r, contracts.SchemaAgentUpdate, &in); err != nil {
			return t, err
		}
		existing, err := store.GetAgent(r.Context(), tx, id)
		if err != nil {
			return t, err
		}
		if in.Scopes != nil {
			if err := authz.CheckAgentScopes(r.Context(), tx, p, existing.OwnerApplicationID, in.Scopes); err != nil {
				return t, err
			}
		}
		if err := authz.CheckApprovalPolicy(p, in.ApprovalPolicy); err != nil {
			return t, err
		}
		if err := d.notYetApprovable(r.Context(), tx, p, audit.AgentsUpdate, existing.ID); err != nil {
			return t, err
		}
		out, err = store.UpdateAgent(r.Context(), tx, id, in)
		return t, err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ----- Credentials -----

func (d Deps) listCredentials(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	pg, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	f := store.CredentialFilter{PrincipalType: q.Get("principalType"), PrincipalID: q.Get("principalId")}
	switch f.PrincipalType {
	case "", "application", "agent", "operator":
	default:
		writeError(w, invalid("principalType", "Must be application, agent or operator."))
		return
	}
	if f.PrincipalID != "" && !uuidPattern.MatchString(f.PrincipalID) {
		writeError(w, invalid("principalId", "Must be a UUID."))
		return
	}
	var out gen.CredentialList
	err = d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		out, err = store.ListCredentials(r.Context(), tx, f, pg, d.Settings.SearchMaxResults)
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// createCredential issues a credential (authz.IssueCredential): its secret is in this
// response only, which is never cached.
func (d Deps) createCredential(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	var out gen.IssuedCredential
	err := d.audited(r, p, audit.CredentialsCreate, func(tx pgx.Tx) (string, error) {
		if err := p.Require(gen.ScopeCredentialsWrite); err != nil {
			return "", err
		}
		var in gen.CredentialCreate
		if err := d.decode(r, contracts.SchemaCredentialCreate, &in); err != nil {
			return "", err
		}
		if err := d.notYetApprovable(r.Context(), tx, p, audit.CredentialsCreate, in.PrincipalID); err != nil {
			return "", err
		}
		var err error
		out, err = authz.IssueCredential(r.Context(), tx, p, in, d.Settings, time.Now())
		return target("credential", out.Credential.ID), err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, out)
}

// revokeCredential revokes a credential from the next request on.
func (d Deps) revokeCredential(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	id := r.PathValue("id")
	var out gen.Credential
	err := d.audited(r, p, audit.CredentialsRevoke, func(tx pgx.Tx) (string, error) {
		t := target("credential", id)
		if err := p.Require(gen.ScopeCredentialsRevoke); err != nil {
			return t, err
		}
		existing, err := store.GetCredential(r.Context(), tx, id)
		if err != nil {
			return t, err
		}
		if err := d.notYetApprovable(r.Context(), tx, p, audit.CredentialsRevoke, existing.PrincipalID); err != nil {
			return t, err
		}
		out, err = store.RevokeCredential(r.Context(), tx, id)
		return t, err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ----- Audit -----

// searchAudit returns the audit records the caller may see, newest first: every record for
// operators, the application's own for applications and their agents.
func (d Deps) searchAudit(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	pg, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	f := audit.Filter{Actor: q.Get("actor"), Action: q.Get("action")}
	if f.Action != "" && !actionPattern.MatchString(f.Action) {
		writeError(w, invalid("action", "Must be an action name such as credentials.revoke."))
		return
	}
	if f.Since, err = optionalTime(r, "since"); err != nil {
		writeError(w, err)
		return
	}
	if f.Until, err = optionalTime(r, "until"); err != nil {
		writeError(w, err)
		return
	}
	var out gen.AuditRecordList
	err = d.inScope(r.Context(), p, func(tx pgx.Tx) error {
		out, err = audit.Search(r.Context(), tx, f, pg, d.Settings.SearchMaxResults)
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
