# PostgreSQL + PostGIS for the Starpath deployment bundle, for amd64 and arm64 hosts.
#
# The official postgis/postgis images are amd64-only, so the bundle builds this small image
# on the host from the official, multi-arch postgres image plus PostGIS from the PostgreSQL
# project's own apt repository (already configured in the base image). Owner's decision,
# TASK-005 (#7).
#
# Pins: the base image by digest (postgres 18 on Debian trixie); PostGIS to the 3.7 series,
# so patch releases are picked up on rebuild and a minor upgrade is a deliberate change here.
FROM postgres:19@sha256:4ea94de574c17f0372722806c949757050fbb1cd7648410fe45d6bba275cc00e

ARG POSTGIS_SERIES=3.7

RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        "postgresql-18-postgis-3=${POSTGIS_SERIES}.*" \
        "postgresql-18-postgis-3-scripts=${POSTGIS_SERIES}.*"; \
    rm -rf /var/lib/apt/lists/*

# Runs once, when the data volume is first initialized. Migrations (packages/core) also
# create the extension, so this only makes a fresh database usable straight away.
COPY initdb-postgis.sql /docker-entrypoint-initdb.d/10-postgis.sql

LABEL org.opencontainers.image.title="starpath-postgis" \
      org.opencontainers.image.description="PostgreSQL 18 with PostGIS for Starpath deployments" \
      org.opencontainers.image.source="https://github.com/Bankole2000/starpath"
