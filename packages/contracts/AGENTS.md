# AGENTS.md — packages/contracts

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this package is
- Purpose: Starpath's interface contracts (ADR-009). JSON Schemas for every shape the interfaces exchange (`schemas/`), the error-code registry (`errors.json`, documented in `errors.md`), Go types generated from both (`gen/`), and `contracts.Validate`, which reports every problem in a document with its JSON path. From M2 it also holds the gateway's OpenAPI document (`openapi/gateway.v1.yaml`, whose schemas are the files in `schemas/`) and the MCP server contract (`mcp/tools.v1.json`: the pinned MCP protocol revision and SDK, and every tool, resource and prompt with its scope), loaded by `LoadMCPManifest` and checked with `ValidateToolInput` and `ValidateToolOutput`.
- Kind: API contract
- Used by: packages/core, apps/cli, apps/pipeline; from M2 apps/gateway and apps/mcp; from M6 apps/tracking; the SDKs in M12.
- Stack: JSON Schema 2020-12; Go; generator `github.com/atombender/go-jsonschema` (pinned as a `tool` in go.mod); validator `github.com/santhosh-tekuri/jsonschema/v6`.

## Rules for this package
- Packages are not deployed or versioned on their own; they ship inside the apps that use them.
- A change here affects every consumer. Run the checks of every app listed under "Used by" (README [Commands](../../README.md#commands) section), not just this package's.
- Schemas are versioned in their file name (`config.v1.json`). Within a version, changes are additive only: new optional properties, new enum values only where consumers tolerate them. A breaking change is a new file (`config.v2.json`) and follows docs/TECHNICAL.md, API compatibility.
- Error codes are stable: never rename one, reuse one or change its meaning or exit code; add a new code instead.
- Every schema has valid examples and an `invalid-cases.json` in `examples/<schema>/`; add cases with every change. The tests require them.
- The OpenAPI document references schemas as `../schemas/<name>` and defines no request or response shape inline (only the `/healthz` liveness body and the raw documents: `/v1/openapi.yaml`, `/v1/schemas/{name}` and the Prometheus text of `/metrics`), so every consumer gets generated types; its tests check it against the OpenAPI 3.1 schema (`testdata/`), that every reference resolves, every operation states its scope, and every example matches its schema.
- `mcp/tools.v1.json` follows the same rules: tool schemas are object schemas that reference `../schemas/<name>` (only trivial inputs, such as one ID, are inline), and every tool has `examples/mcp/<tool>/` with `input-valid-*.json`, `output-valid-*.json`, `input-invalid-cases.json` and `output-invalid-cases.json`. Its `protocolRevision` and `sdk.version` must match docs/TECHNICAL.md, Components (a test checks it); change them only after checking the current MCP specification and SDK release.
- Never import from an app. Never put secrets or environment-specific values here.
- Generated files: `gen/types.go` (from every `schemas/*.json`, by `internal/gentypes`, which names each schema's Go type after its `title`), `gen/errors.go` and `errors.md` (from `errors.json`, by `internal/generrors`). Never edit them by hand; run `task generate` (or `go generate ./...` here). CI fails when they are out of date (`task generate:check`).
