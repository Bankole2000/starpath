# Product Requirements Document

Status: In review | Owner: @Bankole2000 | Version: 0.4 | Last updated: 2026-12-13
References: FEATURES.md (users U-, resources R-, surfaces S-, journeys J-, features FT-), [starpath.md](../starpath.md) (the project specification)
<!-- review:focus OBJ-001, OBJ-003, FR-005, FR-031, BR-003, BR-006, BR-010, NFR-001, NFR-004, "Open decisions", "Internal application (U-03)", "The regional extract", "Client tokens", "Authorization for remote MCP" -->

FEATURES.md feeds this document. When features are approved or changed there, the requirements below are updated to match, and each requirement lists the features it covers. [starpath.md](../starpath.md) is the authoritative specification; this document restates it as numbered, testable requirements and adds nothing it doesn't say, except where marked as a proposal for review.

## Vision and problem
Every location-based product (ride-hailing, food delivery, truck hiring, logistics) needs maps, routing, geocoding and live tracking. Built product by product, that means duplicated mapping stacks, duplicated data and inconsistent results, often on commercial providers with per-request costs and lock-in.

Starpath is a modular, self-hosted, agent-native geospatial infrastructure platform. One regional deployment serves many independent applications and AI agents with shared maps, routing, navigation, geocoding, live tracking, route optimization and geographical data management, while keeping each application's private data isolated. Humans, applications and agents are all first-class consumers, through a REST API, an MCP server, a CLI, SDKs and a console. The core services are deterministic and work without any LLM.

The first goal is shared internal infrastructure. A public multi-tenant Geospatial Platform as a Service is a stretch goal.

## Users
The user list (U-) lives in FEATURES.md.

- **Platform operator (U-01)** installs and runs a deployment, manages applications, agents, credentials and datasets. Needs reproducible setup, clear diagnostics and safe upgrades, backups and rollbacks.
- **Application developer (U-02)** integrates a product. Needs stable contracts, documentation, SDKs and a sandbox.
- **Internal application (U-03)** calls Starpath at runtime. Needs fast, correct routes, maps, places and tracking within its own scopes, and isolation from other applications. The first two are the owner's Chitty Logistics (ride-hailing) and RaveConnect Logistics (deliveries), both in Nigeria (TECHNICAL.md, Internal applications).
- **AI agent (U-04)** discovers and invokes capabilities through MCP or the CLI. Needs machine-readable discovery, predictable errors and approval gates for sensitive actions; never more access than its scopes.
- **Data editor (U-05)** maintains geographical data. Needs editing, validation, review and rollback.
- **Tracked device (U-06)** sends positions for a consented session.
- **Contributor (U-07)** reports map problems through an application.
- **System (U-08)** enforces rules, runs checks, builds and scheduled jobs.

## Platforms
- **Server:** a single Linux host (x86-64 or arm64) with Docker Engine and Docker Compose v2 runs a regional deployment (starpath.md §3, §10). Scaling out to several hosts is later work, decided by load tests.
- **CLI:** native binaries for Linux, macOS and Windows (S-01), from M1. It works both as a local bootstrap tool on the host and as a remote administration client.
- **APIs:** REST (S-03) and MCP (S-04) from M2; WebSockets for tracking (S-05) from M6.
- **Console:** a web app (S-06) for current desktop browsers, from M4 (demo map) and M11 (administration).
- **SDKs:** TypeScript (S-07) and Flutter/Dart (S-08) in M12.
- **Deliberately deferred:** a hosted public service (Cloud, J-15), native mobile apps of Starpath's own (applications bring their own), Kubernetes deployment.

