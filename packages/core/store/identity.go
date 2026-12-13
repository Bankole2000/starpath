package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// The identity store: applications, agents and credentials (docs/TECHNICAL.md, Domain and
// data model; M2 wave contract in docs/ROADMAP.md). Every function takes the transaction it
// runs in, so the caller decides whose rows it sees: InApplication for an application or an
// agent it owns (row-level security), InOwner for operator work, with the caller's own
// checks. Rows another application owns are not found, never forbidden.

// InOwner runs fn in one transaction as the pool's own role, the migration owner, which
// row-level security doesn't restrict: operator work only, after the caller's own checks.
func InOwner(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, pool, fn)
	var e *errs.Error
	if err != nil && !errors.As(err, &e) {
		return unavailable(ctx, err)
	}
	return err
}

// NewID returns a new UUID, version 7: time-ordered, so ID order is creation order and
// lists page by ID.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])                             // crypto/rand never fails on supported platforms
	ms := uint64(time.Now().UnixMilli())               //nolint:gosec // positive for any real clock
	binary.BigEndian.PutUint16(b[0:2], uint16(ms>>32)) //nolint:gosec // the top 16 of 48 bits
	binary.BigEndian.PutUint32(b[2:6], uint32(ms))     //nolint:gosec // the low 32 of 48 bits
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// ValidID reports whether id is a UUID, the form of every identity ID.
func ValidID(id string) bool { return uuidPattern.MatchString(id) }

// Page selects one page of a list: after the cursor of the previous page, at most Limit items.
type Page struct {
	Cursor string
	Limit  int
}

// DefaultPageSize is the page size when a request names none (M2 wave contract).
const DefaultPageSize = 50

// limit returns the page size to query, at most max (SEARCH_MAX_RESULTS).
func (p Page) limit(max int) int {
	if p.Limit <= 0 {
		p.Limit = DefaultPageSize
	}
	if max > 0 && p.Limit > max {
		return max
	}
	return p.Limit
}

// EncodeCursor turns the last item's ID into an opaque cursor; DecodeCursor turns it back.
func EncodeCursor(id string) string { return base64.RawURLEncoding.EncodeToString([]byte(id)) }

// DecodeCursor returns "" for "" and VALIDATION_FAILED for a cursor no list returned.
func DecodeCursor(cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	key, err := DecodeCursorKey(cursor)
	if err != nil || !ValidID(key) {
		return "", invalidParam("cursor", "The cursor is not one a list returned.")
	}
	return key, nil
}

// DecodeCursorKey returns the key inside a cursor of any list (audit records page by number).
func DecodeCursorKey(cursor string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(b) == 0 {
		return "", invalidParam("cursor", "The cursor is not one a list returned.")
	}
	return string(b), nil
}

func invalidParam(path, message string) error {
	return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", []map[string]string{{"path": path, "message": message}}))
}

func notFound(kind, id string) error {
	return errs.New(gen.ErrNotFound, errs.WithMessage("No %s has this ID.", kind), errs.WithDetail("id", id))
}

// dbError maps a database error: unique violations to CONFLICT (with the constraint's field),
// row-level security and privilege refusals to NOT_FOUND (another application's rows don't
// exist for the caller), anything else to DATABASE_UNAVAILABLE.
func dbError(ctx context.Context, err error, kind, id string) error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound(kind, id)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return errs.New(gen.ErrConflict, errs.WithMessage("A %s with this name already exists.", kind),
				errs.WithDetail("field", "name"))
		case "42501", "23503": // insufficient_privilege (including row-level security), foreign_key_violation
			return notFound(kind, id)
		}
	}
	return unavailable(ctx, err)
}

func scopes(in []string) []gen.Scope {
	out := make([]gen.Scope, len(in))
	for i, s := range in {
		out[i] = gen.Scope(s)
	}
	return out
}

func strs[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = string(s)
	}
	return out
}

func rateLimitJSON(r *gen.RateLimit) []byte {
	if r == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(r) // a struct of two optional ints always marshals
	return b
}

