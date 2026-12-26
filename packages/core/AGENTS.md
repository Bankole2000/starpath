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
    From M2 it also holds the identity store: applications, agents and credentials on a caller's transaction (`InOwner` for operator work), `LookupCredential` for authentication, and opaque ID cursors for lists (`Page`).
  - `authz` (M2): principals and the M2 scopes; the grant rules (`CheckGrant`: an application's credentials and agents within its capabilities, an agent's credentials within its scopes, `approvals:decide` never granted, and no one grants a scope they don't hold; `CheckApprovalPolicy`: agents never set approval policies); credentials `sp_<op|app|agt>_<prefix>_<secret>` (`NewToken`, `IssueCredential`, argon2id `HashSecret`); `Authenticator`, which reads the credential row on every request and caches only verification results; `EnsureOperator` for `secrets/operator_token`; the Redis token bucket `Limiter`; `InScope`, which runs work under row-level security for an application's principals; and `Audited`, which writes an action's audit record in its transaction (and a refusal in its own). Settings: `CREDENTIAL_DEFAULT_TTL_DAYS`, `RATE_LIMIT_DEFAULT_RPS`, `RATE_LIMIT_DEFAULT_BURST`, `SEARCH_MAX_RESULTS`, `CREDENTIAL_VERIFY_CACHE_SIZE` (`LoadSettings`).
  - `audit` (M2): writes audit records (`Write`) and searches them newest first (`Search`); the action names of M2.
  - `approvals` (M2): approval requests (`Service`): `Request` stores a sensitive action with its handler's dry-run preview and runs nothing; `Approve` runs the registered `Handler` exactly once, in the requester's scope and in the transaction that records the decision (a failed operation rolls back and leaves the request `failed`); `Decline`; `Get` and `List` (operators see every request, applications and agents only their own); `ExpireDue`; `IsSensitive` (`APPROVAL_REQUIRED_ACTIONS` on another principal's resource, plus an agent's `approval_policy`). Only operators with `approvals:decide` decide; every request, decision and refusal is audited. Settings: `APPROVAL_TTL_HOURS`, `APPROVAL_REQUIRED_ACTIONS` (`LoadSettings`).
- Kind: shared logic
- Used by: apps/cli, apps/pipeline; from M2 apps/gateway and apps/mcp; from M6 apps/tracking.
- Stack: Go; pgx v5 for PostgreSQL; goose v3 for migrations; goccy/go-yaml for YAML; go-redis v9 for the rate limiter; golang.org/x/crypto for argon2id; packages/contracts (by `replace` to `../contracts`).

## Rules for this package
- Packages are not deployed or versioned on their own; they ship inside the apps that use them.
- A change here affects every consumer. Run the checks of every app listed under "Used by" (README [Commands](../../README.md#commands) section), not just this package's.
- Shapes that cross an interface (configuration, error body, status) come from `packages/contracts`; change the contract there first, never a local copy here.
- Never log secrets or precise locations: log through `log.New`, register every secret you read with its `Redactor`, and keep error causes out of error bodies (`errs.Body` drops them).
- Health check details and error messages must never contain secrets or connection strings.
- Limits and timeouts are named settings with defaults (AGENTS.md, Configurable TBDs).
- Never import from an app. Never put secrets or environment-specific values here.
- Migrations: SQL files `store/migrations/NNNNN_name.sql` in goose format. A released migration is never edited: change the schema in a new, additive migration (ADR-010), and give every new application-owned table `application_id`, row-level security keyed on `starpath_current_application()`, grants to `starpath_app`, and a cross-application test in `store/store_test.go` (FR-005). `audit_records` stays INSERT and SELECT only for `starpath_app`, and `applications` SELECT only; `starpath_app` updates only the columns 00002 and 00003 grant. Authorization checks live in `authz` and are never repeated by hand in an app; time comparisons that decide access (credential expiry) use the database's clock.
- Generated files: none in this package. Integration tests (`internal/testdb`) use `STARPATH_TEST_DATABASE_URL` and `STARPATH_TEST_REDIS_URL` (root `.env.example`) and skip when they are unset.
