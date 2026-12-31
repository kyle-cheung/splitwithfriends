package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
)

var (
	sampleJPEG = mustEncodeTestJPEG(4, 4)
	samplePNG  = mustEncodeTestPNG(4, 4)
	sampleWebP = makeTestWebPVP8(4, 4)
)

func mustEncodeTestJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func mustEncodeTestPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// makeTestPNGHeader builds a minimal valid PNG header with an IHDR chunk of arbitrary
// dimensions and valid CRC so dimension limits can be tested without allocating pixels.
func makeTestPNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write(pngMagic)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB color type
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	return buf.Bytes()
}

func makeTestWebPContainer(chunkType string, payload []byte) []byte {
	riffSize := uint32(4 + 8 + len(payload))
	buf := make([]byte, 0, 8+riffSize)
	buf = append(buf, "RIFF"...)
	buf = binary.LittleEndian.AppendUint32(buf, riffSize)
	buf = append(buf, "WEBP"...)
	buf = append(buf, chunkType...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(payload)))
	buf = append(buf, payload...)
	return buf
}

func makeTestWebPVP8(w, h uint16) []byte {
	payload := make([]byte, 10)
	payload[0] = 0x00 // keyframe (bit 0 = 0)
	payload[3], payload[4], payload[5] = 0x9D, 0x01, 0x2A
	binary.LittleEndian.PutUint16(payload[6:8], w&0x3FFF)
	binary.LittleEndian.PutUint16(payload[8:10], h&0x3FFF)
	return makeTestWebPContainer("VP8 ", payload)
}

func makeTestWebPVP8L(w, h uint32) []byte {
	payload := make([]byte, 5)
	payload[0] = 0x2F
	packed := ((w - 1) & 0x3FFF) | (((h - 1) & 0x3FFF) << 14)
	binary.LittleEndian.PutUint32(payload[1:5], packed)
	return makeTestWebPContainer("VP8L", payload)
}

func makeTestWebPVP8X(w, h uint32) []byte {
	payload := make([]byte, 10)
	wm1 := w - 1
	hm1 := h - 1
	payload[4], payload[5], payload[6] = byte(wm1), byte(wm1>>8), byte(wm1>>16)
	payload[7], payload[8], payload[9] = byte(hm1), byte(hm1>>8), byte(hm1>>16)
	return makeTestWebPContainer("VP8X", payload)
}

func hasDiscrepancy(list []Discrepancy, code string) (*Discrepancy, bool) {
	for i := range list {
		if list[i].Code == code {
			return &list[i], true
		}
	}
	return nil, false
}

func TestValidateImage(t *testing.T) {
	t.Run("accepts valid jpeg png webp variants and boundary dimensions", func(t *testing.T) {
		cases := []struct {
			name string
			data []byte
			want string
		}{
			{"jpeg", sampleJPEG, "image/jpeg"},
			{"png", samplePNG, "image/png"},
			{"webp_vp8", sampleWebP, "image/webp"},
			{"webp_vp8l", makeTestWebPVP8L(640, 480), "image/webp"},
			{"webp_vp8x", makeTestWebPVP8X(1920, 1080), "image/webp"},
			{"png_max_side_within_pixel_cap", makeTestPNGHeader(MaxImageDimensionPx, 100), "image/png"},
			{"webp_exact_pixel_cap", makeTestWebPVP8X(10000, 5000), "image/webp"},
		}
		for _, tc := range cases {
			ct, err := ValidateImage(tc.data, 10*1024)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tc.name, err)
			}
			if ct != tc.want {
				t.Fatalf("%s: got content type %q, want %q", tc.name, ct, tc.want)
			}
		}
	})

	t.Run("rejects unsafe unsupported truncated or corrupt payloads", func(t *testing.T) {
		badVP8Sig := makeTestWebPVP8(10, 10)
		badVP8Sig[23] = 0x00
		badVP8LVer := makeTestWebPVP8L(10, 10)
		badVP8LVer[24] |= 0x20 // non-zero version bits

		cases := []struct {
			name string
			data []byte
		}{
			{"empty", nil},
			{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
			{"html", []byte(`<!DOCTYPE html><html><body>receipt</body></html>`)},
			{"plain_text", []byte(`Bistro Lumiere Total: $10.00`)},
			{"pdf", []byte(`%PDF-1.7 binary content`)},
			{"gif", []byte(`GIF89a......`)},
			{"shell_script", []byte("#!/bin/sh\nrm -rf /\n")},
			{"riff_non_webp", []byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'W', 'A', 'V', 'E'}},
			{"truncated_jpeg_magic_only", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}},
			{"truncated_png_magic_only", []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}},
			{"truncated_webp_magic_only", []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}},
			{"webp_bad_vp8_signature", badVP8Sig},
			{"webp_bad_vp8l_version", badVP8LVer},
			{"webp_unknown_chunk", makeTestWebPContainer("JUNK", []byte{1, 2, 3, 4})},
			{"png_width_exceeds_max_dimension", makeTestPNGHeader(MaxImageDimensionPx+1, 10)},
			{"png_height_exceeds_max_dimension", makeTestPNGHeader(10, MaxImageDimensionPx+1)},
			{"png_total_pixels_exceeds_cap", makeTestPNGHeader(8000, 7000)},
			{"webp_vp8l_exceeds_max_dimension", makeTestWebPVP8L(MaxImageDimensionPx+1, 10)},
			{"webp_vp8x_total_pixels_exceeds_cap", makeTestWebPVP8X(10000, 6000)},
		}
		for _, tc := range cases {
			_, err := ValidateImage(tc.data, 10*1024)
			if !errors.Is(err, ErrInvalidImage) {
				t.Errorf("%s: expected ErrInvalidImage, got %v", tc.name, err)
			}
		}
	})

	t.Run("rejects oversized image", func(t *testing.T) {
		big := make([]byte, len(sampleJPEG)+64)
		copy(big, sampleJPEG)
		_, err := ValidateImage(big, 64)
		if !errors.Is(err, ErrImageTooLarge) {
			t.Fatalf("expected ErrImageTooLarge, got %v", err)
		}
	})
}