## Objectives and success criteria
- OBJ-001: Reproducible installation. A developer or authorized coding agent installs and diagnoses Starpath on a clean host with documented commands only; health checks, migrations, dataset import and smoke tests pass without an AI provider (M1 acceptance).
- OBJ-002: Shared infrastructure. At least two independent internal applications use one deployment for maps, routing and places without deploying separate mapping stacks, with private data that cannot cross between them (M2–M5 acceptance).
- OBJ-003: Agent-native but AI-independent. Every capability available to applications is available to authorized agents through MCP and the CLI with the same authorization, and every core service works with no LLM configured.
- OBJ-004: Owned, versioned data. Every published routing graph, tileset and search index traces back to a dataset version with source, checksum and licence, and can be rolled back.
- OBJ-005: Measured performance. Service objectives (latency, throughput, freshness) are set from load tests on the reference host before production use (NFR-001), not assumed.

## MVP scope and functional requirements
Priority uses MoSCoW: Must, Should, Could, Won't. IDs are stable: never renumber or reuse them; mark removed requirements as deprecated.

The Features column lists the FEATURES.md features (FT-) each requirement covers; every approved feature appears in at least one requirement. A requirement that isn't a feature (e.g. "works on every supported platform") writes —. `node scripts/check-features.mjs` checks these links and copies them into FEATURES.md.

The internal-infrastructure MVP is milestones M1–M8 (starpath.md §5); M9–M12 complete the platform; Cloud is a stretch goal.

