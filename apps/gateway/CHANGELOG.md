# Changelog — gateway

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `gateway-vX.Y.Z`.

## [Unreleased]
### Added
- Identity endpoints (TASK-020): `GET|POST /v1/applications`, `GET|PATCH /v1/applications/{id}` (capabilities, rate limit, status; operators only for changes), `GET|POST /v1/agents`, `GET|PATCH /v1/agents/{id}` (scopes, approval policy), `GET|POST /v1/credentials` (the secret in the create response only, with `Cache-Control: no-store`), `POST /v1/credentials/{id}/revoke` and `GET /v1/audit` (actor, action, since, until, cursor). Bodies are validated against the contract schemas (every problem listed) and limited to `GATEWAY_MAX_BODY_BYTES` (1 MiB). Every privileged action, allowed or refused, writes one audit record; another application's resources answer 404. Changed capabilities, rate limits and statuses apply from the next request. Agents can't set approval policies. Actions that need an operator's approval (`APPROVAL_REQUIRED_ACTIONS`, an agent's approval policy) are refused with 403 until approval requests arrive.
- The gateway service (M2): `GET /healthz`, `GET /v1/whoami` and `GET /metrics` (Prometheus, `metrics:read`); bearer authentication with credentials from packages/core (401 `AUTH_UNAUTHENTICATED` with `WWW-Authenticate: Bearer`), per-credential rate limits (429 `RATE_LIMITED` with `Retry-After`), request IDs (`X-Request-ID`), CORS from `GATEWAY_CORS_ORIGINS`, and error bodies with the statuses of the M2 wave contract. At start it makes `secrets/operator_token` the bootstrap operator credential. `gateway healthcheck` checks a running gateway. Logs never hold credentials, headers or query strings.
### Changed
### Fixed
### Removed
