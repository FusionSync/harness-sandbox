# 07 — Stage 1 Implementation Spec: `v2` 3-Channel Framing, Embedded Gatekeeper & Headless Control

## 1. `v2` Multiplexed Framing, Priority Flow Control & Replay Buffer

### 1.1 Dual Ingress Paths (Converging at `Gatekeeper`)
- **Path A (Cross-device / Client -> Cloud Host)**: DeviceNet tunnel carrying `v2` binary multiplexed frames over interactive high-priority channels.
- **Path B (Data-plane HTTP/WS Proxy)**: Direct HTTP + WebSocket forwarding through `harness-control` -> `harness-supervisor` -> `0600` UDS `gatekeeper.sock`.

### 1.2 16-Byte Fixed Binary Frame Header

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|   Chan (1B)   |   Type (1B)   |         StreamId (2B)         |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Seq (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Ack (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                           Len (4B)                            |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                     Payload (0 .. 65536 B)                    |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

- **Channels (`Chan`)**:
  - `1 = Control` (highest priority): handshake auth, `Ping/Pong`, `ReplayReq/ReplayRes/ResyncRequired`, `activeTurns` probes, and control signals.
  - `2 = DSH-Native` (interactive high priority): native DSH HTTP (`/api/*`, `/sidebar/*`) and WebSocket streams (`/api/remote.mux`, `/sidebar/ws/*`).
  - `3 = Serve-Ext` (background extension): reserved for host directory picker, future port forwarding, and bulk transfers.
- **Frame Types (`Type`)**: `0x01=Open`, `0x02=Data`, `0x03=Close`, `0x04=WindowUpdate`, `0x05=Ack`, `0x06=ReplayReq`, `0x07=ReplayRes`, `0x08=Ping`, `0x09=Pong`.
- **Flow Control & Replay**: max `64 KiB` payload per frame, strict `Chan 1 > Chan 2 > Chan 3` scheduling, `512 KiB` per-stream credit window, and `8 MiB` disconnect ring buffer with 3-hour `reconnectionToken`.

## 2. Embedded `Gatekeeper` Four-Stage Pipeline

1. **Identity Resolution**: resolves callers from `direct-uds`, `direct-http`, or `devicenet-v2` into `CallerContext { role: 'owner' | 'app_locked' | 'guest' | 'supervisor', userId, allowedRoots, allowedWorkspaces, allowedSessionIds }`.
2. **Inbound ACL**:
   - `owner`: full workspace/session/terminal/sidebar access; blocks `/sidebar/api/open.external`.
   - `app_locked`: scoped to bound session/workspace allowlists; `403` on `settings/*`, `credentials/*`, `plugins/*`, `terminal/*`.
   - `guest`: `403` on `settings/*`, `credentials/*`, `plugins/*`, `terminal/*`, `git.push`, and canonical path escapes outside `allowedRoots`.
   - `supervisor`: strictly restricted to local `direct-uds` transport and `/internal/control/*`.
3. **Outbound Event Filtering**: strips unauthorized session events from `/api/remote.mux` `$events` broadcasts for non-owner roles.
4. **Local Loopback Forwarder**: injects local DSH auth cookies when forwarding to `127.0.0.1:<dshPort>` and strips `Set-Cookie` from all responses leaving the slot.

## 3. `harness-headless-control` Endpoints

- `POST /internal/control/auth`: hot-injects credentials into `harness-account` in memory.
- `POST /internal/control/sessions/:sessionId/bootstrap`: persists session bootstrap config and parent-child lineage in JSON storage (never SQLite) and emits `harness/session-bootstrapped`.
- `GET /internal/control/runtime-state` & `POST /internal/control/drain`: reports `{ activeTurns, activeTerminals, draining, liveStreams }` for zero-false-kill idle suspension by `harness-supervisor`.
