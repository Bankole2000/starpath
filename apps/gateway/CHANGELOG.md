# Changelog — gateway

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `gateway-vX.Y.Z`.

## [Unreleased]
### Added
- The gateway service (M2): `GET /healthz`, `GET /v1/whoami` and `GET /metrics` (Prometheus, `metrics:read`); bearer authentication with credentials from packages/core (401 `AUTH_UNAUTHENTICATED` with `WWW-Authenticate: Bearer`), per-credential rate limits (429 `RATE_LIMITED` with `Retry-After`), request IDs (`X-Request-ID`), CORS from `GATEWAY_CORS_ORIGINS`, and error bodies with the statuses of the M2 wave contract. At start it makes `secrets/operator_token` the bootstrap operator credential. `gateway healthcheck` checks a running gateway. Logs never hold credentials, headers or query strings.
### Changed
### Fixed
### Removed
