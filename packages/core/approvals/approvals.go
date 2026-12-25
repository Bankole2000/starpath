// Package approvals holds sensitive actions until an operator decides them (PRD FR-008,
// BR-003, BR-009; M2 wave contract in docs/ROADMAP.md; approval-request.v1.json). When an
// application or agent requests a sensitive action, nothing runs: a request is stored with
// the operation and a dry-run preview. An operator approves it, which runs the operation
// exactly once in the transaction that records the decision, or declines it, which runs
// nothing. A request nobody decides expires after APPROVAL_TTL_HOURS.
//
// Every request, approval and decline is audited (core/audit), refusals included.
package approvals

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/audit"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// Settings are the approval settings, each with its default (M2 wave contract).
type Settings struct {
	// TTL is how long a request waits for a decision before it expires
	// (APPROVAL_TTL_HOURS, default 24).
	TTL time.Duration
	// RequiredActions need approval when an application or agent runs them on another
	// principal's resource (APPROVAL_REQUIRED_ACTIONS, comma-separated, default
	// credentials.revoke).
	RequiredActions []string
}

// DefaultSettings are the settings with nothing set.
var DefaultSettings = Settings{TTL: 24 * time.Hour, RequiredActions: []string{audit.CredentialsRevoke}}

// actionPattern is an action name as in agent.v1.json's approval policy.
var actionPattern = regexp.MustCompile(`^[a-z]+(\.[a-z]+)+$`)

// LoadSettings reads the settings from the environment through getenv. Invalid values are
// CONFIG_INVALID, each problem listed.
func LoadSettings(getenv func(string) string) (Settings, error) {
	s := DefaultSettings
	s.RequiredActions = slices.Clone(s.RequiredActions)
	var problems []map[string]string
	if raw := strings.TrimSpace(getenv("APPROVAL_TTL_HOURS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			problems = append(problems, map[string]string{"path": "APPROVAL_TTL_HOURS", "source": "environment",
				"message": "Must be a whole number of at least 1."})
		} else {
			s.TTL = time.Duration(n) * time.Hour
		}
	}
	if raw := strings.TrimSpace(getenv("APPROVAL_REQUIRED_ACTIONS")); raw != "" {
		var actions []string
		for _, a := range strings.Split(raw, ",") {
			a = strings.TrimSpace(a)
			if !actionPattern.MatchString(a) {
				problems = append(problems, map[string]string{"path": "APPROVAL_REQUIRED_ACTIONS", "source": "environment",
					"message": "Must be action names such as credentials.revoke, separated by commas."})
				break
			}
			actions = append(actions, a)
		}
		s.RequiredActions = actions
	}
	if len(problems) > 0 {
		return s, errs.New(gen.ErrConfigInvalid, errs.WithDetail("problems", problems))
	}
	return s, nil
}

// Handler runs one kind of sensitive action. Both functions run in the requester's
// transaction (authz.InScope), so row-level security bounds them as it bounded the request,
// with the requester as it was authorized when it made the request.
type Handler struct {
	// Preview says what Run would change, without changing anything: the dry run shown to
	// the operator. It fails like Run would (e.g. NOT_FOUND), so no request is stored for an
	// action that can't run. Never secrets.
	Preview func(ctx context.Context, tx pgx.Tx, requester authz.Principal, params json.RawMessage) (map[string]any, error)
	// Run performs the action and returns what it produced, stored as the request's result.
	// When it fails, its changes roll back and the request becomes failed.
	Run func(ctx context.Context, tx pgx.Tx, requester authz.Principal, params json.RawMessage) (map[string]any, error)
}

// Service stores and decides approval requests.
type Service struct {
	pool     *pgxpool.Pool
	settings Settings
	// maxResults is SEARCH_MAX_RESULTS, the largest page List returns.
	maxResults int
	handlers   map[string]Handler
}

// New returns a Service. maxResults is SEARCH_MAX_RESULTS (authz.Settings).
func New(pool *pgxpool.Pool, s Settings, maxResults int) *Service {
	return &Service{pool: pool, settings: s, maxResults: maxResults, handlers: map[string]Handler{}}
}

// Register sets the handler that runs action once approved. Every action that can be
// requested needs one; registering an action twice or without both functions panics.
func (s *Service) Register(action string, h Handler) {
	if h.Preview == nil || h.Run == nil {
		panic("approvals: handler for " + action + " needs Preview and Run")
	}
	if _, dup := s.handlers[action]; dup {
		panic("approvals: handler for " + action + " registered twice")
	}
	s.handlers[action] = h
}

