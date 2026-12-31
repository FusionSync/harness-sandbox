// Package controlv1 defines the harness-control northbound HTTP API contract
// used by upstream platforms and operators (docs/architecture/08 §5):
// sandbox intents, node (MeshNode) views, sticky tunnel routes and signed
// webhook events. Authentication is delegated to the configured AuthProvider
// (builtin | oidc | jwt-jwks | introspect).
package controlv1
