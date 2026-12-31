# syntax=docker/dockerfile:1.7
# Multi-stage open-source base runtime image for harness-sandbox.
# Spec: runtime/base/README.md and docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md §3.3.
#
# Build from repository root:
#   docker build -f runtime/base/Dockerfile -t harness-sandbox/runtime:local .
# Optional per-slot pasta netns support:
#   docker build -f runtime/base/Dockerfile --build-arg INSTALL_PASST=true -t harness-sandbox/runtime:local .

# -----------------------------------------------------------------------------
# Stage 1: Static Go build (pure Go 1.23 stdlib, CGO_ENABLED=0)
# -----------------------------------------------------------------------------
FROM golang:1.23-bookworm AS go-builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY migrations ./migrations
COPY cmd ./cmd
COPY pkg ./pkg
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH=amd64

RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/harness-supervisor ./cmd/harness-supervisor && \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/harness-control ./cmd/harness-control && \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/harness-inner-bwrap ./cmd/harness-inner-bwrap

# -----------------------------------------------------------------------------
# Stage 2: Fixed Node 22.x runtime tree (stripped of dev/package-manager bloat)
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

# Create fixed non-root UID/GID 1000:1000 (Model 1A: zero-chown NFS drift).
RUN groupadd --gid 1000 sandbox && \
    useradd --uid 1000 --gid 1000 --create-home --home-dir /home/sandbox --shell /bin/bash sandbox

# Assemble /opt/harness read-only asset layout.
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

# Copy statically linked Go binaries and neutral runtime assets.
COPY --from=go-builder /out/harness-supervisor /opt/harness/bin/harness-supervisor
COPY --from=go-builder /out/harness-inner-bwrap /opt/harness/bin/harness-inner-bwrap
COPY --from=go-builder /out/harness-control /opt/harness/bin/harness-control
COPY runtime/serve/bootstrap.mjs /opt/harness/serve/bootstrap.mjs
COPY runtime/base/cordis.base.yml /opt/harness/base/cordis.base.yml

# Enforce strict ownership and read-only permissions on /opt/harness,
# writable 0700 directories for UID 1000 runtime storage and slot sockets,
# and strip ALL setuid/setgid bits across the entire root filesystem.
RUN chown -R 0:0 /opt/harness && \
    chmod -R a+rX,go-w /opt/harness && \
    chmod 0555 /opt/harness/bin/harness-supervisor /opt/harness/bin/harness-inner-bwrap /opt/harness/bin/harness-control && \
    chmod 0444 /opt/harness/empty /opt/harness/serve/bootstrap.mjs /opt/harness/base/cordis.base.yml && \
    chown -R 1000:1000 /home/sandbox /var/lib/harness/storage /run/harness && \
    chmod 0700 /var/lib/harness/storage /run/harness /run/harness/slots && \
    find / -xdev -perm /6000 -type f -exec chmod a-s {} +

USER 1000:1000
WORKDIR /home/sandbox

EXPOSE 8443

# harness-supervisor runs directly as PID 1 with PR_SET_CHILD_SUBREAPER (no tini required).
ENTRYPOINT ["/opt/harness/bin/harness-supervisor"]
