package domain

import (
	"errors"
	"testing"
)

func TestValidateGroupEmoji(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "spaces only", raw: "   ", want: ""},
		{name: "single emoji", raw: "🗼", want: "🗼"},
		{name: "trimmed spaces", raw: "  🗼  ", want: "🗼"},
		{name: "variation selector", raw: "🏝️", want: "🏝️"},
		{name: "regional indicator flag", raw: "🇯🇵", want: "🇯🇵"},
		{name: "zwj family", raw: "👨‍👩‍👧‍👦", want: "👨‍👩‍👧‍👦"},
		{name: "england flag 7 runes 28 bytes", raw: "🏴󠁧󠁢󠁥󠁮󠁧󠁿", want: "🏴󠁧󠁢󠁥󠁮󠁧󠁿"},
		{name: "exact 8 ascii runes", raw: "12345678", want: "12345678"},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			got, err := ValidateGroupEmoji(tc.raw)
			if err != nil {
				t.Fatalf("ValidateGroupEmoji(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("ValidateGroupEmoji(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "newline inside", raw: "🗼\n🔥"},
		{name: "trailing newline", raw: "🗼\n"},
		{name: "only newline", raw: "\n"},
		{name: "carriage return", raw: "🗼\r"},
		{name: "tab", raw: "\t🗼"},
		{name: "nul control char", raw: "🗼\x00"},
		{name: "del control char", raw: "🗼\x7f"},
		{name: "too many runes ascii", raw: "123456789"},
		{name: "too many bytes", raw: "🗼🗼🗼🗼🗼🗼🗼🗼🗼"}, // 9 runes, 36 bytes
		{name: "invalid utf8", raw: string([]byte{0xff, 0xfe})},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			got, err := ValidateGroupEmoji(tc.raw)
			if !errors.Is(err, ErrInvalidGroupEmoji) {
				t.Fatalf("ValidateGroupEmoji(%q) = (%q, %v), want ErrInvalidGroupEmoji", tc.raw, got, err)
			}
		})
	}
}
