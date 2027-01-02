package receipt

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"image/png"
	"math"
	"math/bits"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

var pngMagic = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

// currencyPrefixes holds known currency symbols and ISO codes ordered longest-first
// so multi-character symbols (e.g. "CA$", "NT$", "USD") are stripped before "$".
var currencyPrefixes = func() []string {
	seen := make(map[string]struct{})
	var list []string
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		list = append(list, s)
	}
	for _, info := range domain.SupportedCurrencies() {
		add(info.Symbol)
		add(info.Code)
	}
	// Common alternate prefix strings printed on receipts.
	add("US$")
	add("C$")
	add("RM")
	add("HK$")

	sort.Slice(list, func(i, j int) bool {
		if len(list[i]) != len(list[j]) {
			return len(list[i]) > len(list[j])
		}
		return list[i] < list[j]
	})
	return list
}()

var trailingCurrencySymbols = []string{"₫", "€", "£", "¥", "₩", "฿", "$"}

// ValidateImage verifies image size, magic bytes, decodable image headers, and
// safe pixel dimensions (<= 12000 px per side, <= 50,000,000 total pixels),
// accepting only valid JPEG, PNG, and WebP images.
func ValidateImage(data []byte, maxBytes int64) (string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxUploadBytes
	}
	if len(data) == 0 {
		return "", fmt.Errorf("%w: empty image payload", ErrInvalidImage)
	}
	if int64(len(data)) > maxBytes {
		return "", fmt.Errorf("%w: %d bytes exceeds maximum of %d bytes", ErrImageTooLarge, len(data), maxBytes)
	}

	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", fmt.Errorf("%w: invalid JPEG image header: %v", ErrInvalidImage, err)
		}
		if err := validateImageDimensions(cfg.Width, cfg.Height); err != nil {
			return "", err
		}
		return "image/jpeg", nil
	case len(data) >= 8 && bytes.Equal(data[:8], pngMagic):
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", fmt.Errorf("%w: invalid PNG image header: %v", ErrInvalidImage, err)
		}
		if err := validateImageDimensions(cfg.Width, cfg.Height); err != nil {
			return "", err
		}
		return "image/png", nil
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		w, h, err := parseWebPDimensions(data)
		if err != nil {
			return "", fmt.Errorf("%w: invalid WebP image header: %v", ErrInvalidImage, err)
		}
		if err := validateImageDimensions(w, h); err != nil {
			return "", err
		}
		return "image/webp", nil
	default:
		return "", fmt.Errorf("%w: only JPEG, PNG, and WebP images are supported", ErrInvalidImage)
	}
}

// StripImageMetadata losslessly removes EXIF, XMP, IPTC, MPF, and text/comment metadata
// segments from validated JPEG, PNG, and WebP payloads while preserving pixel data.
// If the container cannot be safely parsed, the original slice is returned unchanged.
func StripImageMetadata(data []byte, contentType string) []byte {
	switch contentType {
	case "image/jpeg":
		return stripJPEGMetadata(data)
	case "image/png":
		return stripPNGMetadata(data)
	case "image/webp":
		return stripWebPMetadata(data)
	default:
		return data
	}
}

