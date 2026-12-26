# Changelog — mcp

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `mcp-vX.Y.Z`.

## [Unreleased]
### Added
- The MCP server (M2, TASK-022): Streamable HTTP at `/mcp` on port 19481, behind the gateway's `/mcp`, built with the official MCP Go SDK v1.9.1 and pinned to protocol revision 2026-07-28 (`mcp/tools.v1.json`). Each request is authenticated with the gateway (`GET /v1/whoami`; 401 with `WWW-Authenticate: Bearer` otherwise) and lists only the tools, resources and prompts the caller's scopes allow. Tools `whoami`, `get_health` (`health:read`; `status.v1.json` as structured content), `search_audit` (`audit:read`), `revoke_credential` (`credentials:revoke`; the pending approval request when the gateway holds it) and `get_approval`; resources `starpath://status` and `starpath://openapi/gateway.v1`; prompt `diagnose_deployment`. Every call goes to the gateway with the caller's own credential and `X-Starpath-Interface: mcp`; the service holds none. Arguments and results are checked against the contract; a failed call is `isError` with the error body as structured content. Tool schemas are sent self-contained. `mcp healthcheck` checks a running server. Settings: `STARPATH_GATEWAY_URL`, `MCP_GATEWAY_TIMEOUT` (30s), `MCP_READ_HEADER_TIMEOUT` and `MCP_SHUTDOWN_TIMEOUT` (10s).
### Changed
### Fixed
### Removed
