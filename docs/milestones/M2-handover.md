# M2 handover: Gateway and MCP foundation

| | |
|---|---|
| Status | All 13 tasks merged; waiting for the owner's acceptance |
| Written | 2027-01-02, by an agent, at the end of the express-lane pilot |
| Main at | 738f90f (PR 76 merged) |
| Journeys | J-03 Register applications and agents; J-04 Discover and call Starpath as an agent or developer; Platform |

This report is for the owner's acceptance of M2. It lists what was merged, the evidence for each test case, the decisions agents made along the way, and what remains.

## Exit criteria (ROADMAP.md)

> Two internal applications and an agent authenticate independently; unauthorized requests fail; a coding agent discovers and invokes a health tool; REST and MCP contract tests pass.

| Criterion | Evidence |
|---|---|
| Two applications and an agent authenticate independently | Smoke suite (TC-020), `apps/cli/internal/smoke/m2_test.go`: each of the three principals calls `/v1/whoami` and `/v1/health` and sees only its own identity. Passed in CI on PR 76 (run 52209732067) |
| Unauthorized requests fail | The same suite: no credential and a wrong one get 401, app A on `/v1/audit` gets 403, revoked app B gets 401 while app A keeps working. Also covered by the gateway tests for TC-022 and TC-023 |
| A coding agent discovers and invokes a health tool | The same suite: an MCP client over Streamable HTTP with the agent's credential (3 tools, `get_health` healthy) and over stdio through `starpath mcp serve` (5 tools, `get_health` healthy) |
| REST and MCP contract tests pass | TC-028: gateway responses are validated against `openapi/gateway.v1.yaml` in its tests, and the MCP tool results against `mcp/tools.v1.json`. CI green on PR 76 |

## Merged pull requests

| PR | Task | Change |
|---|---|---|
| 62 | — | Roadmap links to the M2 task issues |
| 63 | TASK-014 | Gateway identity API contract, M2 error codes, gateway configuration |
| 67 | TASK-015 | Approvals, health, meta and MCP tool contracts |
| 65 | TASK-016 | Core authorization, credentials, rate limits, audit; migration 00002 |
| 68 | TASK-017 | Core approval requests and their migration |
| 64 | TASK-018 | Compose: gateway and mcp services, the `operator_token` secret, only the gateway port published |
| 69 | TASK-019 | Gateway service: authentication, rate limits, whoami, metrics |
| 71 | TASK-020 | Gateway identity endpoints: applications, agents, credentials, audit |
| 72 | TASK-021 | Gateway agent endpoints: approvals, health, meta, contract documents, the `/mcp` proxy |
| 73 | TASK-022 | MCP service: scope-filtered discovery, tools, resources, prompt |
| 70 | TASK-023 | CLI remote mode: gateway client, profiles, operator token |
| 74 | TASK-024 | `starpath apps` and `agents` commands |
| 75 | TASK-025 | `starpath approvals` and `mcp` commands, the minimum-version warning |
| 76 | TASK-026 | M2 smoke suite, runbooks; `starpath up` starts the gateway and mcp |

The owner merged all of them.

## Test cases