func stripJPEGMetadata(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, 0xFF, 0xD8)
	i := 2
	for i < len(data) {
		if data[i] != 0xFF {
			return data
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return data
		}
		marker := data[i]
		i++

		if marker == 0xD9 { // EOI: stop here so trailing multi-picture (MPF) thumbnails/EXIF are dropped
			out = append(out, 0xFF, marker)
			return out
		}
		if marker == 0xDA { // SOS: copy header, then scan entropy data to next non-stuffed/non-RST marker
			if i+2 > len(data) {
				return data
			}
			segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
			if segLen < 2 || i+segLen > len(data) {
				return data
			}
			out = append(out, 0xFF, marker)
			out = append(out, data[i:i+segLen]...)
			i += segLen

			scanStart := i
			foundNextMarker := false
			for i < len(data) {
				if data[i] != 0xFF {
					i++
					continue
				}
				j := i + 1
				for j < len(data) && data[j] == 0xFF {
					j++
				}
				if j >= len(data) {
					return data
				}
				next := data[j]
				if next == 0x00 || (next >= 0xD0 && next <= 0xD7) {
					i = j + 1
					continue
				}
				out = append(out, data[scanStart:i]...)
				foundNextMarker = true
				break
			}
			if !foundNextMarker {
				return data
			}
			continue
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			out = append(out, 0xFF, marker)
			continue
		}
		if i+2 > len(data) {
			return data
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return data
		}
		// Drop APP1 (EXIF/GPS/XMP), APP2 MPF pointer, APP13 (IPTC/Photoshop), and COM (comments).
		isMPF := marker == 0xE2 && segLen >= 6 && bytes.Equal(data[i+2:i+6], []byte("MPF\x00"))
		if marker != 0xE1 && marker != 0xED && marker != 0xFE && !isMPF {
			out = append(out, 0xFF, marker)
			out = append(out, data[i:i+segLen]...)
		}
		i += segLen
	}
	return out
}

func stripWebPMetadata(data []byte) []byte {
	if len(data) < 20 || !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return data
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	riffEnd := uint64(8) + uint64(riffSize)
	if riffSize < 12 || riffEnd > uint64(len(data)) {
		return data
	}
	end := int(riffEnd)

	out := make([]byte, 0, end)
	out = append(out, data[:12]...)
	vp8xPayloadOffset := -1

	i := 12
	for i < end {
		if i+8 > end {
			return data
		}
		chunkType := string(data[i : i+4])
		chunkSize := binary.LittleEndian.Uint32(data[i+4 : i+8])
		padded := uint64(chunkSize) + uint64(chunkSize&1)
		total := uint64(8) + padded
		if uint64(i)+total > uint64(end) {
			return data
		}
		switch chunkType {
		case "EXIF", "XMP ":
			// Drop EXIF/GPS and XMP metadata chunks.
		case "VP8X":
			if chunkSize < 10 {
				return data
			}
			vp8xPayloadOffset = len(out) + 8
			out = append(out, data[i:i+int(total)]...)
		default:
			out = append(out, data[i:i+int(total)]...)
		}
		i += int(total)
	}

	if vp8xPayloadOffset >= 0 && vp8xPayloadOffset < len(out) {
		// Clear VP8X EXIF (bit 3 = 0x08) and XMP (bit 2 = 0x04) feature flags.
		out[vp8xPayloadOffset] &^= 0x0C
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

func stripPNGMetadata(data []byte) []byte {
	if len(data) < 8 || !bytes.Equal(data[:8], pngMagic) {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:8]...)
	i := 8
	for i < len(data) {
		if i+12 > len(data) {
			return data
		}
		chunkLen := uint64(binary.BigEndian.Uint32(data[i : i+4]))
		chunkType := string(data[i+4 : i+8])
		total := uint64(12) + chunkLen
		if uint64(i)+total > uint64(len(data)) {
			return data
		}
		switch chunkType {
		case "eXIf", "tEXt", "iTXt", "zTXt", "tIME":
			// Drop metadata chunk.
		default:
			out = append(out, data[i:i+int(total)]...)
		}
		i += int(total)
		if chunkType == "IEND" {
			return out
		}
	}
	return out
}

func validateImageDimensions(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("%w: invalid image dimensions %dx%d", ErrInvalidImage, width, height)
	}
	if width > MaxImageDimensionPx || height > MaxImageDimensionPx {
		return fmt.Errorf("%w: image dimensions %dx%d exceed maximum of %d pixels per side", ErrInvalidImage, width, height, MaxImageDimensionPx)
	}
	if pixels := int64(width) * int64(height); pixels > MaxImagePixels {
		return fmt.Errorf("%w: image pixel count %d (%dx%d) exceeds maximum of %d pixels", ErrInvalidImage, pixels, width, height, MaxImagePixels)
	}
	return nil
}

