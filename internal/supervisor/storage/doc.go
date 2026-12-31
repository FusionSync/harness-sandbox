// Package storage resolves sandbox mounts under the configured storage root
// and manages the on-disk fencing lock file `.harness-lock.json`
// (docs/architecture/08 §5.5, dual-lock drift). Layer L2 (lowest within L2).
//
// Rules: model 1A — everything is owned by uid/gid 1000, mode 0700, zero chown;
// no SQLite on shared storage; Resolve MUST reject any source escaping the root.
//
// Allowed deps: pkg/sdk/supervisorv1, internal/pkg/**.
// Forbidden: every other supervisor package (sandbox and slot depend on storage, not vice versa).
package storage
