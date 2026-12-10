# Technical Specification

Status: In review | Owner: @Bankole2000 | Version: 0.2 | Last updated: 2026-12-10
References: FEATURES.md, PRD.md, DESIGN.md, [starpath.md](../starpath.md) §3, §4, §10, §11
<!-- review:focus ADR-001, ADR-002, ADR-003, ADR-006, ADR-007, ADR-008, ADR-010, "packages/contracts", "packages/core", "Repository and workspace" -->

## Architecture overview
Starpath is a set of small services in front of established open-source geospatial engines (starpath.md §4). Starpath's own code handles identity, authorization, contracts, dataset versioning, tracking and orchestration; the engines do routing, tiles and geocoding.

```mermaid
flowchart TD
  subgraph Clients
    UI[console] 
    CLI[cli]
    APP[Internal applications / SDKs]
    AG[AI agents]
    DEV[Tracked devices]
  end
  subgraph Host["Starpath host (Docker Compose, private network)"]
    G[gateway<br/>REST, auth, rate limits, audit]
    M[mcp<br/>stdio / Streamable HTTP]
    T[tracking<br/>ingest + WebSockets]
    P[pipeline<br/>migrations, imports, builds, jobs]
    V[(Valhalla)]
    MT[(Martin tiles)]
    GC[(Geocoder: decided in M5)]
    VR[(VROOM)]
    DB[(PostgreSQL + PostGIS)]
    R[(Redis)]
    FS[(Dataset and artifact volume)]
  end
  UI --> G
  APP --> G
  AG --> M
  AG --> CLI
  CLI -->|remote mode| G
  CLI -->|local bootstrap: docker compose| P
  M --> G
  DEV --> T
  APP -->|WebSocket| T
  G --> V & MT & GC & VR & DB & R
  T --> DB & R
  P --> DB & FS
  FS --> V & MT & GC
```

- **One entry point.** Only `gateway` (HTTP) and `tracking` (ingest and WebSockets) are published outside the host, behind TLS. PostGIS, Redis and the engines listen only on the private Compose network (FR-032).
- **One authorization model.** `gateway` owns authentication and authorization. `mcp` is a client of `gateway` with the calling agent's credentials, so MCP can never do more than REST (FR-005, FR-031). The CLI uses `gateway` in remote mode and, before `gateway` exists or when it is down, local bootstrap mode on the host itself (Docker Compose plus `pipeline` commands).
- **Datasets flow one way.** `pipeline` imports a dataset version, builds versioned artifacts (Valhalla graph, tiles, geocoder index) into the artifact volume, and publishing switches which artifact version the engines serve (ADR-008).
- **M1 runs** PostGIS, Redis and `pipeline` only; each later milestone adds its services.

## Components
One row per deployable app in `apps/`, per shared package in `packages/`, and for `infra/`. App names match folder names, `app:` labels and release tags. Exact versions are pinned when each component is created (verify current stable releases and licences first) and recorded here.

