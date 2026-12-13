package authz

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// Action describes a privileged action for its audit record.
type Action struct {
	Name      string // e.g. audit.CredentialsRevoke
	Target    string // what it acts on, e.g. the credential ID; fn may set it once known
	Interface gen.AuditRecordInterface
	RequestID string
	Details   map[string]any
}

// Audited runs a privileged action for p in p's scope (InScope) and writes its audit record
// (PRD FR-006):
//   - when fn succeeds, the record (result ok) is written in fn's transaction, so the action
//     and its record commit or roll back together;
//   - when fn fails, its transaction rolls back and the refusal is recorded in a transaction
//     of its own: result denied for AUTH_FORBIDDEN and NOT_FOUND, failed otherwise. fn's error
//     is returned either way.
//
// fn returns the action's target when it learns it (e.g. a new ID), or "".
func Audited(ctx context.Context, pool *pgxpool.Pool, p Principal, a Action, fn func(pgx.Tx) (target string, err error)) error {
	var err error
	err = InScope(ctx, pool, p, func(tx pgx.Tx) error {
		target, ferr := fn(tx)
		if ferr != nil {
			return ferr
		}
		if target != "" {
			a.Target = target
		}
		return audit.Write(ctx, tx, record(p, a, gen.AuditRecordResultOk))
	})
	if err == nil {
		return nil
	}
	result := gen.AuditRecordResultFailed
	if errs.Is(err, gen.ErrAuthForbidden) || errs.Is(err, gen.ErrNotFound) {
		result = gen.AuditRecordResultDenied
	}
	rec := record(p, a, result)
	if code := codeOf(err); code != "" {
		rec.Details = withDetail(rec.Details, "error", code)
	}
	// Record the refusal even if the request's context has just ended.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if werr := InScope(wctx, pool, p, func(tx pgx.Tx) error { return audit.Write(wctx, tx, rec) }); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

func record(p Principal, a Action, result gen.AuditRecordResult) audit.Record {
	return audit.Record{
		PrincipalType: gen.AuditRecordPrincipalType(p.Type),
		PrincipalID:   p.ID,
		Interface:     a.Interface,
		Action:        a.Name,
		Target:        a.Target,
		Result:        result,
		ApplicationID: p.ApplicationID,
		RequestID:     a.RequestID,
		Details:       a.Details,
	}
}

func codeOf(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return string(e.Code)
	}
	return ""
}

func withDetail(d map[string]any, k string, v any) map[string]any {
	out := make(map[string]any, len(d)+1)
	for key, val := range d {
		out[key] = val
	}
	out[k] = v
	return out
}

// IssueCredential creates a credential for an application or an agent and returns it with
// its secret, which exists only in this result (credentials.create). It runs in tx, in the
// issuer's scope, and enforces:
//   - the issuer holds credentials:write;
//   - the principal exists and is visible to the issuer (NOT_FOUND otherwise);
//   - the scopes are within the application's capabilities, or the agent's scopes and its
//     application's capabilities, never operator-only, and held by the issuer (CheckGrant);
//   - the expiry is in the future; by default it is now + CREDENTIAL_DEFAULT_TTL_DAYS.
func IssueCredential(ctx context.Context, tx pgx.Tx, issuer Principal, in gen.CredentialCreate, s Settings, now time.Time) (gen.IssuedCredential, error) {
	if err := issuer.Require(gen.ScopeCredentialsWrite); err != nil {
		return gen.IssuedCredential{}, err
	}
	var limit []gen.Scope
	switch PrincipalType(in.PrincipalType) {
	case Application:
		app, err := store.GetApplication(ctx, tx, in.PrincipalID)
		if err != nil {
			return gen.IssuedCredential{}, err
		}
		limit = app.Capabilities
	case Agent:
		ag, err := store.GetAgent(ctx, tx, in.PrincipalID)
		if err != nil {
			return gen.IssuedCredential{}, err
		}
		limit = ag.Scopes
		if ag.OwnerApplicationID != nil {
			app, err := store.GetApplication(ctx, tx, *ag.OwnerApplicationID)
			if err != nil {
				return gen.IssuedCredential{}, err
			}
			limit = Intersect(limit, app.Capabilities)
		}
	default:
		return gen.IssuedCredential{}, errs.New(gen.ErrValidationFailed, errs.WithDetail("problems",
			[]map[string]string{{"path": "/principalType", "message": "Must be application or agent."}}))
	}
	if err := CheckGrant(issuer, "/scopes", in.Scopes, limit); err != nil {
		return gen.IssuedCredential{}, err
	}
	expires := now.Add(s.CredentialTTL)
	if in.ExpiresAt != nil {
		if !in.ExpiresAt.After(now) {
			return gen.IssuedCredential{}, errs.New(gen.ErrValidationFailed, errs.WithDetail("problems",
				[]map[string]string{{"path": "/expiresAt", "message": "Must be in the future."}}))
		}
		expires = *in.ExpiresAt
	}
	tok, err := NewToken(PrincipalType(in.PrincipalType))
	if err != nil {
		return gen.IssuedCredential{}, err
	}
	hash, err := HashSecret(tok.Secret, DefaultHashParams)
	if err != nil {
		return gen.IssuedCredential{}, err
	}
	c, err := store.CreateCredential(ctx, tx, store.NewCredential{
		PrincipalType: string(in.PrincipalType), PrincipalID: in.PrincipalID, Prefix: tok.Prefix,
		SecretHash: hash, Scopes: in.Scopes, ExpiresAt: &expires,
	})
	if err != nil {
		return gen.IssuedCredential{}, err
	}
	return gen.IssuedCredential{Credential: c, Secret: tok.String()}, nil
}
