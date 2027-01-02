// Package linkpreview draws the 1200x630 images chat apps show for shared links: a white
// receipt slip with a torn bottom edge on warm paper, with who sent it, the title and the logo.
// It is pure Go (the server builds with CGO off) and embeds the two fonts it uses.
package linkpreview

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/vector"
)

// Width and Height are the image size every chat app's large preview expects.
const (
	Width  = 1200
	Height = 630
)

// Kind picks the wording on the slip.
type Kind int

const (
	// Generic is the plain Receipt Club card, also used for dead or unknown links.
	Generic Kind = iota
	// SharedBill is a bill someone shared with /e/{token}.
	SharedBill
	// Invite is a group invite, /join/{token}.
	Invite
)

// Card is what one preview image says. Payer is the payer's first name (SharedBill only).
type Card struct {
	Kind  Kind
	Payer string
	Title string
}

//go:embed fonts/InstrumentSerif-Regular.ttf
var instrumentSerifTTF []byte

//go:embed fonts/Inter-Regular-Subset.ttf
var interTTF []byte

var (
	serifFont = mustParse(instrumentSerifTTF)
	sansFont  = mustParse(interTTF)
	// Inter draws larger than Instrument Serif at the same size, so it shrinks when filling in.
	titleType   = typeface{primary: serifFont, fallback: sansFont, fallbackScale: 0.76}
	eyebrowType = typeface{primary: sansFont, fallback: serifFont, fallbackScale: 1.15}
)

func mustParse(ttf []byte) *opentype.Font {
	f, err := opentype.Parse(ttf)
	if err != nil {
		panic(fmt.Sprintf("linkpreview: parse embedded font: %v", err))
	}
	return f
}

// Layout, in px, following the approved link-preview mockup at
// 1200px wide, where 1cqw = 12px.
const (
	slipLeft, slipRight = 240.0, 960.0
	slipTop             = 82.0
	slipPadX            = 36.0
	slipPadTop          = 66.0
	slipPadBottom       = 72.0
	toothWidth          = 36.0
	toothDepth          = 18.0

	eyebrowSize       = 44.4
	eyebrowLineHeight = eyebrowSize * 1.4
	titleGap          = 9.6
	titleLineHeightEm = 1.1
	titleTrackingEm   = -0.02

	brandSize   = 66.0
	brandLogo   = 57.6
	brandGap    = 18.0
	brandBottom = Height * 0.94
	brandText   = "Receipt Club"

	textWidth = slipRight - slipLeft - 2*slipPadX
)

// One-line sizes are tried first, largest first; then two lines; the last two-line size gets an
// ellipsis if the title still does not fit.
var (
	oneLineSizes = []float64{132, 124, 116, 108, 100}
	twoLineSizes = []float64{96, 88, 80, 76}
)

var (
	paper      = color.RGBA{0xfa, 0xf3, 0xeb, 0xff}
	paperGlow  = color.RGBA{0xf5, 0xd8, 0xb8, 0xff}
	inkTitle   = image.NewUniform(color.RGBA{0x11, 0x18, 0x27, 0xff})
	inkEyebrow = image.NewUniform(color.RGBA{0x4b, 0x55, 0x63, 0xff})
	logoOrange = image.NewUniform(color.RGBA{0xff, 0x6a, 0x3d, 0xff})
	logoBlue   = image.NewUniform(color.RGBA{0x20, 0x30, 0xc8, 0xff})
)

const (
	genericEyebrow  = "The easiest way to"
	genericTitle    = "split the bill"
	inviteEyebrow   = "You’re invited to join"
	noPayerEyebrow  = "Split the bill for"
	payerEyebrowFmt = "%s paid for"
)

// resolved is a card reduced to exactly the text that will be drawn. It doubles as the cache key.
type resolved struct {
	eyebrow, title string
}

var genericCard = resolved{eyebrow: genericEyebrow, title: genericTitle}

