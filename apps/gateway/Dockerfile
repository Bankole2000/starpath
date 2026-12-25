# The gateway image (docs/TECHNICAL.md, ADR-003). Build from the repository root, which holds
# the packages it uses:
#   docker build -f apps/gateway/Dockerfile -t starpath-gateway:dev .
# Dockerfile.dockerignore limits the build context to those folders.

FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS build
WORKDIR /src
# Only this module and the packages it replaces (go.mod); not the whole Go workspace.
ENV GOWORK=off CGO_ENABLED=0
COPY packages/contracts/go.mod packages/contracts/go.sum packages/contracts/
COPY packages/core/go.mod packages/core/go.sum packages/core/
COPY apps/gateway/go.mod apps/gateway/go.sum apps/gateway/
RUN cd apps/gateway && go mod download
COPY packages/contracts packages/contracts
COPY packages/core packages/core
COPY apps/gateway apps/gateway
ARG VERSION=dev
RUN cd apps/gateway && go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/gateway ./cmd/gateway

# Distroless static: no shell or package manager; runs as the nonroot user (65532). The
# Compose health check runs `gateway healthcheck`, since there is no curl.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/gateway /usr/local/bin/gateway
USER nonroot:nonroot
EXPOSE 19480
ENTRYPOINT ["/usr/local/bin/gateway"]
