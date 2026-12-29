package receipt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
)

var (
	sampleJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	samplePNG  = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	sampleWebP = []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
)

func hasDiscrepancy(list []Discrepancy, code string) (*Discrepancy, bool) {
	for i := range list {
		if list[i].Code == code {
			return &list[i], true
		}
	}
	return nil, false
}

func TestValidateImage(t *testing.T) {
	t.Run("accepts jpeg png webp", func(t *testing.T) {
		cases := []struct {
			name string
			data []byte
			want string
		}{
			{"jpeg", sampleJPEG, "image/jpeg"},
			{"png", samplePNG, "image/png"},
			{"webp", sampleWebP, "image/webp"},
		}
		for _, tc := range cases {
			ct, err := ValidateImage(tc.data, 1024)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tc.name, err)
			}
			if ct != tc.want {
				t.Fatalf("%s: got content type %q, want %q", tc.name, ct, tc.want)
			}
		}
	})

	t.Run("rejects unsafe or unsupported payloads", func(t *testing.T) {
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
		}
		for _, tc := range cases {
			_, err := ValidateImage(tc.data, 1024)
			if !errors.Is(err, ErrInvalidImage) {
				t.Errorf("%s: expected ErrInvalidImage, got %v", tc.name, err)
			}
		}
	})

	t.Run("rejects oversized image", func(t *testing.T) {
		big := make([]byte, 128)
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
