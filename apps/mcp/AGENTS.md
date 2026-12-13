# AGENTS.md — mcp

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this app is
- Purpose: Starpath's native MCP server. AI agents discover and call Starpath's tools, resources and prompts over Streamable HTTP (through the gateway's `/mcp`) and, locally, over stdio through `starpath mcp serve`.
- Kind: server/API
- Stack: Go (ADR-003), the official MCP Go SDK, pinned to one MCP protocol revision. Details in docs/TECHNICAL.md, Components.
- Depends on: packages/contracts (`mcp/tools.v1.json`, generated types); the gateway's REST API.

## Commands
Use the `mcp` block in the README [Commands](../../README.md#commands) section (added with the first code). Run them from this folder, or `task` from the repository root.

## Rules for this app
- Configuration: the service holds no credential of its own. Every gateway call uses the calling agent's own credential, never a shared or administrator credential (docs/TECHNICAL.md, Security and privacy).
- Directories not to edit by hand: `gen/` (generated from packages/contracts).
- MCP can never do more than REST: no direct database or Redis access, no authorization logic of its own beyond hiding tools the caller's scopes don't allow.
- Tool schemas change only in `packages/contracts/mcp/tools.v1.json`, additively within a version.
- Tests never need an LLM or AI provider (NFR-007); use the MCP SDK client.

## Release
Versioned separately; tags are `mcp-vX.Y.Z`. Record user-visible changes in this folder's CHANGELOG.md. Release steps are in docs/DEPLOYMENT.md; images are built and pushed in `.github/workflows/release.yml`, never on a developer machine or in an agent session.