// IsSensitive reports whether p must request action instead of running it (BR-003). It is
// never true for an operator, whose own requests run directly. For an application or an
// agent it is true when:
//   - action is in APPROVAL_REQUIRED_ACTIONS and acts on another principal's resource:
//     targetOwner is the ID of the principal the target belongs to ("" when it belongs to
//     none, which counts as another's);
//   - p is an agent whose approval policy, as it is now in tx, requires action.
func (s *Service) IsSensitive(ctx context.Context, tx pgx.Tx, p authz.Principal, action, targetOwner string) (bool, error) {
	if p.Type == authz.Operator {
		return false, nil
	}
	if slices.Contains(s.settings.RequiredActions, action) && targetOwner != p.ID {
		return true, nil
	}
	if p.Type != authz.Agent {
		return false, nil
	}
	ag, err := store.GetAgent(ctx, tx, p.ID)
	if err != nil {
		return false, err
	}
	return slices.Contains(ag.ApprovalPolicy.Require, gen.Action(action)), nil
}

// NewRequest is a sensitive action p asks to run.
type NewRequest struct {
	// Action is a registered action, e.g. audit.CredentialsRevoke.
	Action string
	// Target is what it acts on, e.g. "credential:<id>".
	Target string
	// Params are what the handler needs to run it, stored as JSON. Never secrets.
	Params    any
	Interface gen.AuditRecordInterface
	RequestID string
}

// operation is what a request stores to run on approval.
type operation struct {
	Params    json.RawMessage `json:"params"`
	Requester requester       `json:"requester"`
}

// requester is the requesting principal as it was authorized.
type requester struct {
	Type          authz.PrincipalType `json:"type"`
	ID            string              `json:"id"`
	Name          string              `json:"name,omitempty"`
	ApplicationID string              `json:"applicationId,omitempty"`
	Scopes        []gen.Scope         `json:"scopes"`
}

func (r requester) principal() authz.Principal {
	return authz.Principal{Type: r.Type, ID: r.ID, Name: r.Name, ApplicationID: r.ApplicationID, Scopes: r.Scopes}
}

// Request stores a pending request for p to run in.Action, with the handler's preview, and
// audits it (approvals.request, result pending). The caller has already checked that p may
// run the action (its scopes) and that it is sensitive (IsSensitive).
func (s *Service) Request(ctx context.Context, p authz.Principal, in NewRequest) (out gen.ApprovalRequest, err error) {
	rec := audit.Record{
		PrincipalType: gen.AuditRecordPrincipalType(p.Type), PrincipalID: p.ID, Interface: in.Interface,
		Action: audit.ApprovalsRequest, ApplicationID: p.ApplicationID, RequestID: in.RequestID,
		Details: map[string]any{"action": in.Action, "target": in.Target},
	}
	defer func() { err = s.refused(ctx, p, rec, err) }()
	h, ok := s.handlers[in.Action]
	if !ok {
		return out, errs.New(gen.ErrInternal, errs.WithMessage("No approval handler is registered for %s.", in.Action))
	}
	params, err := json.Marshal(in.Params)
	if err != nil {
		return out, errs.Wrap(gen.ErrInternal, err)
	}
	snapshot := requester{Type: p.Type, ID: p.ID, Name: p.Name, ApplicationID: p.ApplicationID, Scopes: p.Scopes}
	op, err := json.Marshal(operation{Params: params, Requester: snapshot})
	if err != nil {
		return out, errs.Wrap(gen.ErrInternal, err)
	}
	iface := in.Interface
	if iface == "" {
		iface = gen.AuditRecordInterfaceRest
	}
	err = authz.InScope(ctx, s.pool, p, func(tx pgx.Tx) error {
		preview, err := h.Preview(ctx, tx, p, params)
		if err != nil {
			return err
		}
		previewJSON, err := json.Marshal(nonNil(preview))
		if err != nil {
			return errs.Wrap(gen.ErrInternal, err)
		}
		id, err := newID()
		if err != nil {
			return err
		}
		out, err = scan(tx.QueryRow(ctx, `INSERT INTO approval_requests
			(id, requested_by_type, requested_by_id, application_id, interface, action, target, operation, preview, expires_at)
			VALUES ($1, $2, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, now() + make_interval(secs => $10))
			RETURNING `+columns,
			id, string(p.Type), p.ID, p.ApplicationID, string(iface), in.Action, in.Target, op, previewJSON,
			s.settings.TTL.Seconds()))
		if err != nil {
			return dbError(ctx, err, id)
		}
		rec.Target = target(id)
		return audit.Write(ctx, tx, withResult(rec, gen.AuditRecordResultPending))
	})
	return out, err
}

