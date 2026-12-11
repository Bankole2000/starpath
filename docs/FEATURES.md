# Features

Status: Approved | Owner: @Bankole2000 | Version: 1.0 | Last updated: 2026-12-10
References: PRD.md (requirements FR-), ROADMAP.md (milestones)
<!-- review:ignore-columns Requirements, Milestone, Status -->

## How this file works
This file is the list of everything the product lets someone do. It is drafted first and feeds the other documents: when it changes, the PRD requirements, DESIGN, TECHNICAL, TESTING and ROADMAP are updated to match, and they refer back to these IDs.

1. **Lists first.** Users, actions, resources and surfaces are short lists with stable IDs. Every feature is built from them, so the same thing always has the same name. Their details feed the other documents: users become roles and permissions, resources the data model and glossary, actions the api operations and audit events, surfaces the apps.
2. **A feature is one sentence:** *user* + *action* + *resource*, with a *scope* where it matters ("own posts only"), on one or more *surfaces*. Its *outcome* is what the user sees when it worked; it becomes the acceptance criterion.
3. **Journeys** group features in the order a user meets them. Milestones are cut from journeys, so each milestone delivers whole journeys end to end (ROADMAP.md).
4. **Status** records the decision only: `proposed`, `approved`, `deferred` or `out-of-scope`. Whether a feature is built is tracked in GitHub through its tasks, not here.
5. **Effective priority** is the lower of the feature's priority and its surface's priority (a Must feature on a Should surface is a Should there).
6. **IDs are stable:** never renumber or reuse them. Mark removed items `out-of-scope` instead of deleting them.
7. **Only humans approve.** Agents add new ideas as `proposed` and never change a status.
8. **Adding features:** open this file in `tools/doc-reviewer.html`, choose Review and use "+ Add item". "Build from lists" picks the user, action, resource, surfaces and journey from dropdowns ("+ New" adds a list item on the spot); "Describe in words" takes a sentence that an agent turns into a row.
9. **Generated columns:** the Requirements column (from the PRD), the journeys' Milestone column (from ROADMAP.md) and the coverage matrix are written by `node scripts/check-features.mjs --write`. Don't edit them by hand; CI fails when they are out of date.

## Users
Kinds: `person`, `app` (another program using the product), `agent` (a script or AI agent acting for someone) or `system` (the product itself: checks, calculations, scheduled jobs).

| ID | Name | Kind | Description | Priority |
|---|---|---|---|---|
| U-01 | Platform operator | person | Installs, configures, upgrades and monitors a Starpath deployment; manages applications, agents, credentials and datasets. | Must |
| U-02 | Application developer | person | Builds an internal location-based product (ride-hailing, food delivery, truck hiring, logistics) and integrates it with Starpath through the REST API, SDKs and CLI. | Must |
| U-03 | Internal application | app | A registered application backend calling Starpath with its own scoped credentials. It sees shared geographical data and only its own private data. | Must |
| U-04 | AI agent | agent | A coding or operations agent that uses Starpath through MCP or the CLI with scoped agent credentials, acting for an operator or developer. | Must |
| U-05 | Data editor | person | Edits, reviews and publishes geographical data (roads, closures, addresses, places) in Atlas. | Should |
| U-06 | Tracked device | app | A driver, courier or vehicle client that sends GPS positions for one authorized, consented tracking session of one application. | Must |
| U-07 | Contributor | person | An end user of an internal application who submits location corrections and disruption reports through that application. | Could |
| U-08 | System | system | Starpath itself: request checks, health checks, dataset builds, retention and other scheduled jobs. | Must |

## Actions
| ID | Verb | Meaning | Writes data |
|---|---|---|---|
| A-01 | creates | Adds a new record. | yes |
| A-02 | views | Lists records or opens one. | no |
| A-03 | edits | Changes fields of an existing record, including its status. | yes |
| A-05 | removes | Deletes a record permanently. | yes |
| A-06 | searches | Finds records by text, location or proximity. | no |
| A-08 | authenticates | Proves its identity with a credential and acts within that credential's scopes. | yes |
| A-09 | revokes | Ends a credential's validity before it expires. | yes |
| A-10 | rejects | Refuses a request that breaks a rule, with a stable error code. | no |
| A-11 | records | Stores a record as a side effect of another action (e.g. an audit entry). | yes |
| A-12 | installs | Prepares a host for a deployment: configuration, generated secrets and service definitions. | yes |
| A-13 | starts | Starts a deployment's services and waits until they are healthy. | yes |
| A-14 | stops | Stops a deployment's services, keeping their data. | yes |
| A-15 | diagnoses | Runs checks and reports each problem found with a suggested fix. | no |
| A-16 | imports | Loads external data, recording its source, checksum, licence and version. | yes |
| A-17 | builds | Produces a versioned artifact (routing graph, tiles, search index) from a dataset version. | yes |
| A-18 | publishes | Makes a version live for its consumers, keeping the previous one for rollback. | yes |
| A-19 | rolls back | Makes the previous version live again. | yes |
| A-20 | calculates | Computes a result on request without storing it. | no |
| A-21 | subscribes | Receives live updates as they happen. | no |
| A-22 | submits | Proposes a change, report or sensitive operation for review instead of applying it. | yes |
| A-23 | approves | Decides on a pending change or operation: approve or decline, with a reason. | yes |
| A-24 | discovers | Lists available capabilities, tools, resources and documentation with their schemas. | no |
| A-25 | sends | Delivers data points (e.g. GPS positions) to Starpath. | yes |
| A-26 | backs up | Copies databases and configuration to a protected backup. | yes |
| A-27 | restores | Replaces data and configuration from a backup. | yes |
| A-28 | cancels | Stops a running job before it finishes. | yes |