func parseRateLimit(b []byte) *gen.RateLimit {
	var r gen.RateLimit
	if json.Unmarshal(b, &r) != nil || (r.Rps == nil && r.Burst == nil) {
		return nil
	}
	return &r
}

// ----- Applications -----

const applicationColumns = "id::text, name, status, capabilities, rate_limit, created_at"

func scanApplication(row pgx.Row) (gen.Application, error) {
	var a gen.Application
	var status string
	var caps []string
	var rl []byte
	if err := row.Scan(&a.ID, &a.Name, &status, &caps, &rl, &a.CreatedAt); err != nil {
		return a, err
	}
	a.Status = gen.ApplicationStatus(status)
	a.Capabilities = scopes(caps)
	a.RateLimit = parseRateLimit(rl)
	return a, nil
}

// CreateApplication registers an application (operator work). A taken name is CONFLICT.
func CreateApplication(ctx context.Context, tx pgx.Tx, in gen.ApplicationCreate) (gen.Application, error) {
	id := NewID()
	a, err := scanApplication(tx.QueryRow(ctx,
		"INSERT INTO applications (id, name, capabilities, rate_limit) VALUES ($1, $2, $3, $4) RETURNING "+applicationColumns,
		id, in.Name, strs(in.Capabilities), rateLimitJSON(in.RateLimit)))
	return a, dbError(ctx, err, "application", id)
}

// GetApplication returns one application, or NOT_FOUND when it doesn't exist or isn't visible.
func GetApplication(ctx context.Context, tx pgx.Tx, id string) (gen.Application, error) {
	if !ValidID(id) {
		return gen.Application{}, notFound("application", id)
	}
	a, err := scanApplication(tx.QueryRow(ctx, "SELECT "+applicationColumns+" FROM applications WHERE id = $1", id))
	return a, dbError(ctx, err, "application", id)
}

// ListApplications returns one page of the visible applications, oldest first.
func ListApplications(ctx context.Context, tx pgx.Tx, page Page, max int) (gen.ApplicationList, error) {
	after, err := DecodeCursor(page.Cursor)
	if err != nil {
		return gen.ApplicationList{}, err
	}
	n := page.limit(max)
	rows, err := tx.Query(ctx, "SELECT "+applicationColumns+" FROM applications WHERE ($1 = '' OR id > NULLIF($1, '')::uuid) ORDER BY id LIMIT $2", after, n+1)
	if err != nil {
		return gen.ApplicationList{}, dbError(ctx, err, "application", "")
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (gen.Application, error) { return scanApplication(r) })
	if err != nil {
		return gen.ApplicationList{}, dbError(ctx, err, "application", "")
	}
	out := gen.ApplicationList{Items: items}
	if len(items) > n {
		out.Items = items[:n]
		c := EncodeCursor(items[n-1].ID)
		out.NextCursor = &c
	}
	return out, nil
}

// UpdateApplication changes the fields set in in (operator work).
func UpdateApplication(ctx context.Context, tx pgx.Tx, id string, in gen.ApplicationUpdate) (gen.Application, error) {
	if !ValidID(id) {
		return gen.Application{}, notFound("application", id)
	}
	var caps []string
	if in.Capabilities != nil {
		caps = strs(in.Capabilities)
	}
	var rl []byte
	if in.RateLimit != nil {
		rl = rateLimitJSON(in.RateLimit)
	}
	var status *string
	if in.Status != nil {
		s := string(*in.Status)
		status = &s
	}
	a, err := scanApplication(tx.QueryRow(ctx,
		`UPDATE applications SET capabilities = COALESCE($2, capabilities), rate_limit = COALESCE($3, rate_limit),
		 status = COALESCE($4, status) WHERE id = $1 RETURNING `+applicationColumns,
		id, caps, rl, status))
	return a, dbError(ctx, err, "application", id)
}

// ----- Agents -----

const agentColumns = "id::text, name, owner_application_id::text, scopes, approval_policy, created_at"

