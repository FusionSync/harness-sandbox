# ADR-0003: Consume `@fusionsync/dsh-*` as Deterministic Overlay Bundles (Zero Source Copy)

- **Status**: Accepted
- **Date**: 2027-01-01

## Context

The `@fusionsync/dsh-*` TypeScript plugin suite was extracted into its own repository (`/opt/workspace/dsh-harness-mesh`) so desktop and server DSH users can install it without any sandbox or supervisor dependency.

## Decision

1. Delete all `packages/dsh-mesh` source code from `fusion-supervisor`.
2. Slot runtime images consume `@fusionsync/dsh-*` (including the optional `@fusionsync/dsh-headless-control` package) exclusively as built/packed deterministic overlay bundles produced from `dsh-harness-mesh` via `scripts/pack-mesh-overlay.mjs` (`node ../dsh-harness-mesh/scripts/pack-mesh-bundle.mjs --include-headless`), mounted read-only at `/opt/fusion/overlay`.

## Consequences

- **Positive**: Single source of truth for `@fusionsync/dsh-*`, zero drift, and verified SHA-256 reproducibility.