## Resources
Kinds: `stored` (kept in the database) or `derived` (calculated from stored data, e.g. a report or a total).

| ID | Name | Kind | Belongs to | Description |
|---|---|---|---|---|
| R-01 | Deployment | stored | — | A Starpath installation on a host: configuration file, environment profile, component versions and generated secrets (kept outside the repository). |
| R-02 | Service health | derived | R-01 | State, version and dependency checks of each running service (PostGIS, Redis, pipeline; later gateway, MCP, Valhalla, tiles, geocoder, tracking). |
| R-03 | Service log | derived | R-01 | Structured logs of a service, filtered by service, time and level; never contains secrets or unnecessary precise locations. |
| R-04 | Dataset version | stored | — | An immutable imported geographical dataset: source URL, region, checksum, size, licence, bounding box, import time and validation result. |
| R-05 | Application | stored | — | A registered internal application: name, status, allowed capabilities, rate limits and default map style. |
| R-06 | Agent | stored | R-05, or — | A registered AI agent identity: owning operator or application, scopes and approval policy. |
| R-07 | Credential | stored | R-05 or R-06 | A scoped API key or token: prefix, hash, scopes, expiry and last use. The secret is shown once and never stored. |
| R-08 | Audit record | stored | — | Who did what, when, through which interface (REST, CLI, MCP, console), on what, with which result. Append-only. |
| R-09 | Approval request | stored | — | A sensitive operation waiting for a human decision: requester, operation, dry-run preview, decision and decider. |
| R-10 | Routing graph | stored | R-04 | Valhalla routing tiles built from a dataset version; versioned, published and kept for rollback. |
| R-11 | Route | derived | R-10 | Geometry, distance, duration, alternatives and turn-by-turn instructions for a vehicle profile, with the graph version used. |
| R-12 | Distance matrix | derived | R-10 | Travel times and distances between sets of origins and destinations. |
| R-13 | Tileset | stored | R-04 | Vector map tiles built from a dataset version, with coverage, zoom range and attribution metadata. |
| R-14 | Map style | stored | R-05 | A MapLibre style owned by an application, referencing the shared base tiles. |
| R-15 | Place | derived | R-04 | An address or point of interest found by geocoding, reverse geocoding or search. |
| R-16 | Custom location | stored | R-05 | A location an application registers (pickup point, depot, entrance) with visibility `public`, `shared` or `private`. |
| R-17 | Tracking session | stored | R-05 | The authorized, consented tracking of one entity by one application: purpose, consent reference, retention period and expiry. |
| R-18 | Position | stored | R-17 | A GPS fix: time, coordinates, accuracy, speed and heading. The latest one is cached with an expiry; history is kept for the session's retention period. |
| R-19 | Map change | stored | R-04 | A proposed edit to roads, buildings, addresses, entrances, points of interest, restrictions or closures, with provenance and review state. |
| R-20 | Contribution | stored | R-05 | A report from an application's end user (missing place, road correction, disruption), with evidence and moderation state. |
| R-21 | Geofence | stored | R-05 | An application's area (service area, zone) that produces enter and exit events. |
| R-22 | Isochrone | derived | R-10 | The area reachable from a point within a time or distance, for a vehicle profile. |
| R-23 | Optimization plan | derived | R-10 | Vehicle routes for a set of stops that respect capacity, time windows and other supported constraints. |
| R-24 | Workflow run | stored | R-05 | A multi-step asynchronous job: steps, status, results, retries, approvals and history. |
| R-25 | Webhook subscription | stored | R-05 | An application's endpoint for events, with its signing secret and delivery history. |
| R-26 | MCP tool | derived | — | A capability exposed over MCP (tool, resource or prompt) with a versioned input and output schema. |
| R-27 | Backup | stored | R-01 | A protected copy of databases and configuration, with checksum and the result of its last restore test. |
| R-28 | Usage metrics | derived | R-05 | Requests, errors, latency and MCP invocations per application and agent. |
| R-29 | Matched trace | derived | R-10 | A GPS trace snapped to the road network. |
| R-30 | Tenant | stored | — | An external organization on the public multi-tenant platform (Cloud stretch goal). |
| R-31 | API description | derived | — | The machine-readable description of every interface: OpenAPI, JSON Schema, MCP tool schemas and CLI command documentation. |
| R-32 | Overlay | stored | R-05 | A custom dataset layered over the base data (e.g. service zones, private roads), visible to its application or shared. |

## Surfaces
Where a feature is offered: one row per app in `apps/` (from the project setup), plus SDKs people use directly.