| Component | Path | Kind | Stack and version | Deploys to | Owner | Requirements |
|---|---|---|---|---|---|---|
| cli | apps/cli | Desktop client | Go (ADR-003), Cobra; Docker Compose v2 for local bootstrap | GitHub Releases: signed binaries for Linux, macOS, Windows | @Bankole2000 | FR-001, FR-002, FR-003, FR-004 |
| pipeline | apps/pipeline | Worker | Go; goose migrations (ADR-010); paulmach/osm for PBF validation; Valhalla, Planetiler and geocoder build containers from M3–M5 | Container image (ghcr.io) on the Starpath host | @Bankole2000 | FR-002, FR-003, FR-010, FR-012, FR-020, FR-027 |
| gateway | apps/gateway | Server/API | Go, net/http, OpenAPI 3.1 (from M2) | Container image on the Starpath host | @Bankole2000 | FR-004 to FR-006, FR-009, FR-011 to FR-015 |
| mcp | apps/mcp | Server/API | Go, official MCP Go SDK (from M2) | Container image on the Starpath host; also run locally over stdio by `starpath mcp serve` | @Bankole2000 | FR-007, FR-008 |
| tracking | apps/tracking | Server/API | Go, WebSockets, Redis and PostGIS (from M6; ADR-003 revisit point) | Container image on the Starpath host | @Bankole2000 | FR-016 to FR-018 |
| console | apps/console | Web client | TypeScript, MapLibre GL JS; framework decided when M4 is planned | Container image (static assets) on the Starpath host | @Bankole2000 | FR-013, FR-026 |
| contracts | packages/contracts | Shared package | OpenAPI 3.1, JSON Schema 2020-12, MCP tool schemas; generated Go types | Not deployed | @Bankole2000 | FR-009 |
| core | packages/core | Shared package | Go: configuration, logging, errors, health checks, authorization, store and migrations | Not deployed | @Bankole2000 | FR-002, FR-005, FR-006 |
| infra | infra/ | Infrastructure | Docker Compose bundle (ADR-002) | The Starpath host | @Bankole2000 | FR-032 |

`packages/contracts` and `packages/core` were not in the project setup; they are proposed here because AGENTS.md requires a contract package for every server app, and because REST, MCP and CLI must share one authorization implementation (FR-005).

Engines run from upstream container images, pinned by digest in `infra/compose`: PostgreSQL + PostGIS, Redis (or a licence-compatible fork; verify the current Redis licence before pinning), Valhalla (M3), Martin (M4), the geocoder (M5), VROOM (M9).

## Local development
- **Ports:** uncommon ones on `127.0.0.1`: PostGIS 15432, Redis 16379, gateway 18080 (M2), mcp 18081 (M2), tracking 18082 (M6), console 13000 (M4), Valhalla 18002 (M3), Martin 18003 (M4). Record each app's port in its `.env.example`.
- **Host:** use `127.0.0.1`, not `localhost`, in URLs and bind addresses.
- **Databases and other services** run in `docker-compose.yml` (committed) with trust authentication on `127.0.0.1` for local use and CI only. Personal extras go in a gitignored `docker-compose.override.yml`. Turn off automatic restarts for local containers. The dev `docker-compose.yml` is distinct from the deployment bundle in `infra/compose/`, which uses generated passwords and a private network.
- **CORS:** `gateway` reads allowed origins from `GATEWAY_CORS_ORIGINS` (default `http://127.0.0.1:13000`) from M2.
- **Datasets:** development and CI use the synthetic dataset in `fixtures/` only; tests never download real extracts (TC-008 uses a local HTTP fixture server).

