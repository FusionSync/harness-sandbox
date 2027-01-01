# Architecture Decision Records

Key architectural decisions for `harness-sandbox` (execution side of the Harness matrix):

| ADR | Title | Status |
|---|---|---|
| [ADR-0001](0001-execution-only-implements-southbound-v1.md) | Execution-Only Repository Implementing `harness-control/pkg/southbound/v1` | Accepted |
| [ADR-0002](0002-fixed-container-bwrap-fd3-and-lock-fencing.md) | Multi-Slot `bubblewrap` Isolation, `fd3` Secrets, and `.harness-lock.json` Fencing | Accepted |
| [ADR-0003](0003-consume-harness-mesh-as-overlay-bundle.md) | Consume `@harness-mesh/*` as Deterministic Overlay Bundles (Zero Source Copy) | Accepted |
| [ADR-0004](0004-single-port-nginx-and-tailscale-derper-compose.md) | Single-Port Nginx + Official Tailscale `derper` Full-Stack Compose Topology | Accepted |
