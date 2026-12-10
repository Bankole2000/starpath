# Review: project setup

- Reviewer: Unnamed reviewer
- Date: 2026-12-10
- Completeness: 9 of 9 required facts
- Review status: Open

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

Resolution: pending

### AGENTS.md

Project name in Purpose; branch naming and commit convention under "Branches and pull requests".

Resolution: pending

### Document headers in docs/*.md

Set Owner to the document owner and Last updated to the date you apply this review.

Resolution: pending

### docs/GITHUB.md

Repository, Project and Default branch under Configuration; the App labels list (one `app:<name>` per app, plus `app:packages` and `app:repo`).

Resolution: pending

### docs/FEATURES.md

Surfaces table: one row per app (S-01, S-02 …: `apps/cli`, `apps/pipeline`, `apps/gateway`, `apps/mcp`, `apps/tracking`, `apps/console`): name, `apps/<app>` path, a short description and priority Must; add SDKs or other packages people use directly as further surfaces. Leave the users, actions, resources, journeys and features for the feature review.

Resolution: pending

### docs/TECHNICAL.md

Components table: one row per app and package (and infra if used) with name, path, kind and owner. API contracts table: one row per server app and its consumers. Leave stack and hosting placeholders for the team to decide.

Resolution: pending

### docs/DEPLOYMENT.md

"Where each app runs": one row per app. Approval: release owner. Remove the "Mobile releases" section and matching checklist wording, since no listed app needs it.

Resolution: pending

### docs/TESTING.md

Strategy table: one row per app (and infra if used).

Resolution: pending

### .github/CODEOWNERS

Default owner on the `*` line; one line per app and package with its code owner; owners for /infra/, docs/, AGENTS.md and .github/ (default code owner unless told otherwise); the release owner on .github/workflows/release.yml.

Resolution: pending

### .github/workflows/ci.yml.example

One path filter and one job per app, named after the app; remove example jobs for apps not listed (keep the infra job only if infra/ is used); add every job to `ci-ok` needs; set the push branch to the default branch.

Resolution: pending

### .github/workflows/release.yml.example

One release job per app (one per platform for mobile, one per operating system for desktop), named after the app, each with environment `release-<app>`; remove example jobs for apps not listed. Creating the environments, their secrets and required reviewers (the release owner) is a human step in GitHub settings.

Resolution: pending

### .github/dependabot.yml.example

Keep only the ecosystems the listed apps use and point directories at their apps.

Resolution: pending

### GitHub labels, milestones and ruleset (not a file)

A human (or an agent explicitly authorized to change GitHub settings) runs: `bash scripts/setup-github.sh --repo Bankole2000/starpath --apps cli,pipeline,gateway,mcp,tracking,console --ruleset --approvals 0` (0 approvals: one person owns everything, and GitHub does not let anyone approve their own pull requests). After CI runs on pull requests, re-run with `--required-check ci-ok`. Milestones come from the docs/ROADMAP.md Milestones table; fill in its slice names first. Record here who ran it.

Resolution: pending
