# Starpath

Modular, self-hosted, agent-native geospatial infrastructure platform serving independent applications and AI agents.

One regional deployment gives ride-hailing, delivery, logistics and other location-based applications shared maps, routing, geocoding, live tracking and geographical data management, through a REST API, an MCP server, a CLI and SDKs, while keeping each application's data isolated. The full specification is [starpath.md](starpath.md); what the product does is in [docs/FEATURES.md](docs/FEATURES.md).

## Using this template (delete this section after setup)
This repository was created from an idea-to-MVP starter kit for solo developers and teams of 2–5. It assumes a monorepo with one or more apps (e.g. web, API, mobile); a single-app project simply has one app. The kit does not provision GitHub configuration or deployment; the CI and Dependabot files are intentionally disabled (`.example`) until real commands are configured.

### Start a new project
You need Git, Node.js 20 or later (the scripts and the doc reviewer install nothing), the GitHub CLI signed in (`gh auth login`; add `gh auth refresh -s project` to use a GitHub Project) and, to run the agents, Claude Code (or another agent CLI, see `--cmd` in docs/GITHUB.md).

Once, make the kit a template repository: on GitHub, Settings → General → **Template repository**, or `gh repo edit Bankole2000/mvp-starter-template --template`. Keep that copy clean: improve the kit there, not in the projects made from it.

Then, for each new project:

```bash
gh repo create <owner>/<project> --template Bankole2000/mvp-starter-template --private --clone
cd <project>
scripts/agent doctor
```

Or, on GitHub, open the kit and choose **Use this template** → **Create a new repository**, then `git clone` it. Either way the project starts from one fresh commit rather than the kit's history, and `origin` is the new repository. Without GitHub's template feature: copy the files (not `.git/`), run `git init` and commit, then `gh repo create <owner>/<project> --private --source . --push`.

### Set it up
`scripts/agent doctor` (`node scripts/agent.mjs doctor`; in cmd or PowerShell, `scripts\agent.cmd doctor`) checks every step below that it can see and prints the next one; run it whenever you're unsure where you are.

