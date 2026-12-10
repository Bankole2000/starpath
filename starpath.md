# Starpath — Project Specification

**Status:** Proposed architecture and implementation roadmap  
**Priority:** Self-hosted shared internal infrastructure first; public multi-tenant platform as a stretch goal.

## 1. Project overview

Starpath is a modular, self-hosted, agent-native geospatial infrastructure platform providing shared maps, routing, navigation, geocoding, live tracking, route optimization and geographical data management to independent applications and AI agents. It eliminates duplicated mapping infrastructure across ride-hailing, food delivery, truck hiring, logistics and other location-based products.

A single regional deployment should serve multiple internal applications with different vehicle profiles and map styles, while isolating private application data. The long-term stretch goal is a public multi-tenant Geospatial Platform as a Service (GPaaS).

## 2. Principles and scope

- Self-hosted and open-source-first; no mandatory commercial mapping or AI provider.
- API-first, MCP-first, CLI-first and agent-native; humans, applications and agents are first-class consumers.
- Deterministic core services that work without an LLM.
- Shared geographical infrastructure, isolated application data, explicit authorization and auditable operations.
- Modular, replaceable services with independently scalable workloads.
- Regional deployment with expandable coverage and reproducible dataset builds.
- Ownership and management of custom geographical data, subject to source licensing.
- Security, privacy, reliability, accessibility and observability by design.
- Internal infrastructure takes precedence over billing, public onboarding and commercial features.

## 3. Proposed technology stack

| Layer | Proposed technology |
|---|---|
| Routing and map matching | Valhalla |
| Base geographical data | OpenStreetMap regional extracts |
| Vector tile generation and serving | Planetiler, Martin (compatible tile artifacts or PostGIS sources) |
| Map rendering | MapLibre |
| Geocoding | Nominatim or Pelias; choose one initially |
| Spatial database | PostgreSQL + PostGIS |
| Cache and current positions | Redis |
| Real-time communication | WebSockets; webhooks for events |
| Route optimization | VROOM, using a compatible routing adapter |
| Agent integration | Model Context Protocol (MCP), official SDKs |
| CLI | Go + Cobra or TypeScript, depending on backend architecture |
| Deployment | Docker Compose initially |
| Contracts | OpenAPI, JSON Schema, versioned MCP tool schemas |
| Client SDKs | Flutter/Dart and JavaScript/TypeScript |

Backend language, framework, job queue and authentication implementation remain architecture decisions. Record selections and trade-offs in ADRs. Verify component versions, interoperability and licenses before pinning dependencies.

## 4. Architecture

```mermaid
flowchart TD
  UI[Web console] --> G[Gateway]
  CLI[CLI] --> G
  SDK[REST / SDK] --> G
  MCP[MCP server] --> G
  G --> S[Shared service contracts and authorization]
  S --> R[Valhalla routing]
  S --> M[Maps and tiles]
  S --> P[Places and geocoding]
  S --> T[Tracking]
  S --> A[Atlas data management]
  S --> O[Optimization and workflows]
  A --> D[Versioned dataset pipeline]
  D --> R
  D --> M
  D --> P
  T --> DB[(PostGIS / Redis)]
  A --> DB
```

The CLI also has a local bootstrap mode for installing and diagnosing infrastructure before the gateway exists. Runtime interfaces reuse shared business logic and authorization; they must not bypass permissions. Keep raw infrastructure endpoints private. A shared Valhalla graph supports multiple costing profiles, and replicas can reuse identical versioned graph artifacts. Visual map tiles and Valhalla routing tiles are distinct artifacts generated from compatible geographical sources. Map styles may differ by application without duplicating base tiles.

### Product modules

| Module | Responsibility |
|---|---|
| Core | Deployment, configuration, lifecycle |
| Gateway | Authentication, authorization, application access |
| Maps | Vector tiles, styles, map metadata |
| Route | Routing, matrices, navigation, map matching |
| Places | Geocoding, search, custom locations |
| Track | Authorized live tracking and history |
| Atlas | Geographical editing, moderation, dataset management |
| Optimize | Multi-stop logistics optimization |
| MCP | Agent discovery and tool invocation |
| CLI | Terminal access, administration, automation |
| Workflows | Jobs, events, approvals and orchestration |
| Console | Graphical administration and monitoring |
| SDK | Developer integration libraries |
| Cloud | Public multi-tenant platform (stretch) |

## 5. Development milestones

Implement sequentially. Each milestone must produce a working, documented, tested deliverable; extend relevant REST, CLI and MCP surfaces as capabilities mature. Do not build later milestones prematurely.

### M1 — Core infrastructure and CLI foundation

