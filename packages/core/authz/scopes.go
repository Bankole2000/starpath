// Package authz is Starpath's one authorization implementation, shared by REST, MCP and the
// CLI (PRD FR-005, FR-031): principals and scopes, the rules for granting scopes,
// credentials (issue, argon2id hashing, verification on every request), rate limits and
// audited actions (M2 wave contract in docs/ROADMAP.md).
package authz

import (
	"slices"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// AllScopes are the M2 scopes (scope.v1.json); operators hold every one.
var AllScopes = []gen.Scope{
	gen.ScopeHealthRead, gen.ScopeAppsRead, gen.ScopeAppsWrite, gen.ScopeAgentsRead, gen.ScopeAgentsWrite,
	gen.ScopeCredentialsWrite, gen.ScopeCredentialsRevoke, gen.ScopeAuditRead, gen.ScopeMetricsRead,
	gen.ScopeApprovalsDecide,
}

// ValidScope reports whether s is a known scope.
func ValidScope(s gen.Scope) bool { return slices.Contains(AllScopes, s) }

// OperatorOnly reports whether s can be held only by operators (approvals:decide).
func OperatorOnly(s gen.Scope) bool { return slices.Contains(contracts.OperatorOnlyScopes, s) }

// Intersect returns the scopes in both a and b, in a's order.
func Intersect(a, b []gen.Scope) []gen.Scope {
	out := []gen.Scope{}
	for _, s := range a {
		if slices.Contains(b, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// CheckGrant checks scopes about to be given to an application (as capabilities), an agent
// or a credential, at the request field named by field:
//   - every scope is known, and none is operator-only (approvals:decide is never granted);
//   - every scope is within limit, when limit is not nil: the application's capabilities for
//     its credentials and agents, the agent's scopes for its credentials;
//   - every scope is held by the granter, so no one grants more than they have.
//
// Problems are VALIDATION_FAILED with each one listed; scopes the granter lacks are
// AUTH_FORBIDDEN.
func CheckGrant(granter Principal, field string, requested, limit []gen.Scope) error {
	var problems []map[string]string
	var missing []gen.Scope
	for _, s := range requested {
		switch {
		case !ValidScope(s):
			problems = append(problems, map[string]string{"path": field, "message": "Unknown scope " + string(s) + "."})
		case OperatorOnly(s):
			problems = append(problems, map[string]string{"path": field, "message": "The scope " + string(s) + " is held only by operators and can't be granted."})
		case limit != nil && !slices.Contains(limit, s):
			problems = append(problems, map[string]string{"path": field, "message": "The scope " + string(s) + " is outside what its owner allows."})
		case !granter.Has(s):
			missing = append(missing, s)
		}
	}
	if len(problems) > 0 {
		return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", problems))
	}
	if len(missing) > 0 {
		return errs.New(gen.ErrAuthForbidden,
			errs.WithMessage("You can't grant scopes you don't hold."),
			errs.WithDetail("scopes", missing))
	}
	return nil
}