| ID | Features | Requirement | Acceptance criterion | Priority |
|---|---|---|---|---|
| FR-001 | FT-001, FT-002, FT-003, FT-005, FT-006 | The CLI installs, validates, starts, stops and shows logs of a deployment on a host, in local bootstrap mode, before any gateway exists. | On a clean host, `starpath init`, `config validate`, `doctor`, `up`, `logs` and `down` work as documented; `up` after `down` keeps the data. | Must |
| FR-002 | FT-004, FT-007, FT-008 | Every service exposes a health check that includes its dependencies; the CLI reports them in human and machine-readable form, with stable exit codes and structured errors, and never prompts in non-interactive mode. | `starpath status --json` validates against its JSON Schema; an unhealthy dependency makes its service unhealthy and the exit code non-zero. | Must |
| FR-003 | FT-009, FT-010, FT-011, FT-012, FT-013 | The pipeline imports a configurable regional OSM extract, or the bundled synthetic dataset, as an immutable dataset version with source, region, checksum, licence, bounding box and validation result; invalid input leaves nothing behind. | Importing the synthetic dataset offline records one version; a corrupted file is rejected with a stable error code and no version is created. | Must |
| FR-004 | FT-014, FT-015, FT-016, FT-017, FT-018, FT-019, FT-023 | Operators register applications and agents and issue, scope, expire and revoke their credentials; the CLI keeps remote credentials in the OS credential store. | Two applications and one agent authenticate independently; a revoked credential fails on the next request. | Must |
| FR-005 | FT-020, FT-048, FT-056 | Authorization is enforced identically on REST, MCP, CLI and WebSocket interfaces, and application data is isolated in storage, cache keys, queries, subscriptions and audit records. | Cross-application access tests fail closed on every interface for every application-owned resource. | Must |
| FR-006 | FT-021, FT-022 | Privileged actions are audited with actor, interface, action, target and result; audit records are append-only and searchable. | Every privileged action in the contract tests produces exactly one audit record. | Must |
| FR-007 | FT-024, FT-025, FT-026 | A native MCP server offers structured tools, resources and prompts with capability discovery and predictable errors, over local stdio and remote Streamable HTTP with MCP-compatible authorization. | A coding agent discovers and invokes the health tool over both transports; tools outside its scopes are not listed. | Must |
| FR-008 | FT-027, FT-028, FT-064 | Sensitive operations need human approval: they return an approval request with a dry-run preview; approved operations run once, declined ones never; non-interactive mode never bypasses approval. | A sensitive tool call through MCP creates an approval request; it runs only after approval, once. | Must |
| FR-009 | FT-029, FT-094 | OpenAPI, JSON Schema, MCP tool schemas and CLI command documentation are generated from or checked against the shared contracts and published. | Contract tests fail when an implementation and its contract differ. | Must |
| FR-010 | FT-030, FT-031 | The pipeline builds Valhalla routing graphs from a dataset version and publishes them without downtime, keeping the previous graph for rollback. | The graph version in route responses changes on publish with no failed requests in a test under load. | Must |
| FR-011 | FT-032, FT-033, FT-034, FT-035 | Routes, alternatives, ETAs, turn-by-turn instructions and time–distance matrices for car, truck, motorcycle, bicycle and pedestrian profiles, with vehicle restrictions and bounded request sizes, on REST, MCP and CLI. | Known fixture routes return valid geometry, distance and duration; restriction and invalid-input fixtures behave as specified. | Must |
| FR-012 | FT-036, FT-037, FT-041 | The pipeline builds vector tiles from a dataset version; tiles, coverage, style and tile metadata are served through the gateway and as MCP resources. | Tiles for the fixture region are served with correct metadata and attribution. | Must |
| FR-013 | FT-038, FT-039, FT-040 | Applications have their own map styles over shared base tiles; the console has a basic interactive map that renders routes, markers and features. | Two applications display the same base tiles with different styles; a calculated route renders correctly; attribution is visible. | Must |
| FR-014 | FT-042, FT-043, FT-044 | Forward and reverse geocoding, address and place search, autocomplete and points of interest, paginated and bounded, on REST, MCP and CLI. | Known fixture addresses resolve; queries over the limits are rejected. | Must |
| FR-015 | FT-045, FT-046, FT-047 | Applications register, edit and remove custom locations with public, shared or private visibility, and search them. | A custom location is searchable by its application within one request of being created. | Must |
| FR-016 | FT-049, FT-050, FT-054 | Applications create consented tracking sessions with purpose, retention and expiry; devices send authenticated GPS positions; applications delete sessions and their history. | Synthetic devices send positions to a session; deleting the session removes its positions. | Must |
| FR-017 | FT-051, FT-052, FT-053, FT-057 | Applications subscribe to live positions over WebSockets with reconnect handling, search nearby entities and read history, only for their own authorized sessions; agents only for sessions their scopes authorize. | Synthetic moving entities update an authorized client in real time; reconnecting resumes updates. | Must |
| FR-018 | FT-055 | Retention jobs delete positions and sessions past their retention period. | After the retention period, positions are gone from the database and the cache. | Must |
| FR-019 | FT-058, FT-059, FT-060, FT-061, FT-065 | Atlas: editors propose changes to roads, buildings, addresses, entrances, points of interest, restrictions, closures and overlays with provenance; invalid topology is rejected; changes are reviewed and approved. | Invalid topology is rejected; a valid change waits for review and its decision is audited. | Must |
| FR-020 | FT-062, FT-063 | Publishing merges approved changes into a new dataset version and rebuilds the affected routing graph, tiles and search index; rollback restores the previous version. | A synthetic new road becomes visible and routable after publication; a verified closure changes routing; rollback restores the previous version. | Must |
| FR-021 | FT-066, FT-067, FT-068, FT-069 | Community contributions through applications: submission with evidence, duplicate detection, moderation, publication or rejection, with audit; AI-assisted validation never publishes unverified high-impact changes. | A contribution goes from submission through review to publication or rejection; every decision is auditable. | Should |
| FR-022 | FT-070, FT-071, FT-072, FT-073 | Geofences with enter and exit events, isochrones and GPS map matching on REST, MCP and CLI. | Geofence event and map matching fixtures pass. | Should |
| FR-023 | FT-074, FT-075 | Multi-stop optimization with capacity, time windows and other supported constraints; traffic-aware routing only where reliable traffic data exists, saying clearly when it does not. | Fixture optimizations respect every supported constraint; unavailable traffic data is indicated. | Should |
| FR-024 | FT-076, FT-077, FT-078, FT-079, FT-081 | Bounded multi-step workflows with status, cancellation, results, idempotent retries, dry-run previews, approval gates and execution history. | An agent submits a bounded workflow, inspects progress and retrieves results; failures and retries are observable. | Should |
| FR-025 | FT-080 | Event subscriptions and signed webhooks with retries and delivery history. | A fixture event is delivered signed; a failing endpoint is retried and the history shows it. | Should |
| FR-026 | FT-082, FT-083, FT-084, FT-088 | The console shows service health, dataset versions and builds, usage per application and agent, MCP invocation metrics, and manages permissions and credentials. | An operator diagnoses a failed service and inspects a dataset build in the console. | Should |
| FR-027 | FT-085, FT-086, FT-087 | Automated backups, verified restores and scheduled map updates. | A tested backup restores; a scheduled import produces an unpublished dataset version. | Must |
| FR-028 | FT-089, FT-090, FT-091, FT-092 | TypeScript and Flutter/Dart SDKs with routing, places and tracking clients and reusable map components, versioned with a compatibility policy. | SDK contract tests pass against the current API. | Should |
| FR-029 | FT-093 | A local sandbox with synthetic data, starter applications, integration examples and MCP client configuration examples. | `starpath dev sandbox` gives a working deployment with test credentials on a clean machine. | Should |
| FR-030 | FT-095, FT-096 | Public multi-tenant platform: self-service tenants, metering and billing. | Not planned. | Won't |
| FR-031 | — | Every capability is designed for REST, CLI and MCP (and SDK and console where useful) together with the service, reusing the same business logic and authorization; no interface bypasses permissions. | Each milestone's review lists the interfaces of every new capability and why any is left out. | Must |
| FR-032 | — | Raw infrastructure endpoints (PostGIS, Redis, Valhalla, tile server, geocoder) are reachable only on the private service network, never from outside the host. | A port scan of the host from outside shows only the gateway (and tracking) ports. | Must |

