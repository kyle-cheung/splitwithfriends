package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func seedArchiveUser(t *testing.T, st *Store, id, name, email string) {
	t.Helper()
	if _, err := st.DB().Exec(
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hash')`,
		id, name, email,
	); err != nil {
		t.Fatalf("seed user %s: %v", id, err)
	}
}

func TestMigration009_UpgradeAndIdempotency(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pre009.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := raw.Exec(query); err != nil {
			t.Fatalf("exec %.60q: %v", query, err)
		}
	}

	exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
	for _, name := range []string{
		"001_init.sql",
		"002_fx_rates.sql",
		"003_itemized_expenses.sql",
		"004_expense_audit_events.sql",
		"005_group_emoji.sql",
		"006_oauth_identities.sql",
		"007_user_default_currency.sql",
		"008_payment_per_expense.sql",
	} {
		content, err := fs.ReadFile(migrationsFS, "migrations/"+name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		exec(string(content))
		exec(`INSERT INTO schema_migrations (version) VALUES ('` + name + `')`)
	}

	exec(`INSERT INTO users (id, name, email, password_hash) VALUES ('u_alice', 'Alice', 'alice@example.com', 'x'), ('u_bob', 'Bob', 'bob@example.com', 'x')`)
	exec(`INSERT INTO groups (id, name, invite_token, created_by) VALUES ('g_trip', 'Trip', 'inv_009', 'u_alice')`)
	exec(`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at) VALUES
		('m_alice', 'g_trip', 'u_alice', 'Alice', 'owner', 'group', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'),
		('m_bob', 'g_trip', 'u_bob', 'Bob', 'member', 'group', '2026-01-02T00:00:00Z', '2026-01-02T00:00:00Z'),
		('m_placeholder', 'g_trip', NULL, 'Charlie', 'member', 'group', '2026-01-03T00:00:00Z', NULL)`)

	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	// Open upgrades the pre-009 DB with 009_group_member_archived.sql.
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open upgraded db: %v", err)
	}

	ctx := context.Background()
	for _, uid := range []string{"u_alice", "u_bob"} {
		state, err := st.GetGroupArchiveState(ctx, "g_trip", uid)
		if err != nil {
			t.Fatalf("GetGroupArchiveState(%s): %v", uid, err)
		}
		if state.Choice != nil {
			t.Errorf("expected nil archive choice for pre-009 member %s, got %v", uid, *state.Choice)
		}
	}

	// Placeholder also defaults to NULL.
	var placeholderArchived sql.NullInt64
	if err := st.DB().QueryRow(`SELECT archived FROM group_members WHERE id = 'm_placeholder'`).Scan(&placeholderArchived); err != nil {
		t.Fatalf("query placeholder archived: %v", err)
	}
	if placeholderArchived.Valid {
		t.Errorf("expected placeholder archived to be NULL, got %d", placeholderArchived.Int64)
	}

	// CHECK constraint rejects values outside {NULL, 0, 1}.
	if _, err := st.DB().Exec(`UPDATE group_members SET archived = 2 WHERE id = 'm_alice'`); err == nil {
		t.Fatalf("expected CHECK constraint to reject archived=2")
	}
	if _, err := st.DB().Exec(`UPDATE group_members SET archived = -1 WHERE id = 'm_alice'`); err == nil {
		t.Fatalf("expected CHECK constraint to reject archived=-1")
	}

	if err := st.Close(); err != nil {
		t.Fatalf("close upgraded db: %v", err)
	}

	// Re-open to verify migration 009 is idempotent.
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open db after 009: %v", err)
	}
	defer st2.Close()

	var recorded int
	if err := st2.DB().QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = '009_group_member_archived.sql'`).Scan(&recorded); err != nil {
		t.Fatalf("check 009 migration record: %v", err)
	}
	if recorded != 1 {
		t.Errorf("expected 009_group_member_archived.sql recorded once, got %d", recorded)
	}
}

func TestGetGroupArchiveState_DeletedNewestExpenseStillCounts(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	seedArchiveUser(t, st, "usr_alice", "Alice", "alice@example.com")

	grp, members, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:             "usr_alice",
		UserName:           "Alice",
		Name:               "Dinner Club",
		DefaultCurrency:    "USD",
		InitialMemberNames: []string{"Bob"},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	aliceMem := members[0].ID

	olderCreated := "2026-01-10T10:00:00Z"
	newerCreated := "2026-02-20T18:30:00Z"

	if _, err := st.DB().Exec(
		`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, split_scope, expense_date, created_by, created_at, updated_at)
		 VALUES
		   ('exp_old', ?, 'Old Lunch', 'USD', 2000, 'USD', 2000, ?, 'equal', 'all_group', '2026-01-10', 'usr_alice', ?, ?),
		   ('exp_new', ?, 'New Dinner', 'USD', 4000, 'USD', 4000, ?, 'equal', 'all_group', '2026-02-20', 'usr_alice', ?, ?)`,
		grp.ID, aliceMem, olderCreated, olderCreated,
		grp.ID, aliceMem, newerCreated, newerCreated,
	); err != nil {
		t.Fatalf("insert expenses: %v", err)
	}

	// Soft-delete the newer expense.
	if _, err := st.DB().Exec(`UPDATE expenses SET deleted_at = '2026-02-21T00:00:00Z' WHERE id = 'exp_new'`); err != nil {
		t.Fatalf("soft delete newest expense: %v", err)
	}

	state, err := st.GetGroupArchiveState(ctx, grp.ID, "usr_alice")
	if err != nil {
		t.Fatalf("GetGroupArchiveState: %v", err)
	}
	want := time.Date(2026, 2, 20, 18, 30, 0, 0, time.UTC)
	if state.LastExpenseAt == nil || !state.LastExpenseAt.Equal(want) {
		t.Fatalf("LastExpenseAt = %v, want %v (soft-deleted newest expense must still count)", state.LastExpenseAt, want)
	}

	// Soft-delete the older expense too (now ALL expenses are soft-deleted): newest deleted expense still counts.
	if _, err := st.DB().Exec(`UPDATE expenses SET deleted_at = '2026-02-21T00:00:00Z' WHERE id = 'exp_old'`); err != nil {
		t.Fatalf("soft delete old expense: %v", err)
	}
	state, err = st.GetGroupArchiveState(ctx, grp.ID, "usr_alice")
	if err != nil {
		t.Fatalf("GetGroupArchiveState all deleted: %v", err)
	}
	if state.LastExpenseAt == nil || !state.LastExpenseAt.Equal(want) {
		t.Fatalf("LastExpenseAt (all deleted) = %v, want %v", state.LastExpenseAt, want)
	}
}

func TestGetGroupArchiveState_MixedTimestampFormats(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	seedArchiveUser(t, st, "usr_alice", "Alice", "alice@example.com")

	grp, members, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:          "usr_alice",
		UserName:        "Alice",
		Name:            "Mixed Timestamps",
		DefaultCurrency: "USD",
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	aliceMem := members[0].ID

	// Lexicographically '2026-03-01T08:00:00Z' > '2026-03-01 15:30:00' because 'T' > ' ',
	// but chronologically 15:30:00 UTC is newer. datetime(e.created_at) must pick 15:30:00.
	if _, err := st.DB().Exec(
		`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, split_scope, expense_date, created_by, created_at, updated_at)
		 VALUES
		   ('exp_rfc', ?, 'RFC3339 Earlier', 'USD', 1000, 'USD', 1000, ?, 'equal', 'all_group', '2026-03-01', 'usr_alice', '2026-03-01T08:00:00Z', '2026-03-01T08:00:00Z'),
		   ('exp_sql', ?, 'SQLite Later', 'USD', 1000, 'USD', 1000, ?, 'equal', 'all_group', '2026-03-01', 'usr_alice', '2026-03-01 15:30:00', '2026-03-01 15:30:00')`,
		grp.ID, aliceMem, grp.ID, aliceMem,
	); err != nil {
		t.Fatalf("insert mixed timestamp expenses: %v", err)
	}

	state, err := st.GetGroupArchiveState(ctx, grp.ID, "usr_alice")
	if err != nil {
		t.Fatalf("GetGroupArchiveState: %v", err)
	}
	want := time.Date(2026, 3, 1, 15, 30, 0, 0, time.UTC)
	if state.LastExpenseAt == nil || !state.LastExpenseAt.Equal(want) {
		t.Fatalf("LastExpenseAt = %v, want %v", state.LastExpenseAt, want)
	}

	// Now add an RFC3339 timestamp with a timezone offset that is later in UTC (21:00+02:00 = 19:00Z).
	if _, err := st.DB().Exec(
		`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, split_scope, expense_date, created_by, created_at, updated_at)
		 VALUES ('exp_offset', ?, 'Offset Latest', 'USD', 1000, 'USD', 1000, ?, 'equal', 'all_group', '2026-03-01', 'usr_alice', '2026-03-01T21:00:00+02:00', '2026-03-01T21:00:00+02:00')`,
		grp.ID, aliceMem,
	); err != nil {
		t.Fatalf("insert offset expense: %v", err)
	}

	state, err = st.GetGroupArchiveState(ctx, grp.ID, "usr_alice")
	if err != nil {
		t.Fatalf("GetGroupArchiveState with offset: %v", err)
	}
	wantOffset := time.Date(2026, 3, 1, 19, 0, 0, 0, time.UTC)
	if state.LastExpenseAt == nil || !state.LastExpenseAt.Equal(wantOffset) {
		t.Fatalf("LastExpenseAt (offset) = %v, want %v", state.LastExpenseAt, wantOffset)
	}
}

func TestGetGroupArchiveState_ClaimingOldPlaceholderUsesClaimedAt(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	seedArchiveUser(t, st, "usr_alice", "Alice", "alice@example.com")
	seedArchiveUser(t, st, "usr_bob", "Bob", "bob@example.com")

	grp, members, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:             "usr_alice",
		UserName:           "Alice",
		Name:               "Old Trip",
		DefaultCurrency:    "USD",
		InitialMemberNames: []string{"Bob Seat"},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	bobSeat := members[1]

	// Backdate the placeholder seat's joined_at to 120 days ago while claimed_at stays NULL.
	oldTime := time.Now().UTC().Add(-120 * 24 * time.Hour).Truncate(time.Second)
	if _, err := st.DB().Exec(
		`UPDATE group_members SET joined_at = ? WHERE id = ?`,
		oldTime.Format(time.RFC3339),
		bobSeat.ID,
	); err != nil {
		t.Fatalf("backdate placeholder joined_at: %v", err)
	}

	beforeClaim := time.Now().UTC().Add(-2 * time.Second)
	_, claimed, err := st.JoinGroupClaimSeat(ctx, grp.InviteToken, "usr_bob", bobSeat.ID)
	if err != nil {
		t.Fatalf("JoinGroupClaimSeat: %v", err)
	}
	if claimed.ClaimedAt == nil {
		t.Fatalf("expected claimed_at to be populated")
	}

	state, err := st.GetGroupArchiveState(ctx, grp.ID, "usr_bob")
	if err != nil {
		t.Fatalf("GetGroupArchiveState: %v", err)
	}
	if state.MemberSince.Before(beforeClaim) {
		t.Fatalf("MemberSince = %v, expected recent claimed_at >= %v (not old joined_at %v)", state.MemberSince, beforeClaim, oldTime)
	}
	if !state.MemberSince.Equal(*claimed.ClaimedAt) {
		t.Fatalf("MemberSince = %v, want claimed_at = %v", state.MemberSince, *claimed.ClaimedAt)
	}
	if domain.GroupArchived(state.Choice, state.LastExpenseAt, state.MemberSince, time.Now().UTC()) {
		t.Fatalf("expected freshly claimed old seat to be active, got archived")
	}
}

func TestReleaseSeat_ClearsArchivedChoice(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	seedArchiveUser(t, st, "usr_alice", "Alice", "alice@example.com")
	seedArchiveUser(t, st, "usr_bob", "Bob", "bob@example.com")
	seedArchiveUser(t, st, "usr_charlie", "Charlie", "charlie@example.com")

	grp, members, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:             "usr_alice",
		UserName:           "Alice",
		Name:               "Roommates",
		DefaultCurrency:    "USD",
		InitialMemberNames: []string{"Guest Seat"},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	seatID := members[1].ID

	if _, _, err := st.JoinGroupClaimSeat(ctx, grp.InviteToken, "usr_bob", seatID); err != nil {
		t.Fatalf("bob claim seat: %v", err)
	}

	if err := st.SetMemberArchived(ctx, grp.ID, "usr_bob", true); err != nil {
		t.Fatalf("bob set archived: %v", err)
	}
	bobState, err := st.GetGroupArchiveState(ctx, grp.ID, "usr_bob")
	if err != nil {
		t.Fatalf("get bob archive state: %v", err)
	}
	if bobState.Choice == nil || !*bobState.Choice {
		t.Fatalf("expected bob archive choice=true, got %v", bobState.Choice)
	}

	// Release Bob's seat; archived must be cleared to NULL.
	if err := st.ReleaseSeat(ctx, grp.ID, seatID); err != nil {
		t.Fatalf("ReleaseSeat: %v", err)
	}
	var archivedVal sql.NullInt64
	if err := st.DB().QueryRow(`SELECT archived FROM group_members WHERE id = ?`, seatID).Scan(&archivedVal); err != nil {
		t.Fatalf("query released seat archived: %v", err)
	}
	if archivedVal.Valid {
		t.Fatalf("expected released seat archived=NULL, got %d", archivedVal.Int64)
	}

	// Charlie claims the released seat and must start fresh with no archive choice.
	if _, _, err := st.JoinGroupClaimSeat(ctx, grp.InviteToken, "usr_charlie", seatID); err != nil {
		t.Fatalf("charlie claim seat: %v", err)
	}
	charlieState, err := st.GetGroupArchiveState(ctx, grp.ID, "usr_charlie")
	if err != nil {
		t.Fatalf("get charlie archive state: %v", err)
	}
	if charlieState.Choice != nil {
		t.Fatalf("expected charlie archive choice=nil after seat release, got %v", *charlieState.Choice)
	}
}

func TestSetAndGetArchiveState_RejectsNonMemberAndExpenseOnlyGuest(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	seedArchiveUser(t, st, "usr_alice", "Alice", "alice@example.com")
	seedArchiveUser(t, st, "usr_guest", "Guest", "guest@example.com")
	seedArchiveUser(t, st, "usr_stranger", "Stranger", "stranger@example.com")

	grp, _, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:          "usr_alice",
		UserName:        "Alice",
		Name:            "Private",
		DefaultCurrency: "USD",
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	// Insert an expense_only guest member.
	if _, err := st.DB().Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
		 VALUES ('mem_guest', ?, 'usr_guest', 'Guest', 'member', 'expense_only', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		grp.ID,
	); err != nil {
		t.Fatalf("insert expense_only guest: %v", err)
	}

	for _, uid := range []string{"usr_guest", "usr_stranger"} {
		if _, err := st.GetGroupArchiveState(ctx, grp.ID, uid); !errors.Is(err, ErrNotFound) {
			t.Errorf("GetGroupArchiveState(%s) err = %v, want ErrNotFound", uid, err)
		}
		if err := st.SetMemberArchived(ctx, grp.ID, uid, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("SetMemberArchived(%s) err = %v, want ErrNotFound", uid, err)
		}
	}
}
