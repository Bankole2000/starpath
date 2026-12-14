package authz

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// OperatorID is the principal ID of the bootstrap operator (secrets/operator_token).
const OperatorID = "00000000-0000-0000-0000-000000000001"

// Authenticator turns a credential into a Principal. It reads the credential's row on every
// request, so revocation, expiry and changes to scopes and capabilities apply from the next
// request; only the argon2id verification result is cached, in memory.
type Authenticator struct {
	pool     *pgxpool.Pool
	settings Settings
	cache    *verifyCache
	dummy    string
}

// NewAuthenticator returns an Authenticator reading credentials from pool.
func NewAuthenticator(pool *pgxpool.Pool, s Settings) *Authenticator {
	// A hash no secret matches, verified for unknown prefixes so they take as long as known ones.
	dummy, _ := HashSecret("unknown", DefaultHashParams) // crypto/rand never fails on supported platforms
	return &Authenticator{pool: pool, settings: s, cache: newVerifyCache(s.VerifyCacheSize), dummy: dummy}
}

// Authenticate returns the principal of credential (the bearer token). Every failure is the
// same AUTH_UNAUTHENTICATED, whether the credential is malformed, unknown, wrong, revoked or
// expired, or its application is suspended or retired; a database failure is
// DATABASE_UNAVAILABLE.
func (a *Authenticator) Authenticate(ctx context.Context, credential string) (Principal, error) {
	tok, err := ParseToken(credential)
	if err != nil {
		return Principal{}, err
	}
	l, found, err := store.LookupCredential(ctx, a.pool, tok.Prefix)
	if err != nil {
		return Principal{}, err
	}
	if !found {
		VerifySecret(tok.Secret, a.dummy)
		return Principal{}, unauthenticated()
	}
	p, ok := a.principal(tok, l)
	if !ok || !a.cache.verify(tok.Secret, l.SecretHash) {
		return Principal{}, unauthenticated()
	}
	_ = store.TouchCredential(ctx, a.pool, l.ID) // bookkeeping; never fails a request
	return p, nil
}

// principal checks the credential's state and works out its effective scopes and limit.
func (a *Authenticator) principal(tok Token, l store.CredentialLookup) (Principal, bool) {
	if PrincipalType(l.PrincipalType) != tok.Type || l.RevokedAt != nil || l.Expired {
		return Principal{}, false
	}
	p := Principal{
		Type: tok.Type,
		ID:   l.PrincipalID,
		Name: l.PrincipalName,
		Credential: gen.WhoamiCredential{
			ID:        l.ID,
			Prefix:    l.Prefix,
			ExpiresAt: l.ExpiresAt,
		},
		Limit: a.settings.DefaultLimit,
	}
	switch tok.Type {
	case Operator:
		p.Scopes = append([]gen.Scope{}, AllScopes...)
		return p, true
	case Agent:
		if !l.AgentFound {
			return Principal{}, false
		}
		p.Scopes = Intersect(l.Scopes, l.AgentScopes)
	case Application:
		p.Scopes = l.Scopes
	}
	if l.ApplicationID != "" {
		if l.ApplicationStatus != string(gen.ApplicationStatusActive) {
			return Principal{}, false
		}
		p.ApplicationID = l.ApplicationID
		p.Scopes = Intersect(p.Scopes, l.ApplicationCapabilities)
		p.Limit = effectiveLimit(a.settings.DefaultLimit, l.ApplicationRateLimit)
	} else if tok.Type == Application {
		return Principal{}, false // its application no longer exists
	}
	// Defence in depth: operator-only scopes never reach anyone else.
	kept := p.Scopes[:0:0]
	for _, s := range p.Scopes {
		if !OperatorOnly(s) {
			kept = append(kept, s)
		}
	}
	p.Scopes = kept
	return p, true
}

// EnsureOperator makes token, read from secrets/operator_token, the one bootstrap operator
// credential, with every scope and no expiry (M2 wave contract). Run it when the gateway
// starts: when the file changed, the old operator credential is revoked. A token that is not
// an operator credential is CONFIG_INVALID.
func EnsureOperator(ctx context.Context, pool *pgxpool.Pool, token string) error {
	tok, err := ParseToken(token)
	if err != nil || tok.Type != Operator {
		return errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("secrets/operator_token is not an operator credential."),
			errs.WithHint("It must look like sp_op_<8 letters or digits>_<43 characters>; `starpath up` writes one."))
	}
	return store.InOwner(ctx, pool, func(tx pgx.Tx) error {
		var hash string
		err := tx.QueryRow(ctx, `SELECT secret_hash FROM credentials
			WHERE principal_type = 'operator' AND prefix = $1 AND revoked_at IS NULL`, tok.Prefix).Scan(&hash)
		if err == nil && VerifySecret(tok.Secret, hash) {
			_, err = tx.Exec(ctx, `UPDATE credentials SET revoked_at = now()
				WHERE principal_type = 'operator' AND revoked_at IS NULL AND prefix <> $1`, tok.Prefix)
			return wrapDB(ctx, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE credentials SET revoked_at = now()
			WHERE principal_type = 'operator' AND revoked_at IS NULL`); err != nil {
			return wrapDB(ctx, err)
		}
		// A revoked row with the same prefix keeps its place in the audit trail; this
		// credential needs the prefix, so that row is renamed out of the way.
		if _, err := tx.Exec(ctx, `UPDATE credentials SET prefix = prefix || '-' || left(id::text, 8)
			WHERE prefix = $1`, tok.Prefix); err != nil {
			return wrapDB(ctx, err)
		}
		hashed, err := HashSecret(tok.Secret, DefaultHashParams)
		if err != nil {
			return err
		}
		_, err = store.CreateCredential(ctx, tx, store.NewCredential{
			PrincipalType: string(Operator), PrincipalID: OperatorID, Prefix: tok.Prefix,
			SecretHash: hashed, Scopes: AllScopes,
		})
		return err
	})
}

func wrapDB(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrDatabaseUnavailable, err)
}