## Repository and workspace
- Monorepo tooling: see ADR-001. A Go workspace (`go.work`) holds one module per Go app and package; a pnpm workspace holds the console and, later, `sdks/typescript`; [Task](https://taskfile.dev) (`Taskfile.yml`) runs repository-wide commands on every OS.
- Layout (starpath.md §11, adapted to the template):
  ```text
  apps/cli  apps/pipeline  apps/gateway  apps/mcp  apps/tracking  apps/console
  packages/contracts  packages/core
  sdks/typescript  sdks/dart          (M12)
  infra/compose                        (deployment bundle)
  fixtures/                            (synthetic datasets, never real user data)
  docs/  docs/runbooks/                (runbooks from M1)
  ```
  Migrations live in `packages/core/store/migrations` (ADR-010); end-to-end and smoke tests in `tests/`.
- Dependency rules: apps may depend on packages; packages never depend on apps; apps never import from another app's folder.
- Go code style: `gofmt`, `golangci-lint` with the repository configuration; packages under `internal/` unless shared through `packages/`. Generated code lives in `gen/` folders and is never edited by hand.

Commands are listed in the README [Commands](../README.md#commands) section, not here.

## Modules
Significant modules within each component. M1 modules are detailed; later ones are filled in when their milestone is planned.

| Component | Module | Responsibility | Dependencies | Requirements |
|---|---|---|---|---|
| cli | `cmd/starpath` | Command tree, global flags, output formatting (human or JSON), exit codes | core, contracts | FR-001, FR-002 |
| cli | `internal/compose` | Runs `docker compose` against the deployment bundle; detects Docker and Compose versions | Docker CLI | FR-001 |
| cli | `internal/doctor` | Host and configuration checks (Docker, Compose, ports, disk, memory, configuration schema), each with a fix | core | FR-001 |
| cli | `internal/bundle` | Writes the deployment bundle (`compose.yaml`, `starpath.yaml`, generated secrets) on `init`, embedded from `infra/compose` at build time | infra | FR-001 |
| pipeline | `cmd/pipeline` | Commands: `migrate`, `health`, `data import/versions/validate`; one JSON document on stdout | core, contracts | FR-002, FR-003 |
| pipeline | `internal/dataset` | Download with resume, SHA-256 verification, PBF validation, atomic version records | core/store | FR-003 |
| core | `config` | Loads `starpath.yaml` and environment overrides; validates against the contract schema | contracts | FR-001 |
| core | `log` | `slog` JSON logging, request IDs, redaction of secrets and precise coordinates | — | NFR-004, NFR-005 |
| core | `errs` | Error type with stable code, message, hint and details; mapping to exit codes and HTTP status | contracts | FR-002 |
| core | `health` | Dependency checks (PostGIS, Redis, files) and the health report | — | FR-002 |
| core | `store` | PostgreSQL access (pgx), migrations, tenant-scoped queries | — | FR-003, FR-005 |
| core | `authz` | Principals, scopes and policy checks shared by every interface (from M2) | store | FR-004, FR-005 |

## Domain and data model
From the resources in FEATURES.md. M1 creates the tables below; later milestones add theirs in new, additive migrations.

- **dataset_versions** (R-04): `id` text PK (`ds_` + 12 hex of SHA-256), `region`, `source_url`, `sha256` (unique), `size_bytes`, `licence`, `bbox` geometry(Polygon, 4326), `imported_at`, `validation` jsonb, `status` (`imported`, `invalid`; later `published`, `retired`). Immutable once written; a failed import leaves no row (one transaction, after the file is verified and moved into place).
- **applications** (R-05): `id` uuid PK, `name` unique, `status`, `capabilities` text[], `rate_limit` jsonb, `created_at`.
- **agents** (R-06): `id` uuid PK, `name`, `owner_application_id` nullable FK, `scopes` text[], `approval_policy` jsonb, `created_at`.
- **credentials** (R-07): `id` uuid PK, `principal_type` (`application`, `agent`, `operator`), `principal_id`, `prefix` unique (shown in lists), `secret_hash` (argon2id), `scopes` text[], `expires_at`, `revoked_at`, `last_used_at`.
- **audit_records** (R-08): `id` bigint identity, `at`, `principal_type`, `principal_id`, `interface`, `action`, `target`, `result`, `application_id` nullable, `request_id`, `details` jsonb. Append-only: the application database role has INSERT and SELECT only.
- **Isolation** (ADR-007): every application-owned table has `application_id NOT NULL`, and row-level security policies restrict rows to `current_setting('starpath.application_id')`, set per transaction by `core/store`. Cache keys are prefixed `app:<application_id>:`. Tests check cross-application access on every table (FR-005).
- **Roles and permissions:** principals are operators, applications and agents. Scopes follow `<capability>:<verb>` (e.g. `route:read`, `datasets:write`, `apps:admin`); the coverage matrix in FEATURES.md is the starting point for the scope list, written down in M2.

## API and integrations
The REST API arrives in M2. In M1 the interfaces are the CLI and the pipeline commands (ROADMAP.md, M1 wave contract).

| ID | Operation | Input/output | Auth and errors | Requirement |
|---|---|---|---|---|
| API-001 | `pipeline migrate up` | none → `{ "applied": [..], "current": "<version>" }` | Local only (inside the Compose network); errors use the error body | FR-001 |
| API-002 | `pipeline health` | none → service health (`status.v1.json` service entry) | Local only; exit 4 when unhealthy | FR-002 |
| API-003 | `pipeline data import` | source URL and checksum URL, or `--synthetic` → dataset version (`dataset-version.v1.json`) | Local only; `DATASET_DOWNLOAD_FAILED`, `DATASET_CHECKSUM_MISMATCH`, `DATASET_INVALID`, `DATASET_EMPTY`, `DATASET_ALREADY_IMPORTED` | FR-003 |
| API-004 | `pipeline data versions` | none → list of dataset versions | Local only | FR-003 |
| API-005 | `pipeline data validate <id>` | dataset version ID → validation result | Local only; `DATASET_NOT_FOUND`, `DATASET_CHECKSUM_MISMATCH` | FR-003 |
| API-006 | `GET /healthz` (each server app, from M2) | none → health report | Unauthenticated, private network only; no internal detail | FR-002 |

External integrations: OSM extract downloads (e.g. Geofabrik mirrors) over HTTPS, with configurable URLs, timeouts (`DATASET_DOWNLOAD_TIMEOUT`, default 2 h), resume and checksum verification. No other external service is needed at runtime.

### API contracts
Every server app has a contract package. List every consumer, including other servers.

| Provider | Contract | Consumers | Consumer auth | Compatibility rule |
|---|---|---|---|---|
| gateway | packages/contracts (`openapi/gateway.v1.yaml`) | cli (remote mode), console, mcp, internal applications, sdks/typescript, sdks/dart | Application and agent credentials; operator credentials for the CLI and console | Installed-client window (below): additive within `/v1` |
| mcp | packages/contracts (`mcp/tools.v1.json`) | AI agents (MCP clients), cli (`starpath mcp tools`) | Agent credentials (stdio) or MCP authorization (Streamable HTTP) | Tool schemas versioned; additive within a version |
| tracking | packages/contracts (`openapi/tracking.v1.yaml`, `asyncapi/tracking.v1.yaml`) | Tracked devices, internal applications, sdks | Session-scoped device tokens; application credentials | Installed-client window |
| pipeline | packages/contracts (`schemas/*.v1.json`) | cli (local bootstrap), gateway (dataset status, from M2) | Local Compose network only; service credentials from M2 | Deploy-together: cli and pipeline ship at the same version |
| gateway | packages/contracts | mcp (server-to-server) | The calling agent's own credential, never a shared super-credential | Rolling-deploy window |

### API compatibility
- Clients and servers use generated or shared types from the contract package; they don't hand-write request shapes.
- Versioning: additive changes only within `/v1`; breaking changes need `/v2`. MCP tool schemas and JSON Schemas carry a version in their name.
- Installed clients (the CLI, applications using SDKs) cannot be force-updated. A provider supports every client version released in the last `COMPAT_WINDOW_MONTHS` (default 12) months.
- Server-to-server: services deploy independently; every change must work with the previous version of each consumer and provider.
- Breaking a field or endpoint: add the replacement → release consumers that use it → wait out the compatibility window → remove the old one. Record each step in an ADR.
- Forced upgrade: `GET /v1/meta` (M2) returns the minimum supported CLI and SDK versions; the CLI warns, and refuses commands that changed meaning.

## Infrastructure
- Tool and layout: see ADR-002 and `infra/AGENTS.md`. `infra/compose/` holds the Compose deployment bundle: `compose.yaml` (one service per component, private network, health checks, named volumes), `.env.example` and `starpath.example.yaml`. The CLI embeds it and writes it out on `starpath init`.
- What it manages: the containers, networks, volumes and secrets of one Starpath host.
- What it does not manage: the host itself (OS, Docker installation, firewall, TLS certificates and DNS), off-host backups storage, GitHub settings. These are in DEPLOYMENT.md and the runbooks.
- State: no IaC state. Applying (`starpath up` or `upgrade` on a shared host) is a release step (DEPLOYMENT.md).

## Third-party services and costs
| Service | Used by | Purpose | Plan / tier | Expected monthly cost | Limits and lock-in notes |
|---|---|---|---|---|---|
| OSM extract mirror (e.g. Geofabrik) | pipeline | Regional OpenStreetMap extracts | Free | 0 | Fair-use download limits; any mirror works, URL is configuration |
| GitHub (Actions, Releases, Container Registry) | repo, release | CI, CLI binaries, container images | Free for public; included minutes for private | 0 to low | Images and binaries can move to another registry |
| Starpath host | all | Runs a deployment | Self-hosted VM or server (e.g. 8 vCPU, 32 GB, 250 GB NVMe) | Depends on provider | No provider lock-in: plain Docker Compose |

## Error handling
- Every error has a stable UPPER_SNAKE_CASE code, a message, a hint (what to do) and optional details; the list is in `packages/contracts/errors.md`. Codes never change meaning.
- The CLI prints the error body on stdout in `--json` mode (stderr otherwise) and maps it to the exit codes in the M1 wave contract. HTTP APIs (M2) map codes to status codes (400 validation, 401, 403, 404, 409, 413 oversize, 429, 503 dependency unavailable).
- Dependencies (PostGIS, Redis, engines) are retried with backoff only for idempotent reads; imports resume downloads but never write partial versions.
- Never shown to users: stack traces, SQL, internal hostnames, secrets, other applications' identifiers.

## Logging and observability
- Every service logs JSON to stdout via `slog` with `time`, `level`, `service`, `version`, `request_id`, `principal` (ID only) and `msg`. Request IDs come from `X-Request-ID` or are generated, and pass between services.
- Never logged: secrets, credentials, authorization headers, full precise coordinates of tracked entities (rounded to `LOG_COORDINATE_DECIMALS`, default 3, about 100 m), personal data in request bodies.
- Metrics (Prometheus format, from M2): request rate, latency histograms, error rates, queue depth, dataset and graph versions, tracking freshness. Dashboards and alerts are in DEPLOYMENT.md (M11).

## Security and privacy
- Client apps (the console, applications using SDKs) are public: their code and configuration ship to users. They hold no secrets. All authorization is enforced server-side by `gateway`.
- The CLI is a client too: it stores remote credentials in the OS credential store (FT-023), never in plain-text profiles.
- Server-to-server calls use service credentials scoped to what the caller needs, or the calling principal's own credential (mcp → gateway), never a shared administrator credential.
- Generated secrets (database and Redis passwords) are written by `starpath init` to `secrets/` with mode 0600 and mounted as Compose secrets; they are never in `starpath.yaml`, logs or the repository.
- TLS terminates at the gateway or a reverse proxy in front of it for every remote connection; the private Compose network is never published.
- Input validation against the contract schemas on every interface; request bounds from configuration (PRD BR-005).
- Location privacy per PRD BR-006 and NFR-004; `review:privacy` before M6 ships.

## Technical decisions
| ID | Decision | Rationale | Status |
|---|---|---|---|
| ADR-001 | Monorepo tooling: Go workspace (`go.work`) with one module per Go app and package; pnpm workspace for TypeScript (console, later the TypeScript SDK); Task (`Taskfile.yml`) as the cross-platform task runner | Go modules need no extra build system; one module per app keeps dependencies and Dependabot updates separate. Task runs on Windows, macOS and Linux without `make`. Alternatives: Bazel or Nx (heavy for a mostly-Go repo), plain Makefiles (awkward on Windows) | Proposed |
| ADR-002 | Infrastructure-as-code: none for cloud resources; the deployment is a Docker Compose bundle in `infra/compose`, embedded in and driven by the CLI | starpath.md §3 starts with Docker Compose on a single host. A cloud IaC tool (OpenTofu) is added only when Starpath manages cloud resources | Proposed |
| ADR-003 | Language: Go for every Starpath service and the CLI; TypeScript for the console and the TypeScript SDK; Dart for the Dart SDK. Rust only where a load test proves Go misses a target (see below) | See "ADR-003: Go now, Rust on evidence" below | Proposed |
| ADR-004 | Routing and map matching: Valhalla, one shared graph with several costing profiles, replicas reusing the same versioned graph artifact | starpath.md §3 and §4 | Proposed |
| ADR-005 | Tiles: Planetiler builds vector tiles (MBTiles or PMTiles) from the dataset version; Martin serves them and PostGIS sources; MapLibre renders; styles per application reference the same tiles | starpath.md §3; visual tiles and Valhalla tiles are separate artifacts from the same dataset version | Proposed |
| ADR-006 | Geocoder: Nominatim or Pelias, decided when M5 is planned | The owner chose to decide at M5. The M1 pipeline keeps the raw PBF of every dataset version, which both can import | Open |
| ADR-007 | Application isolation: `application_id` on every application-owned row, PostgreSQL row-level security as defence in depth under application-level checks in `core/authz`, cache keys prefixed per application | starpath.md §10 asks for isolation in storage, cache keys, queries, subscriptions and audit. RLS catches a forgotten `WHERE`. Alternative: schema or database per application, which makes shared queries and migrations harder | Proposed |
| ADR-008 | Dataset versioning: immutable, content-addressed dataset versions; artifacts (graph, tiles, index) stored per dataset version; publish and rollback switch a pointer | Gives reproducible builds, instant rollback and traceability (OBJ-004). Cost: disk for retained versions, limited by `DATASET_RETAIN_VERSIONS` (default 3) | Proposed |
| ADR-009 | Contracts: OpenAPI 3.1 and JSON Schema 2020-12 in `packages/contracts`, versioned MCP tool schemas; Go types generated from them, with a check that generated files are current | starpath.md §3 (Contracts); one source for REST, MCP and CLI shapes | Proposed |
| ADR-010 | Migrations: SQL migrations with goose, embedded in `packages/core/store`, applied by `pipeline migrate up` (run by `starpath up`); additive only after release | A single migration owner avoids races between services. Alternative: golang-migrate (similar); Atlas (more tooling) | Proposed |

### ADR-003: Go now, Rust on evidence
The owner asked whether hot-path services should be written in Rust. Recommendation: Go everywhere now, with Rust as a measured option for one service.

- **The hottest paths are already native code.** Route calculation, matrices and map matching run in Valhalla (C++). Tiles are built by Planetiler and served by Martin, which is itself written in Rust. Spatial queries run in PostGIS (C) and the cache in Redis (C). Starpath's own services mostly authenticate, validate, proxy and stream, so they wait on network I/O far more than they compute.
- **Go's cost in I/O-bound services is small.** Go servers handle tens of thousands of requests per second per core for proxy-style work, and garbage-collection pauses are well under a millisecond. Rust would use less memory and give tighter tail latency, but on these services the gain is mostly invisible next to engine time and network time.
- **One language has real benefits.** The CLI must share configuration, contracts and authorization logic with the servers (FR-005, FR-031). Two server languages would mean two copies of that logic, two toolchains in CI and slower development for a small team.
- **Where Rust could pay off:** the tracking service (M6). It holds many WebSocket connections, ingests positions at a high rate and fans out updates, so memory per connection and tail latency matter.
- **Rule:** `tracking` sits behind its own contract (OpenAPI and AsyncAPI in `packages/contracts`), so it can be rewritten without touching its clients. If the M6 load test, after profiling, misses the NFR-001 targets for connections per host, ingest rate or p99 latency on the reference host, write a new ADR to rebuild `tracking` (or just its ingest path) in Rust. Apply the same test to any other service that turns out to be compute-bound.

## Open decisions and approval
- Geocoder (ADR-006), remote MCP authorization, job queue, traffic data: see PRD.md, Open decisions.
- Console framework: decided when M4 is planned.
- CLI code signing: Windows certificate and Apple Developer ID, or unsigned binaries with checksums and Sigstore signatures for internal use (DEPLOYMENT.md, Desktop releases).
- Approval: {{Human approver, revision}}
