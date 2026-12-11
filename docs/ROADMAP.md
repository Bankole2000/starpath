# Development Roadmap

Status: Approved | Owner: @Bankole2000 | Version: 1.0.2 | Last updated: 2026-12-11
References: FEATURES.md, PRD.md, DESIGN.md, TECHNICAL.md, TESTING.md, [starpath.md](../starpath.md) §5

## Milestones
This table is the source of truth for milestone names; GitHub milestones must match exactly. `scripts/setup-github.sh` reads them from here.

The milestones follow starpath.md §5 and are delivered in order: each one produces a working, documented, tested deliverable and stops for review before the next begins. M1 is the foundation milestone (the template's M0 checklist below is part of it). Each milestone delivers whole journeys from FEATURES.md and ends with the acceptance check from starpath.md.

Managing milestones: a milestone is the set of journeys in its Journeys column. To add, split or move one, edit this table (a journey belongs to at most one milestone), then run `node scripts/check-features.mjs --write`. It updates the journeys' Milestone column in FEATURES.md, fails if a feature depends on one in a later milestone, and prints what each milestone delivers. Then `bash scripts/setup-github.sh --milestones` creates new milestones on GitHub and keeps their descriptions (outcome and journeys) in step. A journey too large for one milestone is split into two journeys in FEATURES.md first.

| Milestone | Outcome | Journeys | Exit criteria |
|---|---|---|---|
| M1 - Core infrastructure and CLI foundation | An operator or agent installs, starts, diagnoses and stops Starpath on a clean host and imports a regional or synthetic dataset | J-01, J-02 | A clean host starts the stack using documented commands; health checks, migrations and dataset import pass; the CLI emits machine-readable status; smoke tests run without an AI provider (TC-000 to TC-012) |
| M2 - Gateway and MCP foundation | Applications and agents get their own scoped, audited access through REST, MCP and the CLI | J-03, J-04 | Two internal applications and an agent authenticate independently; unauthorized requests fail; a coding agent discovers and invokes a health tool; REST and MCP contract tests pass |
| M3 - Routing engine | Applications get routes, ETAs and matrices for five vehicle profiles | J-05 | Known fixture routes return valid geometry, distance and duration; vehicle restrictions and invalid inputs are tested; graph versions are identifiable |
| M4 - Maps and visual tiles | Applications display shared base maps in their own styles, with routes | J-06 | Two applications display the same base tiles with different styles; a calculated route renders correctly; attribution is visible |
| M5 - Places and geocoding | Applications geocode, search and keep private custom locations | J-07 | Known addresses resolve; custom locations are searchable; private locations cannot leak across applications |
| M6 - Live tracking | Applications track consented entities in real time | J-08 | Synthetic moving entities update an authorized client in real time; expired or unauthorized sessions cannot be accessed; retention jobs and reconnect behavior are tested |
| M7 - Atlas geographical data management | Editors change the map and publish it to routing, tiles and search, with rollback | J-09 | A synthetic new road becomes visible and routable after publication; a verified closure changes routing; invalid topology is rejected; rollback restores the previous version |
| M8 - Community contributions | Application users report map problems that are moderated and published | J-10 | A contribution progresses from submission through review to publication or rejection; private data stays private; every decision is auditable |
| M9 - Advanced geospatial services | Geofences, isochrones, map matching and multi-stop optimization | J-11 | Fixture optimization respects supported constraints; geofence events and map matching are tested; unavailable traffic data is clearly indicated |
| M10 - Agentic workflows and automation | Agents run bounded multi-step workflows with approvals and webhooks | J-12 | An agent submits a bounded workflow, inspects progress and retrieves results; sensitive actions require approval; failures and retries are observable |
| M11 - Administration and observability | Operators diagnose, inspect and recover the platform from a console | J-13 | An operator diagnoses a failed service, inspects a dataset build and restores a tested backup; logs expose no secrets or unnecessary precise locations |
| M12 - SDKs and agentic developer experience | Developers build on Starpath with SDKs, examples and a sandbox | J-14 | SDK, API and MCP contract tests pass; a starter application runs against the sandbox; versioned releases follow the compatibility policy |
| M13 - Public cloud platform (stretch) | External organizations use Starpath without self-hosting | J-15 | Defined when the stretch goal is approved |

### M1 foundation checklist
The template's foundation (M0) items, as they apply to Starpath's M1. Apps not needed in M1 (gateway, mcp, tracking, console) are created in the milestone that first needs them, not as empty skeletons.
- [x] Go workspace and toolchain versions pinned (ADR-001, ADR-003); `apps/cli`, `apps/pipeline`, `packages/contracts`, `packages/core` and `infra/` created from `templates/`.
- [x] The pipeline answers a health check that includes PostGIS and Redis, with request IDs in logs and the standard error body (TECHNICAL.md, Error handling).
- [x] Local defaults (TECHNICAL.md, Local development): uncommon ports, `127.0.0.1`, trust-auth PostGIS in `docker-compose.yml` (from `docker-compose.yml.example`), a gitignored `docker-compose.override.yml`.
- [x] Each app's `.env.example` documents every variable; `starpath.example.yaml` documents every configuration setting.
- [x] CORS: N/A in M1 (no HTTP API yet); added with the gateway in M2.
- [x] Generated contracts (JSON Schemas for CLI output and errors, Go types) are committed, with checks that fail when they are out of date. Generators write their own output files.
- [x] API client collection: N/A in M1 (no HTTP API); added with the gateway in M2.
- [x] CI runs per app with path filters and one required `ci-ok` check; Dependabot configured.
- [ ] TC-000: on a fresh clone, every README step and command works and `starpath status` shows every service healthy. No browser check is needed in M1 (no web client).

### M1 wave contract
Interfaces the M1 tasks share, so tasks in one wave can run in parallel. Changing one needs the owner's agreement.
- **Configuration file** `starpath.yaml` (schema `packages/contracts/schemas/config.v1.json`): `deployment.name`, `deployment.dataDir`, `network.bindAddress`, `postgres.{image,port}`, `redis.{image,port}`, `dataset.{region,sourceUrl,checksumUrl,licence}`, `logging.level`. Secrets live in `secrets/` beside it (mode 0600), never in the YAML.
- **Error body** (`schemas/error.v1.json`): `{ "error": { "code": "DATASET_CHECKSUM_MISMATCH", "message": "…", "hint": "…", "details": {} } }`. Codes are UPPER_SNAKE_CASE, stable and listed in `packages/contracts/errors.md`.
- **CLI exit codes:** 0 success; 1 general failure; 2 usage or invalid configuration; 3 a dependency (Docker, Compose) is missing or unusable; 4 a service is unhealthy; 5 approval required (from M2); 6 timeout; 130 interrupted.
- **Status output** (`schemas/status.v1.json`): `{ "deployment": "…", "healthy": true, "services": [ { "name": "postgres", "state": "running", "health": "healthy", "version": "…", "checks": [ { "name": "…", "ok": true, "detail": "…" } ] } ] }`.
- **Pipeline commands** run by the CLI in local bootstrap mode through `docker compose run --rm pipeline <command> --json`: `migrate up`, `data import [--synthetic] [--source-url URL --checksum-url URL]`, `data versions`, `data validate <version>`, `health`. Each prints one JSON document on stdout (the result, or the error body) and logs on stderr.
- **Dataset version** (`schemas/dataset-version.v1.json`): `id` (`ds_` + first 12 hex chars of the SHA-256), `region`, `sourceUrl`, `sha256`, `sizeBytes`, `licence`, `bbox` [minLon, minLat, maxLon, maxLat], `importedAt`, `validation` { `ok`, `nodes`, `ways`, `relations`, `problems`[] }.
- **Database schema** (migrations in `packages/core/store/migrations`): `dataset_versions`, and the initial identity model `applications`, `agents`, `credentials`, `audit_records` (tables only in M1; used from M2).

## Work breakdown
M1 only; later milestones are broken down when they are planned. Tasks without features are Platform work (docs/GITHUB.md).

| Task key | Outcome | App | Features | Requirement IDs | Tests | Milestone | Depends on | Priority | Issue |
|---|---|---|---|---|---|---|---|---|---|
| TASK-001 | Go workspace, Taskfile, lint configuration, `.gitignore`, editor settings; CI, Dependabot and docker-compose renamed from `.example` and working | repo | Platform | Platform | TC-000 | M1 | None | High | [#3](https://github.com/Bankole2000/starpath/issues/3) |
| TASK-002 | `packages/core`: configuration loading and validation, structured JSON logging with request IDs, error model with stable codes, health-check primitives | packages | FT-002, FT-007, FT-008 | FR-001, FR-002 | TC-001, TC-005, TC-006 | M1 | TASK-001 | High | [#4](https://github.com/Bankole2000/starpath/issues/4) |
| TASK-003 | `packages/contracts`: JSON Schemas for configuration, error body, status and dataset version; generated Go types with an out-of-date check; error code list | packages | FT-004, FT-008 | FR-002 | TC-005 | M1 | TASK-001 | High | [#5](https://github.com/Bankole2000/starpath/issues/5) |
| TASK-004 | Migrations for `dataset_versions` and the initial identity model (applications, agents, credentials, audit records), with row-level isolation by application (ADR-007) | packages | FT-009, FT-012 | FR-003, FR-005 | TC-003, TC-007 | M1 | TASK-002 | High | [#6](https://github.com/Bankole2000/starpath/issues/6) |
| TASK-005 | `infra/compose`: Compose bundle with PostGIS, Redis and the pipeline on a private network; pinned images, health checks, persistent volumes, secrets as files; no database or Redis port published outside the host | infra | Platform | FR-032 | TC-012 | M1 | TASK-001 | High | [#7](https://github.com/Bankole2000/starpath/issues/7) |
| TASK-006 | Pipeline service: container image, `migrate up` and `health` commands (PostGIS, Redis, PostGIS extensions) | pipeline | FT-007 | FR-002 | TC-006 | M1 | TASK-002, TASK-003, TASK-004 | High | [#8](https://github.com/Bankole2000/starpath/issues/8) |
| TASK-007 | Pipeline dataset import: download with resume, checksum verification, PBF validation (counts, bounding box), atomic version record; stable errors and no partial version | pipeline | FT-009, FT-011, FT-012, FT-013 | FR-003 | TC-008, TC-009, TC-010 | M1 | TASK-006 | High | [#9](https://github.com/Bankole2000/starpath/issues/9) |
| TASK-008 | Synthetic dataset: a small generated town (roads with one-way and restrictions, addresses, POIs) committed under `fixtures/`, with its generator, imported offline | pipeline | FT-010 | FR-003 | TC-007 | M1 | TASK-006 | High | [#10](https://github.com/Bankole2000/starpath/issues/10) |
| TASK-009 | CLI foundation: command tree, global flags (`--json`, `--non-interactive`, `--dry-run`, `--timeout`, `--verbose`, `--quiet`, `--profile`), exit codes, structured errors, shell completion, machine-readable command docs | cli | FT-008 | FR-002 | TC-005 | M1 | TASK-002, TASK-003 | High | [#11](https://github.com/Bankole2000/starpath/issues/11) |
| TASK-010 | `starpath init`, `config validate` and `doctor` | cli | FT-001, FT-002 | FR-001 | TC-001, TC-002 | M1 | TASK-009, TASK-005 | High | [#12](https://github.com/Bankole2000/starpath/issues/12) |
| TASK-011 | `starpath up`, `status`, `logs` and `down` over Docker Compose, with migrations on `up` | cli | FT-003, FT-004, FT-005, FT-006 | FR-001, FR-002 | TC-003, TC-004, TC-005, TC-006 | M1 | TASK-010, TASK-006 | High | [#13](https://github.com/Bankole2000/starpath/issues/13) |
| TASK-012 | `starpath data import`, `data versions` and `data validate` | cli | FT-009, FT-010, FT-011, FT-012, FT-013 | FR-003 | TC-007, TC-008, TC-009, TC-010 | M1 | TASK-011, TASK-007, TASK-008 | High | [#14](https://github.com/Bankole2000/starpath/issues/14) |
| TASK-013 | Smoke test suite (`task smoke`): clean start with the synthetic dataset, no AI provider; setup and troubleshooting runbook | repo | Platform | Platform | TC-000, TC-011 | M1 | TASK-012 | High | [#15](https://github.com/Bankole2000/starpath/issues/15) |

## Planning rules
- Plan only the next useful milestone in detail; split large tasks. FEATURES.md is the whole map; tasks are created only for the next slice.
- Plan from approved features (FEATURES.md, status `approved`) and their requirements, never from features that are only proposed.
- Each task belongs to one app (or `packages`/`infra`/`repo`). A feature spanning apps becomes one task per app, ordered infrastructure → contract → servers → clients (see GITHUB.md, Multi-app work).
- Tasks that build on a shared interface several tasks use (an api contract, a shared UI component): write the interface down in the milestone's parent issue first ("wave contract"), so the tasks can run in parallel.
- Mobile releases include store review time, and desktop releases need signing certificates and store accounts that can take days to weeks to obtain (see DEPLOYMENT.md). Start those early enough for the launch milestone.
- Set up the release workflow and each app's release environment before its first release, not during it.
- Map every implementation issue to feature IDs, requirement IDs and acceptance tests (TC IDs).
- Record dependencies and issue URLs; GitHub is the source of truth for task status.
- Reconcile scope changes with FEATURES.md and the approved PRD before generating new tasks.

## Approval
Revision 0.2 approved by the owner (reviewer name not set in the review file) on 2026-12-10 (docs/reviews/2026-12-10-ROADMAP.md, docs/reviews/2026-12-10-ROADMAP-2.md); recorded as version 1.0.
