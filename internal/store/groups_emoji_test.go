package store

import (
	"context"
	"errors"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestGroupEmojiPersistenceAndValidation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	aliceID := NewID("usr")
	bobID := NewID("usr")
	for _, u := range []struct {
		id, name, email string
	}{
		{aliceID, "Alice", "alice@example.com"},
		{bobID, "Bob", "bob@example.com"},
	} {
		if _, err := st.DB().ExecContext(
			ctx,
			`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hash')`,
			u.id, u.name, u.email,
		); err != nil {
			t.Fatalf("seed user %s: %v", u.name, err)
		}
	}

	// 1. Create group without emoji (defaults to "").
	emptyGrp, _, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:          aliceID,
		UserName:        "Alice",
		Name:            "Auto Emoji Group",
		DefaultCurrency: "USD",
	})
	if err != nil {
		t.Fatalf("CreateGroup empty emoji: %v", err)
	}
	if emptyGrp.Emoji != "" {
		t.Fatalf("expected empty emoji, got %q", emptyGrp.Emoji)
	}

	// 2. Create groups with single-rune, variation-selector, flag, ZWJ, and padded emojis.
	emojiCases := []struct {
		in   string
		want string
	}{
		{in: "  🗼  ", want: "🗼"},
		{in: "🇯🇵", want: "🇯🇵"},
		{in: "🏝️", want: "🏝️"},
		{in: "👨‍👩‍👧‍👦", want: "👨‍👩‍👧‍👦"},
	}

	var firstGrp *domain.Group
	for i, tc := range emojiCases {
		grp, _, err := st.CreateGroup(ctx, CreateGroupInput{
			UserID:          aliceID,
			UserName:        "Alice",
			Name:            "Trip",
			Emoji:           tc.in,
			DefaultCurrency: "USD",
		})
		if err != nil {
			t.Fatalf("CreateGroup[%d] (%q): %v", i, tc.in, err)
		}
		if grp.Emoji != tc.want {
			t.Fatalf("CreateGroup[%d] emoji = %q, want %q", i, grp.Emoji, tc.want)
		}
		if i == 0 {
			firstGrp = grp
		}

		// Verify GetGroup, GetGroupByInviteToken, LoadGroupSummary return persisted emoji.
		got, err := st.GetGroup(ctx, grp.ID)
		if err != nil {
			t.Fatalf("GetGroup: %v", err)
		}
		if got.Emoji != tc.want {
			t.Fatalf("GetGroup emoji = %q, want %q", got.Emoji, tc.want)
		}

		byTok, err := st.GetGroupByInviteToken(ctx, grp.InviteToken)
		if err != nil {
			t.Fatalf("GetGroupByInviteToken: %v", err)
		}
		if byTok.Emoji != tc.want {
			t.Fatalf("GetGroupByInviteToken emoji = %q, want %q", byTok.Emoji, tc.want)
		}

		summary, err := st.LoadGroupSummary(ctx, grp.ID)
		if err != nil {
			t.Fatalf("LoadGroupSummary: %v", err)
		}
		if summary.Emoji != tc.want {
			t.Fatalf("LoadGroupSummary emoji = %q, want %q", summary.Emoji, tc.want)
		}
	}

	// Verify ListGroupsForUser and LoadUserGroups include emoji.
	listed, err := st.ListGroupsForUser(ctx, aliceID)
	if err != nil {
		t.Fatalf("ListGroupsForUser: %v", err)
	}
	foundFirst := false
	for _, g := range listed {
		if g.ID == firstGrp.ID {
			foundFirst = true
			if g.Emoji != "🗼" {
				t.Fatalf("ListGroupsForUser emoji = %q, want 🗼", g.Emoji)
			}
		}
	}
	if !foundFirst {
		t.Fatalf("expected group %s in ListGroupsForUser", firstGrp.ID)
	}

	userGroups, err := st.LoadUserGroups(ctx, aliceID)
	if err != nil {
		t.Fatalf("LoadUserGroups: %v", err)
	}
	foundFirst = false
	for _, g := range userGroups {
		if g.ID == firstGrp.ID {
			foundFirst = true
			if g.Emoji != "🗼" {
				t.Fatalf("LoadUserGroups emoji = %q, want 🗼", g.Emoji)
			}
		}
	}
	if !foundFirst {
		t.Fatalf("expected group %s in LoadUserGroups", firstGrp.ID)
	}

	// Verify JoinGroupAsNewMember scans emoji via getGroupByTokenTx.
	joinedGrp, _, _, err := st.JoinGroupAsNewMember(ctx, firstGrp.InviteToken, bobID, "Bob", false)
	if err != nil {
		t.Fatalf("JoinGroupAsNewMember: %v", err)
	}
	if joinedGrp.Emoji != "🗼" {
		t.Fatalf("JoinGroupAsNewMember group emoji = %q, want 🗼", joinedGrp.Emoji)
	}

	// 3. Partial UpdateGroup (name only) preserves existing emoji.
	renamed := "Tokyo Trip"
	updated, err := st.UpdateGroup(ctx, firstGrp.ID, GroupPatch{Name: &renamed})
	if err != nil {
		t.Fatalf("UpdateGroup name only: %v", err)
	}
	if updated.Emoji != "🗼" {
		t.Fatalf("expected emoji preserved after name-only update, got %q", updated.Emoji)
	}

	// Update emoji to flag, then clear back to "".
	flagEmoji := "🇯🇵"
	updated, err = st.UpdateGroup(ctx, firstGrp.ID, GroupPatch{Emoji: &flagEmoji})
	if err != nil {
		t.Fatalf("UpdateGroup emoji flag: %v", err)
	}
	if updated.Emoji != "🇯🇵" {
		t.Fatalf("expected emoji 🇯🇵, got %q", updated.Emoji)
	}

	clearEmoji := ""
	updated, err = st.UpdateGroup(ctx, firstGrp.ID, GroupPatch{Emoji: &clearEmoji})
	if err != nil {
		t.Fatalf("UpdateGroup clear emoji: %v", err)
	}
	if updated.Emoji != "" {
		t.Fatalf("expected cleared emoji \"\", got %q", updated.Emoji)
	}

	// 4. Reject invalid emojis on CreateGroup and UpdateGroup.
	invalidEmojis := []string{
		"too many chars here",
		"123456789",
		"🗼\n",
		"\t🗼",
		"🗼\x00",
		"🗼\x7f",
	}
	for _, bad := range invalidEmojis {
		if _, _, err := st.CreateGroup(ctx, CreateGroupInput{
			UserID:          aliceID,
			UserName:        "Alice",
			Name:            "Bad Emoji",
			Emoji:           bad,
			DefaultCurrency: "USD",
		}); !errors.Is(err, ErrInvalidEmoji) {
			t.Fatalf("CreateGroup(%q) err = %v, want ErrInvalidEmoji", bad, err)
		}

		badCopy := bad
		if _, err := st.UpdateGroup(ctx, firstGrp.ID, GroupPatch{Emoji: &badCopy}); !errors.Is(err, ErrInvalidEmoji) {
			t.Fatalf("UpdateGroup(%q) err = %v, want ErrInvalidEmoji", bad, err)
		}
	}

	// 5. CreateReceiptFirstExpense auto-created group persists emoji & rejects invalid emoji.
	rfRes, err := st.CreateReceiptFirstExpense(ctx, CreateReceiptFirstExpenseInput{
		GroupName: "Izakaya Night",
		GroupEmoji: "🍜",
		UserID:    aliceID,
		UserName:  "Alice",
		Title:     "Ramen",
		Currency:  "USD",
		Items: []ExpenseItemInput{
			{Description: "Tonkotsu", Quantity: 1, AmountMinor: 1800},
		},
	})
	if err != nil {
		t.Fatalf("CreateReceiptFirstExpense with emoji: %v", err)
	}
	if rfRes.Group.Emoji != "🍜" {
		t.Fatalf("CreateReceiptFirstExpense group emoji = %q, want 🍜", rfRes.Group.Emoji)
	}
	reloadedRF, err := st.GetGroup(ctx, rfRes.Group.ID)
	if err != nil {
		t.Fatalf("GetGroup receipt-first: %v", err)
	}
	if reloadedRF.Emoji != "🍜" {
		t.Fatalf("reloaded receipt-first group emoji = %q, want 🍜", reloadedRF.Emoji)
	}

	if _, err := st.CreateReceiptFirstExpense(ctx, CreateReceiptFirstExpenseInput{
		GroupName:  "Bad Emoji",
		GroupEmoji: "invalid\nemoji",
		UserID:     aliceID,
		UserName:   "Alice",
		Title:      "Ramen",
		Currency:   "USD",
		Items: []ExpenseItemInput{
			{Description: "Tonkotsu", Quantity: 1, AmountMinor: 1800},
		},
	}); !errors.Is(err, ErrInvalidEmoji) {
		t.Fatalf("CreateReceiptFirstExpense invalid emoji err = %v, want ErrInvalidEmoji", err)
	}
}
