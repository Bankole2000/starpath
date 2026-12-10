"""Builds docs/plans/m1.json, the M1 milestone plan for `scripts/agent plan --file`.

Run: python docs/plans/build_m1.py   (writes docs/plans/m1.json next to this file)
"""
import json
import os

DOD = "See docs/TESTING.md. Human approval is recorded in the Project's Human Review field, not in this body."


def body(ids, app, objective, reqs, criteria, out_of_scope, deps, testing):
    lines = [
        "## Task key, feature, requirement and test IDs", ids, "",
        "## App", app, "",
        "## Objective and context", objective, "",
        "## Requirements", *[f"- {r}" for r in reqs], "",
        "## Acceptance criteria", *[f"- [ ] {c}" for c in criteria], "",
        "## Out of scope and constraints", out_of_scope, "",
        "## Dependencies", deps, "",
        "## Testing", testing, "",
        "## Definition of done", DOD, "",
    ]
    return "\n".join(lines)


CONTRACT = "the M1 wave contract in docs/ROADMAP.md"
tasks = []


def task(key, title, app, kind, priority, complexity, blocked, **kw):
    tasks.append({
        "key": key, "title": title, "priority": priority, "complexity": complexity,
        "blockedBy": blocked, "labels": [kind, f"app:{app}"], "body": body(app=app, **kw),
    })


task("TASK-001", "Go workspace, Taskfile, lint config and CI enabled", "repo", "type:chore", "High", "Medium", [],
     ids="TASK-001 / Platform",
     objective="Give every later M1 task a working toolchain: one Go workspace, cross-platform task runner and CI that runs per app. ADR-001 and ADR-003 in docs/TECHNICAL.md.",
     reqs=["`go.work` at the repository root (Go version: current stable, verified and pinned in the workspace and each module)",
           "`Taskfile.yml` with `test`, `lint`, `build`, `generate`, `generate:check` and `smoke` tasks that loop over the Go modules in the workspace",
           "`.golangci.yml` with the repository lint configuration; `.gitignore` for Go, Node, `bin/`, `.env`, deployment `secrets/` and `docker-compose.override.yml`; `.editorconfig`",
           "Rename `.github/workflows/ci.yml.example` to `ci.yml`, `.github/dependabot.yml.example` to `dependabot.yml` and `docker-compose.yml.example` to `docker-compose.yml`; keep only the jobs, ecosystems and services whose apps exist (cli, pipeline, packages, infra), with PostGIS and Redis on 127.0.0.1:15432 and 127.0.0.1:16379",
           "README Commands and Local development updated to match the real commands"],
     criteria=["`task test`, `task lint` and `task build` run on Linux, macOS and Windows with an empty workspace and succeed",
               "CI runs on the PR, with the `ci-ok` job passing",
               "`docker compose up -d` starts PostGIS and Redis on 127.0.0.1 only"],
     out_of_scope="No application code; the release workflow stays `.example` until the first CLI release.",
     deps="None",
     testing="Run each task locally on at least Windows (Git Bash) and Linux (CI); report results in the PR.")

