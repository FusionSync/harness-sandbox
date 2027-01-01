# ADR-0003: Consume `@harness-mesh/*` as Deterministic Overlay Bundles (Zero Source Copy)

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

The `@harness-mesh/*` TypeScript plugin suite was extracted into its own repository (`/opt/workspace/harness-mesh`) so desktop and server DSH users can install it without any sandbox or supervisor dependency.

## Decision

1. Delete all `packages/harness-mesh` source code from `harness-sandbox`.
2. Slot runtime images consume `@harness-mesh/*` (including the optional `@harness-mesh/headless-control` package) exclusively as built/packed deterministic overlay bundles produced from `harness-mesh` via `scripts/pack-mesh-overlay.mjs` (`node ../harness-mesh/scripts/pack-mesh-bundle.mjs --include-headless`), mounted read-only at `/opt/harness/overlay`.

## Consequences

- **Positive**: Single source of truth for `@harness-mesh/*`, zero drift, and verified SHA-256 reproducibility.
