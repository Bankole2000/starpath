# AGENTS.md — infra

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this folder is
- Tool: Docker Compose v2 (see docs/TECHNICAL.md, ADR-002). No cloud infrastructure-as-code yet.
- Layout: `compose/` is the deployment bundle: `compose.yaml`, `.env.example` (the variables `starpath init` writes), `starpath.example.yaml` (the deployment configuration) and `images/` (images built on the host, e.g. `images/postgis`). The CLI embeds this folder and writes it into a deployment folder on `starpath init`.
- Environments: local, staging and production hosts each run the same bundle (docs/DEPLOYMENT.md); differences come from `starpath.yaml` and the generated variables, never from edits to the bundle.
- State: none. Data lives in the deployment's Docker volumes and data folder on each host.

## Rules
- Agents may write and change the bundle and validate it (`docker compose config --quiet`, CI's infra job), and may start it in throwaway local test folders. Agents never run `starpath up`, `upgrade` or `docker compose` against a shared deployment (staging, production), and never delete its volumes, unless a human explicitly authorizes that specific action.
- Every infrastructure PR says what changes for a running deployment (images, volumes, networks, secrets) and calls out anything that is recreated or loses data.
- Changes that remove or rename a volume, network or secret need `impact:breaking` and the release owner's approval.
- Secrets are Compose secrets from the deployment's `secrets/` files, never values in `compose.yaml`, `.env` or `starpath.yaml`. Secret files hold the value with no line ending.
- PostgreSQL, Redis and the engines publish no host ports and sit on the internal `backend` network (PRD FR-032). Only services that must download (the pipeline) join `egress`; only the gateway and tracking (from M2 and M6) publish ports, on `network.bindAddress`.
- Images are pinned: upstream images by tag and digest (multi-arch index), images built here by base digest and package series. Every image must support linux/amd64 and linux/arm64 (PRD NFR-009).
- Commands: README [Commands](../README.md#commands), "Infrastructure" line. Applying to a shared host is a release step in docs/DEPLOYMENT.md.