func TestParseQuantityToMilli(t *testing.T) {
	valid := []struct {
		in   string
		want int64
	}{
		{"", 1000},
		{"   ", 1000},
		{"1", 1000},
		{"4", 4000},
		{"0.5", 500},
		{".5", 500},
		{"1.5", 1500},
		{"0.25", 250},
		{"2.125", 2125},
		{"10.000", 10000},
		{"999", 999000},
	}
	for _, tc := range valid {
		got, err := ParseQuantityToMilli(tc.in)
		if err != nil {
			t.Errorf("ParseQuantityToMilli(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseQuantityToMilli(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"0",
		"0.000",
		"-1",
		"+2",
		"1.2345",
		"1.",
		".",
		"1..2",
		"abc",
		"1e2",
		"999.001",
		"1000",
		"1000001",
		"99999999999999999999",
	}
	for _, in := range invalid {
		if got, err := ParseQuantityToMilli(in); err == nil {
			t.Errorf("ParseQuantityToMilli(%q) = %d, expected error", in, got)
		}
	}
}

func TestValidateAndReconcile_CleanMatch(t *testing.T) {
	raw := &RawExtraction{
		Merchant:    "Bistro Lumiere",
		Description: "Dinner",
		ExpenseDate: "2026-03-14",
		Currency:    "usd",
		Items: []RawLineItem{
			{Description: "Pitchers of Beer", Quantity: "4", UnitPrice: "$18.00", TotalPrice: "$72.00"},
			{Description: "Shared Nachos", Quantity: "1.5", UnitPrice: "10.01", TotalPrice: "15.02"},
			{Description: "House Salad", Quantity: "0.25", UnitPrice: "12.00", TotalPrice: "3.00"},
		},
		Subtotal:   "90.02",
		Tax:        "8.10",
		Tip:        "15.00",
		Fee:        "2.00",
		Discount:   "5.00",
		Total:      "110.12",
		Confidence: "high",
	}

	res := ValidateAndReconcile(raw, "gemini", "CAD")
	if len(res.Discrepancies) != 0 {
		t.Fatalf("expected 0 discrepancies, got %+v", res.Discrepancies)
	}
	if res.Currency != "USD" {
		t.Errorf("expected USD, got %q", res.Currency)
	}
	if res.ComputedSubtotalMinor != 9002 {
		t.Errorf("expected computed subtotal 9002, got %d", res.ComputedSubtotalMinor)
	}
	if res.ExtractedSubtotalMinor == nil || *res.ExtractedSubtotalMinor != 9002 {
		t.Errorf("expected extracted subtotal 9002, got %v", res.ExtractedSubtotalMinor)
	}
	if res.ComputedTotalMinor != 11012 {
		t.Errorf("expected computed total 11012, got %d", res.ComputedTotalMinor)
	}
	if res.ExtractedTotalMinor == nil || *res.ExtractedTotalMinor != 11012 {
		t.Errorf("expected extracted total 11012, got %v", res.ExtractedTotalMinor)
	}
	if res.Items[0].QuantityMilli != 4000 || res.Items[1].QuantityMilli != 1500 || res.Items[2].QuantityMilli != 250 {
		t.Errorf("unexpected item quantities: %+v", res.Items)
	}
}

func TestValidateAndReconcile_MismatchesNeverSilentlyAdjusted(t *testing.T) {
	raw := &RawExtraction{
		Merchant:    "Corner Pub",
		ExpenseDate: "2026-04-01",
		Currency:    "USD",
		Items: []RawLineItem{
			{Description: "Burger", Quantity: "2", UnitPrice: "15.00", TotalPrice: "31.00"}, // mismatch vs 30.00
			{Description: "Fries", Quantity: "1", UnitPrice: "", TotalPrice: "6.00"},
		},
		Subtotal:   "35.00", // computed is 37.00 -> diff +200
		Tax:        "3.00",
		Tip:        "5.00",
		Total:      "42.00", // computed is 45.00 -> diff +300
		Confidence: "medium",
	}

	res := ValidateAndReconcile(raw, "openai", "USD")

	// Verify amounts were NEVER silently altered.
	if res.Items[0].AmountMinor != 3100 {
		t.Fatalf("expected item 0 amount preserved as 3100, got %d", res.Items[0].AmountMinor)
	}
	if res.ComputedSubtotalMinor != 3700 {
		t.Fatalf("expected computed subtotal 3700, got %d", res.ComputedSubtotalMinor)
	}
	if res.ExtractedSubtotalMinor == nil || *res.ExtractedSubtotalMinor != 3500 {
		t.Fatalf("expected extracted subtotal preserved as 3500, got %v", res.ExtractedSubtotalMinor)
	}
	if res.ComputedTotalMinor != 4500 {
		t.Fatalf("expected computed total 4500, got %d", res.ComputedTotalMinor)
	}
	if res.ExtractedTotalMinor == nil || *res.ExtractedTotalMinor != 4200 {
		t.Fatalf("expected extracted total preserved as 4200, got %v", res.ExtractedTotalMinor)
	}

	itemDisc, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyItemPriceMismatch)
	if !ok || itemDisc.Severity != SeverityWarning {
		t.Errorf("expected ITEM_PRICE_MISMATCH warning, got %+v", res.Discrepancies)
	}

	subDisc, ok := hasDiscrepancy(res.Discrepancies, DiscrepancySubtotalMismatch)
	if !ok || subDisc.Severity != SeverityError {
		t.Fatalf("expected SUBTOTAL_MISMATCH error, got %+v", res.Discrepancies)
	}
	if subDisc.Details["extracted_minor"] != int64(3500) ||
		subDisc.Details["computed_minor"] != int64(3700) ||
		subDisc.Details["diff_minor"] != int64(200) {
		t.Errorf("unexpected subtotal discrepancy details: %+v", subDisc.Details)
	}

	totDisc, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyTotalMismatch)
	if !ok || totDisc.Severity != SeverityError {
		t.Fatalf("expected TOTAL_MISMATCH error, got %+v", res.Discrepancies)
	}
	if totDisc.Details["extracted_minor"] != int64(4200) ||
		totDisc.Details["computed_minor"] != int64(4500) ||
		totDisc.Details["diff_minor"] != int64(300) {
		t.Errorf("unexpected total discrepancy details: %+v", totDisc.Details)
	}
}

