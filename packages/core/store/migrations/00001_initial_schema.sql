-- M1 schema (docs/TECHNICAL.md, Domain and data model; ADR-007, ADR-010).
-- Released migrations are additive only: change the schema in a new migration, never here.

-- +goose Up
CREATE EXTENSION IF NOT EXISTS postgis;

-- The role services take for work done on behalf of an application (store.InApplication runs
-- SET LOCAL ROLE starpath_app). It can't log in, and row-level security applies to it because
-- it owns no table. Roles are cluster-wide, so create it only if it doesn't exist yet.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'starpath_app') THEN
        CREATE ROLE starpath_app NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS;
    END IF;
END
$$;
-- +goose StatementEnd

-- The application of the current transaction, or NULL when none is set (then no
-- application-owned row is visible).
-- +goose StatementBegin
CREATE FUNCTION starpath_current_application() RETURNS uuid
    LANGUAGE sql STABLE
AS $$ SELECT NULLIF(current_setting('starpath.application_id', true), '')::uuid $$;
-- +goose StatementEnd

-- Dataset versions (R-04): immutable once written; later milestones change only status.
CREATE TABLE dataset_versions (
    id          text PRIMARY KEY CHECK (id ~ '^ds_[0-9a-f]{12}$'),
    region      text,
    source_url  text,
    sha256      text NOT NULL UNIQUE CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    size_bytes  bigint NOT NULL CHECK (size_bytes >= 0),
    licence     text NOT NULL,
    bbox        geometry(Polygon, 4326),
    imported_at timestamptz NOT NULL DEFAULT now(),
    validation  jsonb NOT NULL,
    status      text NOT NULL CHECK (status IN ('imported', 'invalid', 'published', 'retired')),
    CHECK (id = 'ds_' || left(sha256, 12))
);

-- +goose StatementBegin
CREATE FUNCTION starpath_dataset_versions_immutable() RETURNS trigger
    LANGUAGE plpgsql
AS $$
BEGIN
    IF (NEW.id, NEW.region, NEW.source_url, NEW.sha256, NEW.size_bytes, NEW.licence,
        NEW.imported_at, NEW.validation, ST_AsEWKB(NEW.bbox))
       IS DISTINCT FROM
       (OLD.id, OLD.region, OLD.source_url, OLD.sha256, OLD.size_bytes, OLD.licence,
        OLD.imported_at, OLD.validation, ST_AsEWKB(OLD.bbox)) THEN
        RAISE EXCEPTION 'dataset versions are immutable; only status may change'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER dataset_versions_immutable
    BEFORE UPDATE ON dataset_versions
    FOR EACH ROW EXECUTE FUNCTION starpath_dataset_versions_immutable();

-- Identity model (R-05..R-08): tables only in M1, used from M2.
CREATE TABLE applications (
    id           uuid PRIMARY KEY,
    name         text NOT NULL UNIQUE,
    status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'retired')),
    capabilities text[] NOT NULL DEFAULT '{}',
    rate_limit   jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE agents (
    id                   uuid PRIMARY KEY,
    name                 text NOT NULL,
    owner_application_id uuid REFERENCES applications (id),
    scopes               text[] NOT NULL DEFAULT '{}',
    approval_policy      jsonb NOT NULL DEFAULT '{}',
    created_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agents_owner_application_id_idx ON agents (owner_application_id);

CREATE TABLE credentials (
    id             uuid PRIMARY KEY,
    principal_type text NOT NULL CHECK (principal_type IN ('application', 'agent', 'operator')),
    principal_id   uuid NOT NULL,
    prefix         text NOT NULL UNIQUE,
    secret_hash    text NOT NULL,
    scopes         text[] NOT NULL DEFAULT '{}',
    expires_at     timestamptz,
    revoked_at     timestamptz,
    last_used_at   timestamptz
);
CREATE INDEX credentials_principal_idx ON credentials (principal_type, principal_id);

CREATE TABLE audit_records (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at             timestamptz NOT NULL DEFAULT now(),
    principal_type text NOT NULL CHECK (principal_type IN ('application', 'agent', 'operator')),
    principal_id   text NOT NULL,
    interface      text NOT NULL,
    action         text NOT NULL,
    target         text,
    result         text NOT NULL,
    application_id uuid,
    request_id     text,
    details        jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_records_application_at_idx ON audit_records (application_id, at);

-- Row-level security (ADR-007). It applies to starpath_app; the migration owner, which owns
-- the tables, is not restricted (operator and pipeline work).
ALTER TABLE applications ENABLE ROW LEVEL SECURITY;
CREATE POLICY applications_own ON applications
    USING (id = starpath_current_application());

ALTER TABLE agents ENABLE ROW LEVEL SECURITY;
CREATE POLICY agents_own ON agents
    USING (owner_application_id = starpath_current_application())
    WITH CHECK (owner_application_id = starpath_current_application());

ALTER TABLE credentials ENABLE ROW LEVEL SECURITY;
CREATE POLICY credentials_own ON credentials
    USING (
        (principal_type = 'application' AND principal_id = starpath_current_application())
        OR (principal_type = 'agent' AND principal_id IN (
            SELECT id FROM agents WHERE owner_application_id = starpath_current_application()))
    );

ALTER TABLE audit_records ENABLE ROW LEVEL SECURITY;
CREATE POLICY audit_records_read_own ON audit_records FOR SELECT
    USING (application_id = starpath_current_application());
CREATE POLICY audit_records_append_own ON audit_records FOR INSERT
    WITH CHECK (application_id = starpath_current_application());

-- Privileges of the application role. audit_records is append-only: INSERT and SELECT, never
-- UPDATE or DELETE. M2 adds what the identity API needs, in a new migration.
GRANT USAGE ON SCHEMA public TO starpath_app;
GRANT SELECT ON dataset_versions TO starpath_app;
GRANT SELECT ON applications TO starpath_app;
GRANT SELECT, INSERT, UPDATE ON agents, credentials TO starpath_app;
GRANT SELECT, INSERT ON audit_records TO starpath_app;

-- +goose Down
-- Released migrations are never rolled back in production (forward-only); Down exists for
-- local development only. The role is left in place: other databases on the server may use it.
DROP TABLE audit_records;
DROP TABLE credentials;
DROP TABLE agents;
DROP TABLE applications;
DROP TABLE dataset_versions;
DROP FUNCTION starpath_dataset_versions_immutable();
DROP FUNCTION starpath_current_application();