// Get returns one request: any for an operator, only its own for an application or agent
// (NOT_FOUND otherwise).
func (s *Service) Get(ctx context.Context, viewer authz.Principal, id string) (gen.ApprovalRequest, error) {
	var out gen.ApprovalRequest
	if !idPattern.MatchString(id) {
		return out, notFound(id)
	}
	err := authz.InScope(ctx, s.pool, viewer, func(tx pgx.Tx) error {
		var err error
		out, err = scan(tx.QueryRow(ctx, "SELECT "+columns+" FROM approval_requests WHERE id = $1 AND ($2 = '' OR requested_by_id = $2)",
			id, ownOnly(viewer)))
		return dbError(ctx, err, id)
	})
	return out, err
}

// List returns one page of the requests viewer can see (as Get), newest first; status, when
// not "", keeps only requests with that status.
func (s *Service) List(ctx context.Context, viewer authz.Principal, status string, page store.Page) (gen.ApprovalRequestList, error) {
	out := gen.ApprovalRequestList{Items: []gen.ApprovalRequest{}}
	if status != "" && !slices.Contains(statuses, gen.ApprovalRequestStatus(status)) {
		return out, invalidParam("status", "Must be pending, approved, declined, expired or failed.")
	}
	var afterAt *time.Time
	afterID := ""
	if page.Cursor != "" {
		at, id, err := decodeCursor(page.Cursor)
		if err != nil {
			return out, err
		}
		afterAt, afterID = &at, id
	}
	n := page.Limit
	if n <= 0 {
		n = store.DefaultPageSize
	}
	if s.maxResults > 0 && n > s.maxResults {
		n = s.maxResults
	}
	err := authz.InScope(ctx, s.pool, viewer, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+columns+` FROM approval_requests
			WHERE ($1 = '' OR requested_by_id = $1) AND ($2 = '' OR `+statusSQL+` = $2)
			  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4))
			ORDER BY created_at DESC, id DESC LIMIT $5`, ownOnly(viewer), status, afterAt, afterID, n+1)
		if err != nil {
			return errs.Wrap(gen.ErrDatabaseUnavailable, err)
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (gen.ApprovalRequest, error) { return scan(row) })
		if err != nil {
			return errs.Wrap(gen.ErrDatabaseUnavailable, err)
		}
		if len(items) > n {
			items = items[:n]
			last := items[n-1]
			c := store.EncodeCursor(last.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID)
			out.NextCursor = &c
		}
		out.Items = items
		return nil
	})
	return out, err
}

// Decision is an operator's decision on a request.
type Decision struct {
	// Reason is the operator's reason, 1 to 500 characters, or nil.
	Reason    *string
	Interface gen.AuditRecordInterface
	RequestID string
}

// Approve runs the request's operation once and records the decision with its result, in
// one transaction. The decider must be an operator with approvals:decide. A request that
// was already decided or has expired is APPROVAL_ALREADY_DECIDED and nothing runs. When the
// operation fails, its changes roll back and the request is failed, with the error body as
// its result; Approve still returns the request.
func (s *Service) Approve(ctx context.Context, decider authz.Principal, id string, d Decision) (gen.ApprovalRequest, error) {
	return s.decide(ctx, decider, id, d, true)
}

// Decline records the operator's refusal; nothing runs. Its rules are Approve's.
func (s *Service) Decline(ctx context.Context, decider authz.Principal, id string, d Decision) (gen.ApprovalRequest, error) {
	return s.decide(ctx, decider, id, d, false)
}