| TC | What | Evidence | Result |
|---|---|---|---|
| TC-020 | M2 smoke: two applications and an agent, refusals, MCP over both transports | `smoke/m2_test.go` (TestSmoke) | Pass, CI on PR 76 |
| TC-021 | Create applications, keys and agents; secrets hashed; narrowing applies from the next request | gateway `TestApplicationsAgentsAndCredentials`; cli `TestAppsKeysAndAgentsThroughTheCLI` | Pass. The gateway test was flaky on main (issue 79, fixed in PR 81) |
| TC-022 | Capabilities enforced; revoked and expired credentials refused | gateway `TestRevokedAndExpiredCredentialsAreRefusedFromTheNextRequest`; cli `TestExpiredKeyIsRefused` | Pass |
| TC-023 | Isolation and rate limits: 401, 403, 404, 429 with `Retry-After` | gateway `TestAnApplicationCannotReachAnotherApplicationsResources`, `TestOverTheRateLimitIs429WithRetryAfter`; core `TestRateLimitRefusesBeyondTheBucket` | Pass |
| TC-024 | Every privileged action audited once; audit is append-only | gateway `TestEveryPrivilegedActionIsAuditedOnce`; core `TestAuditRecordsAreAppendOnlyForTheApplicationRole`; cli `TestAgentsAuditFilters` | Pass |
| TC-025 | Profile credentials in the OS credential store only | cli `TestProfileAddUseListRemove` (fake store); manual check on Windows 11 on 2027-01-02 ([runbook](../runbooks/manual-check-credential-store.md)) | Pass on Windows. macOS and Linux not yet run; the hidden prompt not yet checked by a person |
| TC-026 | MCP discovery and `get_health` over both transports | mcp `TestAClientListsToolsAndCallsGetHealth`; cli `TestMCPServeRelaysOverStdio` | Pass |
| TC-027 | Approval requests for sensitive actions on REST, MCP and the CLI | gateway `TestSensitiveActionsWaitForAnOperator`; mcp `TestRevokingAnothersCredentialReturnsThePendingRequest`; cli `TestApprovalsThroughTheCLI` | Pass |
| TC-028 | Contract tests | gateway `TestTheServedContractsEqualTheFiles`, the OpenAPI response validation in every gateway test; mcp `TestBundledSchemasMatchTheContractsExamples`; cli golden `docs --json` | Pass |
| TC-029 | Only the gateway publishes a port | `smoke/m2_test.go` `publishedPorts`; CI log shows only `gateway 127.0.0.1:19480->19480/tcp` | Pass |

## Decision log

Decisions that agents made or the owner confirmed during M2. Each one is easy to reverse.

| Where | Decision | Who |
|---|---|---|
| TASK-023 (PR 70) | Deployment settings live in the deployment's `.env`, with a `.env.example` template listing every variable | Owner |
| TASK-024 (PR 74) | `apps keys create` without `--scope` gives the credential all of the application's capabilities. Narrowing the application with `apps permissions <app> --set-capabilities` narrows its credentials from their next request | Agent recommendation, owner agreed |
| TASK-025 (PR 75) | `approvals approve/decline --yes` decides without a prompt | Owner confirmed |
| TASK-026 (PR 76) | `starpath up` starts in two steps: PostGIS and Redis, then migrations, then the gateway and mcp. The gateway needs the migrated schema at startup | Agent, in "Please look at" |
| TASK-026 (PR 76) | The gateway container runs as the host user (`STARPATH_UID`/`STARPATH_GID`, written by `up`) so it can read the 0600 secret files | Agent, in "Please look at" |
| TASK-026 (PR 76) | The smoke suite's stdio check uses the operator credential through `--config`, since CI runners have no OS credential store for an agent profile. The HTTP check uses the agent's own credential | Agent, in "Please look at" |
| TASK-026 (PR 76) | Agent credentials are issued through `POST /v1/credentials` only; the CLI issues application keys | Agent, following the wave contract |

## Still open

For the owner:
1. **TC-025 on macOS and Linux**, and typing the credential at the hidden prompt on any OS. It takes two minutes with the runbook.
2. **PR 81** (the flaky gateway test). It's low risk, so it merges after an agent review.
3. **This PR**: TC-021 wording, the TC-025 link and this report.
4. **Close** the M2 plan issues (59, 60, 61) and the milestone, and the M1 ones (16, 17, 18).
5. **Dependabot PRs** stay ignored, per the owner's rule.

## Pilot findings (for the express lane, before M3)

The express-lane pilot built TASK-026, fixed its CI failure and wrote this report without the owner starting sessions. What didn't work unattended:
1. **No agent review for high-risk PRs.** `review-next` only takes low- and medium-risk PRs, so high-risk ones get no agent review.
2. **The fixer picks Dependabot PRs.** `fix-next` would take Dependabot PRs first (the oldest stuck PR), although the owner excludes them.
3. **Reviewers can't run checks.** Reviewer sessions can't run `go` or `golangci-lint` without permission prompts nobody answers, so reviews relied on CI.

The express-lane PR addresses all three.

## How to re-run the evidence

From a clone (see [setup.md](../runbooks/setup.md) for the tools):

```sh
task check                                   # every module's lint, vet and tests
STARPATH_TEST_DATABASE_URL=… task check      # also the integration tests (README, Local development)
task smoke                                   # builds the images, runs TC-011, TC-020 and TC-029 end to end
```
