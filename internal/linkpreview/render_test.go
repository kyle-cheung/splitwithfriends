package linkpreview

import (
	"bytes"
	"context"
	"image/png"
	"strings"
	"testing"
)

// Characters the fonts cannot draw are dropped, never drawn as empty boxes; a title with nothing
// drawable left becomes the generic card, and an undrawable payer name drops out of the wording.
func TestResolveDropsWhatTheFontsCannotDraw(t *testing.T) {
	cases := []struct {
		name string
		card Card
		want resolved
	}{
		{"latin", Card{Kind: SharedBill, Payer: "Kyle", Title: "  Umi\tSushi "}, resolved{"Kyle paid for", "Umi Sushi"}},
		{"mixed scripts keep what can be drawn",
			Card{Kind: SharedBill, Payer: "王小明", Title: "寿司 Night 🍣\u200d🔥 в Москве"},
			resolved{noPayerEyebrow, "Night в Москве"}},
		{"nothing drawable left", Card{Kind: SharedBill, Payer: "Kyle", Title: "寿司の夜 🍣\ufe0f\u200d"}, genericCard},
		{"decomposed accents compose to what the font draws",
			Card{Kind: SharedBill, Payer: "Zoe\u0308", Title: "Cafe\u0301"}, resolved{"Zoë paid for", "Café"}},
		{"combining marks without a drawn base are dropped",
			Card{Kind: SharedBill, Payer: "Kyle", Title: "\u0301\u0301 Dinner \u0308 寿\u0301司"}, resolved{"Kyle paid for", "Dinner"}},
		{"only orphan marks left", Card{Kind: SharedBill, Payer: "Kyle", Title: "\u0301 \u0327"}, genericCard},
		{"invite", Card{Kind: Invite, Title: "Test group"}, resolved{inviteEyebrow, "Test group"}},
		{"generic ignores text", Card{Title: "Secret"}, genericCard},
	}
	for _, tc := range cases {
		if got := resolve(tc.card); got != tc.want {
			t.Errorf("%s: resolve = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestFitTitleShrinksThenWrapsThenEllipsizes(t *testing.T) {
	short, lines, err := fitTitle("Umi Sushi")
	if err != nil || len(lines) != 1 || short.size != oneLineSizes[0] {
		t.Fatalf("short title: size %v, lines %q, err %v", short.size, lines, err)
	}
	medium, lines, _ := fitTitle("Birthday brunch")
	if len(lines) != 1 || medium.size >= oneLineSizes[0] {
		t.Fatalf("medium title should shrink onto one line: size %v, lines %q", medium.size, lines)
	}
	long := strings.Repeat("Birthday dinner at the Italian place ", 6)
	tt, lines, _ := fitTitle(titleType.sanitize(long))
	if len(lines) != 2 || !strings.HasSuffix(lines[1], ellipsis) {
		t.Fatalf("long title: lines %q", lines)
	}
	for _, l := range lines {
		if w := tt.width(l); w > textWidth {
			t.Errorf("line %q is %.0fpx wide, over %.0fpx", l, w, textWidth)
		}
	}
	// One unbreakable word still fits, cut inside the word.
	if _, lines, _ := fitTitle(strings.Repeat("W", maxInputRunes)); len(lines) != 2 {
		t.Fatalf("unbreakable title: lines %q", lines)
	}
}

func TestRendererCachesWithinItsCapAndGivesUpWhenBusy(t *testing.T) {
	first, err := Render(Card{Kind: SharedBill, Payer: "Kyle", Title: "Umi Sushi"})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(first))
	if err != nil || img.Bounds().Dx() != Width || img.Bounds().Dy() != Height {
		t.Fatalf("not a %dx%d PNG: %v", Width, Height, err)
	}

	r := NewRenderer(1, len(first)*2)
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		if _, err := r.PNG(context.Background(), Card{Kind: Invite, Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	if r.cachedBytes > r.maxCacheBytes || r.order.Len() != len(r.entries) || len(r.entries) == 0 {
		t.Fatalf("cache holds %d bytes in %d entries, cap %d", r.cachedBytes, len(r.entries), r.maxCacheBytes)
	}

	r.slots <- struct{}{} // the only render slot is taken
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.PNG(ctx, Card{Kind: Invite, Title: "Not cached"}); err != ErrBusy {
		t.Fatalf("PNG with no free slot = %v, want ErrBusy", err)
	}
	if _, err := r.PNG(ctx, Card{}); err != nil {
		t.Fatalf("the generic card needs no slot: %v", err)
	}
}