func (s *Service) decide(ctx context.Context, decider authz.Principal, id string, d Decision, approve bool) (out gen.ApprovalRequest, err error) {
	rec := audit.Record{
		PrincipalType: gen.AuditRecordPrincipalType(decider.Type), PrincipalID: decider.ID, Interface: d.Interface,
		Action: audit.ApprovalsDecline, Target: target(id), RequestID: d.RequestID,
	}
	if approve {
		rec.Action = audit.ApprovalsApprove
	}
	// Refusals are recorded in the decider's scope until the request's application is known.
	scope := decider
	defer func() { err = s.refused(ctx, scope, rec, err) }()

	if err := decider.RequireOperator(); err != nil {
		return out, err
	}
	if err := decider.Require(gen.ScopeApprovalsDecide); err != nil {
		return out, err
	}
	if d.Reason != nil && (len([]rune(*d.Reason)) < 1 || len([]rune(*d.Reason)) > 500) {
		return out, invalidParam("/reason", "Must be 1 to 500 characters.")
	}
	if !idPattern.MatchString(id) {
		return out, notFound(id)
	}
	var op operation
	var appID *string
	err = store.InOwner(ctx, s.pool, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, "SELECT operation, application_id::text FROM approval_requests WHERE id = $1", id).Scan(&raw, &appID); err != nil {
			return dbError(ctx, err, id)
		}
		if err := json.Unmarshal(raw, &op); err != nil {
			return errs.Wrap(gen.ErrInternal, err)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	// The decision is recorded, and the operation runs, in the requester's scope, so
	// row-level security bounds it as it bounded the request.
	req := op.Requester.principal()
	if appID != nil {
		rec.ApplicationID = *appID
	}
	scope = req
	err = authz.InScope(ctx, s.pool, req, func(tx pgx.Tx) error {
		cur, err := scan(tx.QueryRow(ctx, "SELECT "+columns+" FROM approval_requests WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return dbError(ctx, err, id)
		}
		rec.Details = map[string]any{"action": cur.Action, "target": cur.Target}
		if cur.Status != gen.ApprovalRequestStatusPending {
			return errs.New(gen.ErrApprovalAlreadyDecided, errs.WithDetail("status", cur.Status))
		}
		status := gen.ApprovalRequestStatusDeclined
		var result []byte
		if approve {
			status, result, err = s.run(ctx, tx, cur.Action, req, op.Params)
			if err != nil {
				return err
			}
		}
		out, err = scan(tx.QueryRow(ctx, `UPDATE approval_requests
			SET status = $2, decided_by_type = $3, decided_by_id = $4, decided_at = now(), reason = $5, result = $6
			WHERE id = $1 RETURNING `+columns, id, string(status), string(decider.Type), decider.ID, d.Reason, result))
		if err != nil {
			return dbError(ctx, err, id)
		}
		rec.Details["status"] = string(status)
		return audit.Write(ctx, tx, withResult(rec, gen.AuditRecordResultOk))
	})
	return out, err
}

// run runs an approved operation in a savepoint of tx: its changes commit with the decision
// when it succeeds and roll back, leaving the request failed, when it fails. A missing
// handler is an error, and the request stays pending.
func (s *Service) run(ctx context.Context, tx pgx.Tx, action string, req authz.Principal, params json.RawMessage) (gen.ApprovalRequestStatus, []byte, error) {
	h, ok := s.handlers[action]
	if !ok {
		return "", nil, errs.New(gen.ErrInternal, errs.WithMessage("No approval handler is registered for %s.", action))
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return "", nil, errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	res, runErr := h.Run(ctx, sp, req, params)
	if runErr != nil {
		if err := sp.Rollback(ctx); err != nil {
			return "", nil, errs.Wrap(gen.ErrDatabaseUnavailable, err)
		}
		body, err := json.Marshal(errs.Body(runErr))
		if err != nil {
			return "", nil, errs.Wrap(gen.ErrInternal, err)
		}
		return gen.ApprovalRequestStatusFailed, body, nil
	}
	if err := sp.Commit(ctx); err != nil {
		return "", nil, errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	body, err := json.Marshal(nonNil(res))
	if err != nil {
		return "", nil, errs.Wrap(gen.ErrInternal, err)
	}
	return gen.ApprovalRequestStatusApproved, body, nil
}

// ExpireDue marks every pending request past its expiry as expired and returns how many it
// marked. Reads already show such requests as expired, and they can't be decided; this
// records it.
func (s *Service) ExpireDue(ctx context.Context) (int64, error) {
	var n int64
	err := store.InOwner(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE approval_requests SET status = 'expired' WHERE status = 'pending' AND expires_at <= now()")
		if err != nil {
			return errs.Wrap(gen.ErrDatabaseUnavailable, err)
		}
		n = tag.RowsAffected()
		return nil
	})
	return n, err
}

// refused records a refused or failed request or decision in a transaction of its own (the
// action's transaction rolled back) and returns err, joined with any error writing it.
func (s *Service) refused(ctx context.Context, scope authz.Principal, rec audit.Record, err error) error {
	if err == nil {
		return nil
	}
	result := gen.AuditRecordResultFailed
	if errs.Is(err, gen.ErrAuthForbidden) || errs.Is(err, gen.ErrNotFound) {
		result = gen.AuditRecordResultDenied
	}
	rec = withResult(rec, result)
	details := map[string]any{}
	for k, v := range rec.Details {
		details[k] = v
	}
	var e *errs.Error
	if errors.As(err, &e) {
		details["error"] = string(e.Code)
	}
	rec.Details = details
	if scope.ApplicationID != rec.ApplicationID {
		// Recorded before the request's application was known: the decider's own scope.
		rec.ApplicationID = scope.ApplicationID
	}
	// Record the refusal even if the request's context has just ended.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if werr := authz.InScope(wctx, s.pool, scope, func(tx pgx.Tx) error { return audit.Write(wctx, tx, rec) }); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

func withResult(rec audit.Record, r gen.AuditRecordResult) audit.Record {
	rec.Result = r
	return rec
}

// statusSQL is a request's status as readers see it: a pending request past its expiry is
// expired, whether or not ExpireDue has recorded it yet.
const statusSQL = `CASE WHEN status = 'pending' AND expires_at <= now() THEN 'expired' ELSE status END`

const columns = `id, requested_by_type, requested_by_id, application_id::text, interface, action, target,
	operation, preview, ` + statusSQL + `, decided_by_type, decided_by_id, decided_at, reason, result, created_at, expires_at`

var statuses = []gen.ApprovalRequestStatus{
	gen.ApprovalRequestStatusPending, gen.ApprovalRequestStatusApproved, gen.ApprovalRequestStatusDeclined,
	gen.ApprovalRequestStatusExpired, gen.ApprovalRequestStatusFailed,
}

func scan(row pgx.Row) (gen.ApprovalRequest, error) {
	var r gen.ApprovalRequest
	var byType, iface, status string
	var opJSON, previewJSON, resultJSON []byte
	var decidedType, decidedID *string
	if err := row.Scan(&r.ID, &byType, &r.RequestedBy.PrincipalID, &r.ApplicationID, &iface, &r.Action, &r.Target,
		&opJSON, &previewJSON, &status, &decidedType, &decidedID, &r.DecidedAt, &r.Reason, &resultJSON,
		&r.CreatedAt, &r.ExpiresAt); err != nil {
		return r, err
	}
	r.RequestedBy.PrincipalType = gen.PrincipalRefPrincipalType(byType)
	var op operation
	if json.Unmarshal(opJSON, &op) == nil && op.Requester.Name != "" {
		name := op.Requester.Name
		r.RequestedBy.Name = &name
	}
	i := gen.ApprovalRequestInterface(iface)
	r.Interface = &i
	r.Status = gen.ApprovalRequestStatus(status)
	r.Preview = gen.ApprovalRequestPreview{}
	_ = json.Unmarshal(previewJSON, &r.Preview) // jsonb is always a valid document
	if len(resultJSON) > 0 {
		r.Result = gen.ApprovalRequestResult{}
		_ = json.Unmarshal(resultJSON, &r.Result)
	}
	if decidedType != nil && decidedID != nil {
		r.DecidedBy = &gen.PrincipalRef{PrincipalType: gen.PrincipalRefPrincipalType(*decidedType), PrincipalID: *decidedID}
	}
	return r, nil
}

// idPattern is a request ID: apr_ and 16 lowercase hexadecimal digits.
var idPattern = regexp.MustCompile(`^apr_[0-9a-f]{16}$`)

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", errs.Wrap(gen.ErrInternal, err)
	}
	return "apr_" + hex.EncodeToString(b), nil
}

func target(id string) string { return "approval:" + id }

// ownOnly is the requester an application or agent is limited to: itself. Operators see
// every request ("").
func ownOnly(viewer authz.Principal) string {
	if viewer.Type == authz.Operator {
		return ""
	}
	return viewer.ID
}

func nonNil(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func notFound(id string) error {
	return errs.New(gen.ErrNotFound, errs.WithMessage("No approval request has this ID."), errs.WithDetail("id", id))
}

func invalidParam(path, message string) error {
	return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", []map[string]string{{"path": path, "message": message}}))
}

// dbError maps a database error: no row (including another application's) to NOT_FOUND,
// errors that are already Starpath errors unchanged, anything else to DATABASE_UNAVAILABLE.
func dbError(ctx context.Context, err error, id string) error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound(id)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrDatabaseUnavailable, err)
}

func decodeCursor(c string) (time.Time, string, error) {
	bad := invalidParam("cursor", "The cursor is not one a list returned.")
	raw, err := store.DecodeCursorKey(c)
	if err != nil {
		return time.Time{}, "", bad
	}
	at, id, ok := strings.Cut(raw, "|")
	if !ok || !idPattern.MatchString(id) {
		return time.Time{}, "", bad
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, "", bad
	}
	return t, id, nil
}