// resolve drops what the fonts cannot draw. A title with nothing drawable left becomes the
// generic card, and a payer name with nothing left falls back to wording without a name.
func resolve(c Card) resolved {
	title := titleType.sanitize(c.Title)
	if c.Kind == Generic || title == "" {
		return genericCard
	}
	return resolved{eyebrow: c.Eyebrow(), title: title}
}

// Eyebrow is the line the image draws above the title. A bill names its payer only with the
// characters the font can draw, and uses the nameless wording when none are left, so text that
// describes the image (such as its alt text) can say exactly what it shows.
func (c Card) Eyebrow() string {
	switch c.Kind {
	case Invite:
		return inviteEyebrow
	case SharedBill:
		if payer := eyebrowType.sanitize(c.Payer); payer != "" {
			return fmt.Sprintf(payerEyebrowFmt, payer)
		}
		return noPayerEyebrow
	default:
		return genericEyebrow
	}
}

// Render draws c as a PNG. It is CPU-bound (tens of milliseconds); callers serving untrusted
// traffic should go through a Renderer, which caches and limits concurrency.
func Render(c Card) ([]byte, error) {
	return renderResolved(resolve(c))
}

func renderResolved(rc resolved) ([]byte, error) {
	eyebrow, err := newStyledText(eyebrowType, eyebrowSize, 0)
	if err != nil {
		return nil, fmt.Errorf("eyebrow face: %w", err)
	}
	title, lines, err := fitTitle(rc.title)
	if err != nil {
		return nil, err
	}
	base, err := background()
	if err != nil {
		return nil, err
	}

	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	copy(img.Pix, base.Pix)

	titleLineHeight := title.lineHeight()
	titleTop := slipTop + slipPadTop + eyebrowLineHeight + titleGap
	slipBottom := titleTop + float64(len(lines))*titleLineHeight + slipPadBottom
	drawSlip(img, slipBottom)

	eyebrowText := eyebrow.ellipsize(rc.eyebrow, textWidth, false)
	eyebrow.draw(img, inkEyebrow, eyebrowText, centeredX(eyebrow.width(eyebrowText)),
		eyebrow.lineBaseline(slipTop+slipPadTop, eyebrowLineHeight))
	for i, line := range lines {
		top := titleTop + float64(i)*titleLineHeight
		title.draw(img, inkTitle, line, centeredX(title.width(line)), title.lineBaseline(top, titleLineHeight))
	}

	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&out, img); err != nil {
		return nil, fmt.Errorf("encode preview png: %w", err)
	}
	return out.Bytes(), nil
}

type titleText struct {
	*styledText
	size float64
}

func (t titleText) lineHeight() float64 { return t.size * titleLineHeightEm }

// fitTitle shrinks the title to fit one line, then wraps it to two, then ellipsizes the second.
func fitTitle(s string) (titleText, []string, error) {
	face := func(size float64) (titleText, error) {
		st, err := newStyledText(titleType, size, titleTrackingEm)
		if err != nil {
			return titleText{}, fmt.Errorf("title face: %w", err)
		}
		return titleText{st, size}, nil
	}
	for _, size := range oneLineSizes {
		t, err := face(size)
		if err != nil {
			return titleText{}, nil, err
		}
		if t.width(s) <= textWidth {
			return t, []string{s}, nil
		}
	}
	var t titleText
	var lines []string
	for _, size := range twoLineSizes {
		var err error
		if t, err = face(size); err != nil {
			return titleText{}, nil, err
		}
		if lines = t.wrap(s, textWidth); len(lines) <= 2 {
			return t, lines, nil
		}
	}
	// Still too long at the smallest size: keep the first line and cut the rest short.
	rest := lines[1]
	for _, l := range lines[2:] {
		rest += " " + l
	}
	return t, []string{lines[0], t.ellipsize(rest, textWidth, true)}, nil
}

func centeredX(w float64) float64 { return (Width - w) / 2 }