func TestValidateAndReconcile_ZeroDecimalCurrencies(t *testing.T) {
	t.Run("JPY clean with commas and symbol", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Ichiran Shibuya",
			ExpenseDate: "2026-05-10",
			Currency:    "JPY",
			Items: []RawLineItem{
				{Description: "Tonkotsu Ramen", Quantity: "2", UnitPrice: "¥1,080", TotalPrice: "¥2,160"},
				{Description: "Matcha Almond Tofu", Quantity: "1", UnitPrice: "390", TotalPrice: "390"},
			},
			Subtotal:   "2,550",
			Tax:        "255",
			Total:      "¥2,805",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies for JPY, got %+v", res.Discrepancies)
		}
		if res.ComputedSubtotalMinor != 2550 || res.TaxMinor != 255 || res.ComputedTotalMinor != 2805 {
			t.Fatalf("unexpected JPY totals: sub=%d tax=%d total=%d", res.ComputedSubtotalMinor, res.TaxMinor, res.ComputedTotalMinor)
		}
	})

	t.Run("VND clean and decimal rejection", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Pho Hoa",
			ExpenseDate: "2026-05-11",
			Currency:    "VND",
			Items: []RawLineItem{
				{Description: "Pho Bo", Quantity: "2", UnitPrice: "75,000₫", TotalPrice: "150,000₫"},
				{Description: "Ca Phe Sua Da", Quantity: "1", UnitPrice: "35000", TotalPrice: "35000.50"}, // invalid decimal for VND
			},
			Subtotal:   "185,000",
			Total:      "185,000",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField); !ok {
			t.Errorf("expected INVALID_AMOUNT_FIELD for VND decimal price, got %+v", res.Discrepancies)
		}
		if res.Items[0].AmountMinor != 150000 {
			t.Errorf("expected 150000 VND for item 0, got %d", res.Items[0].AmountMinor)
		}
	})
}

func TestValidateAndReconcile_NegativeDiscountAndEdgeCases(t *testing.T) {
	t.Run("negative discount string accepted gracefully", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Cafe",
			ExpenseDate: "2026-03-20",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Brunch Combo", Quantity: "1", TotalPrice: "25.00"},
			},
			Subtotal:   "25.00",
			Discount:   "-5.00",
			Total:      "20.00",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies, got %+v", res.Discrepancies)
		}
		if res.DiscountMinor != 500 || res.ComputedTotalMinor != 2000 {
			t.Fatalf("expected discount 500 and total 2000, got discount=%d total=%d", res.DiscountMinor, res.ComputedTotalMinor)
		}

		// Also handles "-$5.00" and "$-5.00"
		raw.Discount = "-$5.00"
		res = ValidateAndReconcile(raw, "gemini", "USD")
		if res.DiscountMinor != 500 || len(res.Discrepancies) != 0 {
			t.Fatalf("expected -$5.00 discount parsed cleanly, got discount=%d disc=%+v", res.DiscountMinor, res.Discrepancies)
		}
		raw.Discount = "$-5.00"
		res = ValidateAndReconcile(raw, "gemini", "USD")
		if res.DiscountMinor != 500 || len(res.Discrepancies) != 0 {
			t.Fatalf("expected $-5.00 discount parsed cleanly, got discount=%d disc=%+v", res.DiscountMinor, res.Discrepancies)
		}
	})

	t.Run("european decimal comma is flagged instead of mangled", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Paris Bistro",
			ExpenseDate: "2026-03-20",
			Currency:    "EUR",
			Items: []RawLineItem{
				{Description: "Croissant", Quantity: "1", TotalPrice: "14,50"},
			},
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "openai", "EUR")
		if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField); !ok {
			t.Fatalf("expected INVALID_AMOUNT_FIELD for European decimal comma, got %+v", res.Discrepancies)
		}
		if res.Items[0].AmountMinor != 0 {
			t.Fatalf("expected unparseable amount to remain 0 (not 145000), got %d", res.Items[0].AmountMinor)
		}
	})

	t.Run("missing items low confidence missing currency and date", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Blurry Receipt",
			ExpenseDate: "2026-02-30", // invalid calendar date
			Currency:    "",
			Items:       nil,
			Confidence:  "low",
		}
		res := ValidateAndReconcile(raw, "gemini", "EUR")
		if res.Currency != "EUR" {
			t.Errorf("expected fallback currency EUR, got %q", res.Currency)
		}
		if res.ExpenseDate != "" {
			t.Errorf("expected invalid date cleared to empty string, got %q", res.ExpenseDate)
		}
		for _, code := range []string{
			DiscrepancyMissingCurrency,
			DiscrepancyMissingDate,
			DiscrepancyNoItemsExtracted,
			DiscrepancyNegativeComputedTotal,
			DiscrepancyLowConfidence,
		} {
			if _, ok := hasDiscrepancy(res.Discrepancies, code); !ok {
				t.Errorf("expected discrepancy %s, got %+v", code, res.Discrepancies)
			}
		}
	})

	t.Run("unsupported currency falls back with discrepancy", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Crypto Cafe",
			ExpenseDate: "2026-06-01",
			Currency:    "BTC",
			Items: []RawLineItem{
				{Description: "Coffee", Quantity: "1", TotalPrice: "5.00"},
			},
			Total:      "5.00",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "openai", "")
		if res.Currency != "USD" {
			t.Errorf("expected default fallback USD, got %q", res.Currency)
		}
		if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyUnsupportedCurrency); !ok {
			t.Errorf("expected UNSUPPORTED_CURRENCY, got %+v", res.Discrepancies)
		}
	})

	t.Run("nil raw extraction does not panic", func(t *testing.T) {
		res := ValidateAndReconcile(nil, "gemini", "USD")
		if res == nil {
			t.Fatal("expected non-nil result")
		}
		if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyNoItemsExtracted); !ok {
			t.Errorf("expected NO_ITEMS_EXTRACTED, got %+v", res.Discrepancies)
		}
	})
}

