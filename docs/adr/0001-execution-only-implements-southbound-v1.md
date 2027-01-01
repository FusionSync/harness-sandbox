# ADR-0001: Execution-Only Repository Implementing `fusion-control/pkg/southbound/v1`

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

`fusion-supervisor` previously bundled the entire control plane, web console, client SDKs, TypeScript mesh plugins, and the container supervisor inside one monorepo. Splitting the matrix requires clear, one-way boundaries without duplicating control-plane binaries or databases.

## Decision

1. **`fusion-supervisor` is strictly the execution side of the Fusion matrix** (analogous to Kubernetes `kubelet`). Its main program is `fusion-supervisor`.
2. **All control-plane concerns move to `fusion-control`**: `fusion-control` is the single master control program (with an optional compute module toggled by `FUSION_MODULE_COMPUTE=true`) and owns the versioned southbound contract `pkg/southbound/v1` + `api/openapi/southbound-v1.yaml`.
3. **`fusion-supervisor` imports `github.com/FusionSync/fusion-control/pkg/southbound/v1`** (temporarily via a local `replace` in `go.mod` until a tagged release is published) and maps domain-agnostic logical mount kinds (`app-home`, `workspace`, `cache`, `shared`) to concrete in-slot paths via its DSH runtime profile (`app-home -> /home/sandbox/.dsh`).

## Consequences

- **Positive**: Zero database, zero second control binary, and zero second console in `fusion-supervisor`.
- **Positive**: `fusion-control` stays 100% free of DSH/sandbox execution logic while driving any executor that implements `pkg/southbound/v1`.