// drawSlip fills the white slip from slipTop to bottom, where the points of the torn edge reach.
// The points sit on the tooth boundaries and the notches between them, as in the mockup.
func drawSlip(img *image.RGBA, bottom float64) {
	z := vector.NewRasterizer(Width, Height)
	z.MoveTo(slipLeft, slipTop)
	z.LineTo(slipRight, slipTop)
	z.LineTo(slipRight, float32(bottom))
	for x := slipRight; x > slipLeft; x -= toothWidth {
		z.LineTo(float32(x-toothWidth/2), float32(bottom-toothDepth))
		z.LineTo(float32(x-toothWidth), float32(bottom))
	}
	z.ClosePath()
	z.Draw(img, img.Bounds(), image.White, image.Point{})
}

var (
	backgroundOnce sync.Once
	backgroundImg  *image.RGBA
	backgroundErr  error
)

// background is the paper, its warm glow and the brand row, which every card shares.
func background() (*image.RGBA, error) {
	backgroundOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, Width, Height))
		paintPaper(img)
		backgroundErr = drawBrand(img)
		backgroundImg = img
	})
	return backgroundImg, backgroundErr
}

// paintPaper is radial-gradient(70% 90% at 50% 70%, glow, transparent 75%) over paper.
func paintPaper(img *image.RGBA) {
	cx, cy := Width*0.5, Height*0.7
	rx, ry := Width*0.7, Height*0.9
	for y := 0; y < Height; y++ {
		for x := 0; x < Width; x++ {
			dx, dy := (float64(x)+0.5-cx)/rx, (float64(y)+0.5-cy)/ry
			a := 1 - math.Sqrt(dx*dx+dy*dy)/0.75
			a = math.Max(0, math.Min(1, a))
			i := img.PixOffset(x, y)
			img.Pix[i+0] = mix(paper.R, paperGlow.R, a)
			img.Pix[i+1] = mix(paper.G, paperGlow.G, a)
			img.Pix[i+2] = mix(paper.B, paperGlow.B, a)
			img.Pix[i+3] = 0xff
		}
	}
}

func mix(from, to uint8, a float64) uint8 {
	return uint8(math.Round(float64(from) + (float64(to)-float64(from))*a))
}

func drawBrand(img *image.RGBA) error {
	text, err := newStyledText(titleType, brandSize, 0)
	if err != nil {
		return fmt.Errorf("brand face: %w", err)
	}
	rowTop := brandBottom - brandSize
	rowWidth := brandLogo + brandGap + text.width(brandText)
	left := centeredX(rowWidth)
	drawLogo(img, left, rowTop+(brandSize-brandLogo)/2, brandLogo)
	text.draw(img, inkTitle, brandText, left+brandLogo+brandGap, text.lineBaseline(rowTop, brandSize))
	return nil
}

// Logo paths in a 76x76 viewBox, copied from the BrandMark SVG.
var (
	logoOrangePaths = [][]float32{
		{30, 27, 30, 4, 34.33, 0, 38.67, 4, 43, 0, 47.33, 4, 51.67, 0, 56, 4, 56, 27},
	}
	logoBluePaths = [][]float32{
		{49, 30, 72, 30, 76, 34.33, 72, 38.67, 76, 43, 72, 47.33, 76, 51.67, 72, 56, 49, 56},
		{46, 49, 46, 72, 41.67, 76, 37.33, 72, 33, 76, 28.67, 72, 24.33, 76, 20, 72, 20, 49},
		{27, 46, 4, 46, 0, 41.67, 4, 37.33, 0, 33, 4, 28.67, 0, 24.33, 4, 20, 27, 20},
	}
)

func drawLogo(img *image.RGBA, left, top, size float64) {
	scale := float32(size / 76)
	fill := func(paths [][]float32, src image.Image) {
		z := vector.NewRasterizer(Width, Height)
		for _, p := range paths {
			z.MoveTo(float32(left)+p[0]*scale, float32(top)+p[1]*scale)
			for i := 2; i < len(p); i += 2 {
				z.LineTo(float32(left)+p[i]*scale, float32(top)+p[i+1]*scale)
			}
			z.ClosePath()
		}
		z.Draw(img, img.Bounds(), src, image.Point{})
	}
	fill(logoOrangePaths, logoOrange)
	fill(logoBluePaths, logoBlue)
}
