package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

const (
	defaultGeminiModel   = "gemini-3.5-flash-lite"
	defaultGeminiBaseURL = "https://generativelanguage.googleapis.com"
	defaultOpenAIModel   = "gpt-4o-mini"
	defaultOpenAIBaseURL = "https://api.openai.com"
	defaultHTTPTimeout   = 30 * time.Second

	maxProviderResponseBytes = 2 * 1024 * 1024 // 2 MiB safety cap on provider responses
)

var extractionSystemPrompt = fmt.Sprintf(`You are a precision receipt parser for an expense-splitting app.
Extract all visible information from the receipt image strictly following the output JSON schema.

Rules:
1. Represent EVERY monetary amount and quantity as a plain decimal string (for example "14.50", "1", "4", "50000"). NEVER output JSON floats, currency symbols, or thousands commas inside numeric strings.
2. Use the currency's decimal places: zero-decimal currencies (%s) as integers ("1200", "50000"); three-decimal currencies (%s) with up to 3 decimals ("1.250").
3. Currency: set "currency" to a 3-letter uppercase ISO 4217 code only when explicitly printed or unambiguous ("USD", "CAD", "EUR", "GBP", "JPY", "AUD", "€", "£", "CA$", "A$", "US$", "NT$", "HK$", "S$", "MX$", "₩", "₫", or "¥" with Japanese/Chinese cues). A bare "$" is ambiguous across multiple countries — NEVER guess "USD"; return "". Extract every amount in ONE single currency (for dual-currency/DCC receipts, use the receipt's primary itemized currency).
4. Set "expense_date" to YYYY-MM-DD, or "" if no clear date is printed.
5. Line items:
   - Fold indented/secondary POS modifiers into their parent item instead of emitting separate lines: append unpriced or $0.00 modifiers to the parent description ("Espresso Martini (Grey Goose)"); for priced upcharges (whether parent + upcharge or unpriced parent + modifier price), emit ONE combined item with the combined total_price and unit_price="".
   - Multi-quantity lines: total_price is ALWAYS the extended line total for all units; unit_price is the per-unit price (or "" if not printed); default quantity="1". Example: "Miyabi Omakase (4 @145.00) 580.00" -> description="Miyabi Omakase", quantity="4", unit_price="145.00", total_price="580.00".
6. Totals, charges, and discounts:
   - Set "discount" to a positive decimal string ("5.00") if present, or "" if none.
   - Put mandatory service charges, auto-gratuity, or kitchen fees in "fee" (or printed actual gratuity in "tip"), never duplicated in "items". For tax-inclusive receipts (Subtotal == Total with an informational "Includes VAT/GST/Tax" note), set "tax": "" and mention it in "notes".
   - Extract the final bill total, including any actual tip. Prefer "Total With Tip" or a completed handwritten final total over "Grand Total" or "Total". If only a pre-tip total is shown, copy it exactly and extract the tip separately. Never calculate a missing total. Ignore suggested tips, payment amounts, change, and remaining balances.
7. Accuracy: before returning, double-check that item totals sum to subtotal and subtotal + tax + fee - discount (+ tip when included in the printed total) matches the printed total, re-checking for split modifiers, swapped unit/total prices, or duplicated charges. NEVER invent, guess, or fudge printed numbers. If text is blurry or cut off, leave the unreadable field "", set confidence to "low", and explain in "notes".`, currencyCodesWithDecimals(0), currencyCodesWithDecimals(3))

// currencyCodesWithDecimals lists supported currency codes with the given minor-unit
// precision, e.g. "JPY, VND, ..." for 0.
func currencyCodesWithDecimals(decimals int) string {
	var codes []string
	for _, c := range domain.SupportedCurrencies() {
		if c.Decimals == decimals {
			codes = append(codes, c.Code)
		}
	}
	return strings.Join(codes, ", ")
}

const extractionUserPrompt = "Extract the merchant, date, currency, every line item, subtotal, tax, tip, fee, discount, and total from this receipt image."

