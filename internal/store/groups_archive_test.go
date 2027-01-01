package store

import (
	"context"
	"database/sql"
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
