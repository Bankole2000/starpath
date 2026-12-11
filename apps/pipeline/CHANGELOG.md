# Changelog — pipeline

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `pipeline-vX.Y.Z`.

## [Unreleased]
### Added
- `pipeline migrate up`: applies every pending database migration and prints the applied migrations and the schema version (`migration-result.v1.json`).
- `pipeline health`: checks PostgreSQL, the PostGIS extension, Redis and the data directory, prints the service status (`status.v1.json` service entry) and exits 4 when a check fails.
- Every command prints one JSON document on stdout and logs JSON on stderr, with passwords from `STARPATH_*_PASSWORD_FILE` kept out of both.
- Container image: distroless, non-root, built from `apps/pipeline/Dockerfile`.
### Changed
### Fixed
### Removed