## Out of scope / stretch
- Public multi-tenant platform, self-service onboarding, billing (J-15, Cloud): stretch goal after the internal platform.
- Rebuilding geospatial engines: Starpath integrates Valhalla, Planetiler, Martin, MapLibre, a geocoder and VROOM rather than writing its own.
- Mandatory commercial mapping or AI providers.
- Autonomous agent workflows inside MCP: MCP is a tool interface; orchestration is the separate workflows capability (M10).
- Real user location data in the repository, fixtures or tests.

## Business rules and glossary
Resources (R-) in FEATURES.md are the main glossary terms.

- BR-001: Shared geographical data (base map, public places) is visible to every application; application data (custom locations, styles, tracking, geofences, overlays, webhooks) is visible only to its application unless its visibility says otherwise.
- BR-002: Credentials are scoped and expire. Secrets are shown once and stored only as hashes. Default expiry is a setting, `CREDENTIAL_DEFAULT_TTL_DAYS` (default 90).
- BR-003: Sensitive operations need human approval: deleting or rolling back datasets, publishing map changes, revoking another principal's credentials, restoring backups, and any operation an agent's approval policy marks. The list is configuration, reviewed with each milestone.
- BR-004: Dataset versions are immutable. Routing graphs, tilesets and search indexes record the dataset version they were built from; publish and rollback switch which version is live.
- BR-005: Request bounds are settings with defaults: `ROUTE_MATRIX_MAX_LOCATIONS` (default 50 origins × 50 destinations), `SEARCH_MAX_RESULTS` (default 50 per page), `RATE_LIMIT_DEFAULT_RPS` per credential (default 50, burst 100). Values are confirmed by load tests.
- BR-006: Precise locations are collected only for an authorized, consent-based purpose recorded on the tracking session. The current position expires after `TRACKING_POSITION_TTL_SECONDS` (default 120); history is kept for the session's retention, at most `TRACKING_MAX_RETENTION_DAYS` (default 30).
- BR-007: Agents get no unrestricted person lookup and no cross-application tracking; their access is limited to the sessions their scopes authorize.
- BR-008: Unverified high-impact map changes (road topology, closures, restrictions) are never published automatically, including those validated by AI.
- BR-009: Non-interactive and `--dry-run` modes never bypass approval requirements.
- BR-010: Geographical data keeps its source licence. OpenStreetMap-derived data is © OpenStreetMap contributors under the ODbL; every map display shows attribution, and published derived databases follow the ODbL's share-alike terms. Legal review is needed before public distribution.
- **Deployment:** one Starpath installation on a host (R-01).
- **Dataset version:** an immutable imported geographical dataset (R-04).
- **Graph, tileset, search index:** artifacts built from a dataset version (R-10, R-13, R-15).
- **Application:** a registered internal product with its own identity and private data (R-05).
- **Principal:** an application, an agent or an operator: anything that holds credentials.
- **Interface:** REST, MCP, CLI, WebSocket or console; all share one authorization model.

