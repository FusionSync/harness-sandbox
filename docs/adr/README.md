# Architecture Decision Records

Key architectural decisions for `fusion-supervisor` (generic execution side of the Fusion matrix):

| ADR | Title | Status |
|---|---|---|
| [ADR-0001](0001-execution-only-implements-southbound-v1.md) | Execution-Only Repository Implementing `fusion-control/pkg/southbound/v1` | Accepted |
| [ADR-0002](0002-fixed-container-bwrap-fd3-and-lock-fencing.md) | Multi-Slot `bubblewrap` Isolation, `fd3` Secrets, and `.fusion-lock.json` Fencing | Accepted |
| [ADR-0003](0003-consume-dsh-mesh-as-overlay-bundle.md) | Consume `@fusionsync/dsh-*` as Deterministic Overlay Bundles (Zero Source Copy) | Superseded by [ADR-0005](0005-generic-executor-with-runtime-profiles.md) |
| [ADR-0004](0004-single-port-nginx-and-tailscale-derper-compose.md) | Single-Port Nginx + Official Tailscale `derper` Full-Stack Compose Topology | Accepted |
| [ADR-0005](0005-generic-executor-with-runtime-profiles.md) | Generic Executor Driven by Versioned Runtime Profiles | Accepted |
