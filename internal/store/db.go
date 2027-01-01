package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Reader pool sizing. DefaultReadMaxOpenConns is used when Options.ReadMaxOpenConns is
// zero; MaxReadMaxOpenConns bounds it so a misconfiguration cannot open an unbounded number
// of SQLite connections (each holds its own page cache and file descriptors).
const (
	DefaultReadMaxOpenConns = 4
	MaxReadMaxOpenConns     = 32

	readConnMaxIdleTime = 5 * time.Minute
)

// Options configures how Open lays out the SQLite connection pools.
type Options struct {
	// ReadMaxOpenConns bounds the read-only WAL pool. Zero means DefaultReadMaxOpenConns.
	// It must be between 0 and MaxReadMaxOpenConns.
	ReadMaxOpenConns int
	// SinglePool routes reads through the single writer connection instead of a separate
	// read-only pool. This is the rollback switch to the pre-reader-pool behaviour.
	SinglePool bool
}

// Store wraps the SQLite connection pools.
//
// db is the only connection that writes: migrations, every mutation and every transaction
// that checks state before changing it run on it, serialised by MaxOpenConns(1). readDB is
// a bounded pool of query_only connections that serves reads concurrently with the writer
// under WAL. For in-memory databases or Options.SinglePool, readDB is the same *sql.DB as db.
type Store struct {
	db     *sql.DB
	readDB *sql.DB

	closeMu  sync.Mutex
	closed   bool
	closeErr error
}

// ErrStoreClosed is returned by Ping on a nil, unopened or closed Store.
var ErrStoreClosed = errors.New("sqlite store is closed")

// Open initializes a SQLite database at dbPath with the default reader pool, configures
// SQLite pragmas, and applies any pending embedded SQL migrations idempotently.
func Open(dbPath string) (*Store, error) {
	return OpenWithOptions(dbPath, Options{})
}

// OpenWithOptions is Open with explicit pool options.
func OpenWithOptions(dbPath string, opts Options) (*Store, error) {
	return openStore(dbPath, opts, nil)
}

// OpenWithConnector opens a store with the same setup as Open. If wrap is provided, it
// decorates every configured SQLite connector (the writer's and the reader pool's) before any
// connection is opened.
func OpenWithConnector(dbPath string, wrap func(driver.Connector) driver.Connector) (*Store, error) {
	return openStore(dbPath, Options{}, wrap)
}

// openSQLitePool opens a *sql.DB on dsn through a modernc.org/sqlite connector, decorated by
// wrap when it is non-nil.
func openSQLitePool(dsn string, wrap func(driver.Connector) driver.Connector) (*sql.DB, error) {
	connector, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	if wrap != nil {
		connector = wrap(connector)
	}
	return sql.OpenDB(connector), nil
}

func openStore(dbPath string, opts Options, wrap func(driver.Connector) driver.Connector) (*Store, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("db path must not be empty")
	}
	if opts.ReadMaxOpenConns < 0 || opts.ReadMaxOpenConns > MaxReadMaxOpenConns {
		return nil, fmt.Errorf("read pool size %d out of range 0..%d", opts.ReadMaxOpenConns, MaxReadMaxOpenConns)
	}
	readConns := opts.ReadMaxOpenConns
	if readConns == 0 {
		readConns = DefaultReadMaxOpenConns
	}

	memory := isMemoryDB(dbPath)
	if !memory {
		dir := filepath.Dir(sqliteFilePath(dbPath))
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create database directory %q: %w", dir, err)
			}
		}
	}

	db, err := openSQLitePool(buildSQLiteDSN(dbPath), wrap)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dbPath, err)
	}

	// SQLite allows a single writer at a time; restricting MaxOpenConns(1)
	// serializes writes safely. Connection-scoped pragmas are configured via DSN
	// _pragma parameters so they persist even when database/sql opens a fresh
	// connection after a cancelled query.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if !memory {
		if err := enableWAL(db); err != nil {
			_ = db.Close()
			return nil, err
		}
	}

	s := &Store{db: db, readDB: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("run migrations: %w", err)
	}

	// A plain :memory: database is private to its connection and cannot use WAL, so a
	// second pool would see an empty database. Those stores keep reads on the writer.
	if memory || opts.SinglePool {
		return s, nil
	}

	readDB, err := openReadPool(dbPath, readConns, wrap)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s.readDB = readDB
	return s, nil
}

