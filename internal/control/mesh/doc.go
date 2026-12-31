// Package mesh is the MeshNode registry: challenge + signature proof of key
// possession, registration (desktop | byo_server | cloud_sandbox | agent_sandbox),
// endpoints, readiness, boot-generation (409) handling, presence with TTL
// leases, device listing and terminal metadata (docs/architecture/08 §5.3).
// Layer L2.
//
// Input: auth.Principal + meshv1-equivalent domain inputs. Output: Node values.
// Allowed deps: auth, lease, internal/pkg/**. Forbidden: signal, wake, scheduler, api, compat, persist.
package mesh