| ID | Name | App or package | Description | Priority |
|---|---|---|---|---|
| S-01 | CLI | apps/cli | The `starpath` command for operators, developers and agents: local bootstrap of a host and authenticated remote administration, with `--json` output and stable exit codes. | Must |
| S-02 | Dataset pipeline | apps/pipeline | Worker that runs migrations and imports, validates, builds and publishes datasets. Operators drive it through the CLI and schedules; it has no public endpoint. | Must |
| S-03 | REST API | apps/gateway | The authenticated HTTP API for applications, agents and the console; the only network entry point to the services. | Must |
| S-04 | MCP server | apps/mcp | MCP tools, resources and prompts for AI agents, over local stdio and remote Streamable HTTP. | Must |
| S-05 | Tracking service | apps/tracking | GPS position ingestion and WebSocket subscriptions for live tracking. | Must |
| S-06 | Console | apps/console | Web console for operators and data editors: health, datasets, applications, agents, usage and map editing. | Must |
| S-07 | TypeScript SDK | sdks/typescript | Client library and MapLibre map components for web and Node.js applications. | Should |
| S-08 | Dart SDK | sdks/dart | Flutter/Dart client library and map widgets for mobile applications. | Should |

## Journeys
A journey is what one user does to reach a goal, as features in order. The Milestone column is generated from ROADMAP.md, where each milestone lists the journeys it delivers.

| ID | Name | Main user | Goal | Features, in order | Milestone |
|---|---|---|---|---|---|
| J-01 | Install and run a deployment | U-01 | Bring up a working Starpath on a clean host and know whether it is healthy | FT-001, FT-002, FT-003, FT-004, FT-005, FT-006, FT-007, FT-008 | M1 |
| J-02 | Import a regional dataset | U-01 | Load a verified regional or synthetic dataset that later builds can use | FT-009, FT-010, FT-011, FT-012, FT-013 | M1 |
| J-03 | Register applications and agents | U-01 | Give each application and agent its own scoped, auditable access | FT-014, FT-015, FT-016, FT-017, FT-018, FT-019, FT-020, FT-021, FT-022, FT-023 | M2 |
| J-04 | Discover and call Starpath as an agent or developer | U-04 | Find what Starpath can do and call it safely, with approval for sensitive operations | FT-024, FT-025, FT-026, FT-027, FT-028, FT-029 | M2 |
| J-05 | Calculate routes | U-03 | Get routes, ETAs and matrices for the right vehicle from a known graph version | FT-030, FT-031, FT-032, FT-033, FT-034, FT-035 | M3 |
| J-06 | Display maps | U-02 | Show shared base maps in each application's own style, with routes drawn on them | FT-036, FT-037, FT-038, FT-039, FT-097, FT-040, FT-041 | M4 |
| J-07 | Find places | U-03 | Turn addresses into coordinates and back, and keep application-specific locations private | FT-042, FT-043, FT-044, FT-045, FT-046, FT-047, FT-048 | M5 |
| J-08 | Track live entities | U-06 | Follow consented, authorized entities in real time without leaking them across applications | FT-049, FT-050, FT-051, FT-052, FT-053, FT-054, FT-055, FT-056, FT-057 | M6 |
| J-09 | Edit and publish map data | U-05 | Correct the map and see the change in routing, tiles and search, with rollback | FT-058, FT-059, FT-060, FT-061, FT-062, FT-063, FT-064, FT-065 | M7 |
| J-10 | Contribute corrections | U-07 | Report a map problem and have it reviewed and fixed | FT-066, FT-067, FT-068, FT-069 | M8 |
| J-11 | Use advanced geospatial services | U-03 | Use geofences, isochrones, map matching and multi-stop optimization | FT-070, FT-071, FT-072, FT-073, FT-074, FT-075 | M9 |
| J-12 | Run workflows | U-04 | Run bounded multi-step jobs, watch them and get results, with approvals where needed | FT-076, FT-077, FT-078, FT-079, FT-080, FT-081 | M10 |
| J-13 | Operate and observe | U-01 | Diagnose failures, inspect datasets and usage, and recover from backups | FT-082, FT-083, FT-084, FT-085, FT-086, FT-087, FT-088 | M11 |
| J-14 | Integrate with SDKs | U-02 | Build an application on Starpath quickly with SDKs, examples and a sandbox | FT-089, FT-090, FT-091, FT-092, FT-093, FT-094 | M12 |
| J-15 | Use the public cloud platform | U-02 | Use Starpath as an external organization without self-hosting (stretch goal) | FT-095, FT-096 | M13 |

