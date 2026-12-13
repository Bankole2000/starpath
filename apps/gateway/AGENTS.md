# AGENTS.md — gateway

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this app is
- Purpose: Starpath's single HTTP entry point. It authenticates applications, agents and operators, enforces scopes, rate limits and application isolation, writes audit records, handles approval requests, serves the REST API `/v1` and its contract documents, and proxies `/mcp` to the `mcp` service.
- Kind: server/API
- Stack: Go (ADR-003), `net/http`, OpenAPI 3.1 contract (ADR-009). Details in docs/TECHNICAL.md, Components.
- Depends on: packages/core (`authz`, `audit`, `approvals`, `store`, `log`, `errs`, `health`), packages/contracts; PostGIS and Redis on the private network; the `mcp` service.

## Commands
Use the `gateway` block in the README [Commands](../../README.md#commands) section (added with the first code). Run them from this folder, or `task` from the repository root.

## Rules for this app
- Configuration: secrets (database and Redis passwords, the bootstrap operator token) come from Compose secret files in the deployment (docs/DEPLOYMENT.md) and are never logged.
- Directories not to edit by hand: `gen/` (generated from packages/contracts).
- The contract comes first: change `packages/contracts/openapi/gateway.v1.yaml`, run `task generate`, then the handlers. Changes within `/v1` are additive only (docs/TECHNICAL.md, API compatibility).
- Authorization lives in `packages/core/authz` so that REST, MCP and the CLI share it (FR-005, FR-031); handlers never check scopes or application IDs by hand.
- Another application's resource answers 404 `NOT_FOUND`, never 403, and error bodies never name other applications.
- Every response in the tests is validated against the OpenAPI contract (TC-028).

## Release
Versioned separately; tags are `gateway-vX.Y.Z`. Record user-visible changes in this folder's CHANGELOG.md. Release steps are in docs/DEPLOYMENT.md; images are built and pushed in `.github/workflows/release.yml`, never on a developer machine or in an agent session.
