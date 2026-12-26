package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// Approvals (M2 wave contract, Approvals; BR-003, BR-009). A sensitive action that an
// application or agent asks for doesn't run: the gateway stores an approval request with a
// dry-run preview and answers 202 with it. An operator approves it, which runs the action
// once through the handler registered here (the same checks as the direct path, as the
// requester was authorized), or declines it.
//
// credentials.create is never approvable: its result holds the new secret, which an
// approval request must never store, so when it is sensitive it is refused (403).

// Params the approval handlers store (never secrets).
type (
	revokeParams struct {
		CredentialID string `json:"credentialId"`
	}
	agentUpdateParams struct {
		AgentID string          `json:"agentId"`
		Update  gen.AgentUpdate `json:"update"`
	}
)

// RegisterApprovalHandlers registers the handler of every action the gateway can hold for
// approval. Call it once for the Service in Deps.Approvals.
func RegisterApprovalHandlers(s *approvals.Service) {
	s.Register(audit.CredentialsRevoke, approvals.Handler{
		Preview: func(ctx context.Context, tx pgx.Tx, _ authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var p revokeParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			c, err := store.GetCredential(ctx, tx, p.CredentialID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"credential": c, "change": "revoked from the next request"}, nil
		},
		Run: func(ctx context.Context, tx pgx.Tx, _ authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var p revokeParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			c, err := store.RevokeCredential(ctx, tx, p.CredentialID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"credential": c}, nil
		},
	})
	s.Register(audit.AgentsCreate, approvals.Handler{
		Preview: func(ctx context.Context, tx pgx.Tx, req authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var in gen.AgentCreate
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			if err := checkAgentCreate(ctx, tx, req, &in); err != nil {
				return nil, err
			}
			return map[string]any{"agent": in}, nil
		},
		Run: func(ctx context.Context, tx pgx.Tx, req authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var in gen.AgentCreate
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			if err := checkAgentCreate(ctx, tx, req, &in); err != nil {
				return nil, err
			}
			a, err := store.CreateAgent(ctx, tx, in)
			if err != nil {
				return nil, err
			}
			return map[string]any{"agent": a}, nil
		},
	})
	s.Register(audit.AgentsUpdate, approvals.Handler{
		Preview: func(ctx context.Context, tx pgx.Tx, req authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var p agentUpdateParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			existing, err := checkAgentUpdate(ctx, tx, req, p.AgentID, p.Update)
			if err != nil {
				return nil, err
			}
			return map[string]any{"agent": existing, "changes": p.Update}, nil
		},
		Run: func(ctx context.Context, tx pgx.Tx, req authz.Principal, raw json.RawMessage) (map[string]any, error) {
			var p agentUpdateParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, errs.Wrap(gen.ErrInternal, err)
			}
			if _, err := checkAgentUpdate(ctx, tx, req, p.AgentID, p.Update); err != nil {
				return nil, err
			}
			a, err := store.UpdateAgent(ctx, tx, p.AgentID, p.Update)
			if err != nil {
				return nil, err
			}
			return map[string]any{"agent": a}, nil
		},
	})
}

// checkAgentCreate resolves in's owner for p and checks the grant rules (authz), as the
// direct path does.
func checkAgentCreate(ctx context.Context, tx pgx.Tx, p authz.Principal, in *gen.AgentCreate) error {
	owner, err := authz.AgentOwner(p, in.OwnerApplicationID)
	if err != nil {
		return err
	}
	if err := authz.CheckAgentScopes(ctx, tx, p, owner, in.Scopes); err != nil {
		return err
	}
	if err := authz.CheckApprovalPolicy(p, in.ApprovalPolicy); err != nil {
		return err
	}
	in.OwnerApplicationID = owner
	return nil
}

// checkAgentUpdate returns the agent p may change as in asks, after the grant rules.
func checkAgentUpdate(ctx context.Context, tx pgx.Tx, p authz.Principal, id string, in gen.AgentUpdate) (gen.Agent, error) {
	existing, err := store.GetAgent(ctx, tx, id)
	if err != nil {
		return existing, err
	}
	if in.Scopes != nil {
		if err := authz.CheckAgentScopes(ctx, tx, p, existing.OwnerApplicationID, in.Scopes); err != nil {
			return existing, err
		}
	}
	return existing, authz.CheckApprovalPolicy(p, in.ApprovalPolicy)
}

// errNotRequestable ends the approval check early: the action would fail anyway, so the
// direct path runs and reports (and audits) the failure.
var errNotRequestable = errors.New("not requestable")