## Features
| ID | User | Action | Resource | Scope | Surfaces | Outcome | Priority | Depends on | Journey | Requirements | Status |
|---|---|---|---|---|---|---|---|---|---|---|---|
| FT-001 | U-01 Platform operator | A-12 installs | R-01 Deployment | — | S-01 | `starpath init` writes a valid configuration and generated secrets for a new deployment, never overwriting existing files without confirmation | Must | — | J-01 | FR-001 | approved |
| FT-002 | U-01 Platform operator | A-15 diagnoses | R-01 Deployment | Host and configuration | S-01 | `starpath doctor` and `starpath config validate` report each problem (Docker, Compose, ports, disk, memory, invalid or missing settings) with where it is and how to fix it, and exit non-zero | Must | FT-001 | J-01 | FR-001 | approved |
| FT-003 | U-01 Platform operator | A-13 starts | R-01 Deployment | — | S-01 | `starpath up` starts PostGIS, Redis and the pipeline, applies migrations, waits for every health check and reports success or the failing service | Must | FT-001 | J-01 | FR-001 | approved |
| FT-004 | U-01 Platform operator | A-02 views | R-02 Service health | — | S-01 | `starpath status` lists each service with state, version and health; `--json` gives the same in a stable schema | Must | FT-003 | J-01 | FR-002 | approved |
| FT-005 | U-01 Platform operator | A-02 views | R-03 Service log | — | S-01 | `starpath logs <service>` shows the service's structured logs, with follow and since options, and no secrets | Must | FT-003 | J-01 | FR-001 | approved |
| FT-006 | U-01 Platform operator | A-14 stops | R-01 Deployment | — | S-01 | `starpath down` stops the services; data volumes remain and the next `up` resumes with the same data | Must | FT-003 | J-01 | FR-001 | approved |
| FT-007 | U-08 System | A-15 diagnoses | R-02 Service health | Every service | S-02 | Every Starpath service exposes a health check that includes its dependencies; an unhealthy dependency shows as unhealthy in `starpath status` | Must | — | J-01 | FR-002 | approved |
| FT-008 | U-04 AI agent | A-02 views | R-02 Service health | Non-interactive CLI | S-01 | An agent runs CLI commands with `--json --non-interactive` and gets machine-readable output on stdout, diagnostics on stderr and stable exit and error codes; prompts never appear and approvals are never bypassed | Must | FT-004 | J-01 | FR-002 | approved |
| FT-009 | U-01 Platform operator | A-16 imports | R-04 Dataset version | Configured region | S-01, S-02 | `starpath data import` downloads the configured OSM extract, verifies its checksum and records source, region, checksum, licence, bounding box and version | Must | FT-003 | J-02 | FR-003 | approved |
| FT-010 | U-01 Platform operator | A-16 imports | R-04 Dataset version | Bundled synthetic dataset | S-01, S-02 | `starpath data import --synthetic` loads the small bundled synthetic dataset offline, for development, tests and smoke checks | Must | FT-003 | J-02 | FR-003 | approved |
| FT-011 | U-08 System | A-10 rejects | R-04 Dataset version | Invalid imports | S-02 | An import with a checksum mismatch, unreadable or empty file fails with a stable error code and leaves no partial dataset version | Must | FT-009 | J-02 | FR-003 | approved |
| FT-012 | U-01 Platform operator | A-02 views | R-04 Dataset version | — | S-01 | `starpath data versions` lists dataset versions with region, source, checksum, import time and validation result | Must | FT-009 | J-02 | FR-003 | approved |
| FT-013 | U-01 Platform operator | A-15 diagnoses | R-04 Dataset version | One version | S-01, S-02 | `starpath data validate` re-checks a stored dataset version's checksum and contents and reports any problem | Should | FT-009 | J-02 | FR-003 | approved |
| FT-014 | U-01 Platform operator | A-01 creates | R-05 Application | — | S-01, S-03 | The application appears in `starpath apps list` with its allowed capabilities and rate limits | Must | FT-003 | J-03 | FR-004 | approved |
| FT-015 | U-01 Platform operator | A-01 creates | R-07 Credential | For one application or agent | S-01, S-03 | A credential with the chosen scopes and expiry is issued; its secret is shown once and only its hash is stored | Must | FT-014 | J-03 | FR-004 | approved |
| FT-016 | U-01 Platform operator | A-01 creates | R-06 Agent | — | S-01, S-03 | The agent appears in `starpath agents list` with its owner, scopes and approval policy | Must | FT-014 | J-03 | FR-004 | approved |
| FT-017 | U-01 Platform operator | A-03 edits | R-05 Application | Capabilities and rate limits | S-01, S-03 | Changed permissions and limits apply from the next request | Must | FT-014 | J-03 | FR-004 | approved |
| FT-018 | U-01 Platform operator | A-09 revokes | R-07 Credential | — | S-01, S-03 | Requests with the revoked credential fail from then on | Must | FT-015 | J-03 | FR-004 | approved |
| FT-019 | U-03 Internal application | A-08 authenticates | R-07 Credential | Own credentials | S-03 | The application calls the API with its credential and can use exactly its granted capabilities | Must | FT-015 | J-03 | FR-004 | approved |
| FT-020 | U-08 System | A-10 rejects | R-07 Credential | Unauthenticated, out-of-scope, cross-application or over-limit requests | S-03, S-04 | The request is refused with a stable error code (unauthenticated, forbidden, rate limited) and reveals nothing about other applications' data | Must | FT-019 | J-03 | FR-005 | approved |
| FT-021 | U-08 System | A-11 records | R-08 Audit record | Privileged actions on every interface | S-01, S-03, S-04 | Each privileged action creates an audit record with actor, interface, action, target and result | Must | FT-014 | J-03 | FR-006 | approved |
| FT-022 | U-01 Platform operator | A-02 views | R-08 Audit record | — | S-01, S-03 | `starpath agents audit` lists and filters audit records by actor, action and time | Must | FT-021 | J-03 | FR-006 | approved |
| FT-023 | U-01 Platform operator | A-08 authenticates | R-07 Credential | Named remote profile | S-01 | The CLI connects to a remote deployment through a named environment profile; the credential is kept in the operating system's credential store, not in plain text | Must | FT-015 | J-03 | FR-004 | approved |
| FT-024 | U-04 AI agent | A-24 discovers | R-26 MCP tool | Tools its scopes allow | S-04, S-01 | The agent lists tools, resources and prompts with their schemas, and sees only those its scopes allow | Must | FT-016 | J-04 | FR-007 | approved |
| FT-025 | U-04 AI agent | A-02 views | R-02 Service health | Through MCP | S-04 | The health tool returns each service's status as structured content | Must | FT-024 | J-04 | FR-007 | approved |
| FT-026 | U-04 AI agent | A-08 authenticates | R-07 Credential | Remote Streamable HTTP and local stdio | S-04 | A remote MCP client connects with MCP-compatible authorization; a local stdio server uses a configured credential; both act within the agent's scopes | Must | FT-016 | J-04 | FR-007 | approved |
| FT-027 | U-04 AI agent | A-22 submits | R-09 Approval request | Sensitive operations | S-04, S-01, S-03 | A sensitive operation returns an approval request with a dry-run preview instead of running | Must | FT-024 | J-04 | FR-008 | approved |
| FT-028 | U-01 Platform operator | A-23 approves | R-09 Approval request | — | S-01, S-03 | An approved operation runs once; a declined one never runs; both decisions are audited | Must | FT-027 | J-04 | FR-008 | approved |
| FT-029 | U-02 Application developer | A-24 discovers | R-31 API description | — | S-03, S-01 | OpenAPI, JSON Schema and CLI command documentation are served and match the implemented interfaces (contract tests) | Must | FT-014 | J-04 | FR-009 | approved |
| FT-030 | U-01 Platform operator | A-17 builds | R-10 Routing graph | From one dataset version | S-01, S-02 | `starpath data build --target routing` builds a Valhalla graph whose version names its dataset version | Must | FT-009 | J-05 | FR-010 | approved |
| FT-031 | U-01 Platform operator | A-18 publishes | R-10 Routing graph | — | S-01, S-02 | Routing switches to the new graph without failed requests; the previous graph is kept for rollback | Must | FT-030 | J-05 | FR-010 | approved |
| FT-032 | U-03 Internal application | A-20 calculates | R-11 Route | Car, truck, motorcycle, bicycle and pedestrian profiles | S-03, S-04, S-01 | The response has geometry, distance, duration, alternatives, turn-by-turn instructions and the graph version | Must | FT-031, FT-019 | J-05 | FR-011 | approved |
| FT-033 | U-03 Internal application | A-20 calculates | R-12 Distance matrix | Up to the configured size | S-03, S-04, S-01 | Times and distances for every origin–destination pair | Must | FT-031, FT-019 | J-05 | FR-011 | approved |
| FT-034 | U-08 System | A-10 rejects | R-11 Route | Invalid input, unsupported options, unroutable points, oversize requests | S-03, S-04 | The request is refused with a stable error code saying what to change | Must | FT-032 | J-05 | FR-011 | approved |
| FT-035 | U-03 Internal application | A-20 calculates | R-11 Route | Vehicle dimensions and access restrictions | S-03, S-04, S-01 | A truck route avoids roads mapped as forbidden for its height, weight or access | Must | FT-032 | J-05 | FR-011 | approved |
| FT-036 | U-01 Platform operator | A-17 builds | R-13 Tileset | From one dataset version | S-01, S-02 | `starpath data build --target tiles` builds vector tiles with coverage and attribution metadata | Must | FT-009 | J-06 | FR-012 | approved |
| FT-037 | U-01 Platform operator | A-18 publishes | R-13 Tileset | — | S-01, S-02 | The new tiles are served through the gateway; the previous tileset is kept for rollback | Must | FT-036 | J-06 | FR-012 | approved |
| FT-038 | U-02 Application developer | A-01 creates | R-14 Map style | Own application | S-03, S-01 | The application's style is stored and references the shared base tiles without copying them | Must | FT-037, FT-014 | J-06 | FR-013 | approved |
| FT-039 | U-03 Internal application | A-02 views | R-13 Tileset | With its own style | S-03, S-06 | Two applications display the same base tiles with different styles, with attribution visible | Must | FT-038 | J-06 | FR-013 | approved |
| FT-040 | U-02 Application developer | A-02 views | R-11 Route | Drawn on a map | S-06 | A calculated route renders correctly on the console's demo map | Must | FT-039, FT-032 | J-06 | FR-013 | approved |
| FT-041 | U-04 AI agent | A-24 discovers | R-13 Tileset | Coverage, styles and metadata | S-04, S-03 | Map coverage, style and tile metadata are available as API responses and MCP resources | Must | FT-037 | J-06 | FR-012 | approved |
| FT-042 | U-01 Platform operator | A-17 builds | R-15 Place | Search index from one dataset version | S-01, S-02 | The geocoder index is built from a dataset version and its version is identifiable | Must | FT-009 | J-07 | FR-014 | approved |
| FT-043 | U-03 Internal application | A-06 searches | R-15 Place | Forward geocoding, autocomplete and points of interest | S-03, S-04, S-01 | Known addresses resolve; results are paginated and bounded | Must | FT-042, FT-019 | J-07 | FR-014 | approved |
| FT-044 | U-03 Internal application | A-06 searches | R-15 Place | Reverse geocoding by coordinates | S-03, S-04, S-01 | Coordinates return the nearest address or place | Must | FT-042, FT-019 | J-07 | FR-014 | approved |
| FT-045 | U-03 Internal application | A-01 creates | R-16 Custom location | Own application, chosen visibility | S-03, S-04, S-01 | The location is validated and becomes searchable according to its visibility | Must | FT-043 | J-07 | FR-015 | approved |
| FT-046 | U-03 Internal application | A-03 edits | R-16 Custom location | Own locations only | S-03, S-04, S-01 | The change is searchable on the next request | Must | FT-045 | J-07 | FR-015 | approved |
| FT-047 | U-03 Internal application | A-05 removes | R-16 Custom location | Own locations only | S-03, S-01 | The location no longer appears in any search | Should | FT-045 | J-07 | FR-015 | approved |
| FT-048 | U-08 System | A-10 rejects | R-16 Custom location | Another application's private locations | S-03, S-04 | Private locations never appear in, or can be inferred from, another application's results | Must | FT-045 | J-07 | FR-005 | approved |
| FT-049 | U-03 Internal application | A-01 creates | R-17 Tracking session | Own application, with consent reference and purpose | S-03, S-05 | The session has a retention period and expiry, and a device token limited to it is issued | Must | FT-019 | J-08 | FR-016 | approved |
| FT-050 | U-06 Tracked device | A-25 sends | R-18 Position | Its authorized session only | S-05 | Positions with timestamp, accuracy, speed and heading are accepted and the current position is updated | Must | FT-049 | J-08 | FR-016 | approved |
| FT-051 | U-03 Internal application | A-21 subscribes | R-18 Position | Own sessions | S-05 | Updates arrive in real time and resume after a reconnect without losing the current position | Must | FT-050 | J-08 | FR-017 | approved |
| FT-052 | U-03 Internal application | A-06 searches | R-18 Position | Nearby entities in own sessions | S-03, S-05 | Entities within the radius are returned, from the application's own sessions only | Must | FT-050 | J-08 | FR-017 | approved |
| FT-053 | U-03 Internal application | A-02 views | R-18 Position | History of own sessions, within retention | S-03 | The session's position history is returned for the requested time range | Must | FT-050 | J-08 | FR-017 | approved |
| FT-054 | U-03 Internal application | A-05 removes | R-17 Tracking session | Own sessions, with their history | S-03 | The session and its positions are deleted and can no longer be read | Must | FT-049 | J-08 | FR-016 | approved |
| FT-055 | U-08 System | A-05 removes | R-18 Position | Past the retention period | S-05 | A scheduled retention job deletes expired positions and sessions | Must | FT-050 | J-08 | FR-018 | approved |
| FT-056 | U-08 System | A-10 rejects | R-18 Position | Expired, unauthorized or cross-application access | S-05, S-03, S-04 | Positions of expired or other applications' sessions cannot be sent, read or subscribed to | Must | FT-050 | J-08 | FR-005 | approved |
| FT-057 | U-04 AI agent | A-02 views | R-18 Position | Only sessions its scopes authorize | S-04 | An agent reads positions of authorized sessions only; there is no open person lookup | Should | FT-053 | J-08 | FR-017 | approved |
| FT-058 | U-05 Data editor | A-22 submits | R-19 Map change | Roads, buildings, addresses, entrances, points of interest, restrictions | S-06, S-03 | The change is saved with provenance and waits for review | Must | FT-014 | J-09 | FR-019 | approved |
| FT-059 | U-05 Data editor | A-22 submits | R-19 Map change | Temporary closures with a time window | S-06, S-03, S-01 | The closure is saved with its time window and waits for review | Must | FT-058 | J-09 | FR-019 | approved |
| FT-060 | U-08 System | A-10 rejects | R-19 Map change | Invalid topology or attributes | S-02, S-03 | A change that breaks road topology or has invalid attributes is refused with the reason | Must | FT-058 | J-09 | FR-019 | approved |
| FT-061 | U-05 Data editor | A-23 approves | R-19 Map change | Changes by other editors | S-06, S-03, S-01 | The change is approved or declined with a reason, and the decision is audited | Must | FT-058 | J-09 | FR-019 | approved |
| FT-062 | U-01 Platform operator | A-18 publishes | R-04 Dataset version | Merging approved changes | S-01, S-02 | A new dataset version is built and the affected routing graph, tiles and search index are rebuilt; a new road becomes visible and routable | Must | FT-061, FT-031, FT-037, FT-042 | J-09 | FR-020 | approved |
| FT-063 | U-01 Platform operator | A-19 rolls back | R-04 Dataset version | — | S-01, S-02 | The previous version is live again for routing, tiles and search | Must | FT-062 | J-09 | FR-020 | approved |
| FT-064 | U-04 AI agent | A-22 submits | R-19 Map change | Proposals only | S-04, S-01 | The proposal waits for review; publication needs an authorized human | Should | FT-058, FT-024 | J-09 | FR-008 | approved |
| FT-065 | U-05 Data editor | A-01 creates | R-32 Overlay | Own application or shared | S-06, S-03 | The overlay is versioned and shown only to the applications allowed to see it | Should | FT-058 | J-09 | FR-019 | approved |
| FT-066 | U-07 Contributor | A-22 submits | R-20 Contribution | Through an application | S-03, S-07, S-08 | The report is received with its evidence and can be tracked | Should | FT-019 | J-10 | FR-021 | approved |
| FT-067 | U-08 System | A-06 searches | R-20 Contribution | Likely duplicates | S-02, S-03 | Likely duplicates are linked for the moderator | Should | FT-066 | J-10 | FR-021 | approved |
| FT-068 | U-05 Data editor | A-23 approves | R-20 Contribution | Moderation queue | S-06, S-03 | An approved contribution becomes a map change; a declined one records the reason; every decision is audited | Should | FT-066, FT-058 | J-10 | FR-021 | approved |
| FT-069 | U-07 Contributor | A-02 views | R-20 Contribution | Own contributions | S-03, S-07, S-08 | The contributor sees whether the report was accepted or declined | Could | FT-066 | J-10 | FR-021 | approved |
| FT-070 | U-03 Internal application | A-01 creates | R-21 Geofence | Own application | S-03, S-04, S-01 | The geofence is stored and validated | Should | FT-019 | J-11 | FR-022 | approved |
| FT-071 | U-03 Internal application | A-21 subscribes | R-21 Geofence | Enter and exit events of own sessions | S-05, S-03 | Enter and exit events arrive for tracked entities | Should | FT-070, FT-050 | J-11 | FR-022 | approved |
| FT-072 | U-03 Internal application | A-20 calculates | R-22 Isochrone | — | S-03, S-04, S-01 | The reachable area for the time or distance is returned | Should | FT-031, FT-019 | J-11 | FR-022 | approved |
| FT-073 | U-03 Internal application | A-20 calculates | R-29 Matched trace | — | S-03, S-04, S-01 | The GPS trace is returned snapped to roads | Should | FT-031, FT-019 | J-11 | FR-022 | approved |
| FT-074 | U-03 Internal application | A-20 calculates | R-23 Optimization plan | Capacity, time windows and other supported constraints | S-03, S-04, S-01 | Vehicle routes respect every supported constraint; unsupported constraints are refused | Should | FT-033 | J-11 | FR-023 | approved |
| FT-075 | U-03 Internal application | A-20 calculates | R-11 Route | Traffic-aware, where reliable traffic data exists | S-03, S-04 | Routes use traffic data where it exists, and say clearly when it does not | Could | FT-032 | J-11 | FR-023 | approved |
| FT-076 | U-04 AI agent | A-01 creates | R-24 Workflow run | Bounded, from a template | S-03, S-04, S-01 | The run is accepted with an ID and limits, and starts | Should | FT-024 | J-12 | FR-024 | approved |
| FT-077 | U-04 AI agent | A-02 views | R-24 Workflow run | Own runs | S-03, S-04, S-01 | Progress, step status and results are returned | Should | FT-076 | J-12 | FR-024 | approved |
| FT-078 | U-04 AI agent | A-28 cancels | R-24 Workflow run | Own runs | S-03, S-04, S-01 | The run stops and its state says so | Should | FT-076 | J-12 | FR-024 | approved |
| FT-079 | U-04 AI agent | A-20 calculates | R-24 Workflow run | Dry-run preview | S-03, S-04, S-01 | A preview of the steps and their effects is returned with no side effects | Should | FT-076 | J-12 | FR-024 | approved |
| FT-080 | U-03 Internal application | A-01 creates | R-25 Webhook subscription | Own application | S-03, S-01 | Events are delivered signed, with retries and a delivery history | Should | FT-019 | J-12 | FR-025 | approved |
| FT-081 | U-08 System | A-03 edits | R-24 Workflow run | Failed steps | S-02 | Failed steps are retried idempotently within limits; failures and retries are visible | Should | FT-076 | J-12 | FR-024 | approved |
| FT-082 | U-01 Platform operator | A-02 views | R-02 Service health | In the console | S-06 | The console shows each service's health, version and recent errors | Should | FT-004 | J-13 | FR-026 | approved |
| FT-083 | U-01 Platform operator | A-02 views | R-04 Dataset version | With builds, in the console | S-06 | The console shows dataset versions and the status and logs of their builds | Should | FT-012 | J-13 | FR-026 | approved |
| FT-084 | U-01 Platform operator | A-02 views | R-28 Usage metrics | — | S-06, S-03, S-01 | Requests, errors, latency and MCP invocations per application and agent are shown | Should | FT-021 | J-13 | FR-026 | approved |
| FT-085 | U-01 Platform operator | A-26 backs up | R-27 Backup | Manual and scheduled | S-01, S-02 | A backup with checksum is written to protected storage | Must | FT-003 | J-13 | FR-027 | approved |
| FT-086 | U-01 Platform operator | A-27 restores | R-27 Backup | — | S-01 | `starpath restore` restores a backup, and a scheduled restore test records its result | Must | FT-085 | J-13 | FR-027 | approved |
| FT-087 | U-08 System | A-16 imports | R-04 Dataset version | Scheduled map updates | S-02 | Updated extracts are imported on schedule and wait for publication | Should | FT-009 | J-13 | FR-027 | approved |
| FT-088 | U-01 Platform operator | A-03 edits | R-05 Application | Permissions and credentials, in the console | S-06 | Operators manage applications, agents and credentials in the console with the same rules as the CLI | Should | FT-017 | J-13 | FR-026 | approved |
| FT-089 | U-02 Application developer | A-20 calculates | R-11 Route | Through an SDK | S-07, S-08 | A route is calculated with a few lines of SDK code using typed requests and errors | Should | FT-032 | J-14 | FR-028 | approved |
| FT-090 | U-02 Application developer | A-02 views | R-13 Tileset | Through SDK map components | S-07, S-08 | A styled map with routes and markers renders using the SDK's components | Should | FT-039 | J-14 | FR-028 | approved |
| FT-091 | U-06 Tracked device | A-25 sends | R-18 Position | Through an SDK tracking client | S-08, S-07 | The SDK sends positions with batching and reconnects | Should | FT-050 | J-14 | FR-028 | approved |
| FT-092 | U-02 Application developer | A-06 searches | R-15 Place | Through an SDK | S-07, S-08 | Search and autocomplete work through typed SDK calls | Should | FT-043 | J-14 | FR-028 | approved |
| FT-093 | U-02 Application developer | A-13 starts | R-01 Deployment | Sandbox with synthetic data | S-01 | `starpath dev sandbox` starts a local deployment seeded with synthetic data and test credentials | Should | FT-010, FT-014 | J-14 | FR-029 | approved |
| FT-094 | U-02 Application developer | A-24 discovers | R-31 API description | Machine-readable, with generated clients | S-01, S-03 | `starpath dev docs` and `dev generate-client` produce documentation and typed clients from the contracts | Should | FT-029 | J-14 | FR-009 | approved |
| FT-095 | U-02 Application developer | A-01 creates | R-30 Tenant | Self-service | S-03, S-06 | An external organization signs up and gets an isolated tenant | Won't | FT-014 | J-15 | FR-030 | approved |
| FT-096 | U-08 System | A-11 records | R-28 Usage metrics | Per tenant, for billing | S-03 | Usage is metered per tenant | Won't | FT-095 | J-15 | FR-030 | approved |
| FT-097 | U-03 Internal application | A-01 creates | R-07 Credential | Short-lived, read-only client token for its own browser and mobile clients: its tiles, styles and tile metadata only | S-03 | The application's clients load its map with the token, from its registered origins, until it expires; the token can do nothing else | Must | FT-014, FT-039 | J-06 | — (new) | proposed |