// enableWAL switches the database file to WAL and checks that SQLite accepted it.
// journal_mode is persistent, so reader connections opened later inherit it.
func enableWAL(db *sql.DB) error {
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL;").Scan(&mode); err != nil {
		return fmt.Errorf("execute %q: %w", "PRAGMA journal_mode=WAL;", err)
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("enable WAL: sqlite kept journal_mode=%q", mode)
	}
	return nil
}

// openReadPool opens the bounded query_only pool and checks one connection before use.
func openReadPool(dbPath string, maxConns int, wrap func(driver.Connector) driver.Connector) (*sql.DB, error) {
	readDB, err := openSQLitePool(buildSQLiteReadDSN(dbPath), wrap)
	if err != nil {
		return nil, fmt.Errorf("open sqlite read pool %q: %w", dbPath, err)
	}
	readDB.SetMaxOpenConns(maxConns)
	readDB.SetMaxIdleConns(maxConns)
	readDB.SetConnMaxIdleTime(readConnMaxIdleTime)

	if err := verifyReadConn(readDB); err != nil {
		_ = readDB.Close()
		return nil, fmt.Errorf("verify sqlite read pool: %w", err)
	}
	return readDB, nil
}

// verifyReadConn checks that a reader connection rejects writes and reads the WAL.
func verifyReadConn(readDB *sql.DB) error {
	conn, err := readDB.Conn(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	var queryOnly int
	var journalMode string
	if err := conn.QueryRowContext(context.Background(), "PRAGMA query_only;").Scan(&queryOnly); err != nil {
		return err
	}
	if err := conn.QueryRowContext(context.Background(), "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		return err
	}
	if queryOnly != 1 || !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf("query_only=%d journal_mode=%q, want 1 and wal", queryOnly, journalMode)
	}
	return nil
}

// DB returns the writer pool (one connection). Use it for every write and for any
// transaction that reads state and then changes it.
func (s *Store) DB() *sql.DB {
	return s.db
}

// ReadDB returns the read-only pool. Its connections reject writes (query_only=1).
// It is the writer pool itself for in-memory databases and in single-pool mode.
func (s *Store) ReadDB() *sql.DB {
	return s.readDB
}

// UsingSeparateReadPool reports whether reads use their own query_only pool.
func (s *Store) UsingSeparateReadPool() bool {
	return s != nil && s.readDB != nil && s.readDB != s.db
}

// Close closes the reader pool completely, then the writer, so the writer is the last
// connection and can checkpoint and remove the WAL. Calls are serialised: concurrent or
// repeated calls wait for the first one and return its result.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true

	var readErr error
	if s.UsingSeparateReadPool() {
		readErr = s.readDB.Close()
	}
	var writeErr error
	if s.db != nil {
		writeErr = s.db.Close()
	}
	storeMaxReceiptBytes.Delete(s)
	s.closeErr = errors.Join(readErr, writeErr)
	return s.closeErr
}

// Ping runs SELECT 1 on the read pool, on purpose: a long write transaction holding the
// single writer connection must not make /healthz report the database as down. A nil,
// unopened or closed store returns ErrStoreClosed (Close shuts the read pool first), and so
// does a writer pool closed on its own.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.readDB == nil || s.db == nil {
		return ErrStoreClosed
	}
	s.closeMu.Lock()
	closed := s.closed
	s.closeMu.Unlock()
	if closed || (s.UsingSeparateReadPool() && writerPoolClosed(s.db)) {
		return ErrStoreClosed
	}
	return s.readDB.PingContext(ctx)
}

// writerPoolClosed probes db with an already-cancelled context. database/sql checks for a
// closed DB before it checks the context, and returns either error before taking or waiting
// for a connection, so this never blocks behind an open write transaction. Pinned by
// TestPingDetectsClosedWriterWithoutWaitingOnIt.
func writerPoolClosed(db *sql.DB) bool {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return !errors.Is(db.PingContext(ctx), context.Canceled)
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
	beforeFragment, _, _ := strings.Cut(dbPath, "#")
	if _, q, ok := strings.Cut(beforeFragment, "?"); ok {
		// SQLite applies the last mode= parameter.
		if vals, err := url.ParseQuery(q); err == nil {
			if modes := vals["mode"]; len(modes) > 0 && strings.EqualFold(modes[len(modes)-1], "memory") {
				return true
			}
		}
	}
	return false
}

