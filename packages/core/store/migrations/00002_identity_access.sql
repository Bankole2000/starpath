-- M2 identity access (docs/ROADMAP.md, M2 wave contract; ADR-007, ADR-010): what the gateway
-- needs to manage applications, agents, credentials and audit records. Additive only.

-- +goose Up

-- An agent's name is unique within its owner (agent.v1.json); operator-owned agents (no
-- application) share one namespace.
CREATE UNIQUE INDEX agents_owner_name_key ON agents (owner_application_id, name) NULLS NOT DISTINCT;

-- Audit search filters (GET /v1/audit?actor=&action=&since=&until=), newest first by id.
CREATE INDEX audit_records_principal_id_idx ON audit_records (principal_id, id DESC);
CREATE INDEX audit_records_action_idx ON audit_records (action, id DESC);
CREATE INDEX audit_records_at_idx ON audit_records (at);

-- The application role may change only what an application manages itself: an agent's name,
-- scopes and approval policy, and a credential's revocation and last use. It can never
-- rewrite a credential's principal, prefix, hash, scopes or expiry, or move an agent to
-- another owner (row-level security already refuses another application's rows). M1 granted
-- UPDATE on whole rows; these column grants replace it.
REVOKE UPDATE ON agents, credentials FROM starpath_app;
GRANT UPDATE (name, scopes, approval_policy) ON agents TO starpath_app;
GRANT UPDATE (revoked_at, last_used_at) ON credentials TO starpath_app;

-- applications stays SELECT only for starpath_app: operators create and change applications.
-- audit_records stays INSERT and SELECT only.

-- No Down section: migrations are forward-only (ADR-010).
