package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

// ---- fixtures ----

func openFileStore(t testing.TB, opts Options) (*Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "split.db")
	s, err := OpenWithOptions(dbPath, opts)
	if err != nil {
		t.Fatalf("OpenWithOptions(%+v): %v", opts, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dbPath
}

// ledgerFixture is one group whose members are all claimed by real users.
type ledgerFixture struct {
	s         *Store
	groupID   string
	userIDs   []string
	memberIDs []string
}

func seedLedgerGroup(t testing.TB, s *Store, members int) *ledgerFixture {
	t.Helper()
	ctx := context.Background()
	f := &ledgerFixture{s: s, groupID: NewID("grp")}
	for i := 0; i < members; i++ {
		uid := NewID("usr")
		if _, err := s.DB().ExecContext(ctx,
			`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hashed')`,
			uid, fmt.Sprintf("User %d", i), strings.ToLower(uid)+"@example.com",
		); err != nil {
			t.Fatalf("insert user: %v", err)
		}
		f.userIDs = append(f.userIDs, uid)
	}
	if _, err := s.DB().ExecContext(ctx,
		`INSERT INTO groups (id, name, default_currency, available_currencies, invite_token, created_by)
		 VALUES (?, 'Load group', 'USD', '["USD","EUR"]', ?, ?)`,
		f.groupID, NewID("inv"), f.userIDs[0],
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	for i, uid := range f.userIDs {
		mid := NewID("mem")
		role := "member"
		if i == 0 {
			role = "owner"
		}
		if _, err := s.DB().ExecContext(ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, claimed_at)
			 VALUES (?, ?, ?, ?, ?, 'group', CURRENT_TIMESTAMP)`,
			mid, f.groupID, uid, fmt.Sprintf("Member %d", i), role,
		); err != nil {
			t.Fatalf("insert member: %v", err)
		}
		f.memberIDs = append(f.memberIDs, mid)
	}
	return f
}

// exactSplits divides amount across members, giving the remainder to the first ones.
func exactSplits(amount int64, memberIDs []string) []domain.ExpenseSplit {
	n := int64(len(memberIDs))
	splits := make([]domain.ExpenseSplit, 0, n)
	for i, mid := range memberIDs {
		share := amount / n
		if int64(i) < amount%n {
			share++
		}
		splits = append(splits, domain.ExpenseSplit{MemberID: mid, ShareMinor: share, InputValueMinor: int64Ptr(share)})
	}
	return splits
}

func (f *ledgerFixture) exactExpense(rng *rand.Rand, currency string) *domain.Expense {
	amount := int64(100 + rng.IntN(100_000))
	return &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Dinner",
		PaidCurrency:      currency,
		PaidAmountMinor:   amount,
		SettleCurrency:    currency,
		SettleAmountMinor: amount,
		PaidByMemberID:    f.memberIDs[rng.IntN(len(f.memberIDs))],
		SplitType:         domain.SplitTypeExact,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-30",
		CreatedBy:         f.userIDs[0],
		Splits:            exactSplits(amount, f.memberIDs),
	}
}

func (f *ledgerFixture) itemizedInput(rng *rand.Rand) CreateItemizedExpenseInput {
	return CreateItemizedExpenseInput{
		GroupID:        f.groupID,
		Title:          "Receipt",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: f.memberIDs[rng.IntN(len(f.memberIDs))],
		ExpenseDate:    "2026-12-30",
		CreatedBy:      f.userIDs[0],
		Items: []ExpenseItemInput{
			{Description: "Pizza", Quantity: 2, AmountMinor: int64(500 + rng.IntN(5000))},
			{Description: "Soda", Quantity: 1, AmountMinor: int64(100 + rng.IntN(500))},
		},
	}
}

// balanceSnapshot computes balances from one read-only transaction, the way the balance
// handlers do.
func balanceSnapshot(ctx context.Context, db *sql.DB, groupID string) (map[string]split.CurrencyBalanceSummary, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return loadGroupBalancesWithExec(ctx, tx, groupID)
}

// checkConservation enforces SUM(net_by_member) == 0 per currency.
func checkConservation(balances map[string]split.CurrencyBalanceSummary) error {
	for cur, b := range balances {
		var sum int64
		for _, net := range b.NetByMember {
			sum += net
		}
		if sum != 0 {
			return fmt.Errorf("currency %s: SUM(net_by_member) = %d", cur, sum)
		}
	}
	return nil
}

func isLockErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database table is locked")
}

// isExpectedRaceErr reports domain errors that concurrent writers legitimately cause, such as
// paying an expense another goroutine just deleted.
func isExpectedRaceErr(err error) bool {
	for _, target := range []error{
		ErrExpenseNotFound, ErrAlreadySettled, ErrOverpayment, ErrSettlementAlreadyVoided,
		ErrSettlementNotFound, ErrSettlementSplitNotFound,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

type connPragmas struct {
	journalMode string
	foreignKeys int
	busyTimeout int
	synchronous int
	queryOnly   int
}

func readConnPragmas(ctx context.Context, conn *sql.Conn) (connPragmas, error) {
	var p connPragmas
	for _, q := range []struct {
		sql  string
		dest any
	}{
		{"PRAGMA journal_mode;", &p.journalMode},
		{"PRAGMA foreign_keys;", &p.foreignKeys},
		{"PRAGMA busy_timeout;", &p.busyTimeout},
		{"PRAGMA synchronous;", &p.synchronous},
		{"PRAGMA query_only;", &p.queryOnly},
	} {
		if err := conn.QueryRowContext(ctx, q.sql).Scan(q.dest); err != nil {
			return p, fmt.Errorf("%s: %w", q.sql, err)
		}
	}
	p.journalMode = strings.ToLower(p.journalMode)
	return p, nil
}

// assertAllReaderConnsPragmas checks out n reader connections at once, so each check runs on
// a distinct pooled connection, and verifies every one of them.
func assertAllReaderConnsPragmas(t *testing.T, s *Store, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	want := connPragmas{journalMode: "wal", foreignKeys: 1, busyTimeout: 5000, synchronous: 1, queryOnly: 1}

	conns := make([]*sql.Conn, 0, n)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i := 0; i < n; i++ {
		c, err := s.ReadDB().Conn(ctx)
		if err != nil {
			t.Fatalf("acquire reader conn %d: %v", i, err)
		}
		conns = append(conns, c)
	}
	if got := s.ReadDB().Stats().InUse; got != n {
		t.Fatalf("reader conns in use = %d, want %d distinct connections", got, n)
	}
	for i, c := range conns {
		got, err := readConnPragmas(ctx, c)
		if err != nil {
			t.Fatalf("reader conn %d: %v", i, err)
		}
		if got != want {
			t.Errorf("reader conn %d pragmas = %+v, want %+v", i, got, want)
		}
	}
}

// ---- tests ----

func TestSQLiteDSNBuilders(t *testing.T) {
	const (
		fk  = "_pragma=foreign_keys(1)"
		bt  = "_pragma=busy_timeout(5000)"
		sy  = "_pragma=synchronous(1)"
		req = fk + "&" + bt + "&" + sy
	)

	t.Run("writer", func(t *testing.T) {
		cases := []struct{ in, want string }{
			{":memory:", "file::memory:?" + req},
			{"file::memory:?cache=shared", "file::memory:?cache=shared&" + req},
			{"/tmp/split.db", "/tmp/split.db?" + req},
			{"file:/tmp/split.db?mode=rwc", "file:/tmp/split.db?mode=rwc&" + req},
			{"/tmp/split.db?_pragma=busy_timeout(9000)&cache=shared", "/tmp/split.db?_pragma=busy_timeout(9000)&cache=shared&" + fk + "&" + sy},
			{
				"file:/tmp/split.db?_query_only=0&_pragma=journal_mode(DELETE)&_pragma=Query_Only(0)&cache=shared",
				"file:/tmp/split.db?_query_only=0&_pragma=Query_Only(0)&cache=shared&" + req,
			},
			{
				"/tmp/split.db?_journal_mode=DELETE&_journal=MEMORY&_auto_vacuum=1&_pragma=busy_timeout(9000)",
				"/tmp/split.db?_auto_vacuum=1&_pragma=busy_timeout(9000)&" + fk + "&" + sy,
			},
			{
				"/tmp/split.db?_pragma=main.journal_mode(DELETE)&_pragma=user_version(7)",
				"/tmp/split.db?_pragma=user_version(7)&" + req,
			},
			{"/tmp/s.db?_pragma=cache_size(-4000)", "/tmp/s.db?_pragma=cache_size(-4000)&" + req},
			// Driver shorthands & modernc dsnPick semantics (case-sensitive, first value, alias overrides primary even if empty).
			{"/tmp/s.db?_busy_timeout=9000", "/tmp/s.db?_busy_timeout=9000&" + fk + "&" + sy},
			{"/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL", "/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL"},
			{"/tmp/s.db?_foreign_keys=1&_synchronous=1", "/tmp/s.db?_foreign_keys=1&_synchronous=1&" + bt},
			{"/tmp/s.db?_busy_timeout=", "/tmp/s.db?_busy_timeout=&" + req},
			{"/tmp/s.db?_foreign_keys=on&_fk=", "/tmp/s.db?_foreign_keys=on&_fk=&" + req},
			{"/tmp/s.db?_busy_timeout=9000&_timeout=", "/tmp/s.db?_busy_timeout=9000&_timeout=&" + req},
			{"/tmp/s.db?_synchronous=1&_sync=", "/tmp/s.db?_synchronous=1&_sync=&" + req},
			{"/tmp/s.db?_foreign_keys=&_fk=1", "/tmp/s.db?_foreign_keys=&_fk=1&" + bt + "&" + sy},
			{"/tmp/s.db?_busy_timeout=9000&_busy_timeout=", "/tmp/s.db?_busy_timeout=9000&_busy_timeout=&" + fk + "&" + sy},
			{"/tmp/s.db?_busy_timeout=&_busy_timeout=9000", "/tmp/s.db?_busy_timeout=&_busy_timeout=9000&" + req},
			{"/tmp/s.db?_FK=1&_Busy_Timeout=9000", "/tmp/s.db?_FK=1&_Busy_Timeout=9000&" + req},
		}
		for _, tc := range cases {
			if got := buildSQLiteDSN(tc.in); got != tc.want {
				t.Errorf("buildSQLiteDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		}
		// Quoted / smuggled journal_mode pragmas are stripped.
		for _, v := range []string{
			`"journal_mode"(DELETE)`,
			"`journal_mode`(DELETE)",
			`[journal_mode](DELETE)`,
			`"main"."journal_mode"(DELETE)`,
			`main.'journal_mode'=DELETE`,
			`JOURNAL_MODE = delete`,
			`cache_size(1);PRAGMA journal_mode=DELETE`,
		} {
			in := "/tmp/s.db?_pragma=" + url.QueryEscape(v)
			if got, want := buildSQLiteDSN(in), "/tmp/s.db?"+req; got != want {
				t.Errorf("buildSQLiteDSN(_pragma=%s)\n got %q\nwant %q", v, got, want)
			}
		}
	})

	t.Run("reader", func(t *testing.T) {
		readReq := req + "&_query_only=1"
		cases := []struct{ in, want string }{
			{"/tmp/split.db", "/tmp/split.db?" + readReq},
			{"file:/tmp/split.db?mode=rwc", "file:/tmp/split.db?mode=rwc&" + readReq},
			{
				"/tmp/split.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(1)&_pragma=synchronous(1)",
				"/tmp/split.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(1)&_pragma=synchronous(1)&_query_only=1",
			},
			{
				"file:/tmp/split.db?_query_only=0&_pragma=journal_mode(DELETE)&_pragma=Query_Only(0)&cache=shared",
				"file:/tmp/split.db?cache=shared&" + readReq,
			},
			{"/tmp/split.db?_auto_vacuum=1&_vacuum=2&_pragma=writable_schema(1)&_pragma=auto_vacuum(1)", "/tmp/split.db?" + readReq},
			{"/tmp/split.db?_query_only=false", "/tmp/split.db?" + readReq},
			// Allowlist filtering.
			{
				"file:/tmp/split.db?cache=shared&vfs=unix&mode=rwc&immutable=1&nolock=1&_txlock=immediate" +
					"&_time_format=sqlite&_timezone=UTC&_pragma=temp_store(2)&_pragma=mmap_size(0)" +
					"&_pragma=user_version(7)&_pragma=main.cache_size(10)&_pragma=Journal_Mode(DELETE)&_query_only=0",
				"file:/tmp/split.db?cache=shared&vfs=unix&mode=rwc&_time_format=sqlite&_timezone=UTC" +
					"&_pragma=temp_store(2)&_pragma=mmap_size(0)&" + readReq,
			},
			// Single simple pragma enforcement (reject compound/quoted/commented, keep simple allowlisted).
			{"/tmp/s.db?_pragma=busy_timeout(5000);PRAGMA user_version=7", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=busy_timeout(1)%3BPRAGMA%20user_version%3D7", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=cache_size(-4000)--x", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=cache_size(1)/*x*/", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=temp_store('memory')", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=temp_store(2) 3", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=busy_timeout", "/tmp/s.db?" + readReq},
			{"/tmp/s.db?_pragma=cache_size(-4000)", "/tmp/s.db?_pragma=cache_size(-4000)&" + readReq},
			{"/tmp/s.db?_pragma=temp_store=MEMORY", "/tmp/s.db?_pragma=temp_store=MEMORY&" + readReq},
			{"/tmp/s.db?_pragma=synchronous(NORMAL)", "/tmp/s.db?_pragma=synchronous(NORMAL)&" + fk + "&" + bt + "&_query_only=1"},
			{"/tmp/s.db?_pragma=busy_timeout( 9000 )", "/tmp/s.db?_pragma=busy_timeout( 9000 )&" + fk + "&" + sy + "&_query_only=1"},
			// Driver shorthands.
			{"/tmp/s.db?_busy_timeout=9000", "/tmp/s.db?_busy_timeout=9000&" + fk + "&" + sy + "&_query_only=1"},
			{"/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL", "/tmp/s.db?_timeout=7000&_fk=1&_sync=NORMAL&_query_only=1"},
			{"/tmp/s.db?_foreign_keys=1&_synchronous=1", "/tmp/s.db?_foreign_keys=1&_synchronous=1&" + bt + "&_query_only=1"},
			{"/tmp/s.db?_busy_timeout=", "/tmp/s.db?_busy_timeout=&" + readReq},
		}
		for _, tc := range cases {
			if got := buildSQLiteReadDSN(tc.in); got != tc.want {
				t.Errorf("buildSQLiteReadDSN(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		}
	})
}

func TestSQLitePathAndMemoryParsing(t *testing.T) {
	t.Run("sqliteFilePath", func(t *testing.T) {
		cases := map[string]string{
			"/data/split.db":                         "/data/split.db",
			"./data/split.db?_pragma=foo(1)":         "./data/split.db",
			"file:/data/split.db?mode=rwc":           "/data/split.db",
			"file:/data/my%20dir/split.db":           "/data/my dir/split.db",
			"file:///data/split.db":                  "/data/split.db",
			"file://localhost/data/a%25b/split.db":   "/data/a%b/split.db",
			"file:data/split.db":                     "data/split.db",
			"file:/data/bad%zzescape/split.db?x=1":   "/data/bad%zzescape/split.db",
			"file://example.com/data/split.db?x=1":   "//example.com/data/split.db",
			"file:/data/a+b/split.db":                "/data/a+b/split.db",
			"file:/data/split.db?cache=shared&x=%20": "/data/split.db",
			"file:/data/a%3Fb.db":                    "/data/a?b.db",
			"file://LOCALHOST/data/split.db":         "/data/split.db",
			"file://LocalHost/data/split.db?x=1":     "/data/split.db",
			"file:/data/split.db#frag":               "/data/split.db",
			"file:/data/split.db?mode=rwc#frag":      "/data/split.db",
			"file:/data/split.db#frag?mode=rwc":      "/data/split.db",
			"file:/data/a%23b.db#frag":               "/data/a#b.db",
			"/data/a#b.db":                           "/data/a#b.db",
			"file://example.com/data/split.db#x=1":   "//example.com/data/split.db",
		}
		for in, want := range cases {
			if got := sqliteFilePath(in); got != want {
				t.Errorf("sqliteFilePath(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("isMemoryDB", func(t *testing.T) {
		cases := map[string]bool{
			":memory:":                                 true,
			"file::memory:?cache=shared":               true,
			"file:/tmp/x.db?mode=memory":               true,
			"file:/tmp/x.db?mode=rwc&mode=memory":      true,
			"file:/tmp/x.db?mode=memory&mode=rwc":      false,
			"file:/tmp/x.db?mode=MEMORY":               true,
			"file:/tmp/x.db?mode=memory#frag":          true,
			"file:/tmp/x.db?mode=rwc#mode=memory":      false,
			"file:/tmp/x.db":                           false,
			"/tmp/x.db":                                false,
			"file:/tmp/x.db?cache=shared&mode=rwc&x=1": false,
		}
		for in, want := range cases {
			if got := isMemoryDB(in); got != want {
				t.Errorf("isMemoryDB(%q) = %v, want %v", in, got, want)
			}
		}
	})
}

// Reader DSNs keep only allowlisted parameters, so a write pragma in DB_PATH (even a
// schema-qualified one) never runs on a reader connection, including after reconnects.
func TestReaderDSNAllowlistBlocksWritePragmasOnReconnect(t *testing.T) {
	const readers = 2
	dir := t.TempDir()
	dsn := "file:" + filepath.Join(dir, "split.db") +
		"?cache=private&_pragma=user_version(7)&_pragma=main.journal_mode(DELETE)&_pragma=cache_size(-4000)"
	s, err := OpenWithOptions(dsn, Options{ReadMaxOpenConns: readers})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	ctx := context.Background()

	// The writer is the caller's to configure; reset user_version on its live connection
	// so any later change can only come from a reader.
	if _, err := s.DB().ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatalf("reset user_version: %v", err)
	}
	for round := 0; round < 2; round++ {
		closedBefore := s.ReadDB().Stats().MaxIdleClosed
		s.ReadDB().SetMaxIdleConns(0)
		s.ReadDB().SetMaxIdleConns(readers)
		if round > 0 && s.ReadDB().Stats().MaxIdleClosed <= closedBefore {
			t.Fatal("reader connections were not closed, so no reconnect is being tested")
		}
		assertAllReaderConnsPragmas(t, s, readers)
	}
	var version int
	var mode string
	if err := s.DB().QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("user_version = %d (err %v), want 3: a reader ran a write pragma", version, err)
	}
	if err := s.DB().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q (err %v), want wal", mode, err)
	}

	// The allowed, connection-local pragma still reaches readers.
	conn, err := s.ReadDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cacheSize int
	err = conn.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&cacheSize)
	_ = conn.Close()
	if err != nil || cacheSize != -4000 {
		t.Fatalf("reader cache_size = %d (err %v), want -4000", cacheSize, err)
	}

	// A reconnected writer drops the schema-qualified journal_mode too.
	s.DB().SetMaxIdleConns(0)
	s.DB().SetMaxIdleConns(1)
	if err := s.DB().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("reconnected writer journal_mode = %q (err %v), want wal", mode, err)
	}
}

func TestReadPoolPragmasOnEveryConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(dir string) string
	}{
		{"plain path", func(dir string) string { return filepath.Join(dir, "split.db") }},
		{"file URI", func(dir string) string { return "file:" + filepath.Join(dir, "split.db") + "?mode=rwc" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const readers = 4
			s, err := OpenWithOptions(tc.path(t.TempDir()), Options{ReadMaxOpenConns: readers})
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer s.Close()
			if !s.UsingSeparateReadPool() {
				t.Fatal("file-backed store should use a separate read pool")
			}
			if got := s.ReadDB().Stats().MaxOpenConnections; got != readers {
				t.Fatalf("reader MaxOpenConnections = %d, want %d", got, readers)
			}
			if got := s.DB().Stats().MaxOpenConnections; got != 1 {
				t.Fatalf("writer MaxOpenConnections = %d, want 1", got)
			}

			assertAllReaderConnsPragmas(t, s, readers)

			ctx := context.Background()
			wconn, err := s.DB().Conn(ctx)
			if err != nil {
				t.Fatalf("writer conn: %v", err)
			}
			got, err := readConnPragmas(ctx, wconn)
			_ = wconn.Close()
			if err != nil {
				t.Fatalf("writer pragmas: %v", err)
			}
			if want := (connPragmas{journalMode: "wal", foreignKeys: 1, busyTimeout: 5000, synchronous: 1, queryOnly: 0}); got != want {
				t.Errorf("writer pragmas = %+v, want %+v", got, want)
			}

			for _, stmt := range []string{
				`INSERT INTO users (id, name, email, password_hash) VALUES ('usr_x', 'X', 'x@example.com', 'h')`,
				`UPDATE users SET name = 'Y'`,
				`DELETE FROM users`,
				`CREATE TABLE should_not_exist (id INTEGER)`,
				`PRAGMA user_version = 7`,
			} {
				_, err := s.ReadDB().ExecContext(ctx, stmt)
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), "readonly") {
					t.Errorf("ReadDB().Exec(%q) err = %v, want a readonly error", stmt, err)
				}
			}
			// A "read-only" transaction on the reader pool is enforced by query_only, not by
			// sql.TxOptions, which modernc.org/sqlite ignores.
			tx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				t.Fatalf("begin read tx: %v", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET name = 'Y'`); err == nil {
				t.Error("write inside a reader-pool transaction succeeded")
			}
			_ = tx.Rollback()
		})
	}
}

