# Review: project setup

- Reviewer: Unnamed reviewer
- Date: 2026-12-10
- Completeness: 9 of 9 required facts
- Review status: Partially applied

> For agents: apply these facts to every file under "Where to apply", replacing the matching placeholders. Expand per-app tables, columns, jobs and lines to exactly the apps listed (remove the template's example apps that are not listed). Replace each "Resolution: pending" with what you changed. Set "Review status" to Applied when all entries are resolved, or Partially applied otherwise. Follow AGENTS.md "Applying doc reviews". Facts marked _Not set_ stay as placeholders.

## Facts

| Fact | Value |
|---|---|
| Project name | Starpath |
| License | MIT |
| One-line description | Modular, self-hosted, agent-native geospatial infrastructure platform serving independent applications and AI agents. |
| Repository | Bankole2000/starpath |
| Default branch | main |
| GitHub Project number | _Not set_ |
| Document owner | @Bankole2000 |
| Release owner | @Bankole2000 |
| Default code owner | @Bankole2000 |
| Branch naming | 123-short-title |
| Commit convention | Conventional Commits, scoped by app |

## Apps (6)

| App | Path | Kind | Code owner |
|---|---|---|---|
| cli | apps/cli | Desktop client | @Bankole2000 |
| pipeline | apps/pipeline | Worker | @Bankole2000 |
| gateway | apps/gateway | Server/API | @Bankole2000 |
| mcp | apps/mcp | Server/API | @Bankole2000 |
| tracking | apps/tracking | Server/API | @Bankole2000 |
| console | apps/console | Web client | @Bankole2000 |

## Shared packages (0)

None listed yet.

## Where to apply (13)

### README.md

Title (project name), one-line description and License. Commands: one block per app (plus blocks for packages with their own checks), named after the app; delete the unused example blocks.

Resolution: Set the title, one-line description (plus a short summary linking starpath.md) and MIT license, and added a LICENSE file. Replaced the example Commands blocks with one block each for cli, pipeline, gateway, mcp, tracking and console, plus packages and the infrastructure line. Commands are proposals until the apps exist (gateway, mcp, tracking and console blocks say which milestone creates them).

### AGENTS.md

Project name in Purpose; branch naming and commit convention under "Branches and pull requests".

Resolution: Set the project name in Purpose and Conventional Commits in "Branches and pull requests". The branch naming (`123-short-title`) was already the template's. Also filled "Project-specific conventions" from starpath.md.

### Document headers in docs/*.md

Set Owner to the document owner and Last updated to the date you apply this review.

Resolution: Set Owner to @Bankole2000 and Last updated to 2026-12-10 in all eight documents.

### docs/GITHUB.md

Repository, Project and Default branch under Configuration; the App labels list (one `app:<name>` per app, plus `app:packages` and `app:repo`).

Resolution: Set Repository (Bankole2000/starpath), Default branch (main), 0 approvals and the app labels (`app:cli`, `app:pipeline`, `app:gateway`, `app:mcp`, `app:tracking`, `app:console`, plus the existing `app:packages`, `app:infra`, `app:repo`). The Project is left as a placeholder because it is _Not set_.

### docs/FEATURES.md

Surfaces table: one row per app (S-01, S-02 …: `apps/cli`, `apps/pipeline`, `apps/gateway`, `apps/mcp`, `apps/tracking`, `apps/console`): name, `apps/<app>` path, a short description and priority Must; add SDKs or other packages people use directly as further surfaces. Leave the users, actions, resources, journeys and features for the feature review.

Resolution: Surfaces S-01 to S-06 added for the six apps, with priority Must; S-07 (sdks/typescript) and S-08 (sdks/dart) added as Should. The users, actions, resources, journeys and features were also drafted, as `proposed`, at the owner's request (separate from this review).

### docs/TECHNICAL.md

Components table: one row per app and package (and infra if used) with name, path, kind and owner. API contracts table: one row per server app and its consumers. Leave stack and hosting placeholders for the team to decide.

Resolution: Components table has one row per app, plus `packages/contracts` and `packages/core` (not in the setup; proposed because AGENTS.md requires a contract package per server app, flagged in review:focus) and infra. The API contracts table has one row per server app and its consumers. The stack is drafted as proposed ADRs for review.

### docs/DEPLOYMENT.md

"Where each app runs": one row per app. Approval: release owner. Remove the "Mobile releases" section and matching checklist wording, since no listed app needs it.

Resolution: "Where each app runs" has one row per app; approval is by the release owner (@Bankole2000); the Mobile releases section is removed, and the Desktop releases section is adapted for the CLI.

### docs/TESTING.md

Strategy table: one row per app (and infra if used).

Resolution: The Strategy table has one row per app plus infra.

### .github/CODEOWNERS

Default owner on the `*` line; one line per app and package with its code owner; owners for /infra/, docs/, AGENTS.md and .github/ (default code owner unless told otherwise); the release owner on .github/workflows/release.yml.

Resolution: @Bankole2000 as the default, per-app, /packages/, /sdks/, /infra/, docs, AGENTS.md, .github/ and release workflow owner.

### .github/workflows/ci.yml.example

One path filter and one job per app, named after the app; remove example jobs for apps not listed (keep the infra job only if infra/ is used); add every job to `ci-ok` needs; set the push branch to the default branch.

Resolution: One path filter and one job per app (Go jobs for cli, pipeline, gateway, mcp and tracking, with PostGIS for pipeline, gateway and tracking; a pnpm job for console), an infra job that validates the Compose bundle, all of them in `ci-ok` needs, and the push branch set to main. It stays `.example` until M1 (TASK-001).

### .github/workflows/release.yml.example

One release job per app (one per platform for mobile, one per operating system for desktop), named after the app, each with environment `release-<app>`; remove example jobs for apps not listed. Creating the environments, their secrets and required reviewers (the release owner) is a human step in GitHub settings.

Resolution: One job per app with environment `release-<app>`: a per-OS matrix for cli (desktop client), and container image jobs for pipeline, gateway, mcp, tracking and console. The example web, api, mobile and desktop jobs are removed. Creating the environments is left to the human.

### .github/dependabot.yml.example

Keep only the ecosystems the listed apps use and point directories at their apps.

Resolution: Kept github-actions; added gomod (each Go app and package), npm (root pnpm workspace), docker-compose (/infra/compose) and docker (server app Dockerfiles); removed pip, terraform, gradle and swift.

### GitHub labels, milestones and ruleset (not a file)

A human (or an agent explicitly authorized to change GitHub settings) runs: `bash scripts/setup-github.sh --repo Bankole2000/starpath --apps cli,pipeline,gateway,mcp,tracking,console --ruleset --approvals 0` (0 approvals: one person owns everything, and GitHub does not let anyone approve their own pull requests). After CI runs on pull requests, re-run with `--required-check ci-ok`. Milestones come from the docs/ROADMAP.md Milestones table; fill in its slice names first. Record here who ran it.

Resolution: Not run. It changes GitHub and needs the owner's explicit authorization. The milestones now exist in docs/ROADMAP.md (M1 to M13). Command for the owner: `bash scripts/setup-github.sh --all --repo Bankole2000/starpath --apps cli,pipeline,gateway,mcp,tracking,console --approvals 0` (`--dry-run` first). Note: the command printed by the review (with `--ruleset` and without `--all`) creates only the ruleset; on 2026-12-10 the owner ran it, which created the `main-guard` ruleset but no labels or milestones.