func parseWebPDimensions(data []byte) (int, int, error) {
	// Minimum RIFF header (12 bytes) + first chunk header (8 bytes).
	if len(data) < 20 {
		return 0, 0, fmt.Errorf("truncated WebP header")
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	if riffSize < 12 || uint64(riffSize)+8 > uint64(len(data)) {
		return 0, 0, fmt.Errorf("truncated WebP RIFF container")
	}

	chunkType := string(data[12:16])
	chunkSize := binary.LittleEndian.Uint32(data[16:20])
	if uint64(20)+uint64(chunkSize) > uint64(len(data)) {
		return 0, 0, fmt.Errorf("truncated WebP %s chunk", chunkType)
	}
	payload := data[20 : 20+chunkSize]

	switch chunkType {
	case "VP8 ":
		// Lossy VP8 bitstream: 3-byte frame tag + 3-byte start code (9D 01 2A) + 2-byte width + 2-byte height.
		if len(payload) < 10 {
			return 0, 0, fmt.Errorf("truncated VP8 frame header")
		}
		if payload[0]&0x01 != 0 {
			return 0, 0, fmt.Errorf("VP8 frame is not a keyframe")
		}
		if payload[3] != 0x9D || payload[4] != 0x01 || payload[5] != 0x2A {
			return 0, 0, fmt.Errorf("invalid VP8 keyframe signature")
		}
		width := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3FFF)
		height := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3FFF)
		return width, height, nil

	case "VP8L":
		// Lossless VP8L bitstream: 0x2F signature + 32-bit packed (14-bit width-1, 14-bit height-1, 1-bit alpha, 3-bit version=0).
		if len(payload) < 5 {
			return 0, 0, fmt.Errorf("truncated VP8L header")
		}
		if payload[0] != 0x2F {
			return 0, 0, fmt.Errorf("invalid VP8L signature")
		}
		headerBits := binary.LittleEndian.Uint32(payload[1:5])
		if (headerBits>>29)&0x07 != 0 {
			return 0, 0, fmt.Errorf("unsupported VP8L version")
		}
		width := int(headerBits&0x3FFF) + 1
		height := int((headerBits>>14)&0x3FFF) + 1
		return width, height, nil

	case "VP8X":
		// Extended WebP header: 10-byte payload (flags, 3 reserved bytes, 24-bit width-1, 24-bit height-1).
		if len(payload) != 10 {
			return 0, 0, fmt.Errorf("invalid VP8X header length %d", len(payload))
		}
		width := int(uint32(payload[4])|uint32(payload[5])<<8|uint32(payload[6])<<16) + 1
		height := int(uint32(payload[7])|uint32(payload[8])<<8|uint32(payload[9])<<16) + 1
		return width, height, nil

	default:
		return 0, 0, fmt.Errorf("unsupported WebP chunk %q", chunkType)
	}
}

// ParseQuantityToMilli strictly parses a positive decimal quantity string into
// integer milli-units (scale 1000: "1" -> 1000, "4" -> 4000, "1.5" -> 1500, "0.25" -> 250).
// An empty string defaults to 1000 (1.000). Rejects <= 0, > 3 fractional digits, and overflow.
func ParseQuantityToMilli(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return QuantityScale, nil
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("invalid quantity %q: sign not allowed", raw)
	}

	dotIdx := strings.IndexByte(s, '.')
	wholeStr := s
	fracStr := ""

	if dotIdx >= 0 {
		if strings.IndexByte(s[dotIdx+1:], '.') >= 0 {
			return 0, fmt.Errorf("invalid quantity %q: multiple decimal points", raw)
		}
		wholeStr = s[:dotIdx]
		fracStr = s[dotIdx+1:]
		if fracStr == "" {
			return 0, fmt.Errorf("invalid quantity %q: trailing decimal point", raw)
		}
		if len(fracStr) > 3 {
			return 0, fmt.Errorf("invalid quantity %q: at most 3 fractional digits allowed", raw)
		}
	}

	if wholeStr == "" && fracStr == "" {
		return 0, fmt.Errorf("invalid quantity %q", raw)
	}

	var whole int64
	for i := range len(wholeStr) {
		ch := wholeStr[i]
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("invalid quantity %q: unexpected character %q", raw, ch)
		}
		digit := int64(ch - '0')
		if whole > (math.MaxInt64-digit)/10 {
			return 0, fmt.Errorf("invalid quantity %q: overflow", raw)
		}
		whole = whole*10 + digit
	}

	var frac int64
	for i := range len(fracStr) {
		ch := fracStr[i]
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("invalid quantity %q: unexpected character %q", raw, ch)
		}
		frac = frac*10 + int64(ch-'0')
	}
	for i := len(fracStr); i < 3; i++ {
		frac *= 10
	}

	if whole > (math.MaxInt64-frac)/QuantityScale {
		return 0, fmt.Errorf("invalid quantity %q: overflow", raw)
	}
	milli := whole*QuantityScale + frac
	if milli <= 0 {
		return 0, fmt.Errorf("invalid quantity %q: must be greater than zero", raw)
	}
	if milli > MaxQuantityMilli {
		return 0, fmt.Errorf("invalid quantity %q: exceeds maximum supported quantity", raw)
	}
	return milli, nil
}