func TestOpenWithOptionsRejectsOutOfRangeReadPool(t *testing.T) {
	for _, n := range []int{-1, MaxReadMaxOpenConns + 1} {
		dbPath := filepath.Join(t.TempDir(), "split.db")
		if s, err := OpenWithOptions(dbPath, Options{ReadMaxOpenConns: n}); err == nil {
			_ = s.Close()
			t.Errorf("OpenWithOptions(ReadMaxOpenConns=%d) succeeded, want error", n)
		}
	}
	s, _ := openFileStore(t, Options{})
	if got := s.ReadDB().Stats().MaxOpenConnections; got != DefaultReadMaxOpenConns {
		t.Errorf("default reader MaxOpenConnections = %d, want %d", got, DefaultReadMaxOpenConns)
	}
}

func TestSinglePoolModesShareTheWriter(t *testing.T) {
	for _, tc := range []struct {
		name     string
		open     func(t *testing.T) *Store
		separate bool
	}{
		{"memory default", func(t *testing.T) *Store {
			s, err := Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		}, false},
		{"memory shared cache", func(t *testing.T) *Store {
			s, err := OpenWithOptions("file::memory:?cache=shared", Options{ReadMaxOpenConns: 8})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		}, false},
		{"file single pool", func(t *testing.T) *Store {
			s, _ := openFileStore(t, Options{SinglePool: true})
			return s
		}, false},
		{"file reader pool", func(t *testing.T) *Store {
			s, _ := openFileStore(t, Options{ReadMaxOpenConns: 2})
			return s
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.open(t)
			if got := s.UsingSeparateReadPool(); got != tc.separate {
				t.Fatalf("UsingSeparateReadPool() = %v, want %v", got, tc.separate)
			}
			if !tc.separate && s.ReadDB() != s.DB() {
				t.Fatal("ReadDB() must be the writer pool in single-pool mode")
			}
			if !tc.separate {
				var queryOnly int
				if err := s.ReadDB().QueryRow(`PRAGMA query_only;`).Scan(&queryOnly); err != nil || queryOnly != 0 {
					t.Fatalf("single-pool query_only = %d (err %v), want 0", queryOnly, err)
				}
			}

			ctx := context.Background()
			f := seedLedgerGroup(t, s, 3)
			rng := rand.New(rand.NewPCG(1, 2))
			created, err := s.CreateExpense(ctx, f.exactExpense(rng, "USD"))
			if err != nil {
				t.Fatalf("create expense: %v", err)
			}
			got, err := s.GetExpense(ctx, created.ID, false)
			if err != nil || got.PaidAmountMinor != created.PaidAmountMinor {
				t.Fatalf("read after write: %+v, %v", got, err)
			}
			list, err := s.ListExpenses(ctx, f.groupID, ExpenseFilter{})
			if err != nil || len(list) != 1 {
				t.Fatalf("ListExpenses = %d rows, %v", len(list), err)
			}
			if err := s.Ping(ctx); err != nil {
				t.Fatalf("Ping: %v", err)
			}
		})
	}
}

