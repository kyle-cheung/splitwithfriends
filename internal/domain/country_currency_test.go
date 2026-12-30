package domain

import "testing"

func TestCountryCurrenciesAreSupported(t *testing.T) {
	for country, code := range CountryCurrencies() {
		if !IsValidCurrency(code) {
			t.Errorf("country %s maps to unsupported currency %s", country, code)
		}
	}
}

func TestCurrencyForCountry(t *testing.T) {
	tests := map[string]string{
		"CA": "CAD", "ca": "CAD", " GB ": "GBP", "DE": "EUR", "IN": "INR",
		"JP": "JPY", "PA": "USD", "BG": "EUR", "": "", "ZZ": "",
	}
	for country, want := range tests {
		if got := CurrencyForCountry(country); got != want {
			t.Errorf("CurrencyForCountry(%q) = %q, want %q", country, got, want)
		}
	}
}

func TestInferCurrencyFromAcceptLanguage(t *testing.T) {
	tests := []struct {
		header string
		want   string
	}{
		{"", "USD"},
		{"en", "USD"},
		{"en-US,en;q=0.9", "USD"},
		{"en-CA,en;q=0.9,fr-CA;q=0.8", "CAD"},
		{"fr;q=0.9, de-DE;q=0.8", "EUR"},
		{"zh-Hant-TW,zh;q=0.9", "TWD"},
		{"es-419,es;q=0.9", "USD"},
		{"es-419,es-MX;q=0.9", "MXN"},
		{"ja_JP", "JPY"},
		{"*", "USD"},
		{"en-ZZ, pt-BR", "BRL"},
		{"en-u-ca-gregory", "USD"},
		{"en-x-ca, de-AT", "EUR"},
	}
	for _, tc := range tests {
		if got := InferCurrencyFromAcceptLanguage(tc.header); got != tc.want {
			t.Errorf("InferCurrencyFromAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}
