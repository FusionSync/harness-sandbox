// Package proxy is the northbound data-plane reverse proxy: HTTP streaming
// and WebSocket upgrade to the slot Gatekeeper UDS (docs/architecture/08 §4.3).
// Layer L4.
//
// Rules: strip all inbound X-Harness-*, Authorization and Cookie headers; inject
// the slot gatekeeperToken and the control-plane-signed role headers; register
// every connection in the slot's live set so Revoke can close them all (WS 1008);
// count inflightHTTP / liveWS / bytes / lastByteAt for the idle judge and metrics.
//
// Allowed deps: slot (Manager), metrics, internal/pkg/**, pkg/sdk/southboundv1.
// Forbidden: sandbox, procs, resources, storage, api.
package proxy