// While a write transaction holds the only writer connection, reads must still complete
// from the reader pool and see the last committed state; after commit they see the change.
func TestReadsDoNotWaitForOpenWriteTransaction(t *testing.T) {
	s, _ := openFileStore(t, Options{ReadMaxOpenConns: 4})
	ctx := context.Background()
	f := seedLedgerGroup(t, s, 4)
	rng := rand.New(rand.NewPCG(3, 4))
	exp, err := s.CreateExpense(ctx, f.exactExpense(rng, "USD"))
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}

	tx, err := s.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin write tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE expenses SET title = 'Pending' WHERE id = ?`, exp.ID); err != nil {
		t.Fatalf("write in tx: %v", err)
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	reads := map[string]func() error{
		"GetGroup": func() error { _, err := s.GetGroup(readCtx, f.groupID); return err },
		"ListGroupMembers": func() error {
			_, err := s.ListGroupMembers(readCtx, f.groupID)
			return err
		},
		"ListSettlements": func() error { _, err := s.ListSettlements(readCtx, f.groupID, false); return err },
		"CanUserAccessExpense": func() error {
			_, _, err := s.CanUserAccessExpense(readCtx, exp.ID, f.userIDs[1])
			return err
		},
		"balances": func() error {
			b, err := balanceSnapshot(readCtx, s.ReadDB(), f.groupID)
			if err != nil {
				return err
			}
			return checkConservation(b)
		},
		"GetExpense sees committed title": func() error {
			got, err := s.GetExpense(readCtx, exp.ID, false)
			if err != nil {
				return err
			}
			if got.Title != "Dinner" {
				return fmt.Errorf("dirty read: title %q", got.Title)
			}
			return nil
		},
		"ListExpenses": func() error { _, err := s.ListExpenses(readCtx, f.groupID, ExpenseFilter{}); return err },
		"LoadGroupSnapshot": func() error {
			snap, err := s.LoadGroupSnapshot(readCtx, f.groupID, f.userIDs[1])
			if err != nil {
				return err
			}
			if len(snap.Expenses) != 1 || snap.Expenses[0].Title != "Dinner" {
				return fmt.Errorf("snapshot saw uncommitted data: %+v", snap.Expenses)
			}
			return checkConservation(split.ComputeGroupBalances(snap.Members, snap.Expenses, snap.Settlements))
		},
		"Ping": func() error { return s.Ping(readCtx) },
	}
	// readCtx expires in 2s while the writer transaction stays open, so a read that waited
	// for the writer fails with a deadline error.
	var wg sync.WaitGroup
	errs := make(chan error, len(reads))
	for name, read := range reads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := read(); err != nil {
				errs <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	got, err := s.GetExpense(ctx, exp.ID, false)
	if err != nil || got.Title != "Pending" {
		t.Fatalf("read after commit = %+v, %v; want title Pending", got, err)
	}
}

// The rollback mode keeps the old behaviour: a read waits for the writer connection.
func TestSinglePoolReadsWaitForWriter(t *testing.T) {
	s, _ := openFileStore(t, Options{SinglePool: true})
	f := seedLedgerGroup(t, s, 2)
	tx, err := s.DB().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := s.GetGroup(ctx, f.groupID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("GetGroup while writer busy in single-pool mode: err = %v, want deadline exceeded", err)
	}
}

func TestReadPoolCancellation(t *testing.T) {
	const readers = 2
	s, _ := openFileStore(t, Options{ReadMaxOpenConns: readers})
	f := seedLedgerGroup(t, s, 3)
	bg := context.Background()

	t.Run("saturated pool", func(t *testing.T) {
		held := make([]*sql.Conn, 0, readers)
		for i := 0; i < readers; i++ {
			c, err := s.ReadDB().Conn(bg)
			if err != nil {
				t.Fatalf("hold reader %d: %v", i, err)
			}
			held = append(held, c)
		}
		ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond)
		start := time.Now()
		_, err := s.GetGroup(ctx, f.groupID)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("GetGroup on saturated pool: err = %v, want deadline exceeded", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("cancellation took %v", elapsed)
		}
		// The writer is independent of the reader pool.
		wctx, wcancel := context.WithTimeout(bg, time.Second)
		if _, err := s.DB().ExecContext(wctx, `UPDATE groups SET name = 'Renamed' WHERE id = ?`, f.groupID); err != nil {
			t.Fatalf("write while readers saturated: %v", err)
		}
		wcancel()
		for _, c := range held {
			_ = c.Close()
		}
	})

	t.Run("mid-query", func(t *testing.T) {
		for attempt := 0; attempt < 3; attempt++ {
			ctx, cancel := context.WithTimeout(bg, 20*time.Millisecond)
			var n int64
			err := s.ReadDB().QueryRowContext(ctx, `
				WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM cnt WHERE x < 100000000)
				SELECT COUNT(*) FROM cnt`).Scan(&n)
			cancel()
			if err == nil {
				t.Fatalf("attempt %d: long query was not cancelled", attempt)
			}
		}
	})

	if got := s.ReadDB().Stats().InUse; got != 0 {
		t.Fatalf("reader connections still in use after cancellations: %d", got)
	}
	if got := s.ReadDB().Stats().OpenConnections; got > readers {
		t.Fatalf("reader pool grew to %d connections, bound is %d", got, readers)
	}
	assertAllReaderConnsPragmas(t, s, readers)
	g, err := s.GetGroup(bg, f.groupID)
	if err != nil || g.Name != "Renamed" {
		t.Fatalf("GetGroup after cancellations = %+v, %v", g, err)
	}
}

func TestCloseShutsBothPools(t *testing.T) {
	s, dbPath := openFileStore(t, Options{ReadMaxOpenConns: 4})
	ctx := context.Background()
	f := seedLedgerGroup(t, s, 2)
	rng := rand.New(rand.NewPCG(5, 6))
	if _, err := s.CreateExpense(ctx, f.exactExpense(rng, "USD")); err != nil {
		t.Fatalf("create: %v", err)
	}
	assertAllReaderConnsPragmas(t, s, 4) // leave several idle reader connections open

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.ReadDB().PingContext(ctx); err == nil {
		t.Error("reader pool still usable after Close")
	}
	if err := s.DB().PingContext(ctx); err == nil {
		t.Error("writer pool still usable after Close")
	}
	if err := s.Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("Store.Ping after Close = %v, want ErrStoreClosed", err)
	}
	if _, err := s.GetGroup(ctx, f.groupID); err == nil {
		t.Error("read succeeded after Close")
	}
	if _, err := s.CreateExpense(ctx, f.exactExpense(rng, "USD")); err == nil {
		t.Error("write succeeded after Close")
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	// The writer closed last, so it checkpointed and removed the WAL.
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Errorf("WAL file left behind after Close (stat err %v)", err)
	}

	// The data survived and the file reopens cleanly.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	list, err := s2.ListExpenses(ctx, f.groupID, ExpenseFilter{})
	if err != nil || len(list) != 1 {
		t.Fatalf("after reopen: %d expenses, %v", len(list), err)
	}

	single, _ := openFileStore(t, Options{SinglePool: true})
	if err := single.Close(); err != nil {
		t.Errorf("single-pool Close: %v", err)
	}
	if err := single.Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("single-pool Ping after Close = %v, want ErrStoreClosed", err)
	}
	if err := single.Close(); err != nil {
		t.Errorf("single-pool second Close: %v", err)
	}
	var nilStore *Store
	if err := nilStore.Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("nil store Ping = %v, want ErrStoreClosed", err)
	}
	if err := (&Store{}).Ping(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Errorf("unopened store Ping = %v, want ErrStoreClosed", err)
	}
	if err := nilStore.Close(); err != nil {
		t.Errorf("nil Close: %v", err)
	}
}

// Ping notices a writer closed on its own, without waiting on a busy writer.
func TestPingDetectsClosedWriterWithoutWaitingOnIt(t *testing.T) {
	ctx := context.Background()

	busy, _ := openFileStore(t, Options{ReadMaxOpenConns: 2})
	tx, err := busy.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `PRAGMA user_version = 9`); err != nil {
		t.Fatal(err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := busy.Ping(pingCtx); err != nil {
		t.Fatalf("Ping with an open write transaction = %v, want nil", err)
	}

	for name, opts := range map[string]Options{"reader pool": {ReadMaxOpenConns: 2}, "single pool": {SinglePool: true}} {
		s, _ := openFileStore(t, opts)
		if err := s.DB().Close(); err != nil {
			t.Fatalf("%s: close writer: %v", name, err)
		}
		if err := s.Ping(ctx); err == nil {
			t.Errorf("%s: Ping after the writer was closed = nil, want an error", name)
		}
	}
}

// Concurrent Close calls must all wait for one ordered shutdown (readers, then writer).
func TestConcurrentCloseIsSerialized(t *testing.T) {
	for i := 0; i < 2; i++ {
		s, dbPath := openFileStore(t, Options{ReadMaxOpenConns: 4})
		seedLedgerGroup(t, s, 2)
		assertAllReaderConnsPragmas(t, s, 4) // leave four idle readers open

		const callers = 16
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, callers)
		for c := 0; c < callers; c++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- s.Close()
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent Close: %v", err)
			}
		}
		if err := s.ReadDB().PingContext(context.Background()); err == nil {
			t.Fatal("reader pool open after Close")
		}
		if err := s.DB().PingContext(context.Background()); err == nil {
			t.Fatal("writer pool open after Close")
		}
		if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
			t.Fatalf("WAL left behind after concurrent Close (stat err %v)", err)
		}
	}
}

// Sustained concurrent writers and readers on a WAL file: no lock errors, and every balance
// snapshot taken from the reader pool conserves money.
func TestMixedLoadConservesLedgerWithoutLockErrors(t *testing.T) {
	runMixedLoadConservation(t, Options{ReadMaxOpenConns: 4})
}

func runMixedLoadConservation(t *testing.T, opts Options) {
	s, _ := openFileStore(t, opts)
	f := seedLedgerGroup(t, s, 5)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var (
		idsMu       sync.Mutex
		expenseIDs  []string
		settleIDs   []string
		lockErrs    atomic.Int64
		writes      atomic.Int64
		snapshots   atomic.Int64
		failuresMu  sync.Mutex
		failures    []string
		stop        = make(chan struct{})
		writerGroup sync.WaitGroup
		readerGroup sync.WaitGroup
	)
	fail := func(format string, args ...any) {
		failuresMu.Lock()
		defer failuresMu.Unlock()
		if len(failures) < 20 {
			failures = append(failures, fmt.Sprintf(format, args...))
		}
	}
	record := func(op string, err error) {
		switch {
		case err == nil:
		case isLockErr(err):
			lockErrs.Add(1)
			fail("%s: lock error: %v", op, err)
		case isExpectedRaceErr(err):
		default:
			fail("%s: %v", op, err)
		}
	}
	pick := func(rng *rand.Rand, ids *[]string) string {
		idsMu.Lock()
		defer idsMu.Unlock()
		if len(*ids) == 0 {
			return ""
		}
		return (*ids)[rng.IntN(len(*ids))]
	}
	add := func(ids *[]string, id string) {
		idsMu.Lock()
		*ids = append(*ids, id)
		idsMu.Unlock()
	}

	const writers, opsPerWriter, readers = 3, 40, 6
	for w := 0; w < writers; w++ {
		writerGroup.Add(1)
		go func() {
			defer writerGroup.Done()
			rng := rand.New(rand.NewPCG(uint64(w), 99))
			for i := 0; i < opsPerWriter; i++ {
				switch op := rng.IntN(7); op {
				case 0, 1:
					cur := []string{"USD", "EUR"}[rng.IntN(2)]
					exp, err := s.CreateExpense(ctx, f.exactExpense(rng, cur))
					record("create expense", err)
					if err == nil {
						add(&expenseIDs, exp.ID)
					}
				case 2:
					detail, err := s.CreateItemizedExpense(ctx, f.itemizedInput(rng))
					record("create itemized", err)
					if err == nil {
						add(&expenseIDs, detail.Expense.ID)
					}
				case 3:
					id := pick(rng, &expenseIDs)
					if id == "" {
						continue
					}
					existing, err := s.GetExpense(ctx, id, false)
					if err != nil {
						record("get for update", err)
						continue
					}
					if existing.SplitType != domain.SplitTypeExact {
						continue
					}
					amount := int64(100 + rng.IntN(100_000))
					existing.PaidAmountMinor, existing.SettleAmountMinor = amount, amount
					existing.Splits = exactSplits(amount, f.memberIDs)
					_, err = s.UpdateExpense(ctx, existing)
					record("update expense", err)
				case 4:
					id := pick(rng, &expenseIDs)
					if id == "" || rng.IntN(3) != 0 {
						continue
					}
					record("delete expense", s.SoftDeleteExpense(ctx, id))
				case 5:
					id := pick(rng, &expenseIDs)
					if id == "" {
						continue
					}
					stl, err := s.CreateSettlement(ctx, CreateSettlementInput{
						GroupID:       f.groupID,
						ExpenseID:     id,
						FromMemberID:  f.memberIDs[rng.IntN(len(f.memberIDs))],
						PaymentMethod: domain.PaymentMethodCash,
						CreatedBy:     f.userIDs[0],
					})
					if errors.Is(err, ErrSettlementSelfPayment) || errors.Is(err, ErrSettlementFieldMismatch) {
						continue // the payer was picked as the sender
					}
					record("create settlement", err)
					if err == nil {
						add(&settleIDs, stl.ID)
					}
				case 6:
					id := pick(rng, &settleIDs)
					if id == "" {
						continue
					}
					_, err := s.VoidSettlement(ctx, id)
					record("void settlement", err)
				}
				writes.Add(1)
			}
		}()
	}

	for r := 0; r < readers; r++ {
		readerGroup.Add(1)
		go func() {
			defer readerGroup.Done()
			rng := rand.New(rand.NewPCG(uint64(r), 7))
			for {
				select {
				case <-stop:
					return
				default:
				}
				switch rng.IntN(4) {
				case 0, 1:
					b, err := balanceSnapshot(ctx, s.ReadDB(), f.groupID)
					record("balance snapshot", err)
					if err == nil {
						snapshots.Add(1)
						if cerr := checkConservation(b); cerr != nil {
							fail("concurrent snapshot: %v", cerr)
						}
					}
				case 2:
					_, err := s.ListExpenses(ctx, f.groupID, ExpenseFilter{})
					record("list expenses", err)
				case 3:
					if id := pick(rng, &expenseIDs); id != "" {
						_, err := s.GetItemizedExpenseDetail(ctx, id)
						if errors.Is(err, ErrNotItemizedExpense) {
							err = nil
						}
						record("expense detail", err)
					}
				}
			}
		}()
	}

	writerGroup.Wait()
	close(stop)
	readerGroup.Wait()

	for _, msg := range failures {
		t.Error(msg)
	}
	if n := lockErrs.Load(); n != 0 {
		t.Errorf("%d lock errors", n)
	}
	if snapshots.Load() == 0 || writes.Load() == 0 {
		t.Fatalf("load did not run: %d writes, %d snapshots", writes.Load(), snapshots.Load())
	}
	for name, db := range map[string]*sql.DB{"reader": s.ReadDB(), "writer": s.DB()} {
		b, err := balanceSnapshot(context.Background(), db, f.groupID)
		if err != nil {
			t.Fatalf("final %s snapshot: %v", name, err)
		}
		if err := checkConservation(b); err != nil {
			t.Errorf("final %s snapshot: %v", name, err)
		}
	}
	t.Logf("writes=%d snapshots=%d", writes.Load(), snapshots.Load())
}
