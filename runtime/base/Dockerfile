# syntax=docker/dockerfile:1.7
# Multi-stage open-source execution runtime image for harness-sandbox.
# Contains ONLY the execution binaries (harness-supervisor + harness-inner-bwrap),
# Node 22 runtime, bubblewrap, neutral base patch, and optional @harness-mesh/* overlay.
# harness-control is NOT built here; it ships in its own repository/image.
#
# Build from repository root (after publishing harness-control tag):
#   docker build -f runtime/base/Dockerfile -t harness-sandbox/runtime:local .
# Build locally during split development (supplying sibling ../harness-control context):
#   docker build -f runtime/base/Dockerfile \
#     --build-context harness-control=../harness-control \
#     -t harness-sandbox/runtime:local .

# -----------------------------------------------------------------------------
# Stage 1: Static Go build (CGO_ENABLED=0) for execution binaries only
# -----------------------------------------------------------------------------
FROM golang:1.23-bookworm AS go-builder

WORKDIR /workspace/harness-sandbox
COPY go.mod go.sum ./
COPY --from=harness-control . /workspace/harness-control
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH=amd64

RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/harness-supervisor ./cmd/harness-supervisor && \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/harness-inner-bwrap ./cmd/harness-inner-bwrap

# -----------------------------------------------------------------------------
# Stage 2: Fixed Node 22.x runtime tree (stripped of package-manager bloat)
# -----------------------------------------------------------------------------
FROM node:22-bookworm-slim AS node-runtime

RUN rm -rf /usr/local/lib/node_modules/corepack \
           /usr/local/bin/corepack \
           /usr/local/bin/yarn \
           /usr/local/bin/yarnpkg \
           /usr/local/bin/pnpm \
           /usr/local/bin/pnpx

# -----------------------------------------------------------------------------
# Stage 3: Final non-root, readOnlyRootFilesystem-compatible supervisor runtime
# -----------------------------------------------------------------------------
FROM debian:bookworm-slim AS runtime

ARG INSTALL_PASST=false

ENV DEBIAN_FRONTEND=noninteractive \
    HARNESS_ROOT=/opt/harness \
    PATH=/opt/harness/bin:/opt/harness/node/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
      bubblewrap \
      ca-certificates \
      git \
      curl && \
    if [ "${INSTALL_PASST}" = "true" ]; then \
      apt-get install -y --no-install-recommends passt; \
    fi && \
    rm -rf /var/lib/apt/lists/*

# Create fixed non-root UID/GID 1000:1000 (zero-chown shared storage).
RUN groupadd --gid 1000 sandbox && \
    useradd --uid 1000 --gid 1000 --create-home --home-dir /home/sandbox --shell /bin/bash sandbox

# Assemble /opt/harness read-only asset layout.
# Pre-packed @harness-mesh/* overlay bundles (from ../harness-mesh via scripts/pack-mesh-overlay.mjs)
# are mounted or extracted read-only into /opt/harness/overlay.
RUN mkdir -p \
      /opt/harness/bin \
      /opt/harness/serve \
      /opt/harness/base \
      /opt/harness/overlay \
      /opt/harness/dsh \
      /opt/harness/node \
      /var/lib/harness/storage \
      /run/harness/slots && \
    : > /opt/harness/empty && \
    chmod 0444 /opt/harness/empty

# Copy Node 22 into /opt/harness/node (matches internal/supervisor/config defaults).
COPY --from=node-runtime /usr/local/bin/node /opt/harness/node/bin/node
COPY --from=node-runtime /usr/local/bin/npm /opt/harness/node/bin/npm
COPY --from=node-runtime /usr/local/bin/npx /opt/harness/node/bin/npx
COPY --from=node-runtime /usr/local/lib/node_modules /opt/harness/node/lib/node_modules

# Copy statically linked execution binaries and neutral slot assets.
COPY --from=go-builder /out/harness-supervisor /opt/harness/bin/harness-supervisor
COPY --from=go-builder /out/harness-inner-bwrap /opt/harness/bin/harness-inner-bwrap
COPY runtime/serve/bootstrap.mjs /opt/harness/serve/bootstrap.mjs
COPY runtime/base/cordis.base.yml /opt/harness/base/cordis.base.yml

# Enforce strict ownership and read-only permissions on /opt/harness,
# writable 0700 directories for UID 1000 runtime storage and slot sockets,
# and strip ALL setuid/setgid bits across the entire root filesystem.
RUN chown -R 0:0 /opt/harness && \
    chmod -R a+rX,go-w /opt/harness && \
    chmod 0555 /opt/harness/bin/harness-supervisor /opt/harness/bin/harness-inner-bwrap && \
    chmod 0444 /opt/harness/empty /opt/harness/serve/bootstrap.mjs /opt/harness/base/cordis.base.yml && \
    chown -R 1000:1000 /home/sandbox /var/lib/harness/storage /run/harness && \
    chmod 0700 /var/lib/harness/storage /run/harness /run/harness/slots && \
    find / -xdev -perm /6000 -type f -exec chmod a-s {} +

USER 1000:1000
WORKDIR /home/sandbox

EXPOSE 8443

# harness-supervisor runs directly as PID 1 with PR_SET_CHILD_SUBREAPER.
ENTRYPOINT ["/opt/harness/bin/harness-supervisor"]
