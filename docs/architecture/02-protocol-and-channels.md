# 02 — Transport & Multiplexed Channel Protocol

> Historical baseline design. See [07-stage1-v2-protocol-and-agent-convergence-spec.md](07-stage1-v2-protocol-and-agent-convergence-spec.md) for v2 framing details and [10-v2-clean-6table-and-extensible-policy-spec.md](10-v2-clean-6table-and-extensible-policy-spec.md) for v2 control-plane specs.

## Four-Layer Protocol Stack

1. **L4 Smart Transport Routing (DeviceNet Transport)**:
   - **Cloud sandbox nodes**: prefer standard `443 WSS` gateway proxying (`harness-control` -> `harness-supervisor` -> `0600` UDS) for clean firewall traversal; same-LAN deployments may use direct TCP.
   - **NAT-ed desktops / BYO servers**: prefer direct LAN TCP (`<5ms`, zero relay bandwidth) -> STUN/WebRTC P2P hole-punching -> TURN / libp2p `circuit-relay-v2` fallback.
2. **L5a Persistent Session & 8 MiB RingBuffer Replay**:
   - Inspired by VS Code `PersistentProtocol`: handshake issues a `reconnectionToken` (default 3h TTL), frames carry monotonic `Seq / Ack`, and `harness-gatekeeper` maintains an **8 MiB ring buffer** per connection.
   - After laptop sleep or Wi-Fi handoffs, the client sends `ReplayReq(lastReceivedSeq)` to recover missed frames seamlessly (falling back to `ResyncRequired` if outside the window).
3. **L5b Three-Channel Multiplexer (`Chan 1 > Chan 2 > Chan 3`)**:
   - **Channel 1 (`Control`)**: handshake auth, `Ping/Pong`, `ReplayReq/ReplayRes/ResyncRequired`, `activeTurns` runtime probes, hot credential/config injection, and emergency revocation.
   - **Channel 2 (`DSH-Native`)**: transparent forwarding through `Gatekeeper` for vanilla DSH `/api/*` (`WS /api/remote.mux`, including remote PTY terminals) and `/sidebar/*` (`WS /sidebar/ws/*`, including file tree, uploads/downloads, fs-watch, and Git).
   - **Channel 3 (`Serve-Ext`)**: reserved background extension slot for host-side directory picker (`directoryList`/`directoryMkdir`), future port-forwarding previews, and large bulk transfers without head-of-line blocking interactive traffic.
4. **L6 Remote Gatekeeper PEP ACL**:
   - **`owner`**: full access to workspaces, sessions, native `terminal/*`, and `/sidebar/*`; blocks `/sidebar/api/open.external` so remote hosts do not pop local browsers.
   - **`app_locked`**: restricted to bound session/workspace allowlists; returns `403` on `settings/*`, `credentials/*`, `plugins/*`, `terminal/*`, and filters outbound `$events`.
   - **`guest`**: hard-blocks `settings/*`, `credentials/*`, `plugins/*`, `terminal/*`, `git.push`, and path escapes outside authorized roots; enforces outbound `$events` filtering.
