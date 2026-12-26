# Changelog — cli

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `cli-vX.Y.Z`.

## [Unreleased]
### Added
- The `starpath` command with `version`, `completion` (bash, zsh, fish, PowerShell) and `docs` (`docs --json`: every command, flag, exit code and error code, for tools and agents).
- Global flags: `--json`, `--non-interactive`, `--dry-run`, `--timeout`, `--verbose`, `--quiet`, `--profile` (remote profiles arrive in M2) and `--config`.
- With `--json`, stdout holds exactly one JSON document: the result or the error body. Diagnostics go to stderr, with colour only on a terminal and never with `NO_COLOR`. Exit codes follow the published list (`starpath docs`).
- `starpath init [--name] [--dir] [--force]`: writes a deployment folder (`starpath.yaml`, `compose.yaml` and the PostGIS image it builds, `.env`, generated passwords in `secrets/` with mode 0600, and the data folder). It refuses to overwrite a deployment without `--force`, and never replaces existing secrets. `--dry-run` shows the files without writing them.
- `starpath config validate`: checks `starpath.yaml` against its schema and lists every problem with its path and source (exit 2).
- `starpath doctor`: checks Docker, Docker Compose v2, the ports the bundle publishes, free disk for the data folder and Docker's memory (minimums `STARPATH_DOCTOR_MIN_DISK_GB`, default 10, and `STARPATH_DOCTOR_MIN_MEMORY_GB`, default 4) and the configuration, each problem with a fix. Exit 3 for Docker or Compose problems, 1 for others.
- `starpath up [--wait]`: starts PostGIS and Redis with Docker Compose, waits for their health checks, applies database migrations with the pipeline and prints the deployment's status. When a service doesn't become healthy it names it and shows its last log lines (exit 4). `--timeout` bounds the wait (default `STARPATH_UP_TIMEOUT`, 10m).
- `starpath status`: each service's state, health, version and checks, including the pipeline's own checks of PostGIS, Redis and the data folder (`status.v1.json`); exit 4 when anything is unhealthy.
- `starpath logs <service> [--follow] [--since] [--tail]`: a service's logs; the pipeline's JSON log lines, with request IDs, are kept in `logs/pipeline.log` in the deployment folder. With `--json` the lines are one document (`logs.v1.json`).
- `starpath down [--volumes --yes]`: stops the deployment and keeps its volumes; deleting them asks for the deployment's name, or needs `--yes` when it can't ask (`down-result.v1.json`).
- Pipeline jobs run as the host user on Linux and macOS, so they can read the deployment's 0600 secrets and write its data folder.
- `starpath data import [--synthetic] [--source-url] [--checksum-url] [--region] [--licence] [--if-absent]`: imports the dataset configured in `starpath.yaml` (flags override it), or the synthetic town offline, through the pipeline. Progress goes to stderr; the result is the new dataset version (`dataset-version.v1.json`), or a summary with its ID, region, size, counts and bounding box.
- `starpath data versions` (`dataset-version-list.v1.json`) and `starpath data validate <version>` (`dataset-check.v1.json`; exit 1 with `DATASET_CHECKSUM_MISMATCH` when the stored file changed).
- `starpath profile add <name> --url <gateway URL> [--force] [--no-check]`, `profile list`, `profile use <name>` and `profile remove <name>` (`profile.v1.json`, `profile-list.v1.json`): remote deployments. Each profile's URL is in the CLI's configuration file (`STARPATH_USER_CONFIG`, or `starpath/config.yaml` in the user configuration folder) and its credential in the OS credential store (service `starpath`): Windows Credential Manager, the macOS Keychain or the Secret Service on Linux. The credential is read from a prompt without echo, or from stdin, never from a flag; on a terminal it is always asked for without echo (also with `--json` or redirected output), and `--non-interactive` refuses there instead of reading it. `profile add` checks it with the gateway (`GET /v1/whoami`) unless `--no-check`, warns when the URL is plain `http://` to a host other than this machine, and keeps the previous credential when `--force` fails to save. The CLI warns when the gateway says it is older than the gateway supports. The gateway client never follows redirects (a redirect is an error naming its target), and `--timeout` can extend its 30-second default per request.
- `starpath init` writes `secrets/operator_token` (mode 0600), the deployment's bootstrap operator credential, and `starpath up` writes it for deployments made before it existed. Neither replaces an existing secret.
### Changed
- `--profile` is refused, as a usage error, by commands that don't use a gateway (all of M1's).
- `starpath docs --json` lists the gateway error codes added for M2 (`AUTH_UNAUTHENTICATED`, `AUTH_FORBIDDEN`, `NOT_FOUND`, `VALIDATION_FAILED`, `CONFLICT`, `RATE_LIMITED`, `DEPENDENCY_UNAVAILABLE`, `APPROVAL_ALREADY_DECIDED`); exit code 5 means an approval request is pending.
- The deployment bundle `starpath init` writes includes the gateway and MCP services (off until M2's gateway is released; `COMPOSE_PROFILES=gateway` starts them), and `starpath.yaml` has a `gateway` section (port 19480, CORS origins).
### Fixed
### Removed
