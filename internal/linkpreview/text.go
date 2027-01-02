package linkpreview

import (
	"image"
	"image/draw"
	"math"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

// maxInputRunes bounds the layout work for hostile input. Two lines at the smallest title size
// hold far fewer characters, so anything past this would be cut by the ellipsis anyway.
const maxInputRunes = 160

// typeface is a primary font plus a fallback that covers scripts the primary lacks (Instrument
// Serif has no Greek or Cyrillic; Inter does). fallbackScale evens out their apparent sizes.
type typeface struct {
	primary, fallback *opentype.Font
	fallbackScale     float64
}

// drawable reports whether r is a visible character one of the fonts can draw. Format
// characters (zero-width joiners, variation selectors, bidi marks) are never drawable, so an
// emoji sequence cannot leave an invisible remainder that looks like text.
func (tf typeface) drawable(buf *sfnt.Buffer, r rune) bool {
	if r == ' ' {
		return true
	}
	if !unicode.IsGraphic(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Variation_Selector, r) || unicode.IsSpace(r) {
		return false
	}
	return hasGlyph(tf.primary, buf, r) || hasGlyph(tf.fallback, buf, r)
}

func hasGlyph(f *opentype.Font, buf *sfnt.Buffer, r rune) bool {
	idx, err := f.GlyphIndex(buf, r)
	return err == nil && idx != 0
}

// sanitize keeps only characters the typeface can draw, so there are never empty boxes. Text is
// composed to NFC first, so an accent typed as a separate mark becomes the accented letter the
// font draws. A combining mark with no drawn base letter before it (at the start, after a space,
// or after a dropped character) is dropped too, so it never stands alone. Runs of whitespace
// (including what dropped characters leave behind) collapse to one space.
func (tf typeface) sanitize(s string) string {
	var buf sfnt.Buffer
	var b strings.Builder
	n := 0
	space := false
	hasBase := false // the last character seen was drawn and can carry a mark
	for _, r := range norm.NFC.String(s) {
		if n >= maxInputRunes {
			break
		}
		n++
		if unicode.IsSpace(r) {
			space, hasBase = true, false
			continue
		}
		isMark := unicode.Is(unicode.M, r)
		if !tf.drawable(&buf, r) || (isMark && !hasBase) {
			hasBase = false
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		hasBase = true
		b.WriteRune(r)
	}
	return b.String()
}

// styledText measures and draws one line of text at a size, switching to the fallback font per
// character. Faces hold scratch buffers, so a styledText belongs to one render.
type styledText struct {
	primary, fallback font.Face
	fonts             [2]*opentype.Font
	tracking          float64 // extra space after each character, in px
	buf               sfnt.Buffer
	ascent, descent   float64
}

func newStyledText(tf typeface, size, trackingEm float64) (*styledText, error) {
	p, err := opentype.NewFace(tf.primary, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	fb, err := opentype.NewFace(tf.fallback, &opentype.FaceOptions{Size: size * tf.fallbackScale, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	m := p.Metrics()
	return &styledText{
		primary:  p,
		fallback: fb,
		fonts:    [2]*opentype.Font{tf.primary, tf.fallback},
		tracking: trackingEm * size,
		ascent:   fixedToFloat(m.Ascent),
		descent:  fixedToFloat(m.Descent),
	}, nil
}

func (t *styledText) faceFor(r rune) font.Face {
	if hasGlyph(t.fonts[0], &t.buf, r) {
		return t.primary
	}
	return t.fallback
}

// width is the advance of s, kerned within each font, without trailing tracking.
func (t *styledText) width(s string) float64 {
	var w fixed.Int26_6
	var prev rune = -1
	var prevFace font.Face
	n := 0
	for _, r := range s {
		face := t.faceFor(r)
		if prev >= 0 && face == prevFace {
			w += face.Kern(prev, r)
		}
		adv, _ := face.GlyphAdvance(r)
		w += adv
		prev, prevFace = r, face
		n++
	}
	total := fixedToFloat(w)
	if n > 1 {
		total += t.tracking * float64(n-1)
	}
	return total
}

// draw paints s with its left edge at x and its baseline at y.
func (t *styledText) draw(dst draw.Image, src image.Image, s string, x, y float64) {
	dot := fixed.Point26_6{X: floatToFixed(x), Y: floatToFixed(y)}
	var prev rune = -1
	var prevFace font.Face
	for _, r := range s {
		face := t.faceFor(r)
		if prev >= 0 && face == prevFace {
			dot.X += face.Kern(prev, r)
		}
		dr, mask, mp, adv, ok := face.Glyph(dot, r)
		if ok {
			draw.DrawMask(dst, dr, src, image.Point{}, mask, mp, draw.Over)
		}
		dot.X += adv + floatToFixed(t.tracking)
		prev, prevFace = r, face
	}
}

// lineBaseline is where the baseline sits in a CSS line box of height lineHeight.
func (t *styledText) lineBaseline(top, lineHeight float64) float64 {
	return top + (lineHeight-(t.ascent+t.descent))/2 + t.ascent
}

const ellipsis = "…"

// ellipsize shortens s until it fits maxWidth with an ellipsis (always adding one when force is
// set). It drops whole words while that leaves something, and cuts inside a word otherwise.
func (t *styledText) ellipsize(s string, maxWidth float64, force bool) string {
	s = strings.TrimSpace(s)
	if !force && t.width(s) <= maxWidth {
		return s
	}
	withEllipsis := func(prefix string) string {
		return strings.TrimRight(prefix, " ,.;:-–—") + ellipsis
	}
	words := strings.Fields(s)
	for n := len(words); n > 1; n-- {
		if cand := withEllipsis(strings.Join(words[:n], " ")); t.width(cand) <= maxWidth && (force || n < len(words)) {
			return cand
		}
	}
	runes := []rune(s)
	for len(runes) > 0 {
		if cand := withEllipsis(string(runes)); t.width(cand) <= maxWidth {
			return cand
		}
		runes = runes[:len(runes)-1]
	}
	return ellipsis
}

// wrap breaks s into lines no wider than maxWidth, at spaces where it can and inside a word
// only when the word alone is too wide.
func (t *styledText) wrap(s string, maxWidth float64) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		cand := word
		if line != "" {
			cand = line + " " + word
		}
		if t.width(cand) <= maxWidth {
			line = cand
			continue
		}
		if line != "" {
			lines = append(lines, line)
			line = ""
		}
		for t.width(word) > maxWidth {
			cut := t.fitPrefix(word, maxWidth)
			lines = append(lines, word[:cut])
			word = word[cut:]
		}
		line = word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// fitPrefix returns the byte length of the longest prefix of word (at least one rune) that fits.
func (t *styledText) fitPrefix(word string, maxWidth float64) int {
	cut := 0
	for i, r := range word {
		end := i + len(string(r))
		if cut > 0 && t.width(word[:end]) > maxWidth {
			break
		}
		cut = end
	}
	return cut
}

func fixedToFloat(v fixed.Int26_6) float64 { return float64(v) / 64 }
func floatToFixed(v float64) fixed.Int26_6 { return fixed.Int26_6(math.Round(v * 64)) }
