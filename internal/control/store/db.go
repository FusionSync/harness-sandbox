package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/harness-sandbox/harness-sandbox/migrations"
)

// Driver names supported by Open.
const (
	DriverPostgres = "postgres"
	DriverSQLite   = "sqlite"
)

// DBConfig controls database connection and goose migrations.
type DBConfig struct {
	Driver          string // "postgres" or "sqlite"
	DSN             string // PostgreSQL DSN or SQLite file path / ":memory:"
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	QuietLog        bool
}

// DB wraps a GORM handle along with dialect metadata and the underlying *sql.DB.
type DB struct {
	GORM   *gorm.DB
	SQL    *sql.DB
	Driver string
}

var gooseMu sync.Mutex

// Open connects to PostgreSQL 16 or pure-Go SQLite and applies versioned goose SQL migrations.
// Production schema changes MUST go through embedded migrations/*.sql (GORM AutoMigrate is never used).
func Open(ctx context.Context, cfg DBConfig) (*DB, error) {
	drv := strings.ToLower(strings.TrimSpace(cfg.Driver))
	if drv == "" {
		if strings.HasPrefix(cfg.DSN, "postgres://") || strings.HasPrefix(cfg.DSN, "postgresql://") || strings.Contains(cfg.DSN, "host=") {
			drv = DriverPostgres
		} else {
			drv = DriverSQLite
		}
	}

	gormCfg := &gorm.Config{
		NowFunc: func() time.Time { return time.Now().UTC() },
	}
	if cfg.QuietLog {
		gormCfg.Logger = logger.Default.LogMode(logger.Silent)
	} else {
		gormCfg.Logger = logger.Default.LogMode(logger.Warn)
	}

	var dialector gorm.Dialector
	switch drv {
	case DriverPostgres:
		if strings.TrimSpace(cfg.DSN) == "" {
			return nil, fmt.Errorf("store: postgres DSN is required")
		}
		dialector = postgres.Open(cfg.DSN)
	case DriverSQLite:
		dsn := strings.TrimSpace(cfg.DSN)
		if dsn == "" {
			dsn = ":memory:"
		}
		dialector = sqlite.Open(dsn)
	default:
		return nil, fmt.Errorf("store: unsupported database driver %q", drv)
	}

	gdb, err := gorm.Open(dialector, gormCfg)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", drv, err)
	}
	sqldb, err := gdb.DB()
	if err != nil {
		return nil, fmt.Errorf("store: unwrap sql.DB: %w", err)
	}

	if drv == DriverSQLite {
		// SQLite single-writer pool prevents SQLITE_BUSY under concurrent goroutines in tests.
		sqldb.SetMaxOpenConns(1)
		sqldb.SetMaxIdleConns(1)
	} else {
		if cfg.MaxOpenConns > 0 {
			sqldb.SetMaxOpenConns(cfg.MaxOpenConns)
		} else {
			sqldb.SetMaxOpenConns(25)
		}
		if cfg.MaxIdleConns > 0 {
			sqldb.SetMaxIdleConns(cfg.MaxIdleConns)
		} else {
			sqldb.SetMaxIdleConns(10)
		}
		if cfg.ConnMaxLifetime > 0 {
			sqldb.SetConnMaxLifetime(cfg.ConnMaxLifetime)
		} else {
			sqldb.SetConnMaxLifetime(30 * time.Minute)
		}
	}

	if err := sqldb.PingContext(ctx); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("store: ping %s: %w", drv, err)
	}

	db := &DB{GORM: gdb, SQL: sqldb, Driver: drv}
	if err := db.Migrate(ctx); err != nil {
		_ = sqldb.Close()
		return nil, err
	}
	return db, nil
}

// Migrate runs embedded versioned goose/v3 migrations for the active dialect.
func (d *DB) Migrate(ctx context.Context) error {
	var (
		subFS   fs.FS
		dialect goose.Dialect
		err     error
	)
	switch d.Driver {
	case DriverPostgres:
		subFS, err = fs.Sub(migrations.PostgresFS, "postgres")
		dialect = goose.DialectPostgres
	case DriverSQLite:
		subFS, err = fs.Sub(migrations.SQLiteFS, "sqlite")
		dialect = goose.DialectSQLite3
	default:
		return fmt.Errorf("store: migrate unsupported driver %q", d.Driver)
	}
	if err != nil {
		return fmt.Errorf("store: load migrations fs: %w", err)
	}

	gooseMu.Lock()
	defer gooseMu.Unlock()

	prov, err := goose.NewProvider(dialect, d.SQL, subFS)
	if err != nil {
		return fmt.Errorf("store: init goose provider (%s): %w", d.Driver, err)
	}
	if _, err := prov.Up(ctx); err != nil {
		return fmt.Errorf("store: apply goose migrations (%s): %w", d.Driver, err)
	}
	return nil
}

// Ping verifies database connectivity.
func (d *DB) Ping(ctx context.Context) error {
	if d == nil || d.SQL == nil {
		return fmt.Errorf("store: nil database")
	}
	return d.SQL.PingContext(ctx)
}

// Close closes the underlying database pool.
func (d *DB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	return d.SQL.Close()
}