1. Run `node tools/review.mjs` and fill in **Project setup** in the doc reviewer (see [Reviewing documents](#reviewing-documents)): name, repository, owners and apps.
2. Draft `docs/FEATURES.md` first: the users, actions, resources and surfaces, then the features built from them, grouped into journeys. An agent can draft it from a short description of the idea; a human reviews it, adding features with the reviewer's "+ Add item". The approved features feed every other document.
3. Draft the rest only as deep as the first milestone needs: the PRD's vision, scope, requirements (each listing its features) and open decisions; TECHNICAL's stack and the decisions it forces (which apps exist, ADR-001 monorepo tooling); the M0 and first slice of `docs/ROADMAP.md`. Everything else stays a short stub that is filled in when its milestone is planned. Customize `AGENTS.md`, `docs/GITHUB.md` and `.github/CODEOWNERS`.
4. Review decisions, not prose: the reviewer shows the items that need a decision first (placeholders, TBDs, open decisions, proposed ADRs), and "Approve as drafted" accepts the rest of a document in one step. Commit the review files; an editor agent applies them and opens a pull request for you to merge. Each later milestone's planning reviews the document sections it needs.
5. Set up GitHub (the repository itself already exists: see Start a new project). For the GitHub Project, pass `--project-from <number of your template Project>` below to copy it (fields, Status options and views included), `--project <number>` to use one you made, or neither for the label fallback in `docs/GITHUB.md`. Run `bash scripts/setup-github.sh --all --apps <app1,app2,…> --approvals <0 solo, 1 team> [--project <number>] --dry-run` to see what it will do, then again without `--dry-run`. It checks your `gh` login first, then creates labels, the milestones from ROADMAP.md, the branch ruleset and the Project fields (or labels in their place), removes GitHub's unused default labels, and ends with a summary of anything left for you. The project setup review prints the exact command. Write the Project in `docs/GITHUB.md` as `- Project: <owner> #<number>` (or `none` for the label fallback): `scripts/agent` reads it there. Once CI and the risk gate have each run on a pull request, re-run it with `--required-check ci-ok,risk-gate`; from then on, PRs merge by themselves once their checks and agent review pass, except high-risk ones (docs/GITHUB.md, Merging and the risk gate).
6. In milestone M0, work through the M0 checklist in `docs/ROADMAP.md`: create each app from `templates/app/` and each shared package from `templates/package/` (see [Repository layout](#repository-layout)), set up `infra/` if the project uses infrastructure-as-code, and fill in the [Commands](#commands). Then rename `.github/workflows/ci.yml.example` to `ci.yml`, `.github/workflows/release.yml.example` to `release.yml`, `.github/dependabot.yml.example` to `dependabot.yml` and `docker-compose.yml.example` to `docker-compose.yml`, adjusting each to your apps. Until `ci.yml` exists, `.github/workflows/repo-checks.yml` runs the repository's own checks on every pull request.
7. Approve `docs/FEATURES.md` and `docs/ROADMAP.md` in the doc reviewer: approved documents approve the tasks they cover, so most journeys need no further approval from you. Then ask a planning agent to plan the next milestone with `scripts/agent plan --file <plan.json> --dry-run` and then without `--dry-run` (docs/GITHUB.md, Milestone plans). It checks every approved feature has a task, orders the tasks into waves that run in parallel, writes one plan issue per journey with its wave contract, and says what waits for you (Platform work, open questions: `scripts/agent approve-journey`, run in your own terminal).
8. Start the agents: `scripts/agent swarm --wait 120` (2 workers, 1 reviewer, 1 fixer, 1 editor by default). Workers claim tasks into their own worktrees and open PRs; reviewers review PRs they didn't write; fixers take PRs that are stuck (merge conflicts, failing CI, changes requested); editors apply committed document reviews. What needs you appears in the "[Digest] Needs me" issue (`.github/workflows/needs-me.yml`; subscribe to it), in `scripts/agent digest` (`--watch 300` to keep it open) and in the "Needs me" Project view: high-risk merges, questions, approvals and PRs the fixers handed over.


## Repository layout
```
apps/<app>/          Deployable apps, e.g. apps/web, apps/api, apps/android, apps/desktop
  AGENTS.md          App-specific agent instructions (stack, commands, boundaries)
  CLAUDE.md          Imports AGENTS.md for Claude Code
  CHANGELOG.md       The app's release history; each app is versioned separately
  .env.example       The app's configuration variables
packages/<name>/     Shared code, e.g. packages/api-contract, packages/design-tokens
  AGENTS.md          Purpose, consumers and change rules
  CLAUDE.md          Imports AGENTS.md for Claude Code
infra/               Infrastructure-as-code for all environments (optional)
  AGENTS.md          Infrastructure rules: plan, never apply without approval
docs/                Project-wide documents; one set for all apps
templates/app/       Starting files for a new app; copy to apps/<app>/
templates/package/   Starting files for a new package; copy to packages/<name>/
templates/infra/     Starting files for infra/
.github/workflows/   ci.yml (every PR) and release.yml (tagged releases, signed native builds)
tools/, scripts/     Repository tooling
```

App, package and infra folders are created by M0 tasks, not shipped empty. The workspace tool (pnpm/npm workspaces, Turborepo, Nx, uv, Gradle, …) is chosen in `docs/TECHNICAL.md` (ADR-001), and the infrastructure tool in ADR-002.

## Conventions
- **Placeholders:** text wrapped in double curly braces marks something to fill in. Run `bash scripts/check-placeholders.sh` to list any that remain (`templates/` and `docs/reviews/` are skipped). Write `TBD` for genuine unknowns; TBD is never an approved decision. A value that could be a setting (a threshold, interval, limit or period) isn't a TBD: write it as a configurable setting with a default (AGENTS.md).
- **Document status:** every document in `docs/` has a header with Status, Owner, Version and Last updated. Status moves Draft → In review → Approved → Superseded. Material changes to an Approved document return it to In review and bump the version.
- **IDs:** feature IDs (`U-` users, `A-` actions, `R-` resources, `S-` surfaces, `J-` journeys, `FT-` features) and requirement and artifact IDs (`OBJ-`, `FR-`, `NFR-`, `BR-`, `FLOW-`, `UI-`, `API-`, `ADR-`, `TC-`, `TASK-`) are stable. Never renumber or reuse an ID; mark removed items as deprecated instead.
- **Apps:** app names (`web`, `api`, `android`, `desktop`, …) are used consistently in folder names, `app:` labels, commit scopes (`feat(web): …`), CI job names and release tags (`web-v1.2.0`). Packages and `infra` use the same names as commit scopes.
- **Configuration:** anything in a web, mobile or desktop app's configuration ships to users and is public. Only server-side apps may hold secrets.
- **Scripts:** run scripts as `bash scripts/<name>.sh`. This works on Windows (Git Bash), macOS and Linux without needing the executable bit, which Git on Windows does not set.
- **Single sources of truth:** what the product does lives in `docs/FEATURES.md`; commands in [Commands](#commands) below; milestones in `docs/ROADMAP.md`; task status in the GitHub Project (or its labels).
- **Checks:** `bash scripts/check-placeholders.sh` and `node scripts/check-features.mjs` (FEATURES.md references, PRD links and its generated parts; `--write` regenerates them) run in CI.

## Reviewing documents
Documents drafted or changed by an agent are reviewed by a human with `tools/doc-reviewer.html`:

1. Run `node tools/review.mjs`. It opens the doc reviewer in your browser, straight onto the documents: `README.md`, `AGENTS.md`, `docs/*.md` and the saved reviews in `docs/reviews/` (shown read-only). Documents are read fresh every time you press **reload**, and reviews save straight into `docs/reviews/`, in any browser. The groups and folders are set at the top of `tools/build-bundle.mjs`; add more there (e.g. an `experiments/` group). Type your name at the top so your reviews record it. (Without the server: run `node tools/build-bundle.mjs` and open `tools/doc-reviewer.html` from disk; Chrome and Edge then ask once for the project folder when saving.)
2. Fill in **Project setup** first: project name, repository, owners, apps and conventions. These facts are used across many files, including CODEOWNERS, CI and the GitHub setup script; the repository and default branch are detected from `.git` where possible. They answer the matching placeholders in every document.
3. Each document card has **Read** and **Review**. **Read** shows the document rendered, with contents, search, Mermaid diagrams and working links between documents; double-click a paragraph, row or list item (or use its **Review** button) to decide on it. **Review** goes item by item (keys `1` `2` `3` decide, arrows move, `A` adds an item). Only what changed is shown: items you accepted in an earlier review and that are unchanged since are carried forward (the review files in `docs/reviews/` record them), and boilerplate (the document header, introduction, "How this file works", "Approval") is approved with the document. Items that need a decision, and items the agent asks you to look at, come first ("Decisions first"; switch to "Document order" in the review header). Flag or modify what needs to change, fill in short placeholders (commands, names, URLs), add missing items, and give the document a verdict. Open placeholders are highlighted; those answered by setup or filled in turn green. **More options** on a card holds the bulk actions: **✓ Accept rest** accepts everything you haven't decided on (also in the review header, and **✓ All** next to a section heading; the review file notes how many items were accepted that way), **Approve as drafted** accepts everything undecided and sets the verdict to Approved in one step (the agent then records that approval in the document), and **Review everything** shows every item again. In `FEATURES.md`, **+ Add item** builds a feature from the lists with dropdowns ("+ New" adds a user, action, resource, surface or journey) or takes one described in words. Progress is saved in the browser, so you can stop and come back.
4. Open **Export reviews**. The setup and each reviewed document get one file for `docs/reviews/` (e.g. `2026-11-25-project-setup.md`, `2026-11-25-PRD.md`). **Save** writes it there; a document whose review asks for nothing new since its last file is not saved again. **Submit as pull request** (shown once the repository is known) opens GitHub with the file ready in `docs/reviews/`: choose *Create a new branch… and start a pull request*, or *Propose changes* without write access; long reviews are copied to the clipboard to paste in. Or **Download** the files and move them into `docs/reviews/`. Commit them (or merge the pull request).
5. The editor agent in `scripts/agent swarm` applies open reviews (or ask an agent to). It edits the documents, records a resolution for each entry (see AGENTS.md, "Applying doc reviews") and opens a pull request, which you review and merge: document changes are high risk.
6. Repeat until the verdict is Approved. A verdict of Approved with changes counts as approval once the agent has applied every requested change as written; the agent then sets Status to Approved.

## Quick start
From a fresh clone to a healthy local deployment with the synthetic dataset (TC-000). Prerequisites, explanations and the Windows variants are in [docs/runbooks/setup.md](docs/runbooks/setup.md); problems in [docs/runbooks/troubleshooting.md](docs/runbooks/troubleshooting.md).

```sh
git clone https://github.com/Bankole2000/starpath.git && cd starpath
task check                                              # every Go check CI runs
cd apps/cli && go build -o ../../bin/ ./cmd/starpath && cd ../..
docker build -f apps/pipeline/Dockerfile -t ghcr.io/bankole2000/starpath-pipeline:dev .
docker build -f apps/gateway/Dockerfile -t ghcr.io/bankole2000/starpath-gateway:dev .
docker build -f apps/mcp/Dockerfile -t ghcr.io/bankole2000/starpath-mcp:dev .
bin/starpath init --dir ../starpath-local --name local
cd ../starpath-local
../starpath/bin/starpath doctor
../starpath/bin/starpath up                             # the gateway answers on http://127.0.0.1:19480
../starpath/bin/starpath data import --synthetic
../starpath/bin/starpath status                         # every service healthy
../starpath/bin/starpath apps create my-app --capability health:read
../starpath/bin/starpath apps keys create my-app        # prints the application's credential once
../starpath/bin/starpath mcp config                     # how coding agents connect over MCP
```

`task smoke` runs the same steps automatically in a temporary folder, and also checks agents, revoked and wrong credentials, and MCP over stdio and HTTP (TC-011, TC-020, TC-029). Applications, agents and credentials: [docs/runbooks/applications-and-agents.md](docs/runbooks/applications-and-agents.md). Coding agents over MCP: [docs/runbooks/mcp-clients.md](docs/runbooks/mcp-clients.md). Approvals: [docs/runbooks/troubleshooting.md](docs/runbooks/troubleshooting.md#approvals).

## Local development
- Prerequisites:
  - Docker Engine with Compose v2.
  - Go 1.27.5, pinned in `go.work` (ADR-003). An older local Go downloads it automatically (`GOTOOLCHAIN=auto`, the default).
  - [Task](https://taskfile.dev) v3.55.0 for the repository-wide commands (ADR-001): `go install github.com/go-task/task/v3/cmd/task@v3.55.0`.
  - golangci-lint v2.16.0 (the version CI uses): `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0`. Add `$(go env GOPATH)/bin` to your `PATH` for both.
  - Node.js 20+ for the repository scripts; pnpm for the console from M4.
- Configure: for each app, copy `apps/<app>/.env.example` to `apps/<app>/.env` and supply local values. The root `.env.example` covers repository-wide tooling only.
- Local services: `docker compose up -d` starts PostGIS (`127.0.0.1:19432`, database `starpath`, trust authentication) and Redis (`127.0.0.1:19479`) from `docker-compose.yml`; integration tests read `STARPATH_TEST_DATABASE_URL` and `STARPATH_TEST_REDIS_URL` (root `.env.example`). Put your own extra services in `docker-compose.override.yml` (gitignored; Compose loads it automatically). This is not a Starpath deployment: deployments come from `infra/compose/` through `starpath init` and `starpath up`. Defaults for ports, hosts and CORS are in `docs/TECHNICAL.md`, Local development.
- Go modules: each app and package is its own module in the workspace. Create one with `go mod init github.com/Bankole2000/starpath/<path>` in its folder, then `go work use ./<path>` from the root; the `task` commands pick it up automatically.

## Commands
This section is the single source of truth for project commands. Other documents and agents refer here. Use "All apps" to check everything before a PR; use an app's block when working inside that app. There is one block per app, package with its own checks, and `infra`; add or delete blocks to match. Write N/A where a command doesn't apply. Keep the blocks separate (blank lines between them), so changes to different apps don't conflict.

### Repository scripts
- Setup status and the next step: `scripts/agent doctor`
- Review documents: `node tools/review.mjs` (the doc reviewer, live, saving into `docs/reviews/`)
- Agent workflow: `scripts/agent <command>` (or `node scripts/agent.mjs`; in cmd or PowerShell, `scripts\agent.cmd`); `scripts/agent help` lists the commands (docs/GITHUB.md, Agent workflow)
- Run agents: `scripts/agent swarm --wait 120` (workers, reviewers, fixers and editors), or one loop: `scripts/agent loop --role work --name worker-1` (docs/GITHUB.md, Running agents)
- What needs you: `scripts/agent digest` (`--watch 300` to keep it open), or the "[Digest] Needs me" issue
- Tidy up and catch stalled work: `scripts/agent cleanup`
- Test the scripts: `node --test scripts/test/`
- Features check: `node scripts/check-features.mjs`
- GitHub setup: `bash scripts/setup-github.sh --all --project <number> --dry-run` (without `--dry-run` it changes GitHub: owner only)

### All apps (repo root)
- Install: `go work sync` (and `pnpm install` once the console exists)
- Every Go check CI runs: `task check` (lint, vet, test, build)
- Test: `task test` (`task test TEST_FLAGS=-race` where cgo is available)
- E2E: `task smoke` (starts the stack with the synthetic dataset and runs the smoke tests; needs Docker)
- Lint: `task lint`
- Typecheck: N/A (Go: covered by `task build`; console: `pnpm -r typecheck` from M4)
- Build: `task build`
- Generated files: `task generate`, check with `task generate:check`
- Format: `task fmt`

### cli
- Run locally: `go run ./apps/cli/cmd/starpath --help`
- Test: `cd apps/cli && go test ./...`
- E2E: `task smoke`
- Lint: `cd apps/cli && golangci-lint run`
- Typecheck: N/A (compiled by Build)
- Build: `cd apps/cli && go build -o ../../bin/ ./cmd/starpath`

### pipeline
- Run locally: `go run ./apps/pipeline/cmd/pipeline --help`
- Test: `cd apps/pipeline && go test ./...` (integration tests need `STARPATH_TEST_DATABASE_URL`, from `docker compose up -d`)
- Lint: `cd apps/pipeline && golangci-lint run`
- Typecheck: N/A (compiled by Build)
- Build: `cd apps/pipeline && go build ./...`; image, from the repository root: `docker build -f apps/pipeline/Dockerfile -t starpath-pipeline:dev .`
- Migrations: `go run ./apps/pipeline/cmd/pipeline migrate up` (reads `STARPATH_DATABASE_URL`; see `apps/pipeline/.env.example`)
- Health: `go run ./apps/pipeline/cmd/pipeline health` (exit 4 when a dependency check fails)

### gateway
Created in M2.
- Run locally: `go run ./apps/gateway/cmd/gateway` (settings from the environment, see `apps/gateway/.env.example`; it needs PostGIS, Redis and an operator token file)
- Health: `go run ./apps/gateway/cmd/gateway healthcheck` (asks a running gateway's `/healthz`; exit 4 when it doesn't answer)
- Test: `cd apps/gateway && go test ./...` (integration tests need `STARPATH_TEST_DATABASE_URL` and `STARPATH_TEST_REDIS_URL`, from `docker compose up -d`)
- Lint: `cd apps/gateway && golangci-lint run`
- Typecheck: N/A (compiled by Build)
- Build: `cd apps/gateway && go build ./...`; image, from the repository root: `docker build -f apps/gateway/Dockerfile -t starpath-gateway:dev .`
- Migrations: N/A (owned by `packages/core`, applied by `pipeline migrate`)

### mcp
Created in M2.
- Run locally: `go run ./apps/mcp/cmd/mcp` (Streamable HTTP on `STARPATH_LISTEN_ADDR`, default :19481; it needs a gateway at `STARPATH_GATEWAY_URL`, see `apps/mcp/.env.example`). Local stdio clients use `starpath mcp serve` (cli, TASK-025).
- Health: `go run ./apps/mcp/cmd/mcp healthcheck` (asks a running server's `/healthz`; exit 4 when it doesn't answer)
- Test: `cd apps/mcp && go test ./...` (an MCP SDK client against a fake gateway; no database or LLM)
- Lint: `cd apps/mcp && golangci-lint run`
- Typecheck: N/A (compiled by Build)
- Build: `cd apps/mcp && go build ./...`; image, from the repository root: `docker build -f apps/mcp/Dockerfile -t starpath-mcp:dev .`
- Migrations: N/A (no database)

### tracking
Created in M6.
- Run locally: `go run ./apps/tracking/cmd/tracking`
- Test: `cd apps/tracking && go test ./...`
- Lint: `cd apps/tracking && golangci-lint run`
- Typecheck: N/A (compiled by Build)
- Build: `cd apps/tracking && go build ./... && docker build -t starpath-tracking:dev .`

### console
Created in M4 (map demo) and grown in M11.
- Run locally: `pnpm --filter console dev`
- Test: `pnpm --filter console test`
- E2E: TBD when the console is planned
- Lint: `pnpm --filter console lint`
- Typecheck: `pnpm --filter console typecheck`
- Build: `pnpm --filter console build`

### packages (contracts, core)
- Test: `cd packages/<name> && go test ./...`
- Lint: `cd packages/<name> && golangci-lint run`
- Generate: `task generate` (OpenAPI and JSON Schema types; writes its own output files), check: `task generate:check`

Infrastructure (`infra/compose/`, ADR-002): plan N/A (no cloud infrastructure; `starpath up --dry-run` shows what would change on a host) · validate/lint `docker compose -f infra/compose/compose.yaml --env-file infra/compose/.env.example config --quiet`. Applying is a release step; see `docs/DEPLOYMENT.md`.

## Documentation
- [Features](docs/FEATURES.md)
- [Product requirements](docs/PRD.md)
- [Design](docs/DESIGN.md)
- [Technical specification](docs/TECHNICAL.md)
- [Roadmap](docs/ROADMAP.md)
- [Testing](docs/TESTING.md)
- [Deployment and operations](docs/DEPLOYMENT.md)
- [GitHub protocol](docs/GITHUB.md)
- [Agent instructions](AGENTS.md) (each app, package and `infra/` also has its own AGENTS.md)
- Changelogs: `apps/<app>/CHANGELOG.md`
- [Document reviews](docs/reviews/)

## License
MIT. See [LICENSE](LICENSE). Geographical data has its own licenses: OpenStreetMap data is © OpenStreetMap contributors under the ODbL, and maps built from it must show attribution (docs/PRD.md, BR-010).