task("TASK-002", "packages/core: config, logging, errors and health checks", "packages", "type:feature", "High", "Medium", ["TASK-001"],
     ids="TASK-002 / FT-002, FT-007, FT-008 / FR-001, FR-002 / TC-001, TC-005, TC-006",
     objective="Shared Go building blocks that the CLI and pipeline use so that configuration, errors, exit codes, logs and health checks behave identically everywhere (FR-005, FR-031).",
     reqs=["Create `packages/core` from `templates/package/` (AGENTS.md: consumers cli, pipeline; later gateway, mcp, tracking)",
           "`config`: load `starpath.yaml` plus `STARPATH_*` environment overrides; validate against `packages/contracts` config schema; report every error with its path",
           "`log`: `slog` JSON handler with service, version and request ID; redaction of secrets and of coordinates beyond `LOG_COORDINATE_DECIMALS` (default 3)",
           "`errs`: error type with stable code, message, hint and details; mapping to the CLI exit codes in " + CONTRACT,
           "`health`: dependency checks for PostgreSQL and Redis with timeouts, producing the status service entry of " + CONTRACT],
     criteria=["Invalid configuration yields one error per problem with its YAML path (unit tests)",
               "Secrets and precise coordinates never appear in log output (unit tests with known secrets)",
               "Each error code maps to the documented exit code (table test)",
               "Health checks report unhealthy within their timeout when PostgreSQL or Redis is unreachable"],
     out_of_scope="No authorization (`authz` arrives in M2). No store or migrations (TASK-004).",
     deps="TASK-001. Uses the schemas of TASK-003 through the wave contract; until TASK-003 merges, validate against the contract as written in docs/ROADMAP.md.",
     testing="Unit tests for each module; integration test of health checks against the CI PostGIS and Redis.")

task("TASK-003", "packages/contracts: JSON Schemas, error codes and generated Go types", "packages", "type:feature", "High", "Small", ["TASK-001"],
     ids="TASK-003 / FT-004, FT-008 / FR-002 / TC-005",
     objective="One source for every M1 interface shape so the CLI and pipeline cannot drift apart (ADR-009).",
     reqs=["Create `packages/contracts` from `templates/package/`",
           "JSON Schema 2020-12 files `schemas/config.v1.json`, `error.v1.json`, `status.v1.json`, `dataset-version.v1.json` exactly as in " + CONTRACT,
           "`errors.md` listing every M1 error code with meaning, hint and exit code",
           "Go types generated into `gen/` by `task generate`, which writes its own output files; `task generate:check` fails when they are out of date"],
     criteria=["Schemas validate the examples in `examples/` and reject invalid ones (tests)",
               "`task generate:check` passes on a clean checkout and fails after a schema edit without regeneration",
               "Every error code used in M1 is listed in `errors.md`"],
     out_of_scope="No OpenAPI or MCP schemas yet (M2).",
     deps="TASK-001",
     testing="Schema tests with valid and invalid examples; generator check in CI.")

task("TASK-004", "Migrations for dataset versions and the initial identity model", "packages", "type:feature", "High", "Medium", ["TASK-002"],
     ids="TASK-004 / FT-009, FT-012 / FR-003, FR-005 / TC-003, TC-007",
     objective="The M1 database schema: dataset versions, and the identity model starpath.md asks M1 to define (used from M2). ADR-007, ADR-010.",
     reqs=["`packages/core/store`: pgx connection helper and goose migrations embedded with `embed.FS`",
           "Tables `dataset_versions`, `applications`, `agents`, `credentials`, `audit_records` as in docs/TECHNICAL.md, Domain and data model; PostGIS extension enabled",
           "Row-level security policies on application-owned tables keyed on `current_setting('starpath.application_id')`; `audit_records` INSERT and SELECT only for the application role",
           "A transaction helper that sets the application ID for the transaction"],
     criteria=["Migrations apply to an empty database and are idempotent on re-run",
               "A test inserts rows for two applications and proves each sees only its own through RLS",
               "UPDATE and DELETE on `audit_records` fail for the application role"],
     out_of_scope="No identity API or CLI commands (M2). Migrations must stay additive once released.",
     deps="TASK-002",
     testing="Integration tests against the CI PostGIS service.")

