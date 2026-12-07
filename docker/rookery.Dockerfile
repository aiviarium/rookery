# The server image (spec: rookery.setup.docker_install): Rookery, the Sparrow
# hub it runs, Bun, bubblewrap and what Docker mode's services need. The
# release workflow builds it for linux/amd64 and linux/arm64 and publishes
# it to ghcr.io/aiviarium/rookery.
#
# The rookery binary comes from the build context, where `make dist` put it
# as dist/rookery-linux-<arch>; the Sparrow hub is fetched from the release
# the Go module names, checked against its SHA256SUMS, as the install does.
FROM debian:stable-slim

LABEL org.opencontainers.image.source="https://github.com/aiviarium/rookery" \
      org.opencontainers.image.licenses="MIT OR Apache-2.0"

ARG TARGETARCH
ARG ROOKERY_VERSION=dev
ARG SPARROW_VERSION
ARG BUN_VERSION=1.4.3

ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl git bubblewrap unzip xz-utils iproute2 \
      postgresql-client \
 && rm -rf /var/lib/apt/lists/*

# The Docker CLI and the compose plugin: only the upgrader service uses
# them, through the engine's socket.
RUN install -m 0755 -d /etc/apt/keyrings \
 && curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc \
 && echo "deb [arch=${TARGETARCH} signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
      > /etc/apt/sources.list.d/docker.list \
 && apt-get update \
 && apt-get install -y --no-install-recommends docker-ce-cli docker-compose-plugin \
 && rm -rf /var/lib/apt/lists/*

# The account the units use on a Linux host, so server.json and the state
# are owned as they are there.
RUN useradd --system --home-dir /var/lib/rookery --no-create-home \
      --shell /usr/sbin/nologin --user-group rookery

# Bun, at the version the install puts in place (rookery/install/bun.go).
RUN set -eux; \
    case "${TARGETARCH}" in \
      amd64) bun=bun-linux-x64.zip; sum=3e730528d89775f03f87f05c06787c4df4099d0a37f3f252e7b829cb23816e18 ;; \
      arm64) bun=bun-linux-aarch64.zip; sum=efa9813da5ed72423bf847f916e8d2c47c0d776add972354026a75e10da9aa21 ;; \
      *) echo "no Bun build for ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/bun.zip "https://github.com/oven-sh/bun/releases/download/bun-v${BUN_VERSION}/${bun}"; \
    echo "${sum}  /tmp/bun.zip" | sha256sum -c -; \
    unzip -q /tmp/bun.zip -d /tmp/bun; \
    install -D -m 0755 "/tmp/bun/${bun%.zip}/bun" /usr/lib/rookery/bun; \
    rm -rf /tmp/bun /tmp/bun.zip

# The Sparrow hub: the release rookery/go.mod names, checked as the
# install checks it. A pseudo-version names a commit on Sparrow's main,
# whose files are in the rolling dev release, stamped with its short SHA.
RUN set -eux; \
    test -n "${SPARROW_VERSION}"; \
    mkdir -p /usr/lib/rookery /tmp/sparrow-dl; \
    tag="${SPARROW_VERSION}"; suffix=""; \
    sha=$(printf '%s' "${SPARROW_VERSION}" | sed -n 's/^v.*[.-][0-9]\{14\}-\([0-9a-f]\{12\}\)$/\1/p'); \
    if [ -n "$sha" ]; then tag=dev; suffix="-$sha"; fi; \
    base="https://github.com/aiviarium/sparrow/releases/download/${tag}"; \
    curl -fsSL -o "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}${suffix}" "${base}/sparrow-linux-${TARGETARCH}${suffix}"; \
    curl -fsSL -o /tmp/sparrow-dl/SHA256SUMS "${base}/SHA256SUMS${suffix}"; \
    (cd /tmp/sparrow-dl && grep " sparrow-linux-${TARGETARCH}${suffix}\$" SHA256SUMS | sha256sum -c -); \
    mv "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}${suffix}" "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}"; \
    install -m 0755 "/tmp/sparrow-dl/sparrow-linux-${TARGETARCH}" /usr/lib/rookery/sparrow; \
    rm -rf /tmp/sparrow-dl

COPY dist/rookery-linux-${TARGETARCH} /usr/local/bin/rookery
RUN chmod 0755 /usr/local/bin/rookery \
 && mkdir -p /var/lib/rookery /etc/rookery

ENTRYPOINT ["rookery"]
