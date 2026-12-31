// Package signal is the signaling center: it validates sender scope and
// signature, consults the installed Interceptor (wake) for suspended targets,
// and publishes envelopes to the target node channel through a Hub backend
// (embedded WebSocket hub by default, Centrifugo adapter for compatibility).
// Layer L3.
//
// Allowed deps: mesh, auth, internal/pkg/**. Forbidden: wake (dependency
// inversion: wake implements Interceptor), scheduler, api, compat.
package signal
