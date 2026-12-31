package api

import (
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// The home screen files are served exactly as committed in web/public (Vite
// copies them into dist unchanged).
func TestSPAHandlerServesHomeScreenFiles(t *testing.T) {
	h := NewSPAHandler(os.DirFS("../../web/public"), "https://app.example.com")
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}
	assertPNG := func(target, size string) {
		t.Helper()
		rec := get(target)
		if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || got != "image/png" {
			t.Fatalf("%s: status %d, Content-Type %q", target, rec.Code, got)
		}
		cfg, err := png.DecodeConfig(rec.Body)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if got := fmt.Sprintf("%dx%d", cfg.Width, cfg.Height); got != size {
			t.Fatalf("%s: size %s, want %s", target, got, size)
		}
	}

	rec := get("/manifest.webmanifest")
	if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || got != "application/manifest+json" {
		t.Fatalf("manifest: status %d, Content-Type %q", rec.Code, got)
	}
	var manifest struct {
		Display string `json:"display"`
		Icons   []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if manifest.Display != "standalone" || len(manifest.Icons) == 0 {
		t.Fatalf("manifest: display %q with %d icons", manifest.Display, len(manifest.Icons))
	}
	for _, icon := range manifest.Icons {
		assertPNG(icon.Src, icon.Sizes)
	}
	assertPNG("/apple-touch-icon.png", "180x180")
}
