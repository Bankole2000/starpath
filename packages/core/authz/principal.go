package authz

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// PrincipalType is who a credential belongs to.
type PrincipalType string

// The principal types (M2 wave contract).
const (
	Operator    PrincipalType = "operator"
	Application PrincipalType = "application"
	Agent       PrincipalType = "agent"
)

// kinds maps principal types to the kind in a credential (sp_<kind>_…).
var kinds = map[PrincipalType]string{Operator: "op", Application: "app", Agent: "agt"}

// Principal is an authenticated caller: who it is, the application it acts for and the
// scopes its credential gives it now.
type Principal struct {
	Type PrincipalType
	ID   string
	// Name is the application's or agent's name; "" for an operator.
	Name string
	// ApplicationID is the application itself, or the one that owns the agent; "" for
	// operators and operator-owned agents. Work for a principal with an ApplicationID runs
	// under row-level security for it (InScope).
	ApplicationID string
	// Scopes are the effective scopes: the credential's, within the agent's scopes and the
	// application's capabilities as they are now.
	Scopes     []gen.Scope
	Credential gen.WhoamiCredential
	// Limit is the credential's rate limit: the defaults, or the application's rate_limit.
	Limit Limit
}

// Has reports whether p holds scope s.
func (p Principal) Has(s gen.Scope) bool { return slices.Contains(p.Scopes, s) }

// Require returns AUTH_FORBIDDEN naming the first scope p lacks, or nil.
func (p Principal) Require(scopes ...gen.Scope) error {
	for _, s := range scopes {
		if !p.Has(s) {
			return errs.New(gen.ErrAuthForbidden,
				errs.WithMessage("This credential lacks the %s scope.", s),
				errs.WithDetail("scope", s))
		}
	}
	return nil
}

// RequireOperator returns AUTH_FORBIDDEN unless p is an operator: for work only operators do,
// such as creating and changing applications.
func (p Principal) RequireOperator() error {
	if p.Type != Operator {
		return errs.New(gen.ErrAuthForbidden, errs.WithMessage("Only an operator can do this."))
	}
	return nil
}

// Whoami describes p as GET /v1/whoami answers (whoami.v1.json).
func (p Principal) Whoami() gen.Whoami {
	w := gen.Whoami{
		PrincipalID:   p.ID,
		PrincipalType: gen.WhoamiPrincipalType(p.Type),
		Scopes:        append([]gen.Scope{}, p.Scopes...),
		Credential:    p.Credential,
	}
	if p.ApplicationID != "" {
		id := p.ApplicationID
		w.ApplicationID = &id
	}
	if p.Name != "" {
		n := p.Name
		w.Name = &n
	}
	return w
}

// InScope runs fn in one transaction scoped to p: as the application role under row-level
// security for an application or an agent it owns, so other applications' rows don't
// exist; as the owner role for operators and operator-owned agents, whose access the
// caller's scope checks bound.
func InScope(ctx context.Context, pool *pgxpool.Pool, p Principal, fn func(pgx.Tx) error) error {
	if p.ApplicationID != "" {
		return store.InApplication(ctx, pool, p.ApplicationID, fn)
	}
	return store.InOwner(ctx, pool, fn)
}