// sensitive is an action that may need an operator's approval.
type sensitive struct {
	action string
	scope  gen.Scope // the scope the action needs
	target string    // e.g. credential:<id>
	// targetOf, when set, gives the target once check has run (e.g. the new agent's
	// owner, which check resolves).
	targetOf func() string
	params   any // what the handler needs (never secrets)
	// check runs the action's checks in the caller's scope and returns the ID of the
	// principal the target belongs to ("" for none), for approvals.IsSensitive.
	check func(tx pgx.Tx) (owner string, err error)
}

// requestIfSensitive stores an approval request instead of running s when p must request it
// (approvals.IsSensitive), and returns it; nil means run s directly. Operators, callers
// without s's scope and actions that would fail anyway take the direct path, which audits
// them. The request itself is audited by core/approvals (approvals.request, pending).
func (d Deps) requestIfSensitive(r *http.Request, p authz.Principal, s sensitive) (*gen.ApprovalRequest, error) {
	if d.Approvals == nil || p.Type == authz.Operator || !p.Has(s.scope) {
		return nil, nil
	}
	ctx := r.Context()
	var needed bool
	err := d.inScope(ctx, p, func(tx pgx.Tx) error {
		owner, err := s.check(tx)
		if err != nil {
			return errNotRequestable
		}
		needed, err = d.Approvals.IsSensitive(ctx, tx, p, s.action, owner)
		return err
	})
	switch {
	case errors.Is(err, errNotRequestable):
		return nil, nil
	case err != nil:
		return nil, err
	case !needed:
		return nil, nil
	}
	if s.targetOf != nil {
		s.target = s.targetOf()
	}
	req, err := d.Approvals.Request(ctx, p, approvals.NewRequest{
		Action: s.action, Target: s.target, Params: s.params,
		Interface: audit.Interface(r.Header.Get("X-Starpath-Interface")), RequestID: log.RequestID(ctx),
	})
	if err != nil {
		return nil, err
	}
	return &req, nil
}

// writePending answers 202 with the pending approval request.
func writePending(w http.ResponseWriter, req *gen.ApprovalRequest) {
	w.Header().Set("Location", "/v1/approvals/"+req.ID)
	writeJSON(w, http.StatusAccepted, req)
}

// refuseIfSensitive refuses an action that needs approval but reached the direct path: one
// that can't be held for approval (credentials.create), or whose sensitivity changed since
// the check (an agent's policy was just changed). Nothing runs; the refusal is audited.
func (d Deps) refuseIfSensitive(ctx context.Context, tx pgx.Tx, p authz.Principal, action, targetOwner string) error {
	if d.Approvals == nil {
		return nil
	}
	needed, err := d.Approvals.IsSensitive(ctx, tx, p, action, targetOwner)
	if err != nil || !needed {
		return err
	}
	msg, hint := "This action needs an operator's approval.", "Send the request again to get an approval request."
	if action == audit.CredentialsCreate {
		msg = "Issuing this credential needs an operator's approval, and a credential's secret can't be held in an approval request."
		hint = "Ask an operator to issue it; its secret is shown only to whoever issues it."
	}
	return errs.New(gen.ErrAuthForbidden, errs.WithMessage("%s", msg), errs.WithHint(hint), errs.WithDetail("action", action))
}

// ----- Endpoints -----

func (d Deps) listApprovals(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	pg, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	status := r.URL.Query().Get("status")
	switch gen.ApprovalRequestStatus(status) {
	case "", gen.ApprovalRequestStatusPending, gen.ApprovalRequestStatusApproved, gen.ApprovalRequestStatusDeclined,
		gen.ApprovalRequestStatusExpired, gen.ApprovalRequestStatusFailed:
	default:
		writeError(w, invalid("status", "Must be pending, approved, declined, expired or failed."))
		return
	}
	out, err := d.Approvals.List(r.Context(), p, status, pg)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (d Deps) getApproval(w http.ResponseWriter, r *http.Request, p authz.Principal) {
	out, err := d.Approvals.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// decideApproval approves (running the operation once) or declines a request. core/approvals
// checks that the caller is an operator with approvals:decide and audits every decision and
// refusal.
func (d Deps) decideApproval(approve bool) func(http.ResponseWriter, *http.Request, authz.Principal) {
	return func(w http.ResponseWriter, r *http.Request, p authz.Principal) {
		ctx := r.Context()
		dec := approvals.Decision{
			Interface: audit.Interface(r.Header.Get("X-Starpath-Interface")), RequestID: log.RequestID(ctx),
		}
		raw, err := d.readBody(r)
		if err == nil && len(raw) > 0 {
			var in gen.ApprovalDecision
			if err = decodeJSON(raw, contracts.SchemaApprovalDecision, &in); err == nil {
				dec.Reason = in.Reason
			}
		}
		if err != nil {
			writeError(w, err)
			return
		}
		decide := d.Approvals.Decline
		if approve {
			decide = d.Approvals.Approve
		}
		out, err := decide(ctx, p, r.PathValue("id"), dec)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}
