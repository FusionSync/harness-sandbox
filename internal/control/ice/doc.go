// Package ice issues TURN REST credentials compatible with coturn
// `use-auth-secret` (username = "<unixExpiry>:<nodeId>",
// credential = base64(HMAC-SHA1(secret, username))) and hands out libp2p
// circuit-relay-v2 service addresses. Layer L2.
// Allowed deps: internal/pkg/**. Forbidden: signal, scheduler, api.
package ice
