# ADR-0001: Execution-Only Repository Implementing `harness-control/pkg/southbound/v1`

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

`harness-sandbox` previously bundled the entire control plane, web console, client SDKs, TypeScript mesh plugins, and the container supervisor inside one monorepo. Splitting the matrix requires clear, one-way boundaries without duplicating control-plane binaries or databases.

## Decision

1. **`harness-sandbox` is strictly the execution side of the Harness matrix** (analogous to Kubernetes `kubelet`). Its main program is `harness-supervisor`.
2. **All control-plane concerns move to `harness-control`**: `harness-control` is the single master control program (with an optional compute module toggled by `HARNESS_MODULE_COMPUTE=true`) and owns the versioned southbound contract `pkg/southbound/v1` + `api/openapi/southbound-v1.yaml`.
3. **`harness-supervisor` imports `github.com/FusionSync/harness-control/pkg/southbound/v1`** (temporarily via a local `replace` in `go.mod` until a tagged release is published) and maps domain-agnostic logical mount kinds (`app-home`, `workspace`, `cache`, `shared`) to concrete in-slot paths via its DSH runtime profile (`app-home -> /home/sandbox/.dsh`).

## Consequences

- **Positive**: Zero database, zero second control binary, and zero second console in `harness-sandbox`.
- **Positive**: `harness-control` stays 100% free of DSH/sandbox execution logic while driving any executor that implements `pkg/southbound/v1`.
