-- M2 approval requests (docs/TECHNICAL.md, Domain and data model; approval-request.v1.json;
-- PRD FR-008, BR-003, BR-009): a sensitive action an application or agent requested, which
-- runs only once an operator approves it. Additive only.

-- +goose Up

CREATE TABLE approval_requests (
    id                text PRIMARY KEY CHECK (id ~ '^apr_[0-9a-f]{16}$'),
    requested_by_type text NOT NULL CHECK (requested_by_type IN ('application', 'agent', 'operator')),
    requested_by_id   text NOT NULL,
    -- The requester's application (its own, or its agent's owner); NULL for operator-owned
    -- agents and operators.
    application_id    uuid REFERENCES applications (id),
    interface         text NOT NULL DEFAULT 'rest' CHECK (interface IN ('rest', 'mcp', 'cli')),
    action            text NOT NULL,
    target            text NOT NULL,
    -- What runs on approval: the registered handler's parameters and the requester as it was
    -- authorized. Never secrets.
    operation         jsonb NOT NULL,
    preview           jsonb NOT NULL DEFAULT '{}',
    status            text NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'approved', 'declined', 'expired', 'failed')),
    decided_by_type   text CHECK (decided_by_type IN ('application', 'agent', 'operator')),
    decided_by_id     text,
    decided_at        timestamptz,
    reason            text CHECK (char_length(reason) BETWEEN 1 AND 500),
    result            jsonb,
    created_at        timestamptz NOT NULL DEFAULT now(),
    expires_at        timestamptz NOT NULL,
    -- A decision has a decider and a time; pending and expired requests have neither, and
    -- only approved and failed ones have a result (approval-request.v1.json).
    CHECK ((status IN ('approved', 'declined', 'failed'))
           = (decided_by_type IS NOT NULL AND decided_by_id IS NOT NULL AND decided_at IS NOT NULL)),
    CHECK (result IS NULL OR status IN ('approved', 'failed')),
    CHECK (expires_at > created_at)
);

-- Lists, newest first (GET /v1/approvals?status=), and expiry of pending requests.
CREATE INDEX approval_requests_application_created_idx ON approval_requests (application_id, created_at DESC, id DESC);
CREATE INDEX approval_requests_pending_expiry_idx ON approval_requests (expires_at) WHERE status = 'pending';

-- Row-level security (ADR-007): an application, and the agents it owns, see only the
-- application's requests.
ALTER TABLE approval_requests ENABLE ROW LEVEL SECURITY;
CREATE POLICY approval_requests_own ON approval_requests
    USING (application_id = starpath_current_application())
    WITH CHECK (application_id = starpath_current_application());

-- The application role creates requests and, when an operator decides one, records the
-- decision in the requester's own transaction (core/approvals). It can never change what a
-- request asks for: the requester, action, target, operation, preview or expiry.
GRANT SELECT, INSERT ON approval_requests TO starpath_app;
GRANT UPDATE (status, decided_by_type, decided_by_id, decided_at, reason, result) ON approval_requests TO starpath_app;

-- No Down section: migrations are forward-only (ADR-010).
