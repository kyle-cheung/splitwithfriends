package domain

import (
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

func TestGroupArchived(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	exact45 := base.Add(GroupAutoArchiveAfter)
	justBefore45 := exact45.Add(-time.Second)
	justAfter45 := exact45.Add(time.Second)

	olderExpense := base.Add(-20 * 24 * time.Hour)
	newerExpense := base.Add(10 * 24 * time.Hour)
	recentExpense := exact45.Add(-time.Second)

	nonUTC := time.FixedZone("UTC+2", 2*3600)
	baseNonUTC := base.In(nonUTC)
	newerExpenseNonUTC := newerExpense.In(nonUTC)

	tests := []struct {
		name        string
		choice      *bool
		lastExpense *time.Time
		memberSince time.Time
		now         time.Time
		want        bool
	}{
		{
			name:        "no choice, no expenses, 44d23h59m59s -> active",
			choice:      nil,
			lastExpense: nil,
			memberSince: base,
			now:         justBefore45,
			want:        false,
		},
		{
			name:        "no choice, no expenses, exactly 45d0h0m0s -> archived",
			choice:      nil,
			lastExpense: nil,
			memberSince: base,
			now:         exact45,
			want:        true,
		},
		{
			name:        "no choice, no expenses, >45d -> archived",
			choice:      nil,
			lastExpense: nil,
			memberSince: base,
			now:         justAfter45,
			want:        true,
		},
		{
			name:        "explicit true overrides recent expense",
			choice:      boolPtr(true),
			lastExpense: &recentExpense,
			memberSince: base,
			now:         exact45,
			want:        true,
		},
		{
			name:        "explicit true overrides brand new group",
			choice:      boolPtr(true),
			lastExpense: nil,
			memberSince: base,
			now:         base,
			want:        true,
		},
		{
			name:        "explicit false overrides >45d quiet group with no expenses",
			choice:      boolPtr(false),
			lastExpense: nil,
			memberSince: base,
			now:         base.Add(365 * 24 * time.Hour),
			want:        false,
		},
		{
			name:        "explicit false overrides >45d quiet group with old expense",
			choice:      boolPtr(false),
			lastExpense: &olderExpense,
			memberSince: base,
			now:         base.Add(100 * 24 * time.Hour),
			want:        false,
		},
		{
			name:        "lastExpense older than memberSince uses memberSince (active before 45d)",
			choice:      nil,
			lastExpense: &olderExpense,
			memberSince: base,
			now:         justBefore45,
			want:        false,
		},
		{
			name:        "lastExpense older than memberSince uses memberSince (archived at 45d)",
			choice:      nil,
			lastExpense: &olderExpense,
			memberSince: base,
			now:         exact45,
			want:        true,
		},
		{
			name:        "lastExpense newer than memberSince uses lastExpense (active at memberSince+45d)",
			choice:      nil,
			lastExpense: &newerExpense,
			memberSince: base,
			now:         exact45,
			want:        false,
		},
		{
			name:        "lastExpense newer than memberSince uses lastExpense (active 1s before expense+45d)",
			choice:      nil,
			lastExpense: &newerExpense,
			memberSince: base,
			now:         newerExpense.Add(GroupAutoArchiveAfter).Add(-time.Second),
			want:        false,
		},
		{
			name:        "lastExpense newer than memberSince uses lastExpense (archived at expense+45d)",
			choice:      nil,
			lastExpense: &newerExpense,
			memberSince: base,
			now:         newerExpense.Add(GroupAutoArchiveAfter),
			want:        true,
		},
		{
			name:        "timezone agnostic comparison (active just before 45d)",
			choice:      nil,
			lastExpense: &newerExpenseNonUTC,
			memberSince: baseNonUTC,
			now:         newerExpense.Add(GroupAutoArchiveAfter).Add(-time.Second),
			want:        false,
		},
		{
			name:        "timezone agnostic comparison (archived at 45d)",
			choice:      nil,
			lastExpense: &newerExpenseNonUTC,
			memberSince: baseNonUTC,
			now:         newerExpense.Add(GroupAutoArchiveAfter),
			want:        true,
		},
	}

	if GroupAutoArchiveDays != 45 {
		t.Fatalf("expected GroupAutoArchiveDays=45, got %d", GroupAutoArchiveDays)
	}
	if GroupAutoArchiveAfter != 45*24*time.Hour {
		t.Fatalf("expected GroupAutoArchiveAfter=45d, got %v", GroupAutoArchiveAfter)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := GroupArchived(tc.choice, tc.lastExpense, tc.memberSince, tc.now)
			if got != tc.want {
				t.Errorf("GroupArchived() = %v, want %v", got, tc.want)
			}
		})
	}
}
