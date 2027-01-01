package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/base64"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store wraps the SQLite database connection pool.
type Store struct {
	db *sql.DB
}

// Open initializes a SQLite database at dbPath, configures SQLite pragmas,
// and applies any pending embedded SQL migrations idempotently.
func Open(dbPath string) (*Store, error) {
	return OpenWithConnector(dbPath, nil)
}

// OpenWithConnector opens a store with the same setup as Open. If wrap is
// provided, it decorates the configured SQLite connector before any connection
// is opened.
func OpenWithConnector(dbPath string, wrap func(driver.Connector) driver.Connector) (*Store, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db path must not be empty")
	}

	if !isMemoryDB(dbPath) {
		dir := filepath.Dir(sqliteFilePath(dbPath))
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create database directory %q: %w", dir, err)
			}
		}
	}

	connector, err := sqlite.NewConnector(buildSQLiteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dbPath, err)
	}
	if wrap != nil {
		connector = wrap(connector)
	}
	db := sql.OpenDB(connector)

	// SQLite allows a single writer at a time; restricting MaxOpenConns(1)
	// serializes writes safely. Connection-scoped pragmas are configured via DSN
	// _pragma parameters so they persist even when database/sql opens a fresh
	// connection after a cancelled query.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if !isMemoryDB(dbPath) {
		if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("execute %q: %w", "PRAGMA journal_mode=WAL;", err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("run migrations: %w", err)
	}

	return s, nil
}

// DB returns the underlying *sql.DB handle.
func (s *Store) DB() *sql.DB {
	return s.db
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Ping verifies the database connection is alive.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) migrate() error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
	`); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	var pending []string
	for _, name := range files {
		var exists int
		err := conn.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if exists == 0 {
			pending = append(pending, name)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	// Disable foreign key enforcement outside transactions so SQLite table rebuilds
	// (e.g., ALTER TABLE ... RENAME TO ...) work cleanly, then re-enable and validate
	// PRAGMA foreign_key_check immediately after.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF;`); err != nil {
		return fmt.Errorf("disable foreign_keys for migration: %w", err)
	}
	fkRestored := false
	defer func() {
		if !fkRestored {
			_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys=ON;`)
		}
	}()

	for _, name := range pending {
		content, err := fs.ReadFile(migrationsFS, "migrations/"+name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}

		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, name); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=ON;`); err != nil {
		return fmt.Errorf("re-enable foreign_keys after migration: %w", err)
	}
	fkRestored = true

	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check;`)
	if err != nil {
		return fmt.Errorf("run foreign_key_check after migration: %w", err)
	}
	defer rows.Close()

	if rows.Next() {
		var tbl, parent string
		var rowid, fkid any
		_ = rows.Scan(&tbl, &rowid, &parent, &fkid)
		return fmt.Errorf("foreign_key_check failed after migration: table=%s rowid=%v parent=%s fkid=%v", tbl, rowid, parent, fkid)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate foreign_key_check: %w", err)
	}

	return nil
}

// NewID generates a cryptographically random URL-safe short ID with an optional prefix
// (e.g. "grp_...", "exp_...", "mem_...", "usr_...", "stl_...", "itm_...", "alc_...", "rcp_...", "shl_...").
func NewID(prefix string) string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	encoded := base64.RawURLEncoding.EncodeToString(buf[:])
	if prefix == "" {
		return encoded
	}
	return prefix + "_" + encoded
}

func isMemoryDB(dbPath string) bool {
	if dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return true
	}
	if _, q, ok := strings.Cut(dbPath, "?"); ok {
		if vals, err := url.ParseQuery(q); err == nil && vals.Get("mode") == "memory" {
			return true
		}
	}
	return false
}

func sqliteFilePath(dbPath string) string {
	pathOnly, _, _ := strings.Cut(dbPath, "?")
	return strings.TrimPrefix(pathOnly, "file:")
}

// buildSQLiteDSN appends connection-scoped SQLite pragmas to the modernc.org/sqlite
// DSN while preserving any existing query parameters on dbPath.
func buildSQLiteDSN(dbPath string) string {
	dsnBase := dbPath
	if dsnBase == ":memory:" {
		dsnBase = "file::memory:"
	}

	base, rawQuery, hasQuery := strings.Cut(dsnBase, "?")
	existingPragmas := make(map[string]struct{})
	if hasQuery {
		if vals, err := url.ParseQuery(rawQuery); err == nil {
			for _, p := range vals["_pragma"] {
				name := strings.ToLower(strings.TrimSpace(p))
				if idx := strings.IndexAny(name, "(="); idx >= 0 {
					name = strings.TrimSpace(name[:idx])
				}
				if name != "" {
					existingPragmas[name] = struct{}{}
				}
			}
		}
	}

	required := []struct {
		name  string
		param string
	}{
		{name: "foreign_keys", param: "_pragma=foreign_keys(1)"},
		{name: "busy_timeout", param: "_pragma=busy_timeout(5000)"},
		{name: "synchronous", param: "_pragma=synchronous(1)"},
	}

	var extra []string
	for _, req := range required {
		if _, ok := existingPragmas[req.name]; !ok {
			extra = append(extra, req.param)
		}
	}
	if len(extra) == 0 {
		return dsnBase
	}

	if !hasQuery || rawQuery == "" {
		return base + "?" + strings.Join(extra, "&")
	}
	return base + "?" + rawQuery + "&" + strings.Join(extra, "&")
}
