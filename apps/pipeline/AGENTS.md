# AGENTS.md — pipeline

These instructions add to the repository root `AGENTS.md`; they never relax it. Read the root file first.

## What this app is
- Purpose: the dataset pipeline worker. It applies database migrations, imports and validates dataset versions, and (from M3) builds and publishes routing graphs, tiles and search indexes. It has no public endpoint: the CLI runs its commands inside the Compose network.
- Kind: worker
- Stack: Go (ADR-003), goose migrations from packages/core (ADR-010), paulmach/osm for PBF validation. Details in docs/TECHNICAL.md, Components.
- Depends on: packages/core, packages/contracts; PostGIS, Redis and the data volume.

## Commands
Use the `pipeline` block in the README [Commands](../../README.md#commands) section. Run them from this folder, or `task` from the repository root.

## Rules for this app
- Configuration: secrets (database and Redis passwords) come from Compose secret files in the deployment, never from the image, the repository or logs.
- Directories not to edit by hand: `gen/` (generated from packages/contracts); `fixtures/synthetic/` is written only by the synthetic dataset generator.
- Every command prints exactly one JSON document on stdout (its result or the error body) and logs on stderr (docs/ROADMAP.md, M1 wave contract).
- Dataset versions are immutable: never update or delete a stored source file or its row; a failed import leaves nothing behind.
- Tests never download from the internet; use the local HTTP fixture server and the synthetic dataset.

## Release
Versioned separately; tags are `pipeline-vX.Y.Z`. Record user-visible changes in this folder's CHANGELOG.md. Release steps are in docs/DEPLOYMENT.md; images are built and pushed in `.github/workflows/release.yml`, never on a developer machine or in an agent session.