- Establish repository structure, architecture, ADRs, AGENTS.md and roadmap.
- Containerize services; configure PostGIS and Redis, secrets, health checks, logs and persistent volumes.
- Import a configurable regional OSM extract with checksum, source and version metadata; provide a small synthetic test dataset.
- Define shared service contracts and initial application identity model.
- Implement CLI bootstrap: init, up, down, status, doctor, logs and configuration validation.
- Provide reproducible installation, deployment and local development scripts.

**Acceptance:** A clean host can start the stack using documented commands; health checks, migrations and dataset import pass; CLI emits machine-readable status; smoke tests run without an AI provider.

### M2 — Gateway and MCP foundation

- Unified service access, internal application and agent registration, scoped credentials, authentication, rate limits and audit logs.
- Native MCP server with local stdio and remote Streamable HTTP transports; authenticate remote access using appropriate MCP-compatible authorization.
- Structured tools, resources, prompts, capability discovery and predictable errors.
- OpenAPI and JSON Schema documentation; shared authorization and validation across interfaces.
- Approval mechanisms for sensitive operations; CLI application, agent and MCP management commands.

**Acceptance:** Two internal applications and an agent can authenticate independently; unauthorized requests fail; a coding agent discovers and invokes a health tool; REST and MCP contract tests pass.

### M3 — Routing engine

- Deploy Valhalla; build and publish regional routing graphs.
- Routes, distances, ETAs, alternative routes, turn-by-turn instructions and time-distance matrices.
- Car, truck, motorcycle, bicycle and pedestrian profiles; validate supported costing options and mapped restrictions.
- Expose routing through REST, MCP and CLI; enforce request size and matrix limits.

**Acceptance:** Known fixture routes return valid geometry, distance and duration; vehicle restrictions and invalid inputs are tested; graph versions are identifiable.

### M4 — Maps and visual tiles

- Generate and serve vector tiles; configure MapLibre and a basic interactive map.
- Render routes, markers and geographical features; configurable styles and attribution.
- Publish map coverage, style and tile metadata through API and MCP resources; CLI build and validation commands.

**Acceptance:** Two applications display the same base tiles with different styles; a calculated route renders correctly; attribution is visible.

### M5 — Places and geocoding

- Forward/reverse geocoding, address and place search, autocomplete and points of interest.
- Custom location registration, validation and search with public/shared versus application-private visibility.
- REST, CLI and MCP location discovery tools; pagination and bounded queries.

**Acceptance:** Known addresses resolve, custom locations are searchable, private locations cannot leak across applications.

### M6 — Live tracking

- Authenticated GPS ingestion with timestamps, accuracy, speed and heading where available.
- Redis current positions with expiry; PostGIS authorized history; WebSocket subscriptions and reconnect handling.
- Authorized nearby entity searches, tracking sessions, consent, retention and deletion policies.
- Scoped agent access to authorized sessions only; no unrestricted person lookup or cross-application tracking.

**Acceptance:** Synthetic moving entities update an authorized client in real time; expired or unauthorized sessions cannot be accessed; retention jobs and reconnect behavior are tested.

### M7 — Atlas geographical data management

- Administrative map editor for roads, buildings, addresses, entrances and points of interest.
- Road topology, one-way restrictions, speed limits, access restrictions and temporary closures.
- Custom datasets and overlays, provenance, validation, versioning, review, approval and rollback.
- Dataset pipeline to merge approved changes and update affected routing graphs, visual tiles and search indexes.
- Agent proposals through MCP and CLI; privileged publication requires authorization and appropriate review.

**Acceptance:** A synthetic new road becomes visible and routable after publication; a verified closure changes routing; invalid topology is rejected; rollback restores the previous version.

### M8 — Community contributions

- Authorized application users submit locations, road corrections and disruption reports.
- Moderation queue, evidence/provenance, duplicate detection, verification and audit history.
- Optional AI-assisted validation; never automatically publish unverified high-impact changes.
- Approved changes benefit relevant applications according to dataset visibility.

**Acceptance:** A contribution progresses from submission through review to publication or rejection; private data stays private; every decision is auditable.

### M9 — Advanced geospatial services

- Geofencing, service coverage areas, GPS map matching and isochrones.
- Multi-stop optimization with vehicle capacity, time windows and other supported constraints.
- Traffic-aware routing where reliable traffic data is available; navigation and route recalculation.
- Composable REST, CLI and MCP tools.

**Acceptance:** Fixture optimization respects supported constraints; geofence events and map matching are tested; unavailable traffic data is clearly indicated.

### M10 — Agentic workflows and automation

- Multi-step workflows, reusable templates, event subscriptions and webhooks.
- Asynchronous jobs with status, cancellation, result retrieval, retries and idempotency.
- Dry-run previews, human approval gates, execution history and audit logs.
- External agent and orchestration framework integration without a mandatory LLM provider.

