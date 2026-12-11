# The pipeline worker image (docs/TECHNICAL.md, ADR-003). Build from the repository root,
# which holds the packages it uses:
#   docker build -f apps/pipeline/Dockerfile -t starpath-pipeline:dev .
# Dockerfile.dockerignore limits the build context to those folders.

FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS build
WORKDIR /src
# Only this module and the packages it replaces (go.mod); not the whole Go workspace.
ENV GOWORK=off CGO_ENABLED=0
COPY packages/contracts/go.mod packages/contracts/go.sum packages/contracts/
COPY packages/core/go.mod packages/core/go.sum packages/core/
COPY apps/pipeline/go.mod apps/pipeline/go.sum apps/pipeline/
RUN cd apps/pipeline && go mod download
COPY packages/contracts packages/contracts
COPY packages/core packages/core
COPY apps/pipeline apps/pipeline
ARG VERSION=dev
RUN cd apps/pipeline && go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/pipeline ./cmd/pipeline

# Distroless static: no shell or package manager; runs as the nonroot user (65532).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/pipeline /usr/local/bin/pipeline
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/pipeline"]
CMD ["--help"]
