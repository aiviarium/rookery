# The server image (spec: rookery.setup.docker): Rookery, the Sparrow hub
# that `rookery server run` runs beside rookery serve, and the CA
# certificates, with iproute2 for the address `rookery server run --address`
# puts on the loopback device, and the Postgres client programs that back up
# and restore the server's database. It is built for linux/amd64 and
# linux/arm64 and published to ghcr.io/aiviarium/rookery.
#
# The rookery binary comes from the build context, where `make dist` put it
# as dist/rookery-linux-<arch>; the Sparrow hub is fetched from the release
# the build argument SPARROW_VERSION names, checked against its SHA256SUMS, as
# the install does, or, with SPARROW_VERSION=dist, taken from the build
# context's dist/sparrow-linux-<arch>, built from the Sparrow checkout that
# Rookery builds against.
FROM debian:stable-slim

LABEL org.opencontainers.image.source="https://github.com/aiviarium/rookery" \
      org.opencontainers.image.licenses="MIT OR Apache-2.0"

ARG TARGETARCH
ARG ROOKERY_VERSION=dev
ARG SPARROW_VERSION
# The major release of the project's Postgres service (install.PostgresImage):
# pg_dump reads a server of its own major or an older one, and not a newer one.
ARG POSTGRES_MAJOR=19

ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8

# The client programs come from the PostgreSQL project's own archive, which
# carries every major release for the current Debian.
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl git iproute2; \
    install -d /usr/share/postgresql-common/pgdg; \
    curl -fsSL -o /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc https://www.postgresql.org/media/keys/ACCC4CF8.asc; \
    . /etc/os-release; \
    echo "deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc] https://apt.postgresql.org/pub/repos/apt ${VERSION_CODENAME}-pgdg main" > /etc/apt/sources.list.d/pgdg.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends "postgresql-client-${POSTGRES_MAJOR}"; \
    rm -rf /var/lib/apt/lists/*

# The account the units use on a Linux host, so server.json and the state
# are owned as they are there.
RUN useradd --system --home-dir /var/lib/rookery --no-create-home \
      --shell /usr/sbin/nologin --user-group rookery

# The Sparrow hub: the Sparrow release SPARROW_VERSION names (a tag such as
# v0.21.0), from its GitHub release, checked as the install checks it, or
# dist's for SPARROW_VERSION=dist.
RUN --mount=type=bind,source=dist,target=/tmp/dist set -eux; \
    test -n "${SPARROW_VERSION}"; \
    mkdir -p /usr/lib/rookery; \
    if [ "${SPARROW_VERSION}" = dist ]; then \
      install -m 0755 "/tmp/dist/sparrow-linux-${TARGETARCH}" /usr/lib/rookery/sparrow; \
    else \
      mkdir -p /tmp/sparrow-dl; \
      base="https://github.com/aiviarium/sparrow/releases/download/${SPARROW_VERSION}"; \
      curl -fsSL -o "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}" "${base}/sparrow-linux-${TARGETARCH}"; \
      curl -fsSL -o /tmp/sparrow-dl/SHA256SUMS "${base}/SHA256SUMS"; \
      (cd /tmp/sparrow-dl && grep " sparrow-linux-${TARGETARCH}\$" SHA256SUMS | sha256sum -c -); \
      install -m 0755 "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}" /usr/lib/rookery/sparrow; \
      rm -rf /tmp/sparrow-dl; \
    fi

COPY dist/rookery-linux-${TARGETARCH} /usr/local/bin/rookery
RUN chmod 0755 /usr/local/bin/rookery \
 && mkdir -p /var/lib/rookery /etc/rookery

ENTRYPOINT ["rookery"]
CMD ["server", "run"]