**Acceptance:** An agent can submit a bounded workflow, inspect progress and retrieve results; sensitive actions require approval; failures and retries are observable.

### M11 — Administration and observability

- Console for service health, dataset versions, application/agent usage and resource utilization.
- MCP invocation metrics, permissions and credential management.
- Automated backups, restore verification, scheduled map updates and operational alerts.
- Document incident response, capacity planning and upgrade/rollback procedures.

**Acceptance:** An operator can diagnose a failed service, inspect a dataset build and restore a tested backup; logs do not expose secrets or unnecessary precise location data.

### M12 — SDKs and agentic developer experience

- Flutter/Dart and JavaScript/TypeScript SDKs, reusable map components and routing, places and tracking clients.
- Starter applications, integration examples, machine-readable documentation and API discovery.
- Coding-agent integration guides, MCP client configuration examples and sandbox with synthetic data.
- Automated SDK, API and MCP contract tests; versioned releases and compatibility policy.

**Acceptance:** A coding agent can discover Starpath capabilities and integrate a sample application using documented contracts; SDK examples run against the sandbox.

### M13 — Public multi-tenant platform (stretch goal)

- Public developer portal, organizations, workspaces and self-service application/agent registration.
- Tenant-scoped APIs, MCP, credentials, datasets and quotas; usage metering, subscriptions and billing.
- Developer and agent sandboxes, abuse controls, horizontal scaling and high availability.
- Public service terms, privacy and licensing review, support and operational readiness.

**Acceptance:** Independent tenants cannot access each other's data; quotas and metering are tested; public deployment passes security and operational review. Do not begin before internal infrastructure is mature.

## 6. Geographical data management

Maintain three logical layers: (1) versioned OSM base data, (2) approved Starpath custom features and corrections, (3) dynamic disruptions and traffic. These are Starpath abstractions, not automatic Valhalla overlay support.

Store custom features separately from upstream imports with stable identifiers, source provenance, geometry, attributes, visibility, timestamps and revision history. Reconcile upstream updates with custom changes and flag conflicts. Validate road connectivity, geometry, access tags and affected intersections. Use a review workflow: draft → submitted → validated → approved → published (or rejected). Keep immutable publication manifests and rollback artifacts.

| Change | Publication mechanism |
|---|---|
| New location or POI | PostGIS update and search indexing; optional tile overlay |
| New road or connectivity change | Merge into compatible source data; rebuild affected routing graph and tiles |
| One-way, speed or access restriction | Update graph attributes and rebuild as required |
| Temporary closure | Supported Valhalla dynamic closure mechanism or bounded request exclusions; verify behavior and expiry |
| Map style | Publish style configuration |
| Private location | Authorized overlay/search only |

Adding a road to PostGIS or displaying it does not make it routable. The pipeline must explicitly build and publish a compatible Valhalla graph. Use staged builds, validation, versioned artifacts and coordinated activation; retain previous working versions. Update latency depends on dataset size and processing. Do not promise live traffic without a reliable source. Review OSM ODbL obligations, attribution, derived database distribution and third-party data rights; private overlays are not automatically exempt from licensing obligations.

## 7. API and data contracts

Illustrative versioned endpoints (final names to be defined in OpenAPI):

| Endpoint | Purpose |
|---|---|
| POST /v1/routes | Calculate route |
| POST /v1/matrix | Time-distance matrix |
| POST /v1/map-match | Match GPS traces |
| POST /v1/isochrones | Reachability |
| POST /v1/optimize | Optimize stops |
| GET /v1/geocode | Address lookup |
| GET /v1/reverse-geocode | Coordinate lookup |
| GET /v1/places | Search places |
| GET /v1/tiles/{z}/{x}/{y} | Visual tiles |
| POST /v1/tracking/location | Ingest authorized position |
| GET /v1/tracking/nearby | Authorized nearby entities |
| WS /v1/tracking/stream | Authorized live session updates |
| POST /v1/atlas/proposals | Submit map change |
| GET /v1/datasets | Dataset versions |
| GET /v1/jobs/{id} | Job status |

Use WGS84 coordinates, explicit coordinate ordering (GeoJSON longitude/latitude), UTC timestamps, meters and seconds, documented geometry encoding, structured errors, request IDs, pagination and versioned schemas. Define application, agent, credential, dataset, feature revision, proposal, tracking session, position, geofence, job and audit event entities. Derive application scope from authenticated identity, not untrusted request fields.

## 8. MCP and agent-native development