task("TASK-005", "infra/compose: deployment bundle with PostGIS, Redis and pipeline", "infra", "type:chore", "High", "Medium", ["TASK-001"],
     ids="TASK-005 / Platform / FR-032 / TC-012",
     objective="The Docker Compose deployment bundle the CLI writes out and starts (ADR-002).",
     reqs=["Create `infra/` from `templates/infra/`; `infra/compose/compose.yaml`, `.env.example` and `starpath.example.yaml`",
           "Services `postgres` (PostGIS), `redis` and `pipeline` on a private network, images pinned by digest (verify current versions and the Redis licence first), health checks, named volumes for database and `data/`",
           "Passwords as Compose secrets read from `secrets/` files; no database or Redis port published on the host",
           "`restart: unless-stopped` for the deployment bundle (the dev `docker-compose.yml` keeps `no`)"],
     criteria=["`docker compose config --quiet` passes in CI",
               "With the bundle running, the host publishes no PostGIS or Redis port (TC-012)",
               "No secret value appears in `compose.yaml` or the example files"],
     out_of_scope="No Valhalla, tiles, geocoder or gateway services (later milestones). No cloud resources.",
     deps="TASK-001",
     testing="CI validation job; manual check of published ports reported in the PR.")

task("TASK-006", "Pipeline service: image, migrate and health commands", "pipeline", "type:feature", "High", "Medium", ["TASK-002", "TASK-003", "TASK-004"],
     ids="TASK-006 / FT-007 / FR-002 / TC-006",
     objective="The pipeline worker exists, can migrate the database and reports its health including dependencies.",
     reqs=["`apps/pipeline` exists with its AGENTS.md, CHANGELOG.md and example configuration (from `templates/app/`); add the Go module",
           "`cmd/pipeline` with `migrate up` and `health`, each printing one JSON document on stdout (" + CONTRACT + ") and logs on stderr",
           "Dockerfile building a small non-root image",
           "Health covers PostgreSQL, PostGIS extension, Redis and the data directory"],
     criteria=["`pipeline migrate up` applies all migrations and reports the current version",
               "`pipeline health` exits 4 and names the failing check when Redis is down (TC-006)",
               "Output validates against the contract schemas"],
     out_of_scope="No dataset commands (TASK-007).",
     deps="TASK-002, TASK-003, TASK-004",
     testing="Unit tests for command output; integration tests with PostGIS and Redis in CI.")

task("TASK-007", "Pipeline dataset import, versions and validation", "pipeline", "type:feature", "High", "Large", ["TASK-006"],
     ids="TASK-007 / FT-009, FT-011, FT-012, FT-013 / FR-003 / TC-008, TC-009, TC-010",
     objective="Import a configurable regional OSM extract as an immutable, verified dataset version (ADR-008).",
     reqs=["`data import --source-url URL --checksum-url URL` (defaults from configuration): download with resume and `DATASET_DOWNLOAD_TIMEOUT` (default 2h), SHA-256/MD5 verification against the published checksum",
           "PBF validation with paulmach/osm: node, way and relation counts and bounding box; empty extracts rejected",
           "Atomic write: file verified, moved into `data/sources/<id>.osm.pbf`, then the row inserted in one transaction; nothing left behind on failure",
           "`data versions` and `data validate <id>` commands",
           "Error codes DATASET_DOWNLOAD_FAILED, DATASET_CHECKSUM_MISMATCH, DATASET_INVALID, DATASET_EMPTY, DATASET_ALREADY_IMPORTED, DATASET_NOT_FOUND"],
     criteria=["TC-008: import from a local HTTP fixture server records every field; an interrupted download resumes to the same checksum",
               "TC-009: wrong checksum, truncated and empty files fail with their codes and leave no row or file",
               "TC-010: versions lists the import; validate detects a corrupted stored file"],
     out_of_scope="No graph, tile or index builds (M3–M5). Tests never download from the internet.",
     deps="TASK-006",
     testing="Unit tests with `httptest` fixture server; integration tests against PostGIS.")

