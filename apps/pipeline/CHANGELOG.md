# Changelog — pipeline

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `pipeline-vX.Y.Z`.

## [Unreleased]
### Added
- `pipeline migrate up`: applies every pending database migration and prints the applied migrations and the schema version (`migration-result.v1.json`).
- `pipeline health`: checks PostgreSQL, the PostGIS extension, Redis and the data directory, prints the service status (`status.v1.json` service entry) and exits 4 when a check fails.
- Every command prints one JSON document on stdout and logs JSON on stderr, with passwords from `STARPATH_*_PASSWORD_FILE` kept out of both.
- Container image: distroless, non-root, built from `apps/pipeline/Dockerfile`.
- Synthville, the synthetic dataset (`fixtures/synthetic`): a small fictional town with a street grid, one-way streets, a height limit, a turn restriction, addressed buildings with entrances and points of interest, written by `cmd/synthgen` byte for byte the same every time.
- `pipeline data import`: downloads an OSM extract (resuming an interrupted download), verifies it against its published SHA-256 or MD5 checksum, validates it as PBF (counts and bounding box) and records it as an immutable dataset version stored at `sources/<id>.osm.pbf` (`dataset-version.v1.json`). `--synthetic` imports Synthville offline; `--if-absent` prints an existing version instead of failing. A failed import leaves no version and no file.
- `pipeline data versions` (`dataset-version-list.v1.json`) and `pipeline data validate <id>` (`dataset-check.v1.json`), which checks a stored file against its recorded checksum and reads it again.
- PBF files are read in a child process, so a malformed file fails with `DATASET_INVALID` instead of crashing the pipeline.
- `STARPATH_REQUEST_ID`: when the CLI passes one, every log line of the command carries it as `request_id`.
### Changed
### Fixed
### Removed
