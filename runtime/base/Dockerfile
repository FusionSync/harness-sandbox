# syntax=docker/dockerfile:1.7
# Multi-stage open-source generic execution runtime image for fusion-supervisor.
# Contains ONLY the generic execution binaries (fusion-supervisor + fusion-inner-bwrap),
# Node 22 runtime, bubblewrap, generic fd3 bootstrap helper, and the static-web example profile.
# Application-specific images (such as Jupyter, code-server, or custom web services) extend this image by
# adding their application binaries and a fusion.supervisor/v1 runtime profile under /opt/fusion/profiles.
#
# Build from repository root (after publishing fusion-control tag):
#   docker build -f runtime/base/Dockerfile -t fusion-supervisor/runtime:local .
# Build locally during split development (supplying sibling ../fusion-control context):
#   docker build -f runtime/base/Dockerfile \
#     --build-context fusion-control=../fusion-control \
#     -t fusion-supervisor/runtime:local .

# -----------------------------------------------------------------------------
# Stage 1: Static Go build (CGO_ENABLED=0) for execution binaries only
# -----------------------------------------------------------------------------
FROM golang:1.23-bookworm AS go-builder

WORKDIR /workspace/fusion-supervisor
COPY go.mod go.sum ./
COPY --from=fusion-control . /workspace/fusion-control
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY profiles ./profiles

ARG TARGETOS=linux
ARG TARGETARCH=amd64

RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/fusion-supervisor ./cmd/fusion-supervisor && \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      go build -trimpath -ldflags="-s -w" -o /out/fusion-inner-bwrap ./cmd/fusion-inner-bwrap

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
# Stage 3: Final non-root, readOnlyRootFilesystem-compatible generic supervisor runtime
# -----------------------------------------------------------------------------
FROM debian:bookworm-slim AS runtime

ARG INSTALL_PASST=false

ENV DEBIAN_FRONTEND=noninteractive \
    FUSION_ROOT=/opt/fusion \
    FUSION_PROFILES_DIR=/opt/fusion/profiles \
    PATH=/opt/fusion/bin:/opt/fusion/node/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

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

# Assemble /opt/fusion read-only asset layout.
# External runtime profiles can be baked into derived images or mounted read-only into /opt/fusion/profiles.
RUN mkdir -p \
      /opt/fusion/bin \
      /opt/fusion/serve \
      /opt/fusion/base \
      /opt/fusion/overlay \
      /opt/fusion/profiles \
      /opt/fusion/node \
      /var/lib/fusion/storage \
      /run/fusion/slots && \
    : > /opt/fusion/empty && \
    chmod 0444 /opt/fusion/empty

# Copy Node 22 into /opt/fusion/node (matches internal/supervisor/config defaults).
COPY --from=node-runtime /usr/local/bin/node /opt/fusion/node/bin/node
COPY --from=node-runtime /usr/local/bin/npm /opt/fusion/node/bin/npm
COPY --from=node-runtime /usr/local/bin/npx /opt/fusion/node/bin/npx
COPY --from=node-runtime /usr/local/lib/node_modules /opt/fusion/node/lib/node_modules

# Copy statically linked execution binaries, generic fd3 bootstrap, profile schema, and example profile.
COPY --from=go-builder /out/fusion-supervisor /opt/fusion/bin/fusion-supervisor
COPY --from=go-builder /out/fusion-inner-bwrap /opt/fusion/bin/fusion-inner-bwrap
COPY runtime/serve/bootstrap.mjs /opt/fusion/serve/bootstrap.mjs
COPY profiles/v1/profile.schema.json /opt/fusion/profiles/profile.schema.json
COPY examples/profiles/static-web /opt/fusion/profiles/static-web

# Enforce strict ownership and read-only permissions on /opt/fusion,
# writable 0700 directories for UID 1000 runtime storage and slot sockets,
# and strip ALL setuid/setgid bits across the entire root filesystem.
RUN chown -R 0:0 /opt/fusion && \
    chmod -R a+rX,go-w /opt/fusion && \
    chmod 0555 /opt/fusion/bin/fusion-supervisor /opt/fusion/bin/fusion-inner-bwrap && \
    chmod 0444 /opt/fusion/empty /opt/fusion/serve/bootstrap.mjs && \
    chown -R 1000:1000 /home/sandbox /var/lib/fusion/storage /run/fusion && \
    chmod 0700 /var/lib/fusion/storage /run/fusion /run/fusion/slots && \
    find / -xdev -perm /6000 -type f -exec chmod a-s {} +

USER 1000:1000
WORKDIR /home/sandbox

EXPOSE 8443

# fusion-supervisor runs directly as PID 1 with PR_SET_CHILD_SUBREAPER.
ENTRYPOINT ["/opt/fusion/bin/fusion-supervisor"]
