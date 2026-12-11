# AGENTS.md — packages/core

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this package is
- Purpose: the Go building blocks every Starpath service and the CLI share, so configuration, errors, exit codes, logs and health checks behave the same on every interface (PRD FR-005, FR-031):
  - `config`: loads `starpath.yaml` with `STARPATH_*` overrides (`config.Overrides`), validates it against `packages/contracts` config.v1.json, reports every problem with its path and source, and fills in the defaults.
  - `log`: `slog` JSON logging with service, version and request ID; redacts secret keys and registered secret values, and rounds coordinates to `LOG_COORDINATE_DECIMALS` (default 3).
  - `errs`: the error type with stable codes from `contracts/gen`, exit codes, and the error body.
  - `health`: dependency checks (PostgreSQL, PostGIS, Redis, writable folder) with timeouts, reported as status.v1.json service entries.
  - `secret`: reads `*_PASSWORD_FILE` secrets as the deployment bundle provides them.
  - `store`: pgx pool (`Open`), goose migrations embedded from `store/migrations` (`Migrate`, `Pending`, serialized by an advisory lock), and `InApplication`, which runs a transaction as the `starpath_app` role with `starpath.application_id` set, so row-level security limits it to one application's rows (ADR-007, ADR-010).
  - Later: `authz` (M2).
- Kind: shared logic
- Used by: apps/cli, apps/pipeline; from M2 apps/gateway and apps/mcp; from M6 apps/tracking.
- Stack: Go; pgx v5 for PostgreSQL; goose v3 for migrations; goccy/go-yaml for YAML; packages/contracts (by `replace` to `../contracts`).

## Rules for this package
- Packages are not deployed or versioned on their own; they ship inside the apps that use them.
- A change here affects every consumer. Run the checks of every app listed under "Used by" (README [Commands](../../README.md#commands) section), not just this package's.
- Shapes that cross an interface (configuration, error body, status) come from `packages/contracts`; change the contract there first, never a local copy here.
- Never log secrets or precise locations: log through `log.New`, register every secret you read with its `Redactor`, and keep error causes out of error bodies (`errs.Body` drops them).
- Health check details and error messages must never contain secrets or connection strings.
- Limits and timeouts are named settings with defaults (AGENTS.md, Configurable TBDs).
- Never import from an app. Never put secrets or environment-specific values here.
- Migrations: SQL files `store/migrations/NNNNN_name.sql` in goose format. A released migration is never edited: change the schema in a new, additive migration (ADR-010), and give every new application-owned table `application_id`, row-level security keyed on `starpath_current_application()`, grants to `starpath_app`, and a cross-application test in `store/store_test.go` (FR-005). `audit_records` stays INSERT and SELECT only for `starpath_app`.
- Generated files: none in this package. Integration tests use `STARPATH_TEST_DATABASE_URL` and `STARPATH_TEST_REDIS_URL` (root `.env.example`) and skip when they are unset.