func scanAgent(row pgx.Row) (gen.Agent, error) {
	var a gen.Agent
	var sc []string
	var policy []byte
	if err := row.Scan(&a.ID, &a.Name, &a.OwnerApplicationID, &sc, &policy, &a.CreatedAt); err != nil {
		return a, err
	}
	a.Scopes = scopes(sc)
	_ = json.Unmarshal(policy, &a.ApprovalPolicy) // stored by CreateAgent and UpdateAgent from the same type
	return a, nil
}

func policyJSON(p *gen.ApprovalPolicy) []byte {
	if p == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(p) // a list of strings always marshals
	return b
}

// CreateAgent registers an agent owned by in.OwnerApplicationID, or by the operator when it
// is nil. Under row-level security only the current application can own it (NOT_FOUND
// otherwise); a name its owner already uses is CONFLICT.
func CreateAgent(ctx context.Context, tx pgx.Tx, in gen.AgentCreate) (gen.Agent, error) {
	id := NewID()
	if in.OwnerApplicationID != nil && !ValidID(*in.OwnerApplicationID) {
		return gen.Agent{}, notFound("application", *in.OwnerApplicationID)
	}
	a, err := scanAgent(tx.QueryRow(ctx,
		"INSERT INTO agents (id, name, owner_application_id, scopes, approval_policy) VALUES ($1, $2, $3, $4, $5) RETURNING "+agentColumns,
		id, in.Name, in.OwnerApplicationID, strs(in.Scopes), policyJSON(in.ApprovalPolicy)))
	if in.OwnerApplicationID != nil {
		return a, dbError(ctx, err, "application", *in.OwnerApplicationID)
	}
	return a, dbError(ctx, err, "agent", id)
}

