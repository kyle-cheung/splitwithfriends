package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func TestNewSPAHandler(t *testing.T) {
	distFS := fstest.MapFS{
		"index.html": {
			Data: []byte("<!doctype html><html><body>SplitWithFriends</body></html>"),
		},
		"assets/app-abc123.js": {
			Data: []byte("console.log('app');"),
		},
		"favicon.svg": {
			Data: []byte("<svg></svg>"),
		},
	}

	h := NewSPAHandler(distFS)

	t.Run("serves root index.html", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "SplitWithFriends") {
			t.Errorf("unexpected body: %q", rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("expected no-cache on index.html, got %q", got)
		}
	})

	t.Run("serves /assets/* with immutable cache headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("expected immutable cache header, got %q", got)
		}
		if !strings.Contains(rec.Body.String(), "console.log") {
			t.Errorf("unexpected asset body: %q", rec.Body.String())
		}
	})

	t.Run("returns 404 JSON for /api/* misses", func(t *testing.T) {
		for _, target := range []string{"/api", "/api/v1/unknown", "/api/groups/123"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s: expected 404, got %d", target, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s: expected application/json Content-Type, got %q", target, ct)
			}
			var payload map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Errorf("%s: expected valid JSON body, err=%v", target, err)
			}
			if payload["error"] != "not_found" {
				t.Errorf("%s: expected error=not_found, got %q", target, payload["error"])
			}
		}
	})

	t.Run("falls back to index.html for client-side SPA routes", func(t *testing.T) {
		for _, route := range []string{"/login", "/groups/grp_123", "/join/token_abc", "/terms", "/terms/", "/privacy", "/privacy/"} {
			req := httptest.NewRequest(http.MethodGet, route, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("%s: expected 200, got %d", route, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), "SplitWithFriends") {
				t.Errorf("%s: expected index.html fallback, got %q", route, rec.Body.String())
			}
		}
	})
}

func TestRouter_PublicLegalRoutesAccessibleWithoutAuth(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	distFS := fstest.MapFS{
		"index.html": {
			Data: []byte("<!doctype html><html><body>Receipt Club SPA</body></html>"),
		},
	}

	router := NewRouter(st, config.Config{AppEnv: "test", BaseURL: "https://app.example.com"}, distFS)

	for _, path := range []string{"/terms", "/terms/", "/privacy", "/privacy/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s without auth: expected 200, got %d: %s", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("GET %s: expected text/html Content-Type, got %q", path, ct)
		}
		if !strings.Contains(rec.Body.String(), "Receipt Club SPA") {
			t.Fatalf("GET %s: unexpected body %q", path, rec.Body.String())
		}
	}
}