// sqliteFilePath returns the filesystem path SQLite opens for dbPath. For file: URIs it
// drops the #fragment and the query, drops an empty or localhost authority ("file:///x",
// "file://LOCALHOST/x") and decodes percent escapes, as SQLite does, so the parent directory
// created is the one SQLite uses. Plain paths only lose the query: '#' is a filename byte.
func sqliteFilePath(dbPath string) string {
	rest, isURI := strings.CutPrefix(dbPath, "file:")
	if !isURI {
		pathOnly, _, _ := strings.Cut(dbPath, "?")
		return pathOnly
	}
	rest, _, _ = strings.Cut(rest, "#")
	rest, _, _ = strings.Cut(rest, "?")
	if after, ok := strings.CutPrefix(rest, "//"); ok {
		if authority, p, found := strings.Cut(after, "/"); found && (authority == "" || strings.EqualFold(authority, "localhost")) {
			rest = "/" + p
		}
	}
	if decoded, err := url.PathUnescape(rest); err == nil {
		return decoded
	}
	return rest
}

// Reader DSNs keep only these caller parameters. Everything else is dropped, because the
// driver runs DSN pragmas on every new connection before _query_only takes effect, so an
// arbitrary pragma there (user_version, journal_mode, ...) would write from a reader.
var (
	// readerURIParams are SQLite URI and modernc.org/sqlite connection options that only
	// affect this connection: how it opens the file and how it decodes values. immutable and
	// nolock are excluded (stale reads), as is _txlock (an IMMEDIATE BEGIN would take the
	// write lock).
	readerURIParams = map[string]bool{
		"cache": true, "vfs": true, "mode": true,
		"_busy_timeout": true, "_timeout": true, "_foreign_keys": true, "_fk": true,
		"_synchronous": true, "_sync": true, "_time_format": true, "_time_integer_format": true,
		"_timezone": true, "_inttotime": true, "_texttotime": true, "_error_rc": true, "_defensive": true,
	}
	// readerPragmas are connection-local pragmas allowed in _pragma, unqualified by schema.
	readerPragmas = map[string]bool{
		"busy_timeout": true, "foreign_keys": true, "synchronous": true,
		"temp_store": true, "cache_size": true, "mmap_size": true,
	}
)

// buildSQLiteReadDSN is buildSQLiteDSN reduced to allowlisted parameters, plus
// _query_only=1. modernc.org/sqlite applies _query_only after every _pragma, for plain paths
// and file: URIs alike, so each reader connection (including ones reopened after a cancelled
// query) rejects writes. mode=ro is not relied on because the driver drops URI parameters
// from plain paths.
func buildSQLiteReadDSN(dbPath string) string {
	dsn := stripDSNParams(normalizeDSNBase(dbPath), func(key, value string) bool {
		k := strings.ToLower(key)
		if k == "_pragma" {
			return !readerPragmaAllowed(value)
		}
		return !readerURIParams[k]
	})
	dsn = appendRequiredPragmas(dsn)
	if strings.Contains(dsn, "?") {
		return dsn + "&_query_only=1"
	}
	return dsn + "?_query_only=1"
}

// simplePragma matches one pragma with one bare value: name(value) or name=value. The driver
// runs a _pragma value verbatim after "pragma ", so anything more (";", quotes, comments,
// extra tokens) could run other SQL on the connection.
var simplePragma = regexp.MustCompile(`^\s*([A-Za-z_]+)\s*(?:\(\s*[+-]?[A-Za-z0-9_]+\s*\)|=\s*[+-]?[A-Za-z0-9_]+)\s*$`)

// readerPragmaAllowed reports whether a _pragma value is a single simple pragma whose name
// is in readerPragmas.
func readerPragmaAllowed(value string) bool {
	m := simplePragma.FindStringSubmatch(value)
	return m != nil && readerPragmas[strings.ToLower(m[1])]
}

