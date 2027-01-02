# GitHub Management Specification

Status: Draft | Owner: @Bankole2000 | Version: 0.2 | Last updated: 2027-01-02
<!-- review:focus "Express lane", "review-next", "fix-next" -->

## Configuration
- Repository: Bankole2000/starpath
- Project: Bankole2000 #10
- Default branch: main
- Branch protection: a ruleset on the default branch that blocks deletion and force-pushes and requires pull requests with 0 approvals (solo owner). Once CI runs on pull requests, also require the `ci-ok` status check (it summarizes the per-app CI jobs, which are skipped when their app is unchanged), and once the risk gate has run on a pull request, the `risk-gate` status (see [Merging and the risk gate](#merging-and-the-risk-gate)). Require only these two. Teams also require review from code owners (`.github/CODEOWNERS`). Use least-privilege credentials. Never store tokens in this file.
- `bash scripts/setup-github.sh --all --apps <app1,app2,…> --approvals <n> --project <number>` links the Project and creates its custom fields, the labels, the milestones from ROADMAP.md and the ruleset, and removes GitHub's unused default labels (`--dry-run` first shows what would change). Without a Project, leave out `--project` to get the label fallback, or use `--project-from <number>` to copy a template Project that already has the fields, Status options and views (the owner keeps one, "MVP project template"; its README lists what it holds). The script adds missing Status options (In Review, Blocked) itself while a Project has no items. `--all` also sets the repository to allow auto-merge and delete head branches after merge, and lists GitHub milestones that ROADMAP.md no longer has. Re-run it with `--required-check ci-ok,risk-gate` once both have run on a pull request. App labels come from `--apps`, or from the folders in `apps/` once they exist. In the ruleset UI the check is under Settings → Rules → Rulesets → the ruleset → "Require status checks to pass" → "Add checks" → `ci-ok`.
- Actions policy: GitHub blocks `pull_request_target` on public repositories by default, which makes the risk gate fail at startup ("startup_failure"). The owner allows it with a repository Actions policy (Settings → Actions → Policies) whose "Restrict events" rule lists every event the workflows use: `pull_request`, `pull_request_target`, `push`, `schedule` and `workflow_dispatch`. The risk gate is safe to allow: it never checks out or runs the pull request's code.

## Project fields
| Field | Values | New issue default |
|---|---|---|
| Status | Todo, In Progress, In Review, Blocked, Done | Todo |
| Priority | Critical, High, Medium, Low | Medium |
| Complexity | Small, Medium, Large | Set by planner |
| Human Review | Required, Approved, Changes Requested | Required |
| AI Ready | No, Yes | No |
| Journey | J-01 … (docs/FEATURES.md, Journeys), Platform | Set by planner (`scripts/agent plan`) |
| Approval | Text: `<journey> <fingerprint> <owner or docs>`, written by `scripts/agent` | Empty |

Human Review and AI Ready are separate: AI Ready indicates sufficient detail; Human Review says the work is approved, by the owner or by documents the owner approved (see [Journey approval](#journey-approval)). The Approval field records which approval holds, so the scripts check every issue in one query. Material scope changes invalidate approval. Do not use labels that duplicate these fields.

### Without a Project
If the repository has no GitHub Project, the same states are kept in labels, which `setup-github.sh` creates when it runs without `--project`. Every rule in this document and AGENTS.md then reads as follows, and Priority and Complexity go in the issue body.

| Project field | Label instead |
|---|---|
| Status Todo, In Progress, In Review, Blocked | `status:todo`, `status:in-progress`, `status:in-review`, `status:blocked` (exactly one; Done = issue closed) |
| Human Review Approved, Changes Requested | `human:approved`, `human:changes-requested` (only a human adds these; none = Required) |
| AI Ready Yes | `ai:ready` (none = No) |
| Journey | `journey:J-01` …, `journey:Platform` (exactly one) |

### Priority
PRD requirements use MoSCoW (Must, Should, Could, Won't) to define scope. Issue Priority orders the work. Default mapping, which the planner may adjust with a stated reason:

| PRD | Issue Priority |
|---|---|
| Must | High (Critical if it blocks other work or users) |
| Should | Medium |
| Could | Low |
| Won't | Not planned; stays out of scope |

## Milestones
Milestones are defined in [ROADMAP.md](ROADMAP.md#milestones). GitHub milestone titles must match them exactly.

## Labels
Use exactly one `type:` label, the `app:` label of each app the issue changes (normally one; see [Multi-app work](#multi-app-work)), `area:` labels where relevant, and optional flags. `app:` says which deployable changes; `area:` says which concern within it. Add project-specific areas only when needed. Labels never duplicate Project fields.

### Type
- `type:feature` — New capability
- `type:bug` — Incorrect behavior
- `type:enhancement` — Improve existing behavior
- `type:refactor` — Internal restructuring
- `type:documentation` — Documentation
- `type:test` — Tests
- `type:chore` — Maintenance
- `type:research` — Investigation
- `type:design` — Design work
- `type:security` — Security work
- `type:performance` — Performance work

### App
One per app in `apps/`, plus one for shared code and one for repository-wide work. Names match the folder names.
- `app:cli`, `app:pipeline`, `app:gateway`, `app:mcp`, `app:tracking`, `app:console` — Work in that app
- `app:packages` — Shared code in `packages/`
- `app:infra` — Infrastructure-as-code in `infra/`
- `app:repo` — Repository-wide work (CI, tooling, docs)

### Area
- `area:frontend`, `area:backend`, `area:mobile`, `area:desktop`, `area:database`, `area:api`, `area:auth`, `area:integrations`, `area:infrastructure`, `area:devops`

### Flags
- `ai:planned` — Created by planning agent
- `needs:human-input` — Agent is waiting on a human answer
- `needs:specification` — Missing requirements
- `needs:decision` — Unresolved decision
- `review:security`, `review:privacy`, `review:legal`, `review:medical`, `review:financial` — Specialist review required before approval or merge
- `impact:breaking` — Compatibility impact

### Merge state
- `risk:high`, `risk:medium`, `risk:low` — Set by the risk gate on every run, never by hand
- `human:merge-ok` — Only a human adds it: approves merging the head commit. The risk gate removes it when new commits are pushed
- `agent:reviewed` — Added by `scripts/agent review` after it posts a review; adding it re-runs the risk gate. Removed when new commits are pushed

## Issue CRUD and planning
- Read approved specs and existing issues first; use stable task keys to prevent duplicates.
- Create or update only authorized issues; preserve human comments and history. Use native parent/sub-issue and dependency relationships where available, otherwise link issue numbers in the body.
- Create and update issues with `scripts/agent plan --file <plan.json>` (see [Agent workflow](#agent-workflow)). It checks the whole plan before writing anything, then sets milestone and labels, adds each issue to the Project, sets Todo, Human Review Required, Journey, Priority and Complexity, and sets AI Ready from the definition-of-ready check. It also links parents (sub-issues) and dependencies (GitHub issue dependencies, "blocked by"). Re-running a plan updates issues by task key instead of duplicating them. Report any failed step; do not claim success on partial writes.
- Each task belongs to one journey: the journey of its features in docs/FEATURES.md. Work that belongs to no journey (repository tooling, infrastructure, cross-cutting work) is **Platform** work in its milestone; repo and infra tasks without features write "Platform" in place of the FT, FR and TC IDs. A task whose features span journeys is split.
- Approval never comes from the planner: approved documents or the owner approve (see [Journey approval](#journey-approval)).

### Milestone plans
Plan a whole milestone in one file, so its tasks can start together:

```json
{ "milestone": "M1",
  "journeys": { "J-12": { "outcome": "…", "contract": "Endpoints and fields other tasks rely on", "questions": "None",
                          "deferred": { "FT-031": "why it waits" } },
                "Platform": { "outcome": "…", "contract": "None", "questions": "None" } },
  "tasks": [ { "key": "TASK-010", "title": "…", "body": "<task template>", "priority": "High",
               "complexity": "Small", "blockedBy": ["TASK-009", 42], "labels": ["type:feature", "app:api"] } ] }
```

`scripts/agent plan --file m1.json --dry-run` checks it and writes nothing: every task against the template and the spec documents, every approved feature of each journey covered by a task or deferred with a reason, dependencies known and without cycles, and the milestone's ROADMAP.md journeys all present (a warning). It prints the **waves**: wave 1 has no dependencies inside the plan, wave 2 depends only on wave 1, and so on; a wave's tasks run in parallel. Without `--dry-run` it creates or updates the tasks and one plan issue per journey, `[Plan] M1 J-12: <name>` (`.github/ISSUE_TEMPLATE/plan.md`), holding the outcome, the tasks by wave, the **wave contract** (ROADMAP.md) and open questions; the tasks become its sub-issues. Then it approves what the approved documents cover and says which journeys wait for the owner. A bare list of tasks still works, without plan issues.
- Close duplicates with a reference only when authorized; prefer closing over deletion. Never delete without explicit authorization.

## Multi-app work
- A feature that needs changes in more than one app gets a parent issue (the user-facing outcome, linked to its FT and FR IDs) with one sub-issue per app. Each sub-issue has a single `app:` label and its own acceptance criteria, and is delivered in its own PR.
- Order sub-issues with dependencies: infrastructure (`app:infra`) first, then the shared contract (`app:packages`), then servers, then clients. Clients may merge behind a feature flag before the server is released.
- The parent issue is Done when all sub-issues are Done and the end-to-end acceptance test passes.

## Journey approval
Work is approved one journey at a time, never issue by issue, in one of two ways.

**Approved documents approve scope.** While `docs/FEATURES.md` and `docs/ROADMAP.md` both have Status Approved, `scripts/agent` approves a task by itself when it uses only approved features of one journey, ROADMAP.md delivers that journey in the task's milestone, it passes the definition-of-ready check, and its journey plan has no open questions. Approving those documents in the doc reviewer is the owner's approval of the work they describe. `plan`, `ready`, `next`, `claim` and `work` apply the rule; the comment on the issue says which document versions approved it. The rule is `approval.fromApprovedDocs` in `.github/risk-rules.json`; set it to false to approve every journey by hand.

**The owner approves the rest** with `scripts/agent approve-journey J-12`, or `scripts/agent approve-journey Platform --milestone M1` for a milestone's Platform work, which the documents don't cover. `scripts/agent approve-milestone M1` does it for every journey in M1 and for its Platform work. `digest` lists what waits, with the command for each.

Either way, approving:
- approves the journey's open tasks that pass the definition-of-ready check (Human Review = Approved, AI Ready = Yes), and lists the ones it skipped and why;
- records the approval on each issue, as a comment and in the Approval field, with a fingerprint of the issue body. Ticking acceptance criteria keeps the approval; any other change to the body undoes it as soon as `next`, `claim`, `ready` or `plan` sees it. A task the documents covered is then approved again by them if it still fits the rule; otherwise it waits for the owner;
- covers only the tasks open at that moment.

`approve-journey` and `approve-milestone` are human actions: they refuse to run inside an agent session and the guard rails block them, so the owner runs them in their own terminal. `--dry-run` shows what would be approved.

## Execution lifecycle
Todo + Approved + AI Ready Yes + completed dependencies → In Progress → In Review → Done (after the merge: by a human, or through the risk gate for low-risk PRs). Early start (AGENTS.md, Execution rules 2): a task whose dependency is an open PR may go In Progress for the parts that don't need it; its PR stays a draft until the dependency is Done. Blocked can interrupt any active stage; return to Todo or In Progress as appropriate after resolution. Changes Requested returns the issue to In Progress (see AGENTS.md). Re-review material changes.

## Definition of ready
Clear objective, approved feature IDs (FEATURES.md) and requirement IDs, linked acceptance tests (TC IDs), bounded scope, testable acceptance criteria, known dependencies and resolved decisions.

## PR rules
Use the template, link the issue, report actual validation, identify risks. Use closing keywords only when the PR fully resolves the issue and targets the default branch. Open it with `scripts/agent pr`, which also reports its risk. Who merges depends on the risk (next section); verify issue closure and Project Done afterward.

## Merging and the risk gate
The `risk-gate` workflow (`.github/workflows/risk-gate.yml`) judges every pull request against `.github/risk-rules.json` and reports a `risk-gate` status on its head commit. There are three levels:
- **High risk:** the workflow and its rules (`.github/`, `.claude/`, `scripts/`, `tools/` (the doc reviewer writes the review files that approve documents), AGENTS.md and CLAUDE.md files), `infra/`, the spec documents (`docs/*.md`), money and secrets (an `apps/` path with payment, payout, refund, wallet, billing or secret in it), a migration that edits an existing file or has destructive SQL (DROP, TRUNCATE, RENAME, DELETE FROM, UPDATE … SET, ALTER COLUMN, SET NOT NULL), a breaking API contract change (removed path, operation, schema or property; newly required field or parameter), or a `review:*` or `impact:breaking` label. It passes only once a human adds `human:merge-ok`, or the human merges it themselves.
- **Medium risk:** auth, sessions, roles, permissions, passwords and tokens under `apps/`, shared `packages/` and `sdks/`, dependency manifests and lock files, `.env.example`, docker-compose, new additive migrations and additive contract changes. It passes once an agent review of the head commit says `Verdict: Approve`, written by a **different agent session** than the PR's author (`scripts/agent pr` records the author's name, `scripts/agent review` the reviewer's; set `AGENT_NAME`), with a "Scope and risk" section.
- **Low risk:** everything else. It passes once any agent review of the head commit says `Verdict: Approve`.
- **Dependency updates:** pull requests opened by an account in `dependencyBots` (Dependabot) get no agent review, and `scripts/agent review-next` skips them. Low- and medium-risk ones pass the gate as they are and merge once CI passes; high-risk ones (for example GitHub Actions updates under `.github/`) still need `human:merge-ok`.

New commits remove `human:merge-ok` and `agent:reviewed`, so an approval never carries over to code nobody looked at. Drafts are pending.

**Auto-merge.** `scripts/agent pr` turns on auto-merge for every ready PR, but only once the default branch requires both `ci-ok` and `risk-gate` (`requiredChecks` in risk-rules.json); until then it says so and the owner merges. With both required, low- and medium-risk PRs merge by themselves when CI passes and their review approves, and a high-risk PR merges as soon as the owner adds `human:merge-ok`. Turn it on once: `bash scripts/setup-github.sh --required-check ci-ok,risk-gate`, after CI and the risk gate have each run on a pull request.

The workflow runs on `pull_request_target`: it uses the rules and code of the default branch, so a pull request can't change what judges it, and it never checks out or runs the pull request's code (it reads changed files, migrations, contracts and reviews through the API). Changing the rules is itself high risk.

### Express lane
The owner can let one milestone's high-risk PRs merge without their merge, when agents have reviewed them thoroughly. It's off by default.
- **Turn it on.** Set `express.milestone` in `.github/risk-rules.json` to the milestone's exact title, and `express.expires` to a date (YYYY-MM-DD, UTC, inclusive). Do it in a one-line PR, which the owner merges: the file is high risk and protected, so agents can't turn it on. Tag main first, so the milestone can be rolled back. Clear both fields, or let the date pass, to turn it off.
- **What changes.** A high-risk PR whose issue (the `<issue>-` of its branch) is in that milestone passes the gate once `express.reviewers` (default 2) different agent sessions approve its head commit. Each approving review must be independent: not by the author's session, and with a "Scope and risk" section. Each reviewer's latest verdict counts. If any of them requests changes, the gate fails until that reviewer approves a fixed commit. The PR keeps its `risk:high` label, and the owner can still merge it or add `human:merge-ok`.
- **What still needs the owner**, even in the express lane:
  - the guard rails (`express.protectedPaths`: `.github/`, `.claude/`, `.codex/`, `scripts/`, `tools/`, the root AGENTS.md and CLAUDE.md, and this document);
  - the high-risk keywords (money, secrets);
  - a changed or destructive migration;
  - a breaking contract change;
  - a `review:*`, `impact:breaking` or `risk:high-override` label.

  Agents can't loosen their own guard rails.
- **Decisions.** In the express lane agents don't wait for easy-to-undo decisions (AGENTS.md, Decisions in the express lane). At the end of the milestone an agent writes a handover report in `docs/milestones/`: the merged PRs, each test case with its evidence, the decision log and anything blocked. The owner checks the milestone and closes it.

## Agent workflow
Agents use `scripts/agent` (`node scripts/agent.mjs`; see the README Commands) instead of editing issue fields by hand:
- `next`: the next tasks, which are Todo, approved and unchanged since, AI Ready, unassigned and not blocked by an open issue; ordered by Priority, milestone, then age.
- `claim <issue>`: checks the same conditions, then creates the branch `<issue>-<title>` on GitHub with a push that fails if the branch already exists, then assigns the issue, comments who claimed it and sets In Progress. Agents share the owner's login, so the branch is the lock: of two agents claiming the same task, one gets it. The branch is checked out in its own worktree, `.worktrees/<branch>` (gitignored), so several agents can work in one repository at once; `--here` uses the current checkout instead. Set `AGENT_NAME` to name the agent.
- `work`: claims the best workable task (the next one if another agent wins it) and prints its brief: where to work, what to read, how to finish.
- `pr`, `block`, `ask`: open the PR (In Review unless it's a draft; auto-merge once the checks are required); set Blocked with `needs:human-input` and the reason; ask the owner a question on the issue.
- `ready`: re-runs the definition-of-ready check, sets AI Ready, approves what the approved documents cover and undoes approvals of changed issues.
- `review-next`: takes the oldest PR that this agent didn't write, no dependency bot opened, and that still needs a review of its head commit. Low and medium risk need one review. High risk needs one advisory review for the owner, or, in the express lane, `express.reviewers` reviews by different sessions. It locks one reviewer slot (an `agent-lock/review-…` branch, with `-2`, `-3` … for further express slots, so two reviewers never take the same slot), checks the PR out in `.worktrees/review-…` and prints the review brief.
- `review <pr> --body-file <file>`: posts a review in the Review output format (AGENTS.md) as a comment review (GitHub doesn't let a PR's author approve it, and agents post as the owner), adds the reviewer's name and `agent:reviewed` to re-run the risk gate, and releases this session's lock. It refuses a review by the PR's author.
- `fix-next`: takes the oldest stuck PR: one that conflicts with the default branch, has a failed CI check, or whose latest agent review of the head commit says "Request changes" (drafts, PRs with `needs:human-input` and dependency bots' PRs are left alone). It locks the head commit (an `agent-lock/fix-…` branch), checks the PR's branch out in its worktree, sets the task In Progress and prints the fix brief. A PR gets at most `agents.maxFixRounds` rounds (`.github/risk-rules.json`, default 3); then it goes to the owner with `needs:human-input`.
- `fixed <pr> --summary <text>`: pushes the fix, records the round on the PR, releases the lock and sets the task In Review. The new commit clears `agent:reviewed`, so the reviewers look again. `--handover <text>` gives the PR to the owner instead (`needs:human-input`; removing the label lets a fixer try again).
- `apply-next`: takes the committed document reviews whose "Review status" is Open (docs/reviews/, on the default branch), on the `docs-review-apply` branch, which is the lock: one editor at a time, until its PR merges. The editor applies them (AGENTS.md, "Applying doc reviews") and opens a PR with `scripts/agent pr`; document changes are high risk, so the owner merges it.
- `cleanup [--stale <hours>]`: removes worktrees and locks of merged or closed work, then catches work whose session died: it releases locks older than `agents.staleClaimHours` (default 24) and blocks In Progress tasks with no commits for that long, saying how to continue or release them.
- `risk`: the current branch's risk, as the gate will judge it.
- `digest`: what needs the owner (next section).
- `doctor`: checks the setup (gh login, labels, milestones, ruleset, repository settings, Project workflows, approved documents, apps, CI, required checks) and prints the next step.
- `release <issue>` (owner only, like `approve-journey`): puts a claimed task back in Todo, deletes its branch and unassigns it.

## Running agents
One agent session per task keeps each session's context small, and a separate session reviews it:
- `scripts/agent loop --role work --name worker-1` repeats: claim the next task in its worktree, start a fresh agent session there with the task brief, and check that it ended with a PR or a reason (otherwise it marks the task Blocked so it isn't lost). `--role review --name reviewer-1` does the same with `review-next`. `--max N` stops after N jobs; `--wait S` keeps polling every S seconds instead of stopping when there is nothing to do.
- `--role fix` runs `fix-next` the same way, and `--role apply` runs `apply-next`. A fix session that pushes nothing counts as a round, so a PR that can't be fixed reaches the owner.
- `scripts/agent swarm --wait 120` starts several loops at once: `--workers 2 --reviewers 1 --fixers 1 --editors 1` by default. Each gets its own name, so reviewers never review their own work.
- Each session is stopped after `agents.sessionTimeoutMinutes` (default 60; `--timeout <minutes>` overrides it), with everything it started, and its job handed back: a task is blocked with the reason, a review or fix lock is released. Settings live in the `agents` section of `.github/risk-rules.json`. Run `scripts/agent cleanup` now and then (or after a crash) to catch work whose session died.
- The agent command is `claude -p --permission-mode acceptEdits` by default, with the prompt on standard input; set `--cmd` or `AGENT_CMD` for another (for example `codex exec -`). Sessions start in the worktree, so `.claude/settings.json` and its guard hook apply to them. Commands the settings don't allow are refused in a non-interactive session; add the project's build and test commands to the allow list.
- Parallel work comes from the plan's waves: tasks in one wave don't depend on each other, and the wave contract fixes the interfaces between them.

## "Needs me" view
Two Project views (Project → **+ New view** → Table; double-click the tab to rename it, type the filter, then **Save**):
- **Needs me**: `is:open label:needs:human-input,risk:high`, which shows questions, blocked tasks and high-risk PRs. A comma means either value. Different qualifiers combine with AND, so one view can't also catch a field value such as Human Review "Changes Requested". Add a third view filtered by `human-review:"Changes Requested"` if you want those listed too.
- **Awaiting approval**: `is:open is:issue human-review:Required ai-ready:Yes`, grouped by Journey (view menu ▾ → Group by → Journey). Field names in filters are lower-case with hyphens; the filter bar autocompletes them.

PRs appear in a view only if they are in the Project. Turn on the built-in **Auto-add to project** workflow with the filter `is:pr is:open`, or high-risk PRs won't show in Needs me.

`scripts/agent digest` prints the same in the terminal: PRs waiting for the owner's merge or `human:merge-ok`, PRs the fixers handed over, questions and blocked tasks, journeys waiting for approval with the command to approve each, and, for information, work in progress, stuck PRs and document reviews waiting for an editor. `--watch <seconds>` keeps it open and prints it again only when what needs the owner changes.

**Notifications.** `.github/workflows/needs-me.yml` runs `scripts/agent digest --post` every hour: it keeps one "[Digest] Needs me" issue's body current and comments, which notifies you, only when what needs you changes. Subscribe to the issue once, or set `agents.notify` in `.github/risk-rules.json` to your @username. With a Project, add a repository secret `AGENT_DIGEST_TOKEN` (a token with the repo and project scopes); without it the digest leaves out approvals and work in progress and says so.

Turn on the Project's built-in workflows (Project → Workflows): Auto-add to project (`is:pr is:open`), Item added to project → Todo, Item closed → Done, Pull request merged → Done. They keep Status right when work is closed or merged outside `scripts/agent`.

## Guard rails
Agents run in the owner's terminal with the owner's GitHub login and keys, so GitHub can't tell them apart from the owner. Human-only actions are therefore stopped locally and checked again on GitHub:
- `.claude/settings.json` denies them (merging, approving PRs, approving journeys and milestones, releasing claimed tasks, editing Project fields or approval records by hand, pushing to the default branch, force-pushing, tags and releases, triggering workflows, `tofu apply`/`import`/`destroy`, reading or editing `.env` files). Its pre-command hook (`.claude/hooks/guard.mjs`, rules in `scripts/lib/guard.mjs`) blocks the same actions however the command is written, and also adding `human:*` labels and running `setup-github.sh` without `--dry-run`.
- On GitHub: the ruleset (pull requests only, no force-push), the required `ci-ok` and `risk-gate` checks, and the removal of `human:merge-ok` and `agent:reviewed` on new commits.

These stop mistakes. They don't stop someone determined to get round them, who could run the same commands outside Claude Code with the same login. Treat them as safety rails, not access control. A team that needs real separation gives agents their own GitHub identity (a GitHub App or machine user) without merge rights.

## Setup verification
Confirm actual field names/options and IDs, milestone names, labels, permissions, branch rules and automation behavior before agents write. Project fields may require separate API permissions (`gh auth refresh -s project`). This document is a specification, not live GitHub configuration.
