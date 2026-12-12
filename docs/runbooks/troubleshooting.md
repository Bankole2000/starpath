# Runbook: troubleshooting a local deployment (M1)

Start with these three commands. They are safe to run at any time and change nothing:

```sh
starpath doctor          # the host: Docker, Compose, memory, disk, configuration
starpath status          # each service's state, health and failing checks (exit 4 when unhealthy)
starpath logs <service>  # postgres, redis or pipeline; add --since 30m or --tail 200
```

Every error prints a code and a hint (`Error: … (CODE)`). With `--json` the error is one `error.v1.json` document on stdout. The exit code tells the kind of failure:

| Exit | Meaning |
|---|---|
| 1 | General failure (e.g. a dataset problem) |
| 2 | Usage error or invalid configuration |
| 3 | Docker or Docker Compose is missing or unusable |
| 4 | A service is unhealthy or unreachable |
| 6 | Timed out |
| 130 | Interrupted (Ctrl+C) |

`starpath docs` lists every code with its hint. The source is `packages/contracts/errors.md`.

## Docker and Compose

| Symptom | Cause and fix |
|---|---|
| `DOCKER_UNAVAILABLE` (exit 3) | Docker isn't installed or isn't running. Start Docker Desktop, or the Docker service on Linux (`sudo systemctl start docker`). On Linux, check that your user may use Docker (`docker version` without sudo). |
| `COMPOSE_UNAVAILABLE` (exit 3) | Docker Compose v2 is missing. It is included in Docker Desktop; on Linux, install the `docker-compose-plugin` package. The standalone `docker-compose` v1 is not supported. |
| `doctor` fails the memory check | Give Docker more memory (Docker Desktop: Settings > Resources), or lower the minimum with `STARPATH_DOCTOR_MIN_MEMORY_GB` (default 4). |
| `doctor` fails the disk check | Free space where `deployment.dataDir` points, or move it. The minimum is `STARPATH_DOCTOR_MIN_DISK_GB` (default 10). |

## Configuration

| Symptom | Cause and fix |
|---|---|
| `CONFIG_NOT_FOUND` (exit 2) | The command doesn't find `starpath.yaml`. Run it from the deployment folder or pass `--config <folder>/starpath.yaml`. Create a deployment with `starpath init`. The message names a folder with no `compose.yaml` when the bundle is missing: run `starpath init --force` there (secrets are kept). |
| `CONFIG_INVALID` (exit 2) | `starpath config validate` lists each setting with its path. The schema is `packages/contracts/schemas/config.v1.json`; `infra/compose/starpath.example.yaml` documents every setting. |
| `DEPLOYMENT_EXISTS` | `init` won't overwrite a deployment. Pick another folder, or pass `--force` to rewrite the configuration and bundle (generated secrets are kept). |

## Starting and health

| Symptom | Cause and fix |
|---|---|
| `up` fails with `SERVICE_UNHEALTHY` (exit 4) | `up` names the service that didn't become healthy and prints its last 20 log lines. See `starpath logs <service>`, fix the cause and run `starpath up` again. |
| `up` fails with `TIMEOUT` (exit 6) | The services took longer than `--timeout` (default `STARPATH_UP_TIMEOUT`, 10m). The first `up` builds the PostGIS image, which is slow on a slow network. Run `starpath up --timeout 30m`. |
| `up` reports an image pull error for `ghcr.io/bankole2000/starpath-pipeline:dev` | A CLI built from source runs the pipeline image tagged `dev`, and none is published. Build it from the repository root: `docker build -f apps/pipeline/Dockerfile -t ghcr.io/bankole2000/starpath-pipeline:dev .` ([setup.md](setup.md), step 3). |
| `MIGRATION_FAILED` | See `starpath logs pipeline`. The database stays at the last migration that succeeded; fix the cause and run `starpath up` again. |
| `status` exits 4 and the pipeline's `redis` or `postgres` check is false | That service is stopped or failing: `starpath logs redis` (or `postgres`), then `starpath up` to start it again. `status` itself never restarts services. |
| `status` shows the pipeline's `data-dir` check failing | The data folder isn't writable by the pipeline. On Linux the pipeline runs as your user, so check the ownership of the folder `deployment.dataDir` names. |
| Permission denied reading `/run/secrets/…` (Linux) | The secrets are mode 0600 and owned by the user who ran `init`. Run `starpath` as that same user. |

## Datasets

| Symptom | Cause and fix |
|---|---|
| `DATASET_ALREADY_IMPORTED` | That file is imported already, and `details.id` names its version. Pass `--if-absent` to treat this as success. |
| `DATASET_CHECKSUM_MISMATCH` on import | The download doesn't match the published checksum. Run the import again, and check that `checksumUrl` belongs to the same extract as `sourceUrl`. Nothing is kept from a failed import. |
| `DATASET_CHECKSUM_MISMATCH` from `data validate` | The stored file changed after import, so treat that version as corrupted. Restore `data/sources/<id>.osm.pbf` from a backup, or import the extract again into a fresh deployment. |
| `DATASET_INVALID` or `DATASET_EMPTY` | The file isn't a readable OSM PBF extract, or it holds no map data. Check that the source URL points to a `.osm.pbf` file for the intended region. |
| `DATASET_DOWNLOAD_FAILED` | Check the URL and the network. Run the import again: it resumes where it stopped. The pipeline retries transient failures `STARPATH_DATASET_DOWNLOAD_RETRIES` times (default 3) within `STARPATH_DATASET_DOWNLOAD_TIMEOUT` (default 2h). |
| `DATASET_NOT_FOUND` | No version has that ID. List them with `starpath data versions`. |

## Logs

- The pipeline runs as one-off jobs, so its log lines are kept in `logs/pipeline.log` in the deployment folder. `starpath logs pipeline --since 1h` shows them, each with the `request_id` of the command that wrote it.
- Add `--verbose` to any command to see more detail on stderr, including the pipeline's raw JSON log lines during `data` commands.
- Logs never contain the generated passwords. If you share logs, still check them for dataset URLs that carry credentials.

## Starting over

`starpath down --volumes` deletes the database and Redis volumes, with every dataset version record. It asks you to type the deployment's name; in scripts, pass `--yes`. The data folder and `secrets/` stay on disk; delete the deployment folder to remove them too.
