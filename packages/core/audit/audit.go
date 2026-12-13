// Package audit writes and searches the append-only audit records (PRD FR-006; M2 wave
// contract in docs/ROADMAP.md). A record is written in the transaction of the action it
// describes, so both commit or roll back together.
package audit

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// The privileged actions of M2 (M2 wave contract).
const (
	ApplicationsCreate = "applications.create"
	ApplicationsUpdate = "applications.update"
	AgentsCreate       = "agents.create"
	AgentsUpdate       = "agents.update"
	CredentialsCreate  = "credentials.create"
	CredentialsRevoke  = "credentials.revoke"
	ApprovalsRequest   = "approvals.request"
	ApprovalsApprove   = "approvals.approve"
	ApprovalsDecline   = "approvals.decline"
)

// Record is one audit record to write. ApplicationID is the application the action belongs
// to: the actor's for an application or an agent it owns ("" otherwise).
type Record struct {
	PrincipalType gen.AuditRecordPrincipalType
	PrincipalID   string
	Interface     gen.AuditRecordInterface
	Action        string
	Target        string
	Result        gen.AuditRecordResult
	ApplicationID string
	RequestID     string
	// Details are action-specific facts; never secrets.
	Details map[string]any
}

// Interface returns the interface named by an X-Starpath-Interface value: rest, mcp or cli,
// and rest for anything else.
func Interface(header string) gen.AuditRecordInterface {
	switch gen.AuditRecordInterface(header) {
	case gen.AuditRecordInterfaceMcp, gen.AuditRecordInterfaceCli:
		return gen.AuditRecordInterface(header)
	}
	return gen.AuditRecordInterfaceRest
}

// Write appends r in tx. Under row-level security the record must belong to the current
// application.
func Write(ctx context.Context, tx pgx.Tx, r Record) error {
	if r.Interface == "" {
		r.Interface = gen.AuditRecordInterfaceRest
	}
	details := []byte("{}")
	if len(r.Details) > 0 {
		b, err := json.Marshal(r.Details)
		if err != nil {
			return errs.Wrap(gen.ErrInternal, err)
		}
		details = b
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit_records
		(principal_type, principal_id, interface, action, target, result, application_id, request_id, details)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, NULLIF($7, '')::uuid, NULLIF($8, ''), $9)`,
		string(r.PrincipalType), r.PrincipalID, string(r.Interface), r.Action, r.Target, string(r.Result),
		r.ApplicationID, r.RequestID, details)
	if err != nil {
		return errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	return nil
}

// Filter selects audit records: each field that is set must match. Since and Until bound
// the record's time (inclusive, exclusive).
type Filter struct {
	Actor  string
	Action string
	Since  *time.Time
	Until  *time.Time
}

// Search returns one page of the visible records that match f, newest first. max is
// SEARCH_MAX_RESULTS.
func Search(ctx context.Context, tx pgx.Tx, f Filter, page store.Page, max int) (gen.AuditRecordList, error) {
	before := int64(0)
	if page.Cursor != "" {
		raw, err := decodeCursor(page.Cursor)
		if err != nil {
			return gen.AuditRecordList{}, err
		}
		before = raw
	}
	n := page.Limit
	if n <= 0 {
		n = store.DefaultPageSize
	}
	if max > 0 && n > max {
		n = max
	}
	rows, err := tx.Query(ctx, `SELECT id, at, principal_type, principal_id, interface, action, target, result,
		application_id::text, request_id, details FROM audit_records
		WHERE ($1 = 0 OR id < $1) AND ($2 = '' OR principal_id = $2) AND ($3 = '' OR action = $3)
		  AND ($4::timestamptz IS NULL OR at >= $4) AND ($5::timestamptz IS NULL OR at < $5)
		ORDER BY id DESC LIMIT $6`, before, f.Actor, f.Action, f.Since, f.Until, n+1)
	if err != nil {
		return gen.AuditRecordList{}, errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	items, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return gen.AuditRecordList{}, errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	out := gen.AuditRecordList{Items: items}
	if len(items) > n {
		out.Items = items[:n]
		c := store.EncodeCursor(strconv.Itoa(items[n-1].ID))
		out.NextCursor = &c
	}
	return out, nil
}

func scan(row pgx.CollectableRow) (gen.AuditRecord, error) {
	var r gen.AuditRecord
	var id int64
	var pt, iface, result string
	var details []byte
	if err := row.Scan(&id, &r.At, &pt, &r.PrincipalID, &iface, &r.Action, &r.Target, &result,
		&r.ApplicationID, &r.RequestID, &details); err != nil {
		return r, err
	}
	r.ID = int(id)
	r.PrincipalType = gen.AuditRecordPrincipalType(pt)
	r.Interface = gen.AuditRecordInterface(iface)
	r.Result = gen.AuditRecordResult(result)
	r.Details = gen.AuditRecordDetails{}
	_ = json.Unmarshal(details, &r.Details) // jsonb is always a valid document
	return r, nil
}

func decodeCursor(c string) (int64, error) {
	bad := errs.New(gen.ErrValidationFailed, errs.WithDetail("problems",
		[]map[string]string{{"path": "cursor", "message": "The cursor is not one a list returned."}}))
	raw, err := store.DecodeCursorKey(c)
	if err != nil {
		return 0, bad
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, bad
	}
	return n, nil
}