// GeminiExtractor extracts structured receipt data via the Google Gemini generateContent REST API.
type GeminiExtractor struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
}

// NewGeminiExtractor constructs a GeminiExtractor using pure net/http.
func NewGeminiExtractor(apiKey, model, baseURL string, httpClient *http.Client) *GeminiExtractor {
	model = strings.TrimSpace(model)
	if model == "" {
		model = defaultGeminiModel
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultGeminiBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &GeminiExtractor{
		apiKey:     strings.TrimSpace(apiKey),
		model:      model,
		baseURL:    baseURL,
		httpClient: httpClient,
	}
}

// ProviderName identifies this extractor as "gemini".
func (g *GeminiExtractor) ProviderName() string {
	return "gemini"
}

// Extract sends the receipt image to Gemini and decodes the structured JSON extraction.
func (g *GeminiExtractor) Extract(ctx context.Context, imageBytes []byte, contentType string) (*RawExtraction, error) {
	if g.apiKey == "" {
		return nil, ErrUnavailable
	}

	genCfg := map[string]any{
		"temperature":      0,
		"responseMimeType": "application/json",
		"responseSchema":   geminiResponseSchema(),
	}
	if strings.HasPrefix(strings.ToLower(g.model), "gemini-2.5-flash") {
		genCfg["thinkingConfig"] = map[string]any{
			"thinkingBudget": 0,
		}
	}

	reqPayload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]any{
				{"text": extractionSystemPrompt},
			},
		},
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{"text": extractionUserPrompt},
					{
						"inlineData": map[string]any{
							"mimeType": contentType,
							"data":     base64.StdEncoding.EncodeToString(imageBytes),
						},
					},
				},
			},
		},
		"generationConfig": genCfg,
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal gemini request: %v", ErrProviderFailed, err)
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.baseURL, url.PathEscape(g.model))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build gemini request: %v", ErrProviderFailed, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: gemini request failed: %w", ErrProviderFailed, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read gemini response: %w", ErrProviderFailed, err)
	}

	var parsed geminiAPIResponse
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = json.Unmarshal(respBytes, &parsed)
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			return nil, fmt.Errorf("%w: gemini HTTP %d: %s", ErrProviderFailed, resp.StatusCode, truncateErrorMessage(parsed.Error.Message))
		}
		return nil, fmt.Errorf("%w: gemini HTTP %d", ErrProviderFailed, resp.StatusCode)
	}

	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode gemini envelope: %v", ErrInvalidExtraction, err)
	}
	if len(parsed.Candidates) == 0 {
		return nil, fmt.Errorf("%w: gemini returned no candidates", ErrInvalidExtraction)
	}

	var textBuilder strings.Builder
	for _, part := range parsed.Candidates[0].Content.Parts {
		if part.Thought {
			continue
		}
		if part.Text != "" {
			textBuilder.WriteString(part.Text)
		}
	}
	jsonText := stripJSONCodeFence(textBuilder.String())
	if jsonText == "" {
		return nil, fmt.Errorf("%w: gemini returned empty content", ErrInvalidExtraction)
	}

	var raw RawExtraction
	if err := json.Unmarshal([]byte(jsonText), &raw); err != nil {
		return nil, fmt.Errorf("%w: decode gemini extraction JSON: %v", ErrInvalidExtraction, err)
	}
	return &raw, nil
}

type geminiAPIResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought,omitempty"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error,omitempty"`
}

func geminiResponseSchema() map[string]any {
	return map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"merchant":     map[string]any{"type": "STRING"},
			"description":  map[string]any{"type": "STRING"},
			"expense_date": map[string]any{"type": "STRING"},
			"currency":     map[string]any{"type": "STRING"},
			"items": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"description": map[string]any{"type": "STRING"},
						"quantity":    map[string]any{"type": "STRING"},
						"unit_price":  map[string]any{"type": "STRING"},
						"total_price": map[string]any{"type": "STRING"},
					},
					"required": []string{"description", "quantity", "unit_price", "total_price"},
				},
			},
			"subtotal":   map[string]any{"type": "STRING"},
			"tax":        map[string]any{"type": "STRING"},
			"tip":        map[string]any{"type": "STRING"},
			"fee":        map[string]any{"type": "STRING"},
			"discount":   map[string]any{"type": "STRING"},
			"total":      map[string]any{"type": "STRING"},
			"confidence": map[string]any{"type": "STRING", "enum": []string{"high", "medium", "low"}},
			"notes":      map[string]any{"type": "STRING"},
		},
		"required": []string{
			"merchant",
			"description",
			"expense_date",
			"currency",
			"items",
			"subtotal",
			"tax",
			"tip",
			"fee",
			"discount",
			"total",
			"confidence",
			"notes",
		},
	}
}

// OpenAIExtractor extracts structured receipt data via the OpenAI Chat Completions REST API.
type OpenAIExtractor struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
}

// NewOpenAIExtractor constructs an OpenAIExtractor using pure net/http.
func NewOpenAIExtractor(apiKey, model, baseURL string, httpClient *http.Client) *OpenAIExtractor {
	model = strings.TrimSpace(model)
	if model == "" {
		model = defaultOpenAIModel
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &OpenAIExtractor{
		apiKey:     strings.TrimSpace(apiKey),
		model:      model,
		baseURL:    baseURL,
		httpClient: httpClient,
	}
}

// ProviderName identifies this extractor as "openai".
func (o *OpenAIExtractor) ProviderName() string {
	return "openai"
}

// Extract sends the receipt image to OpenAI Chat Completions with strict JSON schema output.
func (o *OpenAIExtractor) Extract(ctx context.Context, imageBytes []byte, contentType string) (*RawExtraction, error) {
	if o.apiKey == "" {
		return nil, ErrUnavailable
	}

	dataURI := fmt.Sprintf("data:%s;base64,%s", contentType, base64.StdEncoding.EncodeToString(imageBytes))

	reqPayload := map[string]any{
		"model":       o.model,
		"temperature": 0,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": extractionSystemPrompt,
			},
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "text",
						"text": extractionUserPrompt,
					},
					{
						"type": "image_url",
						"image_url": map[string]any{
							"url":    dataURI,
							"detail": "high",
						},
					},
				},
			},
		},
		"response_format": map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "receipt_extraction",
				"strict": true,
				"schema": openAIJSONSchema(),
			},
		},
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal openai request: %v", ErrProviderFailed, err)
	}

	endpoint := fmt.Sprintf("%s/v1/chat/completions", o.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build openai request: %v", ErrProviderFailed, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: openai request failed: %w", ErrProviderFailed, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read openai response: %w", ErrProviderFailed, err)
	}

	var parsed openAIAPIResponse
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = json.Unmarshal(respBytes, &parsed)
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			return nil, fmt.Errorf("%w: openai HTTP %d: %s", ErrProviderFailed, resp.StatusCode, truncateErrorMessage(parsed.Error.Message))
		}
		return nil, fmt.Errorf("%w: openai HTTP %d", ErrProviderFailed, resp.StatusCode)
	}

	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode openai envelope: %v", ErrInvalidExtraction, err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("%w: openai returned no choices", ErrInvalidExtraction)
	}

	msg := parsed.Choices[0].Message
	if strings.TrimSpace(msg.Refusal) != "" {
		return nil, fmt.Errorf("%w: openai refused request: %s", ErrInvalidExtraction, truncateErrorMessage(msg.Refusal))
	}

	jsonText := stripJSONCodeFence(msg.Content)
	if jsonText == "" {
		return nil, fmt.Errorf("%w: openai returned empty content", ErrInvalidExtraction)
	}

	var raw RawExtraction
	if err := json.Unmarshal([]byte(jsonText), &raw); err != nil {
		return nil, fmt.Errorf("%w: decode openai extraction JSON: %v", ErrInvalidExtraction, err)
	}
	return &raw, nil
}

type openAIAPIResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
}

func openAIJSONSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"merchant":     map[string]any{"type": "string"},
			"description":  map[string]any{"type": "string"},
			"expense_date": map[string]any{"type": "string"},
			"currency":     map[string]any{"type": "string"},
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"description": map[string]any{"type": "string"},
						"quantity":    map[string]any{"type": "string"},
						"unit_price":  map[string]any{"type": "string"},
						"total_price": map[string]any{"type": "string"},
					},
					"required": []string{"description", "quantity", "unit_price", "total_price"},
				},
			},
			"subtotal":   map[string]any{"type": "string"},
			"tax":        map[string]any{"type": "string"},
			"tip":        map[string]any{"type": "string"},
			"fee":        map[string]any{"type": "string"},
			"discount":   map[string]any{"type": "string"},
			"total":      map[string]any{"type": "string"},
			"confidence": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
			"notes":      map[string]any{"type": "string"},
		},
		"required": []string{
			"merchant",
			"description",
			"expense_date",
			"currency",
			"items",
			"subtotal",
			"tax",
			"tip",
			"fee",
			"discount",
			"total",
			"confidence",
			"notes",
		},
	}
}

// MockExtractor returns a deterministic, realistic restaurant receipt for local development and tests.
type MockExtractor struct{}

// NewMockExtractor creates a deterministic MockExtractor.
func NewMockExtractor() *MockExtractor {
	return &MockExtractor{}
}

// ProviderName identifies this extractor as "mock".
func (m *MockExtractor) ProviderName() string {
	return "mock"
}

// Extract returns a deterministic restaurant receipt extraction ("Bistro Lumiere").
func (m *MockExtractor) Extract(ctx context.Context, _ []byte, _ string) (*RawExtraction, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProviderFailed, err)
	}
	return &RawExtraction{
		Merchant:    "Bistro Lumiere",
		Description: "Dinner at Bistro Lumiere",
		ExpenseDate: "2026-03-14",
		Currency:    "USD",
		Items: []RawLineItem{
			{
				Description: "Pitchers of Beer",
				Quantity:    "4",
				UnitPrice:   "18.00",
				TotalPrice:  "72.00",
			},
			{
				Description: "Truffle Fries",
				Quantity:    "2",
				UnitPrice:   "11.50",
				TotalPrice:  "23.00",
			},
			{
				Description: "Steak Frites",
				Quantity:    "1",
				UnitPrice:   "34.00",
				TotalPrice:  "34.00",
			},
			{
				Description: "Wild Mushroom Risotto",
				Quantity:    "1",
				UnitPrice:   "26.00",
				TotalPrice:  "26.00",
			},
		},
		Subtotal:   "155.00",
		Tax:        "13.95",
		Tip:        "27.90",
		Fee:        "",
		Discount:   "",
		Total:      "196.85",
		Confidence: ConfidenceHigh,
		Notes:      "Mock extraction for local development and testing.",
	}, nil
}

// Service coordinates receipt image validation, AI extraction, and deterministic reconciliation.
type Service struct {
	extractor      Extractor
	maxUploadBytes int64
}

// NewService constructs a receipt scanning Service with the given extractor and upload cap.
func NewService(extractor Extractor, maxUploadBytes int64) *Service {
	if maxUploadBytes <= 0 {
		maxUploadBytes = DefaultMaxUploadBytes
	}
	return &Service{
		extractor:      extractor,
		maxUploadBytes: maxUploadBytes,
	}
}

// NewServiceFromConfig builds a Service from application configuration, selecting
// the appropriate provider according to RECEIPT_AI_PROVIDER ("auto", "gemini", "openai", "mock").
func NewServiceFromConfig(cfg config.Config) *Service {
	timeout := time.Duration(cfg.ReceiptScanTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	client := &http.Client{Timeout: timeout}

	var extractor Extractor
	switch strings.ToLower(strings.TrimSpace(cfg.ReceiptAIProvider)) {
	case "mock":
		extractor = NewMockExtractor()
	case "gemini":
		if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
			extractor = NewGeminiExtractor(cfg.GeminiAPIKey, cfg.GeminiModel, cfg.GeminiBaseURL, client)
		}
	case "openai":
		if strings.TrimSpace(cfg.OpenAIAPIKey) != "" {
			extractor = NewOpenAIExtractor(cfg.OpenAIAPIKey, cfg.OpenAIModel, cfg.OpenAIBaseURL, client)
		}
	default: // "auto"
		if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
			extractor = NewGeminiExtractor(cfg.GeminiAPIKey, cfg.GeminiModel, cfg.GeminiBaseURL, client)
		} else if strings.TrimSpace(cfg.OpenAIAPIKey) != "" {
			extractor = NewOpenAIExtractor(cfg.OpenAIAPIKey, cfg.OpenAIModel, cfg.OpenAIBaseURL, client)
		}
	}

	return NewService(extractor, cfg.ReceiptMaxUploadBytes)
}

// IsConfigured reports whether a receipt extraction provider is ready to accept scans.
func (s *Service) IsConfigured() bool {
	return s != nil && s.extractor != nil
}

// ProviderName returns the active provider name, or "" when unconfigured.
func (s *Service) ProviderName() string {
	if !s.IsConfigured() {
		return ""
	}
	return s.extractor.ProviderName()
}

// MaxUploadBytes returns the configured maximum receipt image upload size in bytes.
func (s *Service) MaxUploadBytes() int64 {
	if s == nil || s.maxUploadBytes <= 0 {
		return DefaultMaxUploadBytes
	}
	return s.maxUploadBytes
}

// ValidateImage verifies image size, magic bytes, decodable image headers, and
// safe pixel dimensions using the service's configured upload cap.
// It does not require an AI extraction provider to be configured.
func (s *Service) ValidateImage(imageBytes []byte) (string, error) {
	return ValidateImage(imageBytes, s.MaxUploadBytes())
}

// Scan validates the uploaded image, runs multimodal extraction, and returns a
// deterministically parsed and reconciled ValidatedExtraction alongside the sniffed content type.
func (s *Service) Scan(ctx context.Context, imageBytes []byte, fallbackCurrency string) (string, *ValidatedExtraction, error) {
	contentType, _, validated, err := s.ScanWithRaw(ctx, imageBytes, fallbackCurrency)
	return contentType, validated, err
}

// ScanWithRaw validates the uploaded image, runs multimodal extraction, and returns the
// sniffed content type, raw provider extraction, and deterministically reconciled result.
func (s *Service) ScanWithRaw(ctx context.Context, imageBytes []byte, fallbackCurrency string) (string, *RawExtraction, *ValidatedExtraction, error) {
	if !s.IsConfigured() {
		return "", nil, nil, ErrUnavailable
	}

	contentType, err := s.ValidateImage(imageBytes)
	if err != nil {
		return "", nil, nil, err
	}

	raw, err := s.extractor.Extract(ctx, imageBytes, contentType)
	if err != nil {
		return contentType, nil, nil, err
	}
	if raw == nil {
		return contentType, nil, nil, fmt.Errorf("%w: nil extraction returned", ErrInvalidExtraction)
	}

	validated := ValidateAndReconcile(raw, s.extractor.ProviderName(), fallbackCurrency)
	return contentType, raw, validated, nil
}

func stripJSONCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	if newlineIdx := strings.IndexByte(s, '\n'); newlineIdx >= 0 {
		s = s[newlineIdx+1:]
	} else {
		return ""
	}
	if endIdx := strings.LastIndex(s, "```"); endIdx >= 0 {
		s = s[:endIdx]
	}
	return strings.TrimSpace(s)
}

func truncateErrorMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	const maxLen = 240
	if len(msg) <= maxLen {
		return msg
	}
	return msg[:maxLen] + "..."
}