## Coverage matrix
Generated from the Features table (approved and proposed features only); don't edit it by hand. Each cell lists the actions a user can take on a resource. An empty cell is not an error, but it is worth a look: who can change or remove this resource?

<!-- matrix:start -->
| User \ Resource | Deployment | Service health | Service log | Dataset version | Application | Agent | Credential | Audit record | Approval request | Routing graph | Route | Distance matrix | Tileset | Map style | Place | Custom location | Tracking session | Position | Map change | Contribution | Geofence | Isochrone | Optimization plan | Workflow run | Webhook subscription | MCP tool | Backup | Usage metrics | Matched trace | Tenant | API description | Overlay |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| U-01 Platform operator | installs, diagnoses, starts, stops | views | views | imports, views, diagnoses, publishes, rolls back | creates, edits | creates | creates, revokes, authenticates | views | approves | builds, publishes |  |  | builds, publishes |  | builds |  |  |  |  |  |  |  |  |  |  |  | backs up, restores | views |  |  |  |  |
| U-02 Application developer | starts |  |  |  |  |  |  |  |  |  | views, calculates |  | views | creates | searches |  |  |  |  |  |  |  |  |  |  |  |  |  |  | creates | discovers |  |
| U-03 Internal application |  |  |  |  |  |  | authenticates, creates |  |  |  | calculates | calculates | views |  | searches | creates, edits, removes | creates, removes | subscribes, searches, views |  |  | creates, subscribes | calculates | calculates |  | creates |  |  |  | calculates |  |  |  |
| U-04 AI agent |  | views |  |  |  |  | authenticates |  | submits |  |  |  | discovers |  |  |  |  | views | submits |  |  |  |  | creates, views, cancels, calculates |  | discovers |  |  |  |  |  |  |
| U-05 Data editor |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  | submits, approves | approves |  |  |  |  |  |  |  |  |  |  |  | creates |
| U-06 Tracked device |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  | sends |  |  |  |  |  |  |  |  |  |  |  |  |  |  |
| U-07 Contributor |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  |  | submits, views |  |  |  |  |  |  |  |  |  |  |  |  |
| U-08 System |  | diagnoses |  | rejects, imports |  |  | rejects | records |  |  | rejects |  |  |  |  | rejects |  | removes, rejects | rejects | searches |  |  |  | edits |  |  |  | records |  |  |  |  |
<!-- matrix:end -->

