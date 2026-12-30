package domain

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MaxGroupEmojiBytes caps persisted group emojis to prevent arbitrary text/abuse
	// while comfortably fitting multi-rune ZWJ and regional-indicator flag emojis.
	MaxGroupEmojiBytes = 32
	// MaxGroupEmojiRunes caps persisted group emojis at 8 Unicode code points.
	MaxGroupEmojiRunes = 8
)

// ErrInvalidGroupEmoji is returned when a group emoji violates format or length bounds.
var ErrInvalidGroupEmoji = errors.New("emoji must be at most 8 runes and 32 bytes without control characters")

// ValidateGroupEmoji normalizes and validates an optional persisted group emoji.
// Surrounding spaces are trimmed; an empty result ("") is valid and signals client auto-inference.
// Any ASCII control character (including newlines and tabs), invalid UTF-8, or values exceeding
// 32 bytes or 8 runes are rejected.
func ValidateGroupEmoji(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrInvalidGroupEmoji
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidGroupEmoji
		}
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > MaxGroupEmojiBytes || utf8.RuneCountInString(trimmed) > MaxGroupEmojiRunes {
		return "", ErrInvalidGroupEmoji
	}
	return trimmed, nil
}
