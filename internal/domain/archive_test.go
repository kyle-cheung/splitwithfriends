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
			name:        "explicit true overrides recent expense",
			choice:      boolPtr(true),
			lastExpense: &recentExpense,
			memberSince: base,
			now:         exact45,
			want:        true,
		},
		{
			name:        "explicit false overrides quiet group",
			choice:      boolPtr(false),
			lastExpense: &olderExpense,
			memberSince: base,
			now:         base.Add(365 * 24 * time.Hour),
			want:        false,
		},
		{
			name:        "no expenses, 1s before 45d -> active",
			choice:      nil,
			lastExpense: nil,
			memberSince: base,
			now:         justBefore45,
			want:        false,
		},
		{
			name:        "no expenses, at 45d -> archived",
			choice:      nil,
			lastExpense: nil,
			memberSince: base,
			now:         exact45,
			want:        true,
		},
		{
			name:        "lastExpense older than memberSince uses memberSince",
			choice:      nil,
			lastExpense: &olderExpense,
			memberSince: base,
			now:         justBefore45,
			want:        false,
		},
		{
			name:        "lastExpense newer than memberSince, 1s before 45d -> active",
			choice:      nil,
			lastExpense: &newerExpenseNonUTC,
			memberSince: baseNonUTC,
			now:         newerExpense.Add(GroupAutoArchiveAfter).Add(-time.Second),
			want:        false,
		},
		{
			name:        "lastExpense newer than memberSince, at 45d -> archived",
			choice:      nil,
			lastExpense: &newerExpenseNonUTC,
			memberSince: baseNonUTC,
			now:         newerExpense.Add(GroupAutoArchiveAfter),
			want:        true,
		},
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