func TestValidateAndReconcile_RealReceiptScenariosAndEdgeCases(t *testing.T) {
	t.Run("Pacific Cocktails SF folded unpriced and priced upcharge modifiers", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Pacific Cocktail Haven",
			ExpenseDate: "2026-04-12",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Espresso Martini (Grey Goose)", Quantity: "1", UnitPrice: "", TotalPrice: "16.00"},
				{Description: "Espresso Martini (Grey Goose)", Quantity: "1", UnitPrice: "", TotalPrice: "18.00"},
				{Description: "Old Fashioned (Blanton's)", Quantity: "1", UnitPrice: "", TotalPrice: "+22.00"},
			},
			Subtotal:   "56.00",
			Tax:        "4.83",
			Total:      "60.83",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies, got %+v", res.Discrepancies)
		}
		if res.DetectedCurrency != "USD" || res.Currency != "USD" {
			t.Errorf("expected USD/USD, got currency=%q detected=%q", res.Currency, res.DetectedCurrency)
		}
		if res.Items[0].AmountMinor != 1600 || res.Items[1].AmountMinor != 1800 || res.Items[2].AmountMinor != 2200 {
			t.Errorf("unexpected item amounts: %+v", res.Items)
		}
		if res.ComputedSubtotalMinor != 5600 || res.TaxMinor != 483 || res.ComputedTotalMinor != 6083 {
			t.Errorf("unexpected totals: sub=%d tax=%d total=%d", res.ComputedSubtotalMinor, res.TaxMinor, res.ComputedTotalMinor)
		}
	})

	t.Run("PCH full total with tip and pre-tip Grand Total both reconcile cleanly", func(t *testing.T) {
		basePCH := func(total string) *RawExtraction {
			return &RawExtraction{
				Merchant:    "Pacific Cocktail Haven",
				ExpenseDate: "2026-04-12",
				Currency:    "USD",
				Items: []RawLineItem{
					{Description: "GREY GOOSE (Espresso Martini)", Quantity: "1", UnitPrice: "", TotalPrice: "21.00"},
					{Description: "KOALA LALALA", Quantity: "2", UnitPrice: "21.00", TotalPrice: "42.00"},
					{Description: "Table Cocktails", Quantity: "1", UnitPrice: "", TotalPrice: "164.00"},
				},
				Subtotal:   "227.00",
				Fee:        "11.35",
				Tax:        "20.54",
				Tip:        "29.18",
				Total:      total,
				Confidence: "high",
			}
		}

		// Case 1: TOTAL WITH TIP extracted.
		withTip := ValidateAndReconcile(basePCH("288.07"), "gemini", "USD")
		if len(withTip.Discrepancies) != 0 {
			t.Fatalf("PCH with Total With Tip: expected 0 discrepancies, got %+v", withTip.Discrepancies)
		}
		if withTip.ExtractedTotalMinor == nil || *withTip.ExtractedTotalMinor != 28807 || withTip.ComputedTotalMinor != 28807 {
			t.Fatalf("PCH with tip: extracted=%v computed=%d", withTip.ExtractedTotalMinor, withTip.ComputedTotalMinor)
		}

		// Case 2: Pre-tip Grand Total ($258.89) extracted alongside Tip ($29.18) -> reconciles cleanly without mutating totals.
		preTip := ValidateAndReconcile(basePCH("258.89"), "gemini", "USD")
		if len(preTip.Discrepancies) != 0 {
			t.Fatalf("PCH pre-tip Grand Total: expected 0 discrepancies, got %+v", preTip.Discrepancies)
		}
		if preTip.ExtractedTotalMinor == nil || *preTip.ExtractedTotalMinor != 25889 {
			t.Fatalf("expected ExtractedTotalMinor preserved as 25889, got %v", preTip.ExtractedTotalMinor)
		}
		if preTip.ComputedTotalMinor != 28807 {
			t.Fatalf("expected ComputedTotalMinor preserved as 28807, got %d", preTip.ComputedTotalMinor)
		}

		// Case 3: Genuine 1-cent mismatch ($258.90 vs $258.89) still emits TOTAL_MISMATCH SeverityError.
		mismatch := ValidateAndReconcile(basePCH("258.90"), "gemini", "USD")
		disc, ok := hasDiscrepancy(mismatch.Discrepancies, DiscrepancyTotalMismatch)
		if !ok || disc.Severity != SeverityError {
			t.Fatalf("expected SeverityError TOTAL_MISMATCH on 1-cent mismatch, got %+v", mismatch.Discrepancies)
		}
		if disc.Details["diff_minor"] != int64(2917) {
			t.Errorf("expected diff_minor=2917, got %+v", disc.Details)
		}
	})

	t.Run("invalid quantity with unit_price and blank total_price does not derive amount", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Garbled POS",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Cocktail", Quantity: "abc", UnitPrice: "10.00", TotalPrice: ""},
			},
			Subtotal:   "10.00",
			Total:      "10.00",
			Confidence: "medium",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if res.Items[0].AmountMinor != 0 {
			t.Fatalf("expected invalid-quantity item not to derive 1000, got %d", res.Items[0].AmountMinor)
		}
		foundMissingTotal := false
		for _, d := range res.Discrepancies {
			if d.Code == DiscrepancyInvalidAmountField && d.Field == "items[0].total_price" && d.Severity == SeverityError {
				foundMissingTotal = true
			}
		}
		if !foundMissingTotal {
			t.Fatalf("expected SeverityError INVALID_AMOUNT_FIELD on items[0].total_price, got %+v", res.Discrepancies)
		}
	})

	t.Run("invalid quantity with unit_price and valid total_price does not emit cascading ITEM_PRICE_MISMATCH", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Garbled POS",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Cocktail", Quantity: "abc", UnitPrice: "15.00", TotalPrice: "30.00"},
			},
			Subtotal:   "30.00",
			Total:      "30.00",
			Confidence: "medium",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if res.Items[0].AmountMinor != 3000 {
			t.Fatalf("expected total_price 3000 preserved, got %d", res.Items[0].AmountMinor)
		}
		foundInvalidQty := false
		for _, d := range res.Discrepancies {
			if d.Code == DiscrepancyInvalidAmountField && d.Field == "items[0].quantity" && d.Severity == SeverityWarning {
				foundInvalidQty = true
			}
			if d.Code == DiscrepancyItemPriceMismatch {
				t.Fatalf("unexpected cascading ITEM_PRICE_MISMATCH for invalid quantity: %+v", res.Discrepancies)
			}
		}
		if !foundInvalidQty {
			t.Fatalf("expected SeverityWarning INVALID_AMOUNT_FIELD on items[0].quantity, got %+v", res.Discrepancies)
		}
	})

	t.Run("non-empty invalid total_price with valid quantity and unit_price does not derive amount", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Blurry POS",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Cocktail", Quantity: "2", UnitPrice: "15.00", TotalPrice: "bad"},
			},
			Subtotal:   "30.00",
			Total:      "30.00",
			Confidence: "low",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if res.Items[0].AmountMinor != 0 {
			t.Fatalf("expected non-empty invalid total_price not to derive amount, got %d", res.Items[0].AmountMinor)
		}
		foundInvalidTotal := false
		for _, d := range res.Discrepancies {
			if d.Code == DiscrepancyInvalidAmountField && d.Field == "items[0].total_price" && d.Severity == SeverityError {
				foundInvalidTotal = true
			}
		}
		if !foundInvalidTotal {
			t.Fatalf("expected SeverityError INVALID_AMOUNT_FIELD on items[0].total_price, got %+v", res.Discrepancies)
		}
	})

	t.Run("Umi Sushi multi-quantity omakase receipt reconciles cleanly", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Umi Sushi",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Miyabi Omakase", Quantity: "4", UnitPrice: "145.00", TotalPrice: "580.00"},
				{Description: "Umi House Sake Carafe", Quantity: "1", UnitPrice: "", TotalPrice: "16.00"},
				{Description: "Shochu", Quantity: "1", UnitPrice: "", TotalPrice: "10.00"},
				{Description: "Miso Soup", Quantity: "1", UnitPrice: "", TotalPrice: "6.00"},
				{Description: "Tokyo Black", Quantity: "1", UnitPrice: "", TotalPrice: "9.00"},
			},
			Subtotal:   "621.00",
			Tax:        "49.98",
			Total:      "670.98",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies for Umi Sushi, got %+v", res.Discrepancies)
		}
		if res.Items[0].QuantityMilli != 4000 || res.Items[0].AmountMinor != 58000 {
			t.Errorf("expected Miyabi Omakase qty=4000 amount=58000, got %+v", res.Items[0])
		}
		if res.Items[0].UnitPriceMinor == nil || *res.Items[0].UnitPriceMinor != 14500 {
			t.Errorf("expected Miyabi Omakase unit_price_minor=14500, got %v", res.Items[0].UnitPriceMinor)
		}
		if res.ComputedSubtotalMinor != 62100 || res.TaxMinor != 4998 || res.ComputedTotalMinor != 67098 {
			t.Errorf("unexpected Umi Sushi totals: sub=%d tax=%d total=%d", res.ComputedSubtotalMinor, res.TaxMinor, res.ComputedTotalMinor)
		}
		if res.ExtractedTotalMinor == nil || *res.ExtractedTotalMinor != 67098 {
			t.Errorf("expected extracted total 67098, got %v", res.ExtractedTotalMinor)
		}
	})

	t.Run("multi-qty item with omitted total_price derives from qty * unit_price", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Umi Sushi",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Miyabi Omakase", Quantity: "4", UnitPrice: "145.00", TotalPrice: ""},
			},
			Subtotal:   "580.00",
			Total:      "580.00",
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies when deriving omitted total_price, got %+v", res.Discrepancies)
		}
		if res.Items[0].AmountMinor != 58000 {
			t.Fatalf("expected derived amount 58000, got %d", res.Items[0].AmountMinor)
		}
		if res.ComputedSubtotalMinor != 58000 || res.ComputedTotalMinor != 58000 {
			t.Fatalf("unexpected totals: sub=%d total=%d", res.ComputedSubtotalMinor, res.ComputedTotalMinor)
		}
	})

	t.Run("omitted total_price exceeding MaxAmountMinor emits error", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Big Receipt",
			ExpenseDate: "2026-04-15",
			Currency:    "JPY",
			Items: []RawLineItem{
				{Description: "Huge Item", Quantity: "999", UnitPrice: "1000000000000000", TotalPrice: ""},
			},
			Confidence: "high",
		}
		res := ValidateAndReconcile(raw, "gemini", "JPY")
		disc, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField)
		if !ok || disc.Severity != SeverityError {
			t.Fatalf("expected SeverityError INVALID_AMOUNT_FIELD on overflow, got %+v", res.Discrepancies)
		}
	})

	t.Run("item missing both unit_price and total_price still emits error", func(t *testing.T) {
		raw := &RawExtraction{
			Merchant:    "Incomplete Bar",
			ExpenseDate: "2026-04-15",
			Currency:    "USD",
			Items: []RawLineItem{
				{Description: "Grey Goose", Quantity: "1", UnitPrice: "", TotalPrice: ""},
				{Description: "Espresso Martini", Quantity: "1", UnitPrice: "", TotalPrice: "18.00"},
			},
			Subtotal:   "18.00",
			Total:      "18.00",
			Confidence: "medium",
		}
		res := ValidateAndReconcile(raw, "gemini", "USD")
		disc, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField)
		if !ok {
			t.Fatalf("expected INVALID_AMOUNT_FIELD for item missing both unit_price and total_price, got %+v", res.Discrepancies)
		}
		if disc.Severity != SeverityError {
			t.Errorf("expected SeverityError, got %q", disc.Severity)
		}
		if !strings.Contains(disc.Message, "is missing a total price") {
			t.Errorf("unexpected error message: %q", disc.Message)
		}
	})

	t.Run("leading plus and parenthesized discount cleaning", func(t *testing.T) {
		plusCases := []string{"+2.00", "+$2.00", "$+2.00", "USD +2.00", "+USD 2.00", "USD+2.00"}
		for _, price := range plusCases {
			raw := &RawExtraction{
				Merchant:    "Upcharge Cafe",
				ExpenseDate: "2026-04-16",
				Currency:    "USD",
				Items: []RawLineItem{
					{Description: "Add Shot", Quantity: "1", TotalPrice: price},
				},
				Subtotal:   "2.00",
				Total:      "2.00",
				Confidence: "high",
			}
			res := ValidateAndReconcile(raw, "gemini", "USD")
			if len(res.Discrepancies) != 0 || res.Items[0].AmountMinor != 200 {
				t.Errorf("price %q: expected 200 with 0 discrepancies, got amount=%d disc=%+v", price, res.Items[0].AmountMinor, res.Discrepancies)
			}
		}

		parenDiscountCases := []string{"(5.00)", "($5.00)", "$(5.00)", "( 5.00 )", "USD (5.00)", "USD(5.00)", "(5.00)€", "(5.00€)"}
		for _, discStr := range parenDiscountCases {
			raw := &RawExtraction{
				Merchant:    "Discount Bistro",
				ExpenseDate: "2026-04-16",
				Currency:    "USD",
				Items: []RawLineItem{
					{Description: "Combo", Quantity: "1", TotalPrice: "25.00"},
				},
				Subtotal:   "25.00",
				Discount:   discStr,
				Total:      "20.00",
				Confidence: "high",
			}
			res := ValidateAndReconcile(raw, "gemini", "USD")
			if len(res.Discrepancies) != 0 || res.DiscountMinor != 500 || res.ComputedTotalMinor != 2000 {
				t.Errorf("discount %q: expected discount=500 total=2000 with 0 discrepancies, got discount=%d total=%d disc=%+v", discStr, res.DiscountMinor, res.ComputedTotalMinor, res.Discrepancies)
			}
		}

		// Zero-decimal trailing currency symbol inside accounting parens.
		vndParen := ValidateAndReconcile(&RawExtraction{
			Merchant:    "Pho Hoa",
			ExpenseDate: "2026-04-16",
			Currency:    "VND",
			Items:       []RawLineItem{{Description: "Pho", Quantity: "1", TotalPrice: "200,000₫"}},
			Subtotal:    "200,000",
			Discount:    "(150,000₫)",
			Total:       "50,000",
			Confidence:  "high",
		}, "gemini", "VND")
		if len(vndParen.Discrepancies) != 0 || vndParen.DiscountMinor != 150000 || vndParen.ComputedTotalMinor != 50000 {
			t.Errorf("VND paren discount: expected discount=150000 total=50000 with 0 discrepancies, got discount=%d total=%d disc=%+v", vndParen.DiscountMinor, vndParen.ComputedTotalMinor, vndParen.Discrepancies)
		}

		// Parentheses are rejected on non-discount amounts; double signs are rejected everywhere.
		invalidItemPrices := []string{"(5.00)", "($5.00)", "++2.00", "+-2.00", "-2.00", "14,50"}
		for _, bad := range invalidItemPrices {
			raw := &RawExtraction{
				Merchant:    "Strict Cafe",
				ExpenseDate: "2026-04-16",
				Currency:    "USD",
				Items:       []RawLineItem{{Description: "Bad", Quantity: "1", TotalPrice: bad}},
				Confidence:  "high",
			}
			res := ValidateAndReconcile(raw, "gemini", "USD")
			if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField); !ok {
				t.Errorf("expected INVALID_AMOUNT_FIELD for item price %q, got %+v", bad, res.Discrepancies)
			}
		}

		invalidDiscounts := []string{"(-5.00)", "--5.00", "(5.00", "5.00)", "((5.00))", "(+5.00)", "($-5.00)", "(14,50)"}
		for _, bad := range invalidDiscounts {
			raw := &RawExtraction{
				Merchant:    "Strict Cafe",
				ExpenseDate: "2026-04-16",
				Currency:    "USD",
				Items:       []RawLineItem{{Description: "Meal", Quantity: "1", TotalPrice: "20.00"}},
				Discount:    bad,
				Confidence:  "high",
			}
			res := ValidateAndReconcile(raw, "gemini", "USD")
			if _, ok := hasDiscrepancy(res.Discrepancies, DiscrepancyInvalidAmountField); !ok {
				t.Errorf("expected INVALID_AMOUNT_FIELD for discount %q, got %+v", bad, res.Discrepancies)
			}
		}
	})

	t.Run("DetectedCurrency distinguishes explicit currencies from fallback", func(t *testing.T) {
		for _, code := range []string{"EUR", "JPY", "USD"} {
			total := "10.00"
			if code == "JPY" {
				total = "1000"
			}
			raw := &RawExtraction{
				Merchant:    "Explicit Currency Shop",
				ExpenseDate: "2026-04-16",
				Currency:    code,
				Items:       []RawLineItem{{Description: "Item", Quantity: "1", TotalPrice: total}},
				Total:       total,
				Confidence:  "high",
			}
			res := ValidateAndReconcile(raw, "gemini", "CAD")
			if res.Currency != code || res.DetectedCurrency != code {
				t.Errorf("code %s: got currency=%q detected=%q", code, res.Currency, res.DetectedCurrency)
			}
			payload, err := json.Marshal(res)
			if err != nil {
				t.Fatalf("marshal failed: %v", err)
			}
			if !strings.Contains(string(payload), `"detected_currency":"`+code+`"`) {
				t.Errorf("expected detected_currency %q in JSON: %s", code, string(payload))
			}
		}

		// Ambiguous bare $ -> raw.Currency == "" -> falls back to CAD, DetectedCurrency is "" and omitted from JSON.
		ambiguousRaw := &RawExtraction{
			Merchant:    "Dollar Diner",
			ExpenseDate: "2026-04-16",
			Currency:    "",
			Items:       []RawLineItem{{Description: "Burger", Quantity: "1", TotalPrice: "15.00"}},
			Total:       "15.00",
			Confidence:  "high",
		}
		ambiguousRes := ValidateAndReconcile(ambiguousRaw, "gemini", "CAD")
		if ambiguousRes.Currency != "CAD" || ambiguousRes.DetectedCurrency != "" {
			t.Errorf("ambiguous currency: got currency=%q detected=%q, want CAD and empty", ambiguousRes.Currency, ambiguousRes.DetectedCurrency)
		}
		if _, ok := hasDiscrepancy(ambiguousRes.Discrepancies, DiscrepancyMissingCurrency); !ok {
			t.Errorf("expected MISSING_CURRENCY discrepancy, got %+v", ambiguousRes.Discrepancies)
		}
		ambiguousJSON, err := json.Marshal(ambiguousRes)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if strings.Contains(string(ambiguousJSON), "detected_currency") {
			t.Errorf("expected detected_currency omitted from JSON when empty: %s", string(ambiguousJSON))
		}

		// Unsupported currency -> falls back to CAD, DetectedCurrency is "" and omitted from JSON.
		unsupportedRaw := &RawExtraction{
			Merchant:    "Crypto Coffee",
			ExpenseDate: "2026-04-16",
			Currency:    "BTC",
			Items:       []RawLineItem{{Description: "Latte", Quantity: "1", TotalPrice: "6.00"}},
			Total:       "6.00",
			Confidence:  "high",
		}
		unsupportedRes := ValidateAndReconcile(unsupportedRaw, "gemini", "CAD")
		if unsupportedRes.Currency != "CAD" || unsupportedRes.DetectedCurrency != "" {
			t.Errorf("unsupported currency: got currency=%q detected=%q, want CAD and empty", unsupportedRes.Currency, unsupportedRes.DetectedCurrency)
		}
		if _, ok := hasDiscrepancy(unsupportedRes.Discrepancies, DiscrepancyUnsupportedCurrency); !ok {
			t.Errorf("expected UNSUPPORTED_CURRENCY discrepancy, got %+v", unsupportedRes.Discrepancies)
		}
		unsupportedJSON, err := json.Marshal(unsupportedRes)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if strings.Contains(string(unsupportedJSON), "detected_currency") {
			t.Errorf("expected detected_currency omitted from JSON for unsupported currency: %s", string(unsupportedJSON))
		}
	})
}