// ValidateAndReconcile deterministically parses all monetary values and quantities
// from a RawExtraction into integer minor units and reconciles arithmetic.
// It NEVER silently invents or adjusts line item amounts or totals to make math match;
// instead, every discrepancy is surfaced explicitly in Discrepancies.
func ValidateAndReconcile(raw *RawExtraction, provider string, fallbackCurrency string) *ValidatedExtraction {
	if raw == nil {
		raw = &RawExtraction{}
	}

	res := &ValidatedExtraction{
		Provider:      strings.TrimSpace(provider),
		Merchant:      strings.TrimSpace(raw.Merchant),
		Description:   strings.TrimSpace(raw.Description),
		Notes:         strings.TrimSpace(raw.Notes),
		Items:         make([]ValidatedItem, 0, len(raw.Items)),
		Discrepancies: make([]Discrepancy, 0),
	}

	// 1. Resolve currency without silently dropping warnings.
	fallback := strings.ToUpper(strings.TrimSpace(fallbackCurrency))
	if !domain.IsValidCurrency(fallback) {
		fallback = "USD"
	}

	rawCurrency := strings.ToUpper(strings.TrimSpace(raw.Currency))
	switch {
	case rawCurrency == "":
		res.Currency = fallback
		res.DetectedCurrency = ""
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyMissingCurrency,
			Severity: SeverityWarning,
			Field:    "currency",
			Message:  fmt.Sprintf("Receipt currency was not detected; using %s for parsing — please verify.", fallback),
			Details: map[string]any{
				"fallback_currency": fallback,
			},
		})
	case !domain.IsValidCurrency(rawCurrency):
		res.Currency = fallback
		res.DetectedCurrency = ""
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyUnsupportedCurrency,
			Severity: SeverityWarning,
			Field:    "currency",
			Message:  fmt.Sprintf("Currency %q is not supported; using %s for parsing — please verify.", rawCurrency, fallback),
			Details: map[string]any{
				"extracted_currency": rawCurrency,
				"fallback_currency":  fallback,
			},
		})
	default:
		res.Currency = rawCurrency
		res.DetectedCurrency = rawCurrency
	}

	// 2. Validate expense date (YYYY-MM-DD real calendar date).
	rawDate := strings.TrimSpace(raw.ExpenseDate)
	if rawDate == "" {
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyMissingDate,
			Severity: SeverityWarning,
			Field:    "expense_date",
			Message:  "Receipt date was not detected; please confirm the expense date.",
		})
	} else if isValidExpenseDate(rawDate) {
		res.ExpenseDate = rawDate
	} else {
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyMissingDate,
			Severity: SeverityWarning,
			Field:    "expense_date",
			Message:  fmt.Sprintf("Extracted receipt date %q is not a valid YYYY-MM-DD date; please confirm.", rawDate),
			Details: map[string]any{
				"raw_value": rawDate,
			},
		})
	}

	// 3. Parse and validate line items.
	var computedSubtotal int64
	for i, rawItem := range raw.Items {
		desc := strings.TrimSpace(rawItem.Description)
		rawQty := strings.TrimSpace(rawItem.Quantity)
		rawUnit := strings.TrimSpace(rawItem.UnitPrice)
		rawTotal := strings.TrimSpace(rawItem.TotalPrice)

		if desc == "" && rawUnit == "" && rawTotal == "" {
			continue
		}

		qtyMilli, err := ParseQuantityToMilli(rawQty)
		qtyValid := err == nil
		if !qtyValid {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityWarning,
				Field:    fmt.Sprintf("items[%d].quantity", i),
				Message:  fmt.Sprintf("Item %d (%q) has an invalid quantity %q.", i+1, desc, rawQty),
				Details: map[string]any{
					"item_index": i,
					"raw_value":  rawQty,
					"error":      err.Error(),
				},
			})
			qtyMilli = QuantityScale
		}

		var unitPriceMinor *int64
		if rawUnit != "" {
			parsedUnit, unitErr := parseReceiptAmount(rawUnit, res.Currency, false)
			if unitErr != nil {
				res.Discrepancies = append(res.Discrepancies, Discrepancy{
					Code:     DiscrepancyInvalidAmountField,
					Severity: SeverityWarning,
					Field:    fmt.Sprintf("items[%d].unit_price", i),
					Message:  fmt.Sprintf("Item %d (%q) has an invalid unit price %q.", i+1, desc, rawUnit),
					Details: map[string]any{
						"item_index": i,
						"raw_value":  rawUnit,
						"error":      unitErr.Error(),
					},
				})
			} else {
				v := parsedUnit
				unitPriceMinor = &v
			}
		}

		var amountMinor int64
		totalValid := false
		derivedTotal := false
		if rawTotal == "" {
			if qtyValid && unitPriceMinor != nil {
				if expected, ok := roundMulDiv1000(qtyMilli, *unitPriceMinor); ok && expected <= domain.MaxAmountMinor {
					amountMinor = expected
					totalValid = true
					derivedTotal = true
				} else {
					res.Discrepancies = append(res.Discrepancies, Discrepancy{
						Code:     DiscrepancyInvalidAmountField,
						Severity: SeverityError,
						Field:    fmt.Sprintf("items[%d].total_price", i),
						Message:  fmt.Sprintf("Item %d (%q) total price computed from quantity × unit price exceeds supported range.", i+1, desc),
						Details: map[string]any{
							"item_index":       i,
							"quantity_milli":   qtyMilli,
							"unit_price_minor": *unitPriceMinor,
						},
					})
				}
			} else {
				res.Discrepancies = append(res.Discrepancies, Discrepancy{
					Code:     DiscrepancyInvalidAmountField,
					Severity: SeverityError,
					Field:    fmt.Sprintf("items[%d].total_price", i),
					Message:  fmt.Sprintf("Item %d (%q) is missing a total price.", i+1, desc),
					Details: map[string]any{
						"item_index": i,
						"raw_value":  rawTotal,
					},
				})
			}
		} else {
			parsedTotal, totalErr := parseReceiptAmount(rawTotal, res.Currency, false)
			if totalErr != nil {
				res.Discrepancies = append(res.Discrepancies, Discrepancy{
					Code:     DiscrepancyInvalidAmountField,
					Severity: SeverityError,
					Field:    fmt.Sprintf("items[%d].total_price", i),
					Message:  fmt.Sprintf("Item %d (%q) has an invalid total price %q.", i+1, desc, rawTotal),
					Details: map[string]any{
						"item_index": i,
						"raw_value":  rawTotal,
						"error":      totalErr.Error(),
					},
				})
			} else {
				amountMinor = parsedTotal
				totalValid = true
			}
		}

		if qtyValid && unitPriceMinor != nil && totalValid && !derivedTotal {
			expected, ok := roundMulDiv1000(qtyMilli, *unitPriceMinor)
			if !ok || expected != amountMinor {
				details := map[string]any{
					"item_index":       i,
					"description":      desc,
					"quantity_milli":   qtyMilli,
					"unit_price_minor": *unitPriceMinor,
					"extracted_minor":  amountMinor,
				}
				if ok {
					details["expected_minor"] = expected
					details["diff_minor"] = amountMinor - expected
				}
				res.Discrepancies = append(res.Discrepancies, Discrepancy{
					Code:     DiscrepancyItemPriceMismatch,
					Severity: SeverityWarning,
					Field:    fmt.Sprintf("items[%d]", i),
					Message: fmt.Sprintf(
						"Item %q: quantity × unit price (%s) does not match line total (%s).",
						desc,
						domain.FormatMinor(expected, res.Currency),
						domain.FormatMinor(amountMinor, res.Currency),
					),
					Details: details,
				})
			}
		}

		res.Items = append(res.Items, ValidatedItem{
			Description:    desc,
			QuantityMilli:  qtyMilli,
			UnitPriceMinor: unitPriceMinor,
			AmountMinor:    amountMinor,
		})

		if next, ok := addInt64Checked(computedSubtotal, amountMinor); ok {
			computedSubtotal = next
		} else {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityError,
				Field:    "subtotal",
				Message:  "Sum of extracted line item amounts exceeds supported range.",
			})
		}
	}

	res.ComputedSubtotalMinor = computedSubtotal

	if len(res.Items) == 0 {
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyNoItemsExtracted,
			Severity: SeverityError,
			Field:    "items",
			Message:  "No line items could be extracted from the receipt.",
		})
	}

	// 4. Parse summary amounts without modifying or inventing values.
	if rawSubtotal := strings.TrimSpace(raw.Subtotal); rawSubtotal != "" {
		if parsed, err := parseReceiptAmount(rawSubtotal, res.Currency, false); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityWarning,
				Field:    "subtotal",
				Message:  fmt.Sprintf("Extracted subtotal %q could not be parsed.", rawSubtotal),
				Details:  map[string]any{"raw_value": rawSubtotal, "error": err.Error()},
			})
		} else {
			v := parsed
			res.ExtractedSubtotalMinor = &v
		}
	}

	if rawTax := strings.TrimSpace(raw.Tax); rawTax != "" {
		if parsed, err := parseReceiptAmount(rawTax, res.Currency, false); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityError,
				Field:    "tax",
				Message:  fmt.Sprintf("Extracted tax %q could not be parsed.", rawTax),
				Details:  map[string]any{"raw_value": rawTax, "error": err.Error()},
			})
		} else {
			res.TaxMinor = parsed
		}
	}

	if rawTip := strings.TrimSpace(raw.Tip); rawTip != "" {
		if parsed, err := parseReceiptAmount(rawTip, res.Currency, false); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityError,
				Field:    "tip",
				Message:  fmt.Sprintf("Extracted tip %q could not be parsed.", rawTip),
				Details:  map[string]any{"raw_value": rawTip, "error": err.Error()},
			})
		} else {
			res.TipMinor = parsed
		}
	}

	if rawFee := strings.TrimSpace(raw.Fee); rawFee != "" {
		if parsed, err := parseReceiptAmount(rawFee, res.Currency, false); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityError,
				Field:    "fee",
				Message:  fmt.Sprintf("Extracted fee %q could not be parsed.", rawFee),
				Details:  map[string]any{"raw_value": rawFee, "error": err.Error()},
			})
		} else {
			res.FeeMinor = parsed
		}
	}

	if rawDiscount := strings.TrimSpace(raw.Discount); rawDiscount != "" {
		if parsed, err := parseReceiptAmount(rawDiscount, res.Currency, true); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityError,
				Field:    "discount",
				Message:  fmt.Sprintf("Extracted discount %q could not be parsed.", rawDiscount),
				Details:  map[string]any{"raw_value": rawDiscount, "error": err.Error()},
			})
		} else {
			res.DiscountMinor = parsed
		}
	}

	if rawTotal := strings.TrimSpace(raw.Total); rawTotal != "" {
		if parsed, err := parseReceiptAmount(rawTotal, res.Currency, false); err != nil {
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyInvalidAmountField,
				Severity: SeverityWarning,
				Field:    "total",
				Message:  fmt.Sprintf("Extracted total %q could not be parsed.", rawTotal),
				Details:  map[string]any{"raw_value": rawTotal, "error": err.Error()},
			})
		} else {
			v := parsed
			res.ExtractedTotalMinor = &v
		}
	}

	// 5. Reconcile subtotal and grand total.
	res.ComputedTotalMinor = res.ComputedSubtotalMinor + res.TaxMinor + res.TipMinor + res.FeeMinor - res.DiscountMinor

	if res.ExtractedSubtotalMinor != nil && *res.ExtractedSubtotalMinor != res.ComputedSubtotalMinor {
		diff := res.ComputedSubtotalMinor - *res.ExtractedSubtotalMinor
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancySubtotalMismatch,
			Severity: SeverityError,
			Field:    "subtotal",
			Message: fmt.Sprintf(
				"Sum of line items (%s) does not match extracted subtotal (%s).",
				domain.FormatMinor(res.ComputedSubtotalMinor, res.Currency),
				domain.FormatMinor(*res.ExtractedSubtotalMinor, res.Currency),
			),
			Details: map[string]any{
				"extracted_minor": *res.ExtractedSubtotalMinor,
				"computed_minor":  res.ComputedSubtotalMinor,
				"diff_minor":      diff,
			},
		})
	}

	if res.ExtractedTotalMinor != nil {
		diff := res.ComputedTotalMinor - *res.ExtractedTotalMinor
		switch {
		case diff == 0:
			// Final total reconciles.
		case res.TipMinor > 0 && diff == res.TipMinor:
			// Extracted total reconciles exactly as pre-tip total (e.g. printed Grand Total + tip).
		default:
			res.Discrepancies = append(res.Discrepancies, Discrepancy{
				Code:     DiscrepancyTotalMismatch,
				Severity: SeverityError,
				Field:    "total",
				Message: fmt.Sprintf(
					"Computed total (%s) does not match extracted receipt total (%s).",
					domain.FormatMinor(res.ComputedTotalMinor, res.Currency),
					domain.FormatMinor(*res.ExtractedTotalMinor, res.Currency),
				),
				Details: map[string]any{
					"extracted_minor": *res.ExtractedTotalMinor,
					"computed_minor":  res.ComputedTotalMinor,
					"diff_minor":      diff,
				},
			})
		}
	}

	if res.ComputedTotalMinor <= 0 {
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyNegativeComputedTotal,
			Severity: SeverityError,
			Field:    "total",
			Message: fmt.Sprintf(
				"Computed receipt total (%s) must be greater than zero.",
				domain.FormatMinor(res.ComputedTotalMinor, res.Currency),
			),
			Details: map[string]any{
				"computed_minor": res.ComputedTotalMinor,
			},
		})
	}

	// 6. Confidence evaluation.
	confidence := strings.ToLower(strings.TrimSpace(raw.Confidence))
	switch confidence {
	case ConfidenceHigh, ConfidenceMedium, ConfidenceLow:
		res.Confidence = confidence
	default:
		res.Confidence = ConfidenceMedium
	}
	if res.Confidence == ConfidenceLow {
		res.Discrepancies = append(res.Discrepancies, Discrepancy{
			Code:     DiscrepancyLowConfidence,
			Severity: SeverityWarning,
			Field:    "confidence",
			Message:  "Receipt scan confidence is low; please carefully verify all extracted items and totals.",
		})
	}

	return res
}

