# Product Design

Status: In review | Owner: @Bankole2000 | Version: 0.2 | Last updated: 2026-12-10
References: PRD.md, FEATURES.md, [starpath.md](../starpath.md) §9
<!-- review:focus "Command tree", "Output conventions", FLOW-001, FLOW-002 -->

M1's only user interface is the CLI (S-01), so this document mostly designs the CLI. The console (S-06) is designed when M4 (demo map) and M11 (administration) are planned.

## Platforms and navigation
- **CLI:** Linux, macOS and Windows terminals (bash, zsh, fish, PowerShell). One binary, `starpath`, with nested commands. Help is available on every command (`--help`), and machine-readable command documentation comes from `starpath docs --json`.
- **Console:** current desktop browsers (Chrome, Edge, Firefox, Safari). Pages: Overview (health), Datasets, Applications, Agents, Audit, Map (M4 demo; Atlas editing in M7). Phones are not a target.

### Command tree
Commands marked (Mn) arrive in that milestone; nothing is shown before it exists (starpath.md §9: "illustrative command families").

```text
starpath init | up | down | status | doctor | logs           (M1)
starpath config validate                                     (M1)
starpath data import | versions | validate                   (M1)
starpath data build | publish | rollback | update            (M3, M7)
starpath apps create | list | permissions | keys             (M2)
starpath agents register | list | permissions | audit        (M2)
starpath approvals list | approve | decline                  (M2)
starpath mcp serve | config | tools list | describe | test   (M2)
starpath route calculate | matrix | optimize                 (M3, M9)
starpath places search | geocode | reverse-geocode | propose (M5, M7)
starpath backup | restore | upgrade                          (M2 upgrade; M11 backup, restore)
starpath dev sandbox | seed | test | docs | schema | generate-client  (M12)
starpath profile add | list | use | remove                   (M2)
starpath version | completion | docs                         (M1)
```

### Output conventions
- **Global flags:** `--json`, `--non-interactive`, `--dry-run` (where meaningful), `--timeout <duration>`, `--verbose`, `--quiet`, `--profile <name>`, `--config <path>`, `--help`.
- **stdout is for results, stderr for diagnostics.** With `--json`, stdout holds exactly one JSON document per command: the result, or the error body (TECHNICAL.md, Error handling). Progress, logs and warnings go to stderr.
- **Human output:** short tables and one-line summaries; colour only on a TTY and never when `NO_COLOR` is set; no emoji.
- **Exit codes** are stable (ROADMAP.md, M1 wave contract).
- **Prompts** appear only on a TTY without `--non-interactive`. Destructive or high-impact commands ask for confirmation; `--yes` confirms in scripts, but never satisfies an approval requirement (PRD BR-009).
- **Errors** say what happened, why, and what to do next: `Error: dataset checksum mismatch (DATASET_CHECKSUM_MISMATCH). The downloaded file does not match <checksum URL>. Retry with --force-download, or check the source mirror.`

## User flows
- FLOW-001 (FR-001, FR-002): Operator → `starpath init --name <deployment>` → edit `starpath.yaml` (region, data directory) → `starpath doctor` → `starpath up` → `starpath status`. Failure paths: doctor reports Docker missing (exit 3) or invalid configuration (exit 2) with fixes; `up` stops at the first unhealthy service and prints its last log lines and a suggested `starpath logs <service>`.
- FLOW-002 (FR-003): Operator → `starpath data import` (configured region) or `--synthetic` → progress on stderr (download, verify, validate) → the new dataset version on stdout → `starpath data versions`. Failure paths: checksum mismatch, invalid or empty file, or an already-imported checksum (`DATASET_ALREADY_IMPORTED`, which returns the existing version and exits 0 with `--if-absent`).
- FLOW-003 (FR-002): Agent → `starpath status --json --non-interactive` → parses `healthy` and per-service checks → on exit 4, `starpath logs <service> --json --since 10m`.

## Screens
| ID | Screen | Platforms | Requirements | Actions and states |
|---|---|---|---|---|
| UI-001 | `starpath status` (human output) | CLI | FR-002 | Table of services (name, state, health, version); a summary line; unhealthy rows list their failing checks; loading spinner on stderr while waiting with `--wait` |
| UI-002 | `starpath doctor` | CLI | FR-001 | One line per check (ok, warning, failed) with a fix for each problem; summary and exit code |
| UI-003 | `starpath data import` | CLI | FR-003 | Download progress, verify and validate steps on stderr; result summary (version ID, region, size, counts, bounding box) |
| UI-004 | Console screens | web | FR-013, FR-026 | Designed when M4 and M11 are planned |

## Visual guidelines
- CLI: plain text first; tables aligned with two spaces; colour only to emphasize state (green healthy, yellow warning, red failed), always with a text label so it reads without colour.
- Console: MapLibre maps; design tokens defined when the console is planned. Attribution is always visible on maps (PRD BR-010).

## Accessibility
- CLI: no information conveyed by colour alone; works with screen readers (no cursor animation without a TTY; `--quiet` and `--json` for tooling); honours `NO_COLOR`.
- Console: WCAG 2.2 AA (NFR-008), keyboard navigation for every action, map controls with labels.

## References
- [starpath.md](../starpath.md) §9 (CLI specification).
- [clig.dev](https://clig.dev) command-line interface guidelines.

## Open decisions and approval
- Console framework and design system: when M4 is planned.
- Approval: {{Human approver, revision}}