// mentionsJournalMode reports whether a writer _pragma value could set journal_mode. SQLite
// accepts quoted identifiers ("journal_mode", `journal_mode`, [journal_mode],
// "main"."journal_mode") and the driver runs the whole value, so a later statement counts too:
// the check ignores quoting and looks anywhere in the value.
func mentionsJournalMode(value string) bool {
	unquoted := strings.NewReplacer(`"`, "", "`", "", "[", "", "]", "", "'", "").Replace(strings.ToLower(value))
	return strings.Contains(unquoted, "journal_mode")
}

// stripDSNParams removes query parameters for which drop returns true, keeping the rest
// byte-for-byte and in order.
func stripDSNParams(dsn string, drop func(key, value string) bool) string {
	base, rawQuery, hasQuery := strings.Cut(dsn, "?")
	if !hasQuery {
		return dsn
	}
	var kept []string
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(part, "=")
		key, kerr := url.QueryUnescape(rawKey)
		value, verr := url.QueryUnescape(rawValue)
		if kerr == nil && verr == nil && drop(key, value) {
			continue
		}
		kept = append(kept, part)
	}
	if len(kept) == 0 {
		return base
	}
	return base + "?" + strings.Join(kept, "&")
}

// pragmaName returns the lower-cased pragma name of a _pragma value like "busy_timeout(5000)",
// including any schema prefix ("main.journal_mode").
func pragmaName(value string) string {
	name := strings.ToLower(strings.TrimSpace(value))
	if idx := strings.IndexAny(name, "(="); idx >= 0 {
		name = strings.TrimSpace(name[:idx])
	}
	return name
}

// buildSQLiteDSN appends connection-scoped SQLite pragmas to the modernc.org/sqlite
// DSN while preserving any existing query parameters on dbPath. For file databases it drops
// caller journal-mode parameters: Open sets WAL once, and a journal_mode pragma rerun on a
// reconnected writer could switch the file out of WAL under the reader pool.
func buildSQLiteDSN(dbPath string) string {
	dsn := normalizeDSNBase(dbPath)
	if !isMemoryDB(dbPath) {
		dsn = stripDSNParams(dsn, func(key, value string) bool {
			k := strings.ToLower(key)
			return k == "_journal_mode" || k == "_journal" || (k == "_pragma" && mentionsJournalMode(value))
		})
	}
	return appendRequiredPragmas(dsn)
}

// normalizeDSNBase maps the bare ":memory:" name to the URI form the driver needs for params.
func normalizeDSNBase(dbPath string) string {
	if dbPath == ":memory:" {
		return "file::memory:"
	}
	return dbPath
}

// driverPragmaShorthands are modernc.org/sqlite DSN keys that set a pragma themselves
// (_busy_timeout even runs before any _pragma), as pragma name -> {primary key, alias}.
var driverPragmaShorthands = map[string][2]string{
	"busy_timeout": {"_busy_timeout", "_timeout"},
	"foreign_keys": {"_foreign_keys", "_fk"},
	"synchronous":  {"_synchronous", "_sync"},
}

// driverShorthandPick mirrors modernc.org/sqlite v1.58.0's dsnPick: keys are case-sensitive,
// a key yields its first value, and a present alias overrides the primary key even when its
// value is empty. The driver applies the shorthand only when the picked value is non-empty.
func driverShorthandPick(vals url.Values, primary, alias string) string {
	var val string
	if _, ok := vals[primary]; ok {
		val = vals.Get(primary)
	}
	if _, ok := vals[alias]; ok {
		val = vals.Get(alias)
	}
	return val
}

// appendRequiredPragmas adds foreign_keys(1), busy_timeout(5000) and synchronous(1) unless the
// DSN already sets that pragma, through _pragma or a driver shorthand the driver will actually
// apply (see driverShorthandPick), preserving existing parameters and their order.
func appendRequiredPragmas(dsnBase string) string {
	base, rawQuery, hasQuery := strings.Cut(dsnBase, "?")
	existingPragmas := make(map[string]struct{})
	if hasQuery {
		if vals, err := url.ParseQuery(rawQuery); err == nil {
			for _, p := range vals["_pragma"] {
				if name := pragmaName(p); name != "" {
					existingPragmas[name] = struct{}{}
				}
			}
			for name, keys := range driverPragmaShorthands {
				if driverShorthandPick(vals, keys[0], keys[1]) != "" {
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
