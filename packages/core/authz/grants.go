package authz

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// CheckCapabilities checks an application's capabilities as an operator sets them: known
// scopes, never operator-only ones. Only operators create and change applications.
func CheckCapabilities(granter Principal, capabilities []gen.Scope) error {
	if err := granter.RequireOperator(); err != nil {
		return err
	}
	return CheckGrant(granter, "/capabilities", capabilities, nil)
}

// AgentOwner returns the application that owns an agent granter registers: an application
// (or an agent it owns) registers agents only for its own application, and leaving the
// owner out means that one; another application is NOT_FOUND, as it doesn't exist for the
// caller. Operators may name any application, or none for an operator-owned agent.
func AgentOwner(granter Principal, requested *string) (*string, error) {
	if granter.ApplicationID == "" {
		if granter.Type != Operator && requested != nil {
			return nil, errs.New(gen.ErrNotFound, errs.WithMessage("No application has this ID."), errs.WithDetail("id", *requested))
		}
		return requested, nil
	}
	if requested != nil && *requested != granter.ApplicationID {
		return nil, errs.New(gen.ErrNotFound, errs.WithMessage("No application has this ID."), errs.WithDetail("id", *requested))
	}
	own := granter.ApplicationID
	return &own, nil
}

// CheckAgentScopes checks the scopes granter gives an agent owned by owner (nil: the
// operator): within the owner application's capabilities, never operator-only, and held by
// the granter (CheckGrant). It runs in tx, in the granter's scope.
func CheckAgentScopes(ctx context.Context, tx pgx.Tx, granter Principal, owner *string, scopes []gen.Scope) error {
	var limit []gen.Scope
	if owner != nil {
		app, err := store.GetApplication(ctx, tx, *owner)
		if err != nil {
			return err
		}
		limit = app.Capabilities
	}
	return CheckGrant(granter, "/scopes", scopes, limit)
}

// CheckApprovalPolicy refuses an agent setting an approval policy, on any agent. A policy
// holds an agent's actions for an operator's approval (BR-003), so an agent that could set
// policies could lift its own. Operators and applications set them; nil (no change) passes.
func CheckApprovalPolicy(granter Principal, policy *gen.ApprovalPolicy) error {
	if policy == nil || granter.Type != Agent {
		return nil
	}
	return errs.New(gen.ErrAuthForbidden,
		errs.WithMessage("An agent can't set approval policies."),
		errs.WithHint("An operator or the agent's application sets an agent's approval policy."),
		errs.WithDetail("field", "/approvalPolicy"))
}