## Non-functional requirements
- NFR-001: Performance. Service objectives for route latency (p95), matrix latency, tile latency, geocoding latency, tracking end-to-end latency and position throughput are set after load tests on the reference host (8 vCPU, 32 GB RAM, 250 GB NVMe, starpath.md §10) and recorded here before production use. Until then the targets are TBD.
- NFR-002: Reliability. Services restart on failure in non-local environments, health checks gate startup, and publishing a new graph or tileset causes no failed requests.
- NFR-003: Security. TLS for remote access; private service network; scoped credentials with rotation and revocation; no secrets in the repository or logs; input validation on every interface; rate limits and abuse monitoring.
- NFR-004: Privacy. Location data minimized and retained per BR-006; deletion supported; logs contain no precise positions beyond what diagnosis requires; residential and personal locations are not exposed unnecessarily.
- NFR-005: Observability. Structured JSON logs with request IDs across services; metrics for latency, error rate, resource use, queue depth, graph and dataset versions and tracking freshness.
- NFR-006: Reproducibility. Pinned dependency and container versions; dataset builds reproducible from a dataset version and pinned tool versions; documented upgrades.
- NFR-007: AI independence. No LLM or AI provider is needed to install, run or test any core service.
- NFR-008: Accessibility. The console meets WCAG 2.2 AA.
- NFR-009: Portability. The CLI runs on Linux, macOS and Windows; the server stack on Linux x86-64 and arm64.

## Constraints and risks
- Single-host start: one host is a single point of failure; scaling out comes when production needs it (starpath.md §10).
- Dataset builds (Valhalla graphs, Planetiler tiles, geocoder import) can need more memory and disk than serving; they may need separate resources for large regions.
- Licences: ODbL obligations for OSM-derived data; component licences (Valhalla MIT, Planetiler Apache-2.0, Martin MIT/Apache-2.0, MapLibre BSD, VROOM BSD-2, Nominatim GPL-2.0, Pelias MIT) must be verified before pinning (starpath.md §3).
- Privacy law applies to tracking data depending on where applications operate; this needs `review:privacy` before M6 ships.
- MCP is a young protocol; its authorization spec has changed between versions. Pin a protocol version and test against it.

## Open decisions
- Geocoder: Nominatim or Pelias. Owner: @Bankole2000. Needed by: M5 planning.
- Authorization for remote MCP: decided by @Bankole2000 on 2026-12-13 (M2 planning). Remote MCP clients send their gateway-issued agent credential as a bearer token; OAuth 2.1 per the MCP authorization spec is added once the console can host its sign-in and consent page (TECHNICAL.md, ADR-011).
- Job queue for workflows and scheduled jobs. Owner: @Bankole2000. Needed by: M10 planning (scheduled jobs before that run on the pipeline's scheduler).
- Traffic data source, if any. Owner: @Bankole2000. Needed by: M9 planning.
- Service objectives (NFR-001). Owner: @Bankole2000. Needed by: after M3 and M6 load tests.
- The regional extract for the first real deployment: the region is Nigeria, for the first internal applications (@Bankole2000, 2026-12-11). Still open is the source mirror (drafted: Geofabrik's `africa/nigeria-latest.osm.pbf` with its published checksum). Owner: @Bankole2000. Needed by: M1 acceptance on a real host; development uses the synthetic dataset.
- Client tokens: how an application's own browser and mobile clients load its map tiles and styles without holding the application's credential (FT-097, proposed; drafted in TECHNICAL.md, Open decisions). Owner: @Bankole2000. Needed by: M4 planning.

## Approval
{{Human approver, date, approved revision}}
