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
			Data: []byte("<!doctype html><html><body>Receipt Club</body></html>"),
		},
		"assets/app-abc123.js": {
			Data: []byte("console.log('app');"),
		},
		"favicon.svg": {
			Data: []byte("<svg></svg>"),
		},
	}

	h := NewSPAHandler(distFS, "https://app.example.com")

	t.Run("serves root index.html", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Receipt Club") {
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
			if !strings.Contains(rec.Body.String(), "Receipt Club") {
				t.Errorf("%s: expected index.html fallback, got %q", route, rec.Body.String())
			}
		}
	})
}

func TestNewSPAHandler_SecretShareRoutesAreNoindex(t *testing.T) {
	distFS := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>Receipt Club</body></html>")},
		"assets/app-abc123.js": {Data: []byte("console.log('app');")},
		"robots.txt":           {Data: []byte("User-agent: *\n")},
	}
	h := NewSPAHandler(distFS, "https://app.example.com")

	tests := []struct {
		name        string
		path        string
		wantNoindex bool
	}{
		{name: "group invite token", path: "/join/inv_tok_abc", wantNoindex: true},
		{name: "group invite token trailing slash", path: "/join/inv_tok_abc/", wantNoindex: true},
		{name: "expense share token", path: "/e/shr_tok_abc", wantNoindex: true},
		{name: "expense claim token", path: "/claim/shr_tok_abc", wantNoindex: true},
		{name: "unclean token path", path: "/foo/../e/shr_tok_abc", wantNoindex: true},
		{name: "landing page", path: "/", wantNoindex: false},
		{name: "index.html", path: "/index.html", wantNoindex: false},
		{name: "login", path: "/login", wantNoindex: false},
		{name: "group route", path: "/groups/grp_123", wantNoindex: false},
		{name: "legal page", path: "/terms", wantNoindex: false},
		{name: "lookalike prefix", path: "/equipment", wantNoindex: false},
		{name: "asset", path: "/assets/app-abc123.js", wantNoindex: false},
		{name: "robots.txt", path: "/robots.txt", wantNoindex: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", tc.path, rec.Code)
			}
			got := rec.Header().Get("X-Robots-Tag")
			if tc.wantNoindex && got != "noindex, nofollow" {
				t.Errorf("GET %s: X-Robots-Tag = %q, want %q", tc.path, got, "noindex, nofollow")
			}
			if !tc.wantNoindex && got != "" {
				t.Errorf("GET %s: X-Robots-Tag = %q, want unset", tc.path, got)
			}
		})
	}
}

func TestNewSPAHandler_CanonicalLinkOnPublicPagesOnly(t *testing.T) {
	distFS := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>Receipt Club</body></html>")},
		"assets/app-abc123.js": {Data: []byte("console.log('app');")},
	}
	h := NewSPAHandler(distFS, "https://app.example.com")

	tests := map[string]string{
		"/":                     `<https://app.example.com/>; rel="canonical"`,
		"/?utm_source=x":        `<https://app.example.com/>; rel="canonical"`,
		"/index.html":           `<https://app.example.com/>; rel="canonical"`,
		"/how-it-works":         `<https://app.example.com/how-it-works>; rel="canonical"`,
		"/terms":                `<https://app.example.com/terms>; rel="canonical"`,
		"/privacy/":             `<https://app.example.com/privacy>; rel="canonical"`,
		"/login":                "",
		"/join/inv_tok_abc":     "",
		"/groups/grp_123":       "",
		"/assets/app-abc123.js": "",
	}
	for path, want := range tests {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Link"); got != want {
			t.Errorf("GET %s: Link = %q, want %q", path, got, want)
		}
	}
}

