// Package auth defines the pluggable AuthProvider contract (docs/architecture/08 §5.7).
// Layer L1 (leaf).
//
// Providers: builtin (API keys for services + Ed25519 JWT for edge nodes),
// oidc (any IdP), jwt-jwks (verify upstream-issued JWTs), introspect (call an
// upstream user-info endpoint, cache by token hash for 60s).
// Allowed deps: internal/pkg/**. No upstream platform names in code.
package auth
