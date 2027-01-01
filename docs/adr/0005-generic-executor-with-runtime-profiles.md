# ADR-0005: Generic Executor Driven by Versioned Runtime Profiles

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

`fusion-supervisor` initially hardcoded application-specific behavior for DSH inside its Go core: default entrypoint `/opt/fusion/dsh/lib/bin.js` with appended `web` argument, `DSH_HOME` environment variable, `$DSH_HOME/.credentials.yaml` masking inside `fusion-inner-bwrap`, `dsh-auth-*` cookie log redaction, Cordis patch discovery (`cordis.base.yml`, `cordis.overlay.yml`, `cordis.mode.<mode>.yml`), and a hardcoded `DSHMountProfile()` mapping `app-home -> /home/sandbox/.dsh`.

Because `fusion-supervisor` is the general-purpose execution side of the Fusion matrix (analogous to Kubernetes `kubelet`), coupling its core to a single application prevented running arbitrary isolated workloads (web services, Jupyter, code-server, CLI workers, or other agents) on the same executor fleet.

## Decision

1. **Zero application-specific logic in `fusion-supervisor` core**: Remove all DSH, Cordis, and application-specific paths, arguments, environment variables, inner-bwrap masks, and log redaction rules from `cmd/`, `internal/`, `profiles/`, `runtime/`, and `test/`. Enforce this permanently in `TestRepositorySanitizationClean`.
2. **Versioned Runtime Profile Schema (`profiles/v1`, `apiVersion: fusion.supervisor/v1`, `kind: RuntimeProfile`)**:
   - Define Go types, an embedded JSON Schema (`profiles/v1/profile.schema.json`), a strict YAML/JSON loader, and a validator.
   - A profile declaratively specifies: entry `command`/`args`/`optionalArgs`, `workingDir`, non-secret `env` and `envSecrets` (tmpfs file paths only), mapping of generic mount kinds (`app-home`, `workspace`, `cache`, `shared`) to concrete in-slot paths, `ingress` (`unix` socket or loopback `tcp` port, with `none` or `bearer` auth), optional `control` endpoints, `healthCheck` (`http`, `socket`, or `exec`) with readiness timeout, `secrets` delivery (`fd3` JSON fields and/or `0600` tmpfs files under `/run/fusion/slot/`), `maskedPaths` (relative to mount kinds, passed to `fusion-inner-bwrap` via `FUSION_INNER_BWRAP_MASKS`), `logRedaction` RE2 rules, `resources` defaults, and optional `idleSuspendSeconds`.
   - `fusion-supervisor` loads profiles from `FUSION_PROFILES_DIR` (OS path-list of external directories or files) and resolves each slot's profile from `southboundv1.EnsureRequest.Profile` (falling back to `FUSION_DEFAULT_PROFILE` or a sole loaded profile).
3. **Domain-agnostic profile name in `fusion-control`**:
   - Add an opaque `profile` string to `southboundv1.EnsureRequest`, `southboundv1.SlotStatus`, `InstanceSpec`, `/v1/instances`, `/console`, and SDKs. `fusion-control` never inspects or interprets what a profile runs.
4. **Clear ownership of profiles and derived images**:
   - `fusion-supervisor` ships the generic base image (`runtime/base/Dockerfile`) and a non-DSH example profile (`examples/profiles/static-web`).
   - Application repositories own their own runtime profiles and derived slot images (for example, `dsh-harness-mesh` owns `profiles/dsh.yaml`, `runtime/cordis.base.yml`, and `runtime/Dockerfile`).

## Consequences

- **Positive**: One `fusion-supervisor` binary and base container image can simultaneously execute slots of completely different workloads (`static-web`, DSH, Jupyter, code-server, arbitrary CLIs) selected per instance by profile name.
- **Positive**: Strict one-way dependency boundaries are strengthened—`fusion-supervisor` no longer depends on `dsh-harness-mesh` at all; derived application images build on top of `fusion-supervisor/runtime`.
- **Trade-off**: Operators must provide at least one profile directory via `FUSION_PROFILES_DIR` (default `/opt/fusion/profiles`, which ships `static-web` in the base image).