func parseReceiptAmount(raw string, currency string, allowLeadingMinus bool) (int64, error) {
	cleaned := cleanAmountString(raw, allowLeadingMinus)
	return domain.ParseNonNegativeAmountToMinor(cleaned, currency)
}

func cleanAmountString(raw string, allowLeadingMinus bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}

	s, strippedTrailing := stripTrailingCurrencySymbol(s)
	s, strippedSign := stripSignOrParens(s, allowLeadingMinus)
	s = strings.TrimSpace(stripLeadingCurrencyPrefix(s))
	if !strippedSign {
		s, _ = stripSignOrParens(s, allowLeadingMinus)
	}
	if !strippedTrailing {
		s, _ = stripTrailingCurrencySymbol(s)
	}

	if isThousandsFormatted(s) {
		s = strings.ReplaceAll(s, ",", "")
	}
	return s
}

func stripSignOrParens(s string, allowNegative bool) (string, bool) {
	switch {
	case allowNegative && strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"):
		return strings.TrimSpace(s[1 : len(s)-1]), true
	case strings.HasPrefix(s, "+"):
		return strings.TrimSpace(s[1:]), true
	case allowNegative && strings.HasPrefix(s, "-"):
		return strings.TrimSpace(s[1:]), true
	default:
		return s, false
	}
}