func TestNewSPAHandler_ServesOnlyTheRequestedPagesBlocks(t *testing.T) {
	distFS := fstest.MapFS{
		"index.html": {Data: []byte("<head><!--page /-->HOME\nhead<!--/page--><!--page /how-it-works-->HOW\nhead<!--/page-->" +
			"<!--page other-->OTHER<!--/page--></head><div id=\"app\"><!--page /-->HOME<!--/page--><!--page /how-it-works-->HOW<!--/page--></div>")},
	}
	h := NewSPAHandler(distFS, "https://app.example.com")

	tests := map[string]string{
		"/":              "<head>HOME\nhead</head><div id=\"app\">HOME</div>",
		"/how-it-works":  "<head>HOW\nhead</head><div id=\"app\">HOW</div>",
		"/how-it-works/": "<head>HOW\nhead</head><div id=\"app\">HOW</div>",
		"/terms":         "<head>OTHER</head><div id=\"app\"></div>",
		"/join/tok":      "<head>OTHER</head><div id=\"app\"></div>",
	}
	for path, want := range tests {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Body.String(); got != want {
			t.Errorf("GET %s: body = %q, want %q", path, got, want)
		}
	}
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

func TestNewSPAHandler_CloudflareWebAnalyticsInjection(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	wantTag := `<script type="module" src="https://static.cloudflareinsights.com/beacon.min.js" data-cf-beacon='{"token":"0123456789abcdef0123456789abcdef"}'></script>`

	distFS := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>Receipt Club</body></html>")},
		"assets/app-abc123.js": {Data: []byte("console.log('app');")},
		"robots.txt":           {Data: []byte("User-agent: *\n")},
	}

	h := NewSPAHandlerWithAnalytics(distFS, "https://app.example.com", token)

	cases := []struct {
		name       string
		path       string
		wantBeacon bool
	}{
		{name: "landing page", path: "/", wantBeacon: true},
		{name: "how it works", path: "/how-it-works", wantBeacon: true},
		{name: "index.html", path: "/index.html", wantBeacon: true},
		{name: "login", path: "/login", wantBeacon: true},
		{name: "signup", path: "/signup", wantBeacon: true},
		{name: "privacy", path: "/privacy", wantBeacon: true},
		{name: "terms", path: "/terms", wantBeacon: true},
		{name: "group route", path: "/groups/grp_123", wantBeacon: true},
		{name: "lookalike prefix", path: "/equipment", wantBeacon: true},
		{name: "group invite token", path: "/join/inv_tok_abc", wantBeacon: false},
		{name: "group invite token trailing slash", path: "/join/inv_tok_abc/", wantBeacon: false},
		{name: "uppercase invite token", path: "/JOIN/inv_tok_abc", wantBeacon: false},
		{name: "bare join prefix", path: "/join", wantBeacon: false},
		{name: "expense share token", path: "/e/shr_tok_abc", wantBeacon: false},
		{name: "uppercase share token", path: "/E/shr_tok_abc", wantBeacon: false},
		{name: "expense claim token", path: "/claim/shr_tok_abc", wantBeacon: false},
		{name: "uppercase claim token", path: "/CLAIM/shr_tok_abc", wantBeacon: false},
		{name: "unclean traversal share path", path: "/foo/../e/shr_tok_abc", wantBeacon: false},
		{name: "asset", path: "/assets/app-abc123.js", wantBeacon: false},
		{name: "robots.txt", path: "/robots.txt", wantBeacon: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			hasBeacon := strings.Contains(body, "static.cloudflareinsights.com/beacon.min.js")
			if tc.wantBeacon {
				if !strings.Contains(body, wantTag+"\n</body>") {
					t.Errorf("GET %s: expected beacon tag before </body>, got %q", tc.path, body)
				}
			} else if hasBeacon {
				t.Errorf("GET %s: must not inject Cloudflare Web Analytics beacon, got %q", tc.path, body)
			}
		})
	}

	t.Run("omitted when token is empty or malformed", func(t *testing.T) {
		badTokens := []string{
			"",
			"   ",
			`bad"token`,
			"bad'token",
			"<script>alert(1)</script>",
			"token with spaces",
			strings.Repeat("a", 129),
		}
		for _, bad := range badTokens {
			handler := NewSPAHandlerWithAnalytics(distFS, "https://app.example.com", bad)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("token %q: expected 200, got %d", bad, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "cloudflareinsights.com") {
				t.Errorf("token %q: expected no beacon injection, got %q", bad, rec.Body.String())
			}
		}
	})

	t.Run("router wires CLOUDFLARE_WEB_ANALYTICS_TOKEN and excludes secret routes", func(t *testing.T) {
		st, err := store.Open(":memory:")
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })

		router := NewRouter(st, config.Config{
			AppEnv:                      "test",
			CloudflareWebAnalyticsToken: token,
		}, distFS)

		rootRec := httptest.NewRecorder()
		router.ServeHTTP(rootRec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rootRec.Code != http.StatusOK || !strings.Contains(rootRec.Body.String(), wantTag) {
			t.Fatalf("GET /: expected 200 with beacon tag, got %d body=%q", rootRec.Code, rootRec.Body.String())
		}

		for _, secretPath := range []string{"/join/secret_invite", "/e/secret_share", "/claim/secret_claim"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, secretPath, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", secretPath, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "cloudflareinsights.com") {
				t.Fatalf("GET %s: leaked beacon onto secret route: %q", secretPath, rec.Body.String())
			}
			if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
				t.Fatalf("GET %s: expected X-Robots-Tag noindex, nofollow, got %q", secretPath, got)
			}
		}
	})
}
