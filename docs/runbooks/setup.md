# Runbook: set up a local Starpath deployment (M1)

From a fresh clone to a healthy deployment with the synthetic dataset imported (TESTING.md TC-000). `task smoke` runs the same commands automatically (TC-011). For problems, see [troubleshooting.md](troubleshooting.md).

M1 has no published images or CLI releases yet, so you build both from the repository. Nothing here needs an AI provider. The only network access is Docker's image pulls and Go's module downloads.

## 1. Prerequisites

| Tool | Version | Check |
|---|---|---|
| Docker Engine (Linux) or Docker Desktop (Windows, macOS) | with Compose v2 | `docker version` and `docker compose version` |
| Go | 1.27.5, pinned in `go.work`; an older Go downloads it automatically | `go version` |
| Task | v3.55.0: `go install github.com/go-task/task/v3/cmd/task@v3.55.0` | `task --version` |
| golangci-lint (for `task check`) | v2.16.0: `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0` | `golangci-lint version` |

Put `$(go env GOPATH)/bin` on your `PATH` for Task and golangci-lint. Give Docker at least 4 GB of memory and leave 10 GB free for the data folder: `starpath doctor` checks both.

## 2. Clone and check

```sh
git clone https://github.com/Bankole2000/starpath.git
cd starpath
task check
```

`task check` runs lint, vet, the tests and the build of every Go module. Integration tests that need the development database are skipped unless `STARPATH_TEST_DATABASE_URL` is set (README, Local development).

## 3. Build the CLI and the pipeline image

From the repository root:

```sh
cd apps/cli && go build -o ../../bin/ ./cmd/starpath && cd ../..
docker build -f apps/pipeline/Dockerfile -t ghcr.io/bankole2000/starpath-pipeline:dev .
```

A CLI built this way reports version `dev` (`bin/starpath version`), and its deployments run the pipeline image tagged `dev`. Tagging the local build with that name means Compose uses it instead of pulling one. The PostGIS image (`starpath-postgis:dev`) is built by `starpath up` from the bundle.

On Windows, the binary is `bin\starpath.exe`.

## 4. Create the deployment

Choose a folder outside the repository, for example `~/starpath-local`:

```sh
bin/starpath init --dir ~/starpath-local --name local
cd ~/starpath-local
```

`init` writes:
- `starpath.yaml` (the configuration; check it with `starpath config validate`);
- `compose.yaml`, the PostGIS image's build files and `.env`, with `.env.example` beside it listing every variable. The variables that come from `starpath.yaml` (name, data folder, log level, bind address, gateway port, CORS origins, image overrides) are written again by every `starpath up`, so change them in `starpath.yaml`. Settings such as `RATE_LIMIT_DEFAULT_RPS` go in `.env`, and `up` keeps them;
- generated passwords and the bootstrap operator credential in `secrets/` (mode 0600);
- the `data/` folder.

It refuses to overwrite an existing deployment unless you pass `--force`, and it never replaces existing secrets. The commands below run from the deployment folder, where they find `starpath.yaml`. From elsewhere, pass `--config <folder>/starpath.yaml`.

Use the path to the binary you built. On Linux and macOS, for example, `alias starpath="$HOME/src/starpath/bin/starpath"`.

## 5. Check the host

```sh
starpath doctor
```

Every check should be `ok`: Docker, Compose v2, memory, free disk for the data folder and the configuration. Each failing check prints its fix. The exit code is 3 when Docker or Compose is the problem, and 1 for other problems.

## 6. Start it

```sh
starpath up
```

`up` starts PostGIS and Redis, waits for their health checks (bounded by `--timeout`, default `STARPATH_UP_TIMEOUT` = 10m) and applies the database migrations. Then it prints the status. The first run builds the PostGIS image, which takes a few minutes.

## 7. Import the synthetic dataset

```sh
starpath data import --synthetic
starpath data versions
starpath data validate <id>
```

The synthetic dataset is Synthville, a small fictional town, and it imports offline. The result shows the dataset version ID, its size, counts and bounding box. Importing it again fails with `DATASET_ALREADY_IMPORTED`, or prints the existing version with `--if-absent`.

To import the region configured in `starpath.yaml` (`dataset.sourceUrl` and `checksumUrl`), run `starpath data import` without `--synthetic`. It downloads the extract and resumes an interrupted download. It verifies the published checksum, then validates the file.

## 8. Confirm it is healthy

```sh
starpath status
```

Every service is `healthy`: postgres, redis and the pipeline's own checks of PostGIS, Redis and the data folder. `status` exits 4 when anything is unhealthy. With `--json` it prints one `status.v1.json` document for scripts and agents.

## Day-to-day commands

| Task | Command |
|---|---|
| Stop, keeping all data | `starpath down` |
| Start again (migrations already applied are skipped) | `starpath up` |
| Logs of a service | `starpath logs postgres`, `starpath logs redis`, `starpath logs pipeline` (`--follow`, `--since 10m`, `--tail 100`) |
| Delete the deployment's data (asks for its name) | `starpath down --volumes` |
| All commands, flags, exit and error codes | `starpath docs` (`--json` for tools) |

Pipeline log lines are kept in `logs/pipeline.log` in the deployment folder, each with a `request_id`.

## Automated check

From the repository root, `task smoke` builds the CLI and the pipeline image as in step 3. It then runs `init` (in a temporary folder), `doctor`, `up`, `data import --synthetic`, `status`, `down`, `up`, `data versions` and `down`, and deletes the test deployment's volumes at the end. Because it imports only the synthetic dataset, it lowers doctor's free-disk minimum to 1 GB unless `STARPATH_DOCTOR_MIN_DISK_GB` is set. CI runs it on every pull request that changes the CLI, the pipeline, `packages/` or `infra/`.