// GetAgent returns one agent, or NOT_FOUND.
func GetAgent(ctx context.Context, tx pgx.Tx, id string) (gen.Agent, error) {
	if !ValidID(id) {
		return gen.Agent{}, notFound("agent", id)
	}
	a, err := scanAgent(tx.QueryRow(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = $1", id))
	return a, dbError(ctx, err, "agent", id)
}

// AgentFilter narrows ListAgents: OwnerApplicationID "" lists every visible agent.
type AgentFilter struct {
	OwnerApplicationID string
}

// ListAgents returns one page of the visible agents, oldest first.
func ListAgents(ctx context.Context, tx pgx.Tx, f AgentFilter, page Page, max int) (gen.AgentList, error) {
	after, err := DecodeCursor(page.Cursor)
	if err != nil {
		return gen.AgentList{}, err
	}
	if f.OwnerApplicationID != "" && !ValidID(f.OwnerApplicationID) {
		return gen.AgentList{Items: []gen.Agent{}}, nil
	}
	n := page.limit(max)
	rows, err := tx.Query(ctx, "SELECT "+agentColumns+` FROM agents
		WHERE ($1 = '' OR id > NULLIF($1, '')::uuid) AND ($2 = '' OR owner_application_id = NULLIF($2, '')::uuid) ORDER BY id LIMIT $3`,
		after, f.OwnerApplicationID, n+1)
	if err != nil {
		return gen.AgentList{}, dbError(ctx, err, "agent", "")
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (gen.Agent, error) { return scanAgent(r) })
	if err != nil {
		return gen.AgentList{}, dbError(ctx, err, "agent", "")
	}
	out := gen.AgentList{Items: items}
	if len(items) > n {
		out.Items = items[:n]
		c := EncodeCursor(items[n-1].ID)
		out.NextCursor = &c
	}
	return out, nil
}

// UpdateAgent changes an agent's scopes or approval policy.
func UpdateAgent(ctx context.Context, tx pgx.Tx, id string, in gen.AgentUpdate) (gen.Agent, error) {
	if !ValidID(id) {
		return gen.Agent{}, notFound("agent", id)
	}
	var sc []string
	if in.Scopes != nil {
		sc = strs(in.Scopes)
	}
	var policy []byte
	if in.ApprovalPolicy != nil {
		policy = policyJSON(in.ApprovalPolicy)
	}
	a, err := scanAgent(tx.QueryRow(ctx,
		"UPDATE agents SET scopes = COALESCE($2, scopes), approval_policy = COALESCE($3, approval_policy) WHERE id = $1 RETURNING "+agentColumns,
		id, sc, policy))
	return a, dbError(ctx, err, "agent", id)
}

// ----- Credentials -----

const credentialColumns = "id::text, principal_type, principal_id::text, prefix, scopes, expires_at, revoked_at, last_used_at" //nolint:gosec // column names, not a credential

func scanCredential(row pgx.Row) (gen.Credential, error) {
	var c gen.Credential
	var pt string
	var sc []string
	if err := row.Scan(&c.ID, &pt, &c.PrincipalID, &c.Prefix, &sc, &c.ExpiresAt, &c.RevokedAt, &c.LastUsedAt); err != nil {
		return c, err
	}
	c.PrincipalType = gen.CredentialPrincipalType(pt)
	c.Scopes = scopes(sc)
	return c, nil
}

// NewCredential is a credential to store: its secret is already an argon2id hash.
type NewCredential struct {
	PrincipalType string
	PrincipalID   string
	Prefix        string
	SecretHash    string
	Scopes        []gen.Scope
	ExpiresAt     *time.Time
}

// CreateCredential stores a credential. Under row-level security, a principal of another
// application is NOT_FOUND. A taken prefix (one chance in 36^8) is CONFLICT; issue a new one.
func CreateCredential(ctx context.Context, tx pgx.Tx, in NewCredential) (gen.Credential, error) {
	id := NewID()
	c, err := scanCredential(tx.QueryRow(ctx,
		`INSERT INTO credentials (id, principal_type, principal_id, prefix, secret_hash, scopes, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+credentialColumns,
		id, in.PrincipalType, in.PrincipalID, in.Prefix, in.SecretHash, strs(in.Scopes), in.ExpiresAt))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return c, errs.New(gen.ErrConflict, errs.WithMessage("The credential prefix is taken."), errs.WithDetail("field", "prefix"))
		}
	}
	return c, dbError(ctx, err, in.PrincipalType, in.PrincipalID)
}

// GetCredential returns one credential (never its hash), or NOT_FOUND.
func GetCredential(ctx context.Context, tx pgx.Tx, id string) (gen.Credential, error) {
	if !ValidID(id) {
		return gen.Credential{}, notFound("credential", id)
	}
	c, err := scanCredential(tx.QueryRow(ctx, "SELECT "+credentialColumns+" FROM credentials WHERE id = $1", id))
	return c, dbError(ctx, err, "credential", id)
}

// CredentialFilter narrows ListCredentials; "" matches everything visible.
type CredentialFilter struct {
	PrincipalType string
	PrincipalID   string
}

// ListCredentials returns one page of the visible credentials, oldest first.
func ListCredentials(ctx context.Context, tx pgx.Tx, f CredentialFilter, page Page, max int) (gen.CredentialList, error) {
	after, err := DecodeCursor(page.Cursor)
	if err != nil {
		return gen.CredentialList{}, err
	}
	if f.PrincipalID != "" && !ValidID(f.PrincipalID) {
		return gen.CredentialList{Items: []gen.Credential{}}, nil
	}
	n := page.limit(max)
	rows, err := tx.Query(ctx, "SELECT "+credentialColumns+` FROM credentials
		WHERE ($1 = '' OR id > NULLIF($1, '')::uuid) AND ($2 = '' OR principal_type = $2) AND ($3 = '' OR principal_id = NULLIF($3, '')::uuid)
		ORDER BY id LIMIT $4`, after, f.PrincipalType, f.PrincipalID, n+1)
	if err != nil {
		return gen.CredentialList{}, dbError(ctx, err, "credential", "")
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (gen.Credential, error) { return scanCredential(r) })
	if err != nil {
		return gen.CredentialList{}, dbError(ctx, err, "credential", "")
	}
	out := gen.CredentialList{Items: items}
	if len(items) > n {
		out.Items = items[:n]
		c := EncodeCursor(items[n-1].ID)
		out.NextCursor = &c
	}
	return out, nil
}

// RevokeCredential revokes a credential from now on; an already revoked one is returned
// unchanged.
func RevokeCredential(ctx context.Context, tx pgx.Tx, id string) (gen.Credential, error) {
	if !ValidID(id) {
		return gen.Credential{}, notFound("credential", id)
	}
	c, err := scanCredential(tx.QueryRow(ctx,
		"UPDATE credentials SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1 RETURNING "+credentialColumns, id))
	return c, dbError(ctx, err, "credential", id)
}

// CredentialLookup is a credential found by prefix, with what authentication needs about its
// principal. Application fields describe the application itself, or the one that owns the
// agent; they are empty for operators and operator-owned agents.
type CredentialLookup struct {
	ID            string
	PrincipalType string
	PrincipalID   string
	Prefix        string
	SecretHash    string
	Scopes        []gen.Scope
	ExpiresAt     *time.Time
	RevokedAt     *time.Time
	// Expired is decided by the database's clock, which every gateway process shares.
	Expired bool

	PrincipalName string // the application's or the agent's name; "" for an operator
	AgentFound    bool
	AgentScopes   []gen.Scope

	ApplicationID           string
	ApplicationStatus       string
	ApplicationCapabilities []gen.Scope
	ApplicationRateLimit    *gen.RateLimit
}

// LookupCredential finds a credential by prefix for authentication, before anyone is known,
// so it reads as the owner role. ok is false when no credential has the prefix.
func LookupCredential(ctx context.Context, pool *pgxpool.Pool, prefix string) (CredentialLookup, bool, error) {
	var l CredentialLookup
	var sc, agScopes, caps []string
	var agName, appID, appName, appStatus *string
	var rl []byte
	err := pool.QueryRow(ctx, `
		SELECT c.id::text, c.principal_type, c.principal_id::text, c.prefix, c.secret_hash, c.scopes, c.expires_at, c.revoked_at,
		       (c.expires_at IS NOT NULL AND c.expires_at <= now()),
		       ag.name, ag.scopes, app.id::text, app.name, app.status, app.capabilities, app.rate_limit
		FROM credentials c
		LEFT JOIN agents ag ON c.principal_type = 'agent' AND ag.id = c.principal_id
		LEFT JOIN applications app ON app.id = CASE WHEN c.principal_type = 'application' THEN c.principal_id ELSE ag.owner_application_id END
		WHERE c.prefix = $1`, prefix).Scan(
		&l.ID, &l.PrincipalType, &l.PrincipalID, &l.Prefix, &l.SecretHash, &sc, &l.ExpiresAt, &l.RevokedAt, &l.Expired,
		&agName, &agScopes, &appID, &appName, &appStatus, &caps, &rl)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, false, nil
	}
	if err != nil {
		return l, false, unavailable(ctx, err)
	}
	l.Scopes = scopes(sc)
	if agName != nil {
		l.AgentFound = true
		l.PrincipalName = *agName
		l.AgentScopes = scopes(agScopes)
	}
	if appID != nil {
		l.ApplicationID = *appID
		l.ApplicationStatus = *appStatus
		l.ApplicationCapabilities = scopes(caps)
		l.ApplicationRateLimit = parseRateLimit(rl)
		if l.PrincipalType == "application" {
			l.PrincipalName = *appName
		}
	}
	return l, true, nil
}

// TouchCredential records that a credential was used, at most once a minute, so requests
// don't each write a row. Failures are ignored by callers: it is bookkeeping only.
func TouchCredential(ctx context.Context, pool *pgxpool.Pool, id string) error {
	_, err := pool.Exec(ctx,
		"UPDATE credentials SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')", id)
	return err
}