func stripTrailingCurrencySymbol(s string) (string, bool) {
	for _, sym := range trailingCurrencySymbols {
		if strings.HasSuffix(s, sym) {
			return strings.TrimSpace(strings.TrimSuffix(s, sym)), true
		}
	}
	return s, false
}

func stripLeadingCurrencyPrefix(s string) string {
	upper := strings.ToUpper(s)
	for _, prefix := range currencyPrefixes {
		upperPrefix := strings.ToUpper(prefix)
		if !strings.HasPrefix(upper, upperPrefix) {
			continue
		}
		rest := s[len(prefix):]
		if rest == "" {
			continue
		}
		// If the prefix is alphabetic (e.g. "USD", "CHF", "Rp"), require a separator,
		// digit, sign, or opening parenthesis next so we never strip letters from arbitrary invalid text.
		if isAllASCIIAlpha(prefix) {
			next := rest[0]
			if next != ' ' && next != '\t' && next != '-' && next != '+' && next != '(' && next != '.' && (next < '0' || next > '9') {
				continue
			}
		}
		return rest
	}
	return s
}

func isAllASCIIAlpha(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		ch := s[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')) {
			return false
		}
	}
	return true
}

// isThousandsFormatted reports whether s uses strict US/ISO thousands commas
// (e.g. "1,234.56" or "50,000"). Strings like "14,50" return false so European
// decimal commas are never silently turned into 100x larger integers.
func isThousandsFormatted(s string) bool {
	if !strings.ContainsRune(s, ',') {
		return false
	}
	intPart := s
	if dotIdx := strings.IndexByte(s, '.'); dotIdx >= 0 {
		intPart = s[:dotIdx]
		fracPart := s[dotIdx+1:]
		if fracPart == "" {
			return false
		}
		for i := range len(fracPart) {
			if fracPart[i] < '0' || fracPart[i] > '9' {
				return false
			}
		}
	}

	groups := strings.Split(intPart, ",")
	if len(groups) < 2 {
		return false
	}
	if len(groups[0]) < 1 || len(groups[0]) > 3 || !isAllDigits(groups[0]) {
		return false
	}
	for _, g := range groups[1:] {
		if len(g) != 3 || !isAllDigits(g) {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidExpenseDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return false
	}
	return t.Format("2006-01-02") == s && t.Year() >= 1900 && t.Year() <= 2100
}

// roundMulDiv1000 computes round(qtyMilli * unitPriceMinor / 1000) using exact
// 128-bit integer arithmetic with half-up rounding and zero floating-point math.
func roundMulDiv1000(qtyMilli, unitPriceMinor int64) (int64, bool) {
	if qtyMilli < 0 || unitPriceMinor < 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(qtyMilli), uint64(unitPriceMinor))
	lo, carry := bits.Add64(lo, uint64(QuantityScale/2), 0)
	hi += carry
	if hi >= uint64(QuantityScale) {
		return 0, false
	}
	q, _ := bits.Div64(hi, lo, uint64(QuantityScale))
	if q > math.MaxInt64 {
		return 0, false
	}
	return int64(q), true
}

func addInt64Checked(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, false
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, false
	}
	return a + b, true
}
