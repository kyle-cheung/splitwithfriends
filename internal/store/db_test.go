package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenPragmasAndMigrationsIdempotent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "dir", "split.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	// Verify WAL mode on file-backed DB.
	var journalMode string
	if err := s.DB().QueryRow(`PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Errorf("expected journal_mode=wal, got %q", journalMode)
	}

	// Verify foreign_keys=ON.
	var fk int
	if err := s.DB().QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Errorf("expected foreign_keys=1, got %d", fk)
	}

	// Verify busy_timeout=5000.
	var busyTimeout int
	if err := s.DB().QueryRow(`PRAGMA busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("expected busy_timeout=5000, got %d", busyTimeout)
	}

	// Verify all required tables exist (exact 16 tables in v2 schema).
	expectedTables := []string{
		"schema_migrations",
		"users",
		"sessions",
		"api_tokens",
		"idempotency_keys",
		"groups",
		"group_members",
		"expenses",
		"expense_splits",
		"settlements",
		"settlement_splits",
		"fx_rates",
		"expense_items",
		"expense_item_claims",
		"expense_receipts",
		"expense_share_grants",
		"user_identities",
	}
	for _, tbl := range expectedTables {
		var count int
		err := s.DB().QueryRow(
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`,
			tbl,
		).Scan(&count)
		if err != nil {
			t.Fatalf("check table %s: %v", tbl, err)
		}
		if count != 1 {
			t.Errorf("expected table %s to exist", tbl)
		}
	}

	var totalUserTables int
	if err := s.DB().QueryRow(
		`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`,
	).Scan(&totalUserTables); err != nil {
		t.Fatalf("count user tables: %v", err)
	}
	if totalUserTables != len(expectedTables) {
		t.Errorf("expected %d tables, got %d", len(expectedTables), totalUserTables)
	}

	// Verify removed v1 tables do not exist.
	for _, removed := range []string{"expense_item_allocations", "expense_item_allocation_members", "expense_share_links"} {
		var count int
		if err := s.DB().QueryRow(
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`,
			removed,
		).Scan(&count); err != nil {
			t.Fatalf("check removed table %s: %v", removed, err)
		}
		if count != 0 {
			t.Errorf("expected v1 table %s to be removed", removed)
		}
	}

	// Verify all required indexes exist.
	expectedIndexes := []string{
		"idx_group_members_group_id",
		"idx_group_members_user_id",
		"idx_expenses_group_date",
		"idx_expense_splits_member_id",
		"idx_settlements_group_created",
		"idx_sessions_user_id",
		"idx_fx_rates_pair_date",
		"idx_expense_items_expense_pos",
		"idx_expense_item_claims_member_id",
		"idx_expense_receipts_expense_id",
		"idx_expense_receipts_group_id",
		"idx_expense_share_grants_member_id",
		"idx_user_identities_user_id",
	}
	for _, idx := range expectedIndexes {
		var count int
		err := s.DB().QueryRow(
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'index' AND name = ?`,
			idx,
		).Scan(&count)
		if err != nil {
			t.Fatalf("check index %s: %v", idx, err)
		}
		if count != 1 {
			t.Errorf("expected index %s to exist", idx)
		}
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Re-open same DB to verify migrations are idempotent.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	defer s2.Close()

	var migrationCount int
	if err := s2.DB().QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if migrationCount != 4 {
		t.Errorf("expected 4 recorded migrations, got %d", migrationCount)
	}
}

func TestSchemaConstraintsAndForeignKeys(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open memory DB failed: %v", err)
	}
	defer s.Close()

	db := s.DB()

	// Insert user, group, two members (one registered, one placeholder with NULL user_id),
	// an expense, splits, settlement, and settlement_split.
	userID := NewID("usr")
	groupID := NewID("grp")
	member1ID := NewID("mem")
	member2ID := NewID("mem")
	member3ID := NewID("mem")
	expenseID := NewID("exp")
	settlementID := NewID("stl")

	if _, err := db.Exec(
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, ?)`,
		userID, "Alice", "alice@example.com", "hashed",
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if _, err := db.Exec(
		`INSERT INTO groups (id, name, invite_token, created_by) VALUES (?, ?, ?, ?)`,
		groupID, "Tokyo Trip", "inv_token_123", userID,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}

	// Owner with user_id
	if _, err := db.Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, ?, ?, ?)`,
		member1ID, groupID, userID, "Alice", "owner",
	); err != nil {
		t.Fatalf("insert member1: %v", err)
	}

	// Multiple unclaimed placeholder members (user_id IS NULL) must be allowed.
	if _, err := db.Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, NULL, ?, ?)`,
		member2ID, groupID, "Bob", "member",
	); err != nil {
		t.Fatalf("insert placeholder member2: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, NULL, ?, ?)`,
		member3ID, groupID, "Charlie", "member",
	); err != nil {
		t.Fatalf("insert placeholder member3: %v", err)
	}

	// Duplicate (group_id, user_id) must fail.
	if _, err := db.Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, ?, ?, ?)`,
		NewID("mem"), groupID, userID, "Alice Dup", "member",
	); err == nil {
		t.Fatalf("expected duplicate (group_id, user_id) to fail")
	}

	// Invalid split_type CHECK constraint must fail.
	if _, err := db.Exec(
		`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, expense_date, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("exp"), groupID, "Bad Split", "USD", 1000, "USD", 1000, member1ID, "invalid", "2026-01-01", userID,
	); err == nil {
		t.Fatalf("expected invalid split_type to fail CHECK constraint")
	}

	// Valid expense & splits.
	if _, err := db.Exec(
		`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, expense_date, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		expenseID, groupID, "Ramen", "JPY", 3000, "USD", 2000, member1ID, "equal", "2026-01-01", userID,
	); err != nil {
		t.Fatalf("insert expense: %v", err)
	}

	if _, err := db.Exec(
		`INSERT INTO expense_splits (expense_id, member_id, share_minor, settled_minor) VALUES (?, ?, ?, ?)`,
		expenseID, member2ID, 1000, 500,
	); err != nil {
		t.Fatalf("insert expense_split: %v", err)
	}

	// settled_minor > share_minor must fail CHECK constraint.
	if _, err := db.Exec(
		`INSERT INTO expense_splits (expense_id, member_id, share_minor, settled_minor) VALUES (?, ?, ?, ?)`,
		expenseID, member3ID, 1000, 1001,
	); err == nil {
		t.Fatalf("expected settled_minor > share_minor to fail CHECK constraint")
	}

	// Valid settlement and settlement_split.
	if _, err := db.Exec(
		`INSERT INTO settlements (id, group_id, from_member_id, to_member_id, currency, amount_minor, mode, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		settlementID, groupID, member2ID, member1ID, "USD", 500, "expense_split", userID,
	); err != nil {
		t.Fatalf("insert settlement: %v", err)
	}

	if _, err := db.Exec(
		`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor) VALUES (?, ?, ?, ?)`,
		settlementID, expenseID, member2ID, 500,
	); err != nil {
		t.Fatalf("insert settlement_split: %v", err)
	}

	// Composite FK on settlement_splits must reject non-existent (expense_id, member_id).
	if _, err := db.Exec(
		`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor) VALUES (?, ?, ?, ?)`,
		settlementID, expenseID, member3ID, 500,
	); err == nil {
		t.Fatalf("expected composite foreign key violation on settlement_splits")
	}

	// Verify user payment_method defaults and CHECK constraint.
	var userPM, userPH string
	if err := db.QueryRow(`SELECT payment_method, payment_handle FROM users WHERE id = ?`, userID).Scan(&userPM, &userPH); err != nil {
		t.Fatalf("select user payment fields: %v", err)
	}
	if userPM != "" || userPH != "" {
		t.Errorf("expected empty default payment fields on user, got %q / %q", userPM, userPH)
	}
	if _, err := db.Exec(`UPDATE users SET payment_method = 'etransfer', payment_handle = 'alice@example.com' WHERE id = ?`, userID); err != nil {
		t.Fatalf("update user payment fields: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET payment_method = 'crypto' WHERE id = ?`, userID); err == nil {
		t.Fatalf("expected invalid user payment_method to fail CHECK constraint")
	}

	// Verify settlement payment_method default ('cash') and CHECK constraint.
	var stlPM string
	if err := db.QueryRow(`SELECT payment_method FROM settlements WHERE id = ?`, settlementID).Scan(&stlPM); err != nil {
		t.Fatalf("select settlement payment_method: %v", err)
	}
	if stlPM != "cash" {
		t.Errorf("expected default settlement payment_method 'cash', got %q", stlPM)
	}
	if _, err := db.Exec(
		`INSERT INTO settlements (id, group_id, from_member_id, to_member_id, currency, amount_minor, mode, payment_method, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("stl"), groupID, member2ID, member1ID, "USD", 250, "partial", "venmo", userID,
	); err != nil {
		t.Fatalf("insert settlement with venmo payment_method: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO settlements (id, group_id, from_member_id, to_member_id, currency, amount_minor, mode, payment_method, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("stl"), groupID, member2ID, member1ID, "USD", 250, "partial", "", userID,
	); err == nil {
		t.Fatalf("expected empty settlement payment_method to fail CHECK constraint")
	}
}

func TestNewID(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		id := NewID("grp")
		if !strings.HasPrefix(id, "grp_") {
			t.Fatalf("expected grp_ prefix, got %q", id)
		}
		if len(id) != len("grp_")+16 {
			t.Fatalf("unexpected id length %d for %q", len(id), id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate ID generated: %q", id)
		}
		seen[id] = struct{}{}
	}

	bare := NewID("")
	if strings.Contains(bare, "_") && len(bare) != 16 {
		t.Fatalf("unexpected bare id: %q", bare)
	}
	if len(bare) != 16 {
		t.Fatalf("expected length 16 for bare id, got %d", len(bare))
	}
}

func TestDBBuildSQLiteDSNAndOpenVariants(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   ":memory:",
			want: "file::memory:?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
		},
		{
			in:   "file::memory:?cache=shared",
			want: "file::memory:?cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
		},
		{
			in:   "/tmp/split.db",
			want: "/tmp/split.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
		},
		{
			in:   "file:/tmp/split.db?mode=rwc",
			want: "file:/tmp/split.db?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(1)",
		},
		{
			in:   "/tmp/split.db?_pragma=busy_timeout(9000)&cache=shared",
			want: "/tmp/split.db?_pragma=busy_timeout(9000)&cache=shared&_pragma=foreign_keys(1)&_pragma=synchronous(1)",
		},
	}
	for _, tc := range cases {
		if got := buildSQLiteDSN(tc.in); got != tc.want {
			t.Errorf("buildSQLiteDSN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Verify file: URI with query params opens cleanly and enforces pragmas.
	uriPath := "file:" + filepath.Join(t.TempDir(), "uri_sub", "split.db") + "?mode=rwc"
	s, err := Open(uriPath)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", uriPath, err)
	}
	defer s.Close()

	var fk, busyTimeout, syncMode int
	if err := s.DB().QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if err := s.DB().QueryRow(`PRAGMA busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if err := s.DB().QueryRow(`PRAGMA synchronous;`).Scan(&syncMode); err != nil {
		t.Fatalf("read synchronous: %v", err)
	}
	if fk != 1 || busyTimeout != 5000 || syncMode != 1 {
		t.Fatalf("unexpected pragmas on URI open: fk=%d busy_timeout=%d synchronous=%d", fk, busyTimeout, syncMode)
	}
}

func TestDBPragmasSurviveCancelledQueries(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cancel_pragmas.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	db := s.DB()

	// Create a connection-scoped temp table on the initial connection so we can prove
	// that cancelling a mid-flight query actually discards the connection and opens a new one.
	if _, err := db.Exec(`CREATE TEMP TABLE _conn_marker (id INTEGER);`); err != nil {
		t.Fatalf("create temp marker table: %v", err)
	}

	for attempt := 0; attempt < 3; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		var count int64
		err := db.QueryRowContext(ctx, `
			WITH RECURSIVE cnt(x) AS (
				SELECT 1
				UNION ALL
				SELECT x + 1 FROM cnt WHERE x < 100000000
			)
			SELECT COUNT(*) FROM cnt;
		`).Scan(&count)
		cancel()
		if err == nil {
			t.Fatalf("attempt %d: expected cancelled query error, got nil (count=%d)", attempt, count)
		}

		// Verify connection was replaced (temp marker table should no longer exist after first cancel).
		if attempt == 0 {
			var markerCount int
			if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_temp_master WHERE type = 'table' AND name = '_conn_marker';`).Scan(&markerCount); err != nil {
				t.Fatalf("check temp marker table: %v", err)
			}
			if markerCount != 0 {
				t.Fatalf("expected cancelled query to replace pooled connection (temp table still existed)")
			}
		}

		var fk, busyTimeout, syncMode int
		if err := db.QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil {
			t.Fatalf("attempt %d: read foreign_keys: %v", attempt, err)
		}
		if err := db.QueryRow(`PRAGMA busy_timeout;`).Scan(&busyTimeout); err != nil {
			t.Fatalf("attempt %d: read busy_timeout: %v", attempt, err)
		}
		if err := db.QueryRow(`PRAGMA synchronous;`).Scan(&syncMode); err != nil {
			t.Fatalf("attempt %d: read synchronous: %v", attempt, err)
		}

		if fk != 1 {
			t.Fatalf("attempt %d: foreign_keys lost after cancelled query: got %d, want 1", attempt, fk)
		}
		if busyTimeout != 5000 {
			t.Fatalf("attempt %d: busy_timeout lost after cancelled query: got %d, want 5000", attempt, busyTimeout)
		}
		if syncMode != 1 {
			t.Fatalf("attempt %d: synchronous lost after cancelled query: got %d, want 1", attempt, syncMode)
		}
	}

	// Confirm foreign key enforcement still actively rejects orphaned child rows.
	if _, err := db.Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, NULL, ?, ?)`,
		NewID("mem"), "grp_nonexistent", "Orphan", "member",
	); err == nil {
		t.Fatalf("expected foreign key violation on orphan group_member insert after cancelled queries")
	}
}