Support three audiences: coding agents developing Starpath, coding agents integrating it, and runtime agents consuming its services. Provide discoverable tools with typed inputs and outputs, contextual resources (coverage, schemas, versions, documentation), and optional reusable prompts. Keep operational tools separate from privileged administration; do not expose arbitrary shell execution or raw database access through MCP.

Illustrative tools: `calculate_route`, `calculate_matrix`, `search_places`, `geocode`, `reverse_geocode`, `optimize_route`, `create_geofence`, `propose_location`, `propose_road`, `report_road_closure`, `validate_map_changes`, `get_dataset_version`, `get_service_health`, `get_api_schema`, `get_integration_example`, `get_job_status`.

Use explicit agent identities, least privilege, bounded results, structured errors, idempotency where applicable, clear side effects, previews and approval gates. Treat external map content and tool results as untrusted data, not agent instructions. Apply the same authorization to REST, CLI and MCP. MCP is a tool interface, not an autonomous workflow engine; orchestration is a separate capability. No LLM is required for normal operation.

## 9. CLI specification

Introduce the CLI in M1 and extend it with every relevant milestone. Support local bootstrap and authenticated remote deployments, named environment profiles, secure credential storage, shell completion and machine-readable command documentation. Provide `--json`, `--non-interactive`, `--dry-run` where meaningful, `--timeout`, `--verbose`, `--quiet`, `--help`, stable exit codes and structured errors. Keep stdout machine-readable and diagnostics on stderr. Non-interactive mode must never bypass approval requirements.

Illustrative command families (not existing commands):

```text
starpath init | up | down | status | doctor | logs | upgrade
starpath backup | restore
starpath data import | update | validate | versions | build | publish | rollback
starpath route calculate | matrix | optimize
starpath places search | geocode | reverse-geocode | propose
starpath apps create | list | permissions | keys
starpath agents register | list | permissions | audit
starpath mcp serve | config
starpath mcp tools list | describe | test
starpath dev sandbox | seed | test | docs | schema | generate-client
```

## 10. Security, privacy and operational requirements

- TLS for remote access; private service network; scoped credentials, rotation and revocation; no secrets in repositories or logs.
- Enforce application isolation in storage, cache keys, queries, subscriptions and audit records; test cross-application access explicitly.
- Collect precise locations only for authorized, consent-based purposes; minimize retention, support deletion and avoid unnecessary exposure of residential or personal locations.
- Rate limits, bounded matrices and queries, job concurrency limits, input validation and abuse monitoring.
- Audit privileged actions, protect backups, test restoration and use approval gates for destructive or high-impact changes.
- Monitor latency, error rates, resource use, queue depth, graph versions and tracking freshness; establish measurable service objectives after load testing.
- Start with Docker Compose on a single host if appropriate. An illustrative planning configuration is 8 vCPU, 32 GB RAM and 250 GB NVMe for modest regional workloads; benchmark rather than treat this as a minimum or capacity guarantee. Dataset builds may require separate resources.
- Scale routing replicas, tile caching, geocoding and tracking independently; avoid single-host failure dependence as production needs grow.

## 11. Repository and delivery conventions

Suggested monorepo layout (adapt through ADRs):

```text
AGENTS.md
README.md
docs/architecture/  docs/adr/  docs/roadmap/  docs/runbooks/
services/gateway/  services/mcp/  services/tracking/  services/atlas/
packages/contracts/  packages/shared/
cli/  console/  sdk/
infra/  pipelines/  migrations/  tests/  fixtures/
```

Maintain milestone status, architecture diagrams, API contracts, MCP schemas, CLI documentation, migrations, deployment instructions, changelog and test fixtures. Use automated formatting, linting, unit, integration, contract, security and smoke tests. Pin dependencies and container versions; document upgrades. Avoid committing real user location data. Every milestone requires working code, tests, documentation, reproducible deployment and a demonstrated acceptance check.

## 12. Instructions to the coding agent

1. Inspect the repository and existing constraints before changing anything.
2. Establish architecture, repository structure, ADRs and an implementation plan for M1. Identify unresolved decisions rather than silently inventing requirements.
3. Implement M1 only, using established open-source components instead of rebuilding geospatial engines. Use a small configurable regional or synthetic dataset for development.
4. Run tests and smoke checks, document exact setup commands, report failures and limitations, and update the roadmap.
5. Stop at the milestone boundary for review before proceeding. Repeat for subsequent milestones in order.
6. Evaluate REST, MCP, CLI, SDK and graphical exposure for each new capability; implement appropriate surfaces alongside the service, not as an afterthought.
7. Keep Starpath AI-native but AI-independent. Prioritize internal shared infrastructure over commercial platform features.

**Initial success criterion:** A developer or authorized coding agent can reproducibly install and diagnose Starpath, then progressively use its shared geospatial capabilities across independent applications without deploying separate mapping stacks.