task("TASK-008", "Synthetic dataset and generator", "pipeline", "type:feature", "High", "Medium", ["TASK-006"],
     ids="TASK-008 / FT-010 / FR-003 / TC-007",
     objective="A small, offline, synthetic town for development, tests and smoke checks; no real data.",
     reqs=["A generator (Go, under `apps/pipeline/cmd/synthgen`) writing a small OSM PBF: a road grid with one-way streets, a turn restriction, a height-limited road, addresses, entrances and a few POIs",
           "The generated file and its checksum committed under `fixtures/synthetic/`, with a README describing what it contains for later routing and geocoding fixtures",
           "`pipeline data import --synthetic` imports it offline with licence `CC0-1.0 (synthetic)`"],
     criteria=["TC-007: offline import records one version with the fixture's checksum and bounding box",
               "Re-running the generator reproduces the committed file byte for byte"],
     out_of_scope="No real place names or coordinates of real people's homes.",
     deps="TASK-006",
     testing="Generator determinism test; import integration test.")

task("TASK-009", "CLI foundation: command tree, global flags, output and exit codes", "cli", "type:feature", "High", "Medium", ["TASK-002", "TASK-003"],
     ids="TASK-009 / FT-008 / FR-002 / TC-005",
     objective="The `starpath` binary with the conventions in docs/DESIGN.md that every command shares.",
     reqs=["`apps/cli` exists with its AGENTS.md (from `templates/app/`); add the Go module and a Cobra command tree with `version`, `completion` and `docs --json` (machine-readable command documentation)",
           "Global flags: `--json`, `--non-interactive`, `--dry-run`, `--timeout`, `--verbose`, `--quiet`, `--profile`, `--config`",
           "Output helpers: exactly one JSON document on stdout with `--json`, diagnostics on stderr, no colour without a TTY or with NO_COLOR",
           "Errors printed as the contract error body and mapped to exit codes; prompts only on a TTY without `--non-interactive`"],
     criteria=["TC-005 for `version` and an invalid command",
               "Golden-file tests for `--help` and `docs --json`",
               "Builds for linux, darwin and windows (amd64, arm64) in CI"],
     out_of_scope="No deployment commands (TASK-010, TASK-011). No remote profiles (M2).",
     deps="TASK-002, TASK-003",
     testing="Unit and golden-file tests; cross-compilation in CI.")

task("TASK-010", "starpath init, config validate and doctor", "cli", "type:feature", "High", "Medium", ["TASK-009", "TASK-005"],
     ids="TASK-010 / FT-001, FT-002 / FR-001 / TC-001, TC-002",
     objective="An operator can create a deployment and find out what is wrong with the host or configuration before starting it.",
     reqs=["`init [--name] [--dir] [--force]`: writes `starpath.yaml`, `compose.yaml` (embedded from infra/compose) and `secrets/` with generated passwords (mode 0600 where the OS supports it); refuses to overwrite without `--force`",
           "`config validate`: schema validation with every error and its path; exit 2 on errors",
           "`doctor`: Docker running, Compose v2 present, required ports free, free disk and memory against configurable minimums, configuration valid; each problem with a fix; exit 3 for Docker or Compose problems, 1 for others"],
     criteria=["TC-001 passes", "TC-002 passes, with a fake Docker runner in unit tests", "`--json` output validates against the contract schemas"],
     out_of_scope="Does not start anything (TASK-011).",
     deps="TASK-009, TASK-005",
     testing="Unit tests with a fake command runner and temp directories; one integration test on a CI runner with Docker.")

task("TASK-011", "starpath up, status, logs and down", "cli", "type:feature", "High", "Large", ["TASK-010", "TASK-006"],
     ids="TASK-011 / FT-003, FT-004, FT-005, FT-006 / FR-001, FR-002 / TC-003, TC-004, TC-005, TC-006",
     objective="Start, inspect and stop a deployment from the CLI in local bootstrap mode.",
     reqs=["`up [--wait] [--timeout]`: `docker compose up -d`, then `pipeline migrate up`, then waits for every health check; on failure names the service and shows its last log lines",
           "`status`: per-service state, health, version and checks from Compose and `pipeline health`; exit 4 when anything is unhealthy",
           "`logs <service> [--follow] [--since]`: passes through structured logs",
           "`down`: stops services, keeps volumes; `down --volumes` only with confirmation (and never in `--non-interactive` without `--yes`)"],
     criteria=["TC-003, TC-004, TC-005 and TC-006 pass in CI with Docker",
               "`status --json` validates against `status.v1.json`"],
     out_of_scope="No `upgrade` (M2), no remote mode (M2).",
     deps="TASK-010, TASK-006",
     testing="Unit tests with a fake runner; end-to-end tests in CI with Docker.")

