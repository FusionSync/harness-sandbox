package migrations

import "embed"

// PostgresFS embeds versioned PostgreSQL 16 goose migrations (the canonical schema source of truth).
//
//go:embed postgres/*.sql
var PostgresFS embed.FS

// SQLiteFS embeds SQLite-compatible goose migrations for zero-dependency unit tests
// and standalone single-binary dev runs.
//
//go:embed sqlite/*.sql
var SQLiteFS embed.FS