func TestGeminiExtractor(t *testing.T) {
	t.Run("sends valid request and parses structured response", func(t *testing.T) {
		const secretKey = "super-secret-gemini-key"

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			if r.URL.Path != "/v1beta/models/gemini-3.5-flash-lite:generateContent" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			if r.URL.RawQuery != "" {
				t.Errorf("API key must NOT be in URL query string, got %q", r.URL.RawQuery)
			}
			if got := r.Header.Get("x-goog-api-key"); got != secretKey {
				t.Errorf("expected x-goog-api-key header %q, got %q", secretKey, got)
			}

			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			genCfg, _ := payload["generationConfig"].(map[string]any)
			if genCfg["responseMimeType"] != "application/json" {
				t.Errorf("expected responseMimeType application/json, got %v", genCfg["responseMimeType"])
			}
			if genCfg["responseSchema"] == nil {
				t.Errorf("expected responseSchema in generationConfig")
			}
			if _, hasThinking := genCfg["thinkingConfig"]; hasThinking {
				t.Errorf("did not expect thinkingConfig for default model, got %v", genCfg["thinkingConfig"])
			}

			contents, _ := payload["contents"].([]any)
			firstContent, _ := contents[0].(map[string]any)
			parts, _ := firstContent["parts"].([]any)
			inlinePart, _ := parts[1].(map[string]any)
			inlineData, _ := inlinePart["inlineData"].(map[string]any)
			if inlineData["mimeType"] != "image/jpeg" {
				t.Errorf("expected mimeType image/jpeg, got %v", inlineData["mimeType"])
			}
			if inlineData["data"] != base64.StdEncoding.EncodeToString(sampleJPEG) {
				t.Errorf("base64 image payload mismatch")
			}

			extractionJSON, _ := json.Marshal(RawExtraction{
				Merchant:    "Ramen Nagi",
				Description: "Ramen dinner",
				ExpenseDate: "2026-03-18",
				Currency:    "USD",
				Items: []RawLineItem{
					{Description: "Original King", Quantity: "2", UnitPrice: "16.50", TotalPrice: "33.00"},
				},
				Subtotal:   "33.00",
				Tax:        "3.00",
				Total:      "36.00",
				Confidence: "high",
			})

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"parts": []map[string]any{
								{"text": "Let me inspect the receipt totals...", "thought": true},
								{"text": string(extractionJSON)},
							},
						},
					},
				},
			})
		}))
		defer srv.Close()

		ext := NewGeminiExtractor(secretKey, "", srv.URL, srv.Client())
		svc := NewService(ext, 1024*1024)

		ct, res, err := svc.Scan(context.Background(), sampleJPEG, "USD")
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if ct != "image/jpeg" {
			t.Errorf("expected image/jpeg, got %q", ct)
		}
		if res.Provider != "gemini" || res.Merchant != "Ramen Nagi" || res.ComputedTotalMinor != 3600 {
			t.Fatalf("unexpected extraction result: %+v", res)
		}
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies, got %+v", res.Discrepancies)
		}
	})

	t.Run("sets thinkingBudget 0 for gemini-2.5-flash", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1beta/models/gemini-2.5-flash:generateContent" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			genCfg, _ := payload["generationConfig"].(map[string]any)
			thinkingCfg, ok := genCfg["thinkingConfig"].(map[string]any)
			if !ok {
				t.Fatalf("expected thinkingConfig for gemini-2.5-flash, got %v", genCfg["thinkingConfig"])
			}
			if thinkingCfg["thinkingBudget"] != float64(0) {
				t.Errorf("expected thinkingBudget 0, got %v", thinkingCfg["thinkingBudget"])
			}

			extractionJSON, _ := json.Marshal(RawExtraction{
				Merchant:    "Cafe Test",
				ExpenseDate: "2026-03-18",
				Currency:    "USD",
				Items:       []RawLineItem{{Description: "Coffee", Quantity: "1", TotalPrice: "5.00"}},
				Subtotal:    "5.00",
				Total:       "5.00",
				Confidence:  "high",
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{"content": map[string]any{"parts": []map[string]any{{"text": string(extractionJSON)}}}},
				},
			})
		}))
		defer srv.Close()

		ext := NewGeminiExtractor("key", "gemini-2.5-flash", srv.URL, srv.Client())
		raw, err := ext.Extract(context.Background(), sampleJPEG, "image/jpeg")
		if err != nil {
			t.Fatalf("Extract failed: %v", err)
		}
		if raw.Merchant != "Cafe Test" {
			t.Fatalf("unexpected merchant: %q", raw.Merchant)
		}
	})

	t.Run("handles http error without leaking api key", func(t *testing.T) {
		const secretKey = "gem-secret-do-not-leak"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":429,"message":"quota exceeded"}}`))
		}))
		defer srv.Close()

		ext := NewGeminiExtractor(secretKey, "", srv.URL, srv.Client())
		_, err := ext.Extract(context.Background(), sampleJPEG, "image/jpeg")
		if !errors.Is(err, ErrProviderFailed) {
			t.Fatalf("expected ErrProviderFailed, got %v", err)
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("error leaked API key: %v", err)
		}
	})

	t.Run("handles malformed payload and timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"not valid json"}]}}]}`))
		}))
		defer srv.Close()

		ext := NewGeminiExtractor("key", "", srv.URL, srv.Client())
		_, err := ext.Extract(context.Background(), sampleJPEG, "image/jpeg")
		if !errors.Is(err, ErrInvalidExtraction) {
			t.Fatalf("expected ErrInvalidExtraction, got %v", err)
		}

		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
			}
		}))
		defer slowSrv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		slowExt := NewGeminiExtractor("key", "", slowSrv.URL, slowSrv.Client())
		_, err = slowExt.Extract(ctx, sampleJPEG, "image/jpeg")
		if !errors.Is(err, ErrProviderFailed) {
			t.Fatalf("expected ErrProviderFailed on timeout, got %v", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected wrapped DeadlineExceeded, got %v", err)
		}
	})
}