## Gaps
Questions found while building the lists that the features don't answer yet. Each needs a decision: add a feature (as `proposed`), or note here that it is intentionally missing.

- Upgrades: starpath.md lists `starpath upgrade` but no milestone describes it. Suggested for M2, with the first server image release; no feature yet.
- Removing applications and agents (removes on R-05, R-06) is not in the spec. Revoking credentials (FT-018) covers the security need; deleting an application would also have to delete its private data.
- Who approves map changes when there is only one editor (FT-061, "changes by other editors"): drafted as a setting, `ATLAS_REQUIRE_SECOND_REVIEWER` (default true), that a solo operator can turn off.
- Whether agents are owned by an operator, an application, or both (R-06 "Belongs to") is not in the spec; drafted as both.
- The Cloud stretch goal (J-15) is drafted with priority Won't, so it is visible but not planned.
- Maps in an application's own clients: browsers and mobile apps can't hold the application's credential, so FT-039 alone doesn't let them load tiles. FT-097 (proposed) adds short-lived, read-only client tokens; the alternative is each application proxying tiles (PRD, Open decisions).

## Not features
Requirements that are not user + action + resource stay in the PRD: quality targets (NFR-), constraints, and "works on every surface" requirements, which the Surfaces list covers.

## Approval
Revision 0.2 approved by the owner (reviewer name not set in the review file) on 2026-12-10 (docs/reviews/2026-12-10-FEATURES.md, docs/reviews/2026-12-10-FEATURES-2.md); recorded as version 1.0.