task("TASK-012", "starpath data import, versions and validate", "cli", "type:feature", "High", "Medium", ["TASK-011", "TASK-007", "TASK-008"],
     ids="TASK-012 / FT-009, FT-010, FT-011, FT-012, FT-013 / FR-003 / TC-007, TC-008, TC-009, TC-010",
     objective="Operators and agents import and inspect datasets from the CLI.",
     reqs=["`data import [--synthetic] [--source-url] [--checksum-url] [--if-absent]`, `data versions`, `data validate <id>`, each running the pipeline command through `docker compose run --rm pipeline … --json`",
           "Progress on stderr; the pipeline's JSON result or error body relayed unchanged on stdout with `--json`, and as a summary otherwise"],
     criteria=["TC-007 to TC-010 pass through the CLI",
               "The CLI decodes recorded pipeline outputs with the generated contract types (contract test)"],
     out_of_scope="No build, publish or rollback (M3, M7).",
     deps="TASK-011, TASK-007, TASK-008",
     testing="Contract tests with recorded outputs; end-to-end tests in CI.")

task("TASK-013", "Smoke test suite and setup runbook", "repo", "type:test", "High", "Small", ["TASK-012"],
     ids="TASK-013 / Platform / TC-000, TC-011",
     objective="Prove the M1 acceptance check end to end and document it.",
     reqs=["`task smoke`: build the CLI and pipeline image, `init` in a temp directory, `doctor`, `up`, `data import --synthetic`, `status --json`, `down`, `up`, `data versions`, `down`",
           "CI job running the smoke suite on PRs touching apps/cli, apps/pipeline, packages/ or infra/, with no AI provider configured",
           "`docs/runbooks/setup.md` and `docs/runbooks/troubleshooting.md` from the real commands; ROADMAP M1 checklist ticked where done"],
     criteria=["TC-011 passes in CI", "TC-000 steps are written in the README and work on a fresh clone (the owner confirms)"],
     out_of_scope="No new product behaviour.",
     deps="TASK-012",
     testing="The smoke suite itself; report its CI run in the PR.")

plan = {
    "milestone": "M1",
    "journeys": {
        "J-01": {
            "outcome": "An operator or agent installs, diagnoses, starts, inspects and stops a Starpath deployment from the CLI, with machine-readable output.",
            "contract": "M1 wave contract in docs/ROADMAP.md: starpath.yaml schema, error body, exit codes, status output, pipeline commands.",
            "questions": "None",
        },
        "J-02": {
            "outcome": "An operator or agent imports a verified regional or synthetic dataset as an immutable dataset version and inspects it.",
            "contract": "M1 wave contract in docs/ROADMAP.md: dataset version schema, pipeline data commands, error codes, database schema.",
            "questions": "None",
        },
        "Platform": {
            "outcome": "Toolchain, CI, deployment bundle and smoke tests that every M1 journey relies on.",
            "contract": "M1 wave contract in docs/ROADMAP.md.",
            "questions": "None",
        },
    },
    "tasks": tasks,
}
out = os.path.join(os.path.dirname(os.path.abspath(__file__)), "m1.json")
with open(out, "w", encoding="utf8", newline="\n") as f:
    json.dump(plan, f, indent=2, ensure_ascii=False)
    f.write("\n")
print(f"wrote {out}: {len(tasks)} tasks")
