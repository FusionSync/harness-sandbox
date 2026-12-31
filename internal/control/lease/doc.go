// Package lease provides single-writer leases with monotonically increasing
// fencing epochs (Redis in production) and short named locks for mesh
// registration (account/route/device/identity/terminal). It is the control-plane
// half of the dual-lock drift protocol (docs/architecture/08 §5.5). Layer L1.
// Allowed deps: internal/pkg/**.
package lease
