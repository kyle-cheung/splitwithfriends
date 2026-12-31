package domain

import "time"

const (
	// GroupAutoArchiveDays is the number of quiet days after which a group
	// without an explicit member archive choice is considered archived.
	GroupAutoArchiveDays = 45

	// GroupAutoArchiveAfter is the duration equivalent of GroupAutoArchiveDays.
	GroupAutoArchiveAfter = GroupAutoArchiveDays * 24 * time.Hour
)

// GroupStatus represents a group's active or archived state for a given member.
type GroupStatus string

const (
	GroupStatusActive   GroupStatus = "active"
	GroupStatusArchived GroupStatus = "archived"
)

// GroupArchived reports whether a group is archived for a member at time now.
//
// An explicit personal choice (choice != nil) always wins. Otherwise, the group
// is archived once GroupAutoArchiveAfter has elapsed since the later of
// memberSince and lastExpense.
func GroupArchived(choice *bool, lastExpense *time.Time, memberSince, now time.Time) bool {
	if choice != nil {
		return *choice
	}
	ref := memberSince
	if lastExpense != nil && lastExpense.After(ref) {
		ref = *lastExpense
	}
	return !now.Before(ref.Add(GroupAutoArchiveAfter))
}