func TestOpenAIExtractor(t *testing.T) {
	t.Run("sends valid request and parses strict json_schema response", func(t *testing.T) {
		const secretKey = "sk-test-secret-openai"

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+secretKey {
				t.Errorf("unexpected Authorization header: %q", got)
			}

			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			if payload["model"] != "gpt-4o-mini" {
				t.Errorf("expected model gpt-4o-mini, got %v", payload["model"])
			}

			respFmt, _ := payload["response_format"].(map[string]any)
			if respFmt["type"] != "json_schema" {
				t.Errorf("expected response_format type json_schema, got %v", respFmt["type"])
			}
			js, _ := respFmt["json_schema"].(map[string]any)
			if js["name"] != "receipt_extraction" || js["strict"] != true {
				t.Errorf("unexpected json_schema config: %+v", js)
			}

			messages, _ := payload["messages"].([]any)
			userMsg, _ := messages[1].(map[string]any)
			content, _ := userMsg["content"].([]any)
			imgPart, _ := content[1].(map[string]any)
			imgURLObj, _ := imgPart["image_url"].(map[string]any)
			wantURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(samplePNG)
			if imgURLObj["url"] != wantURI {
				t.Errorf("unexpected image_url data URI")
			}

			extractionJSON, _ := json.Marshal(RawExtraction{
				Merchant:    "Tartine Bakery",
				Description: "Morning pastries",
				ExpenseDate: "2026-03-22",
				Currency:    "USD",
				Items: []RawLineItem{
					{Description: "Morning Bun", Quantity: "3", UnitPrice: "6.25", TotalPrice: "18.75"},
					{Description: "Latte", Quantity: "2", UnitPrice: "5.50", TotalPrice: "11.00"},
				},
				Subtotal:   "29.75",
				Tax:        "2.57",
				Tip:        "4.00",
				Total:      "36.32",
				Confidence: "high",
			})

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"content": string(extractionJSON),
						},
					},
				},
			})
		}))
		defer srv.Close()

		ext := NewOpenAIExtractor(secretKey, "gpt-4o-mini", srv.URL, srv.Client())
		svc := NewService(ext, 1024*1024)

		ct, res, err := svc.Scan(context.Background(), samplePNG, "USD")
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if ct != "image/png" {
			t.Errorf("expected image/png, got %q", ct)
		}
		if res.Provider != "openai" || res.Merchant != "Tartine Bakery" || res.ComputedTotalMinor != 3632 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(res.Discrepancies) != 0 {
			t.Fatalf("expected 0 discrepancies, got %+v", res.Discrepancies)
		}
	})

	t.Run("handles http error refusal and timeout", func(t *testing.T) {
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
		}))
		defer errSrv.Close()

		ext := NewOpenAIExtractor("sk-secret", "", errSrv.URL, errSrv.Client())
		_, err := ext.Extract(context.Background(), samplePNG, "image/png")
		if !errors.Is(err, ErrProviderFailed) {
			t.Fatalf("expected ErrProviderFailed, got %v", err)
		}

		refusalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"refusal":"cannot process image"}}]}`))
		}))
		defer refusalSrv.Close()

		refExt := NewOpenAIExtractor("sk-secret", "", refusalSrv.URL, refusalSrv.Client())
		_, err = refExt.Extract(context.Background(), samplePNG, "image/png")
		if !errors.Is(err, ErrInvalidExtraction) {
			t.Fatalf("expected ErrInvalidExtraction on refusal, got %v", err)
		}

		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
			}
		}))
		defer slowSrv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		slowExt := NewOpenAIExtractor("sk-secret", "", slowSrv.URL, slowSrv.Client())
		_, err = slowExt.Extract(ctx, samplePNG, "image/png")
		if !errors.Is(err, ErrProviderFailed) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected ErrProviderFailed wrapping DeadlineExceeded, got %v", err)
		}
	})
}

func TestMockExtractorAndServiceFromConfig(t *testing.T) {
	t.Run("mock extractor produces clean reconciled Bistro Lumiere receipt", func(t *testing.T) {
		svc := NewServiceFromConfig(config.Config{
			ReceiptAIProvider:     "mock",
			ReceiptScanTimeoutSec: 15,
			ReceiptMaxUploadBytes: 2 * 1024 * 1024,
		})
		if !svc.IsConfigured() || svc.ProviderName() != "mock" {
			t.Fatalf("expected configured mock service, got configured=%v provider=%q", svc.IsConfigured(), svc.ProviderName())
		}

		ct, res, err := svc.Scan(context.Background(), sampleWebP, "CAD")
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if ct != "image/webp" {
			t.Errorf("expected image/webp, got %q", ct)
		}
		if res.Merchant != "Bistro Lumiere" || len(res.Items) != 4 {
			t.Fatalf("unexpected mock receipt: %+v", res)
		}
		if res.Items[0].QuantityMilli != 4000 || res.Items[0].AmountMinor != 7200 {
			t.Errorf("expected 4x Pitchers of Beer = 7200, got %+v", res.Items[0])
		}
		if res.ComputedSubtotalMinor != 15500 || res.TaxMinor != 1395 || res.TipMinor != 2790 || res.ComputedTotalMinor != 19685 {
			t.Errorf("unexpected mock totals: %+v", res)
		}
		if len(res.Discrepancies) != 0 {
			t.Errorf("expected 0 discrepancies from mock receipt, got %+v", res.Discrepancies)
		}
	})

	t.Run("provider selection rules", func(t *testing.T) {
		// Unconfigured auto
		s := NewServiceFromConfig(config.Config{ReceiptAIProvider: "auto"})
		if s.IsConfigured() || s.ProviderName() != "" {
			t.Fatalf("expected unconfigured service")
		}
		if _, _, err := s.Scan(context.Background(), sampleJPEG, "USD"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}

		// Auto prefers Gemini when both keys present
		s = NewServiceFromConfig(config.Config{
			ReceiptAIProvider: "auto",
			GeminiAPIKey:      "g-key",
			OpenAIAPIKey:      "o-key",
		})
		if !s.IsConfigured() || s.ProviderName() != "gemini" {
			t.Fatalf("expected auto to prefer gemini, got %q", s.ProviderName())
		}

		// Auto falls back to OpenAI when only OpenAI key present
		s = NewServiceFromConfig(config.Config{
			ReceiptAIProvider: "auto",
			OpenAIAPIKey:      "o-key",
		})
		if !s.IsConfigured() || s.ProviderName() != "openai" {
			t.Fatalf("expected auto to pick openai, got %q", s.ProviderName())
		}

		// Explicit openai with both keys picks openai
		s = NewServiceFromConfig(config.Config{
			ReceiptAIProvider: "openai",
			GeminiAPIKey:      "g-key",
			OpenAIAPIKey:      "o-key",
		})
		if !s.IsConfigured() || s.ProviderName() != "openai" {
			t.Fatalf("expected explicit openai, got %q", s.ProviderName())
		}

		// Explicit gemini without key is unconfigured
		s = NewServiceFromConfig(config.Config{
			ReceiptAIProvider: "gemini",
			OpenAIAPIKey:      "o-key",
		})
		if s.IsConfigured() {
			t.Fatalf("expected explicit gemini without key to be unconfigured")
		}
	})
}
