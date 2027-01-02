package api

import (
	"bytes"
	"encoding/json"
	"html"
	"image/png"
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
		"manifest.webmanifest": {
			Data: []byte(`{"display":"standalone"}`),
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

	t.Run("serves /manifest.webmanifest with manifest Content-Type", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
		if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || got != "application/manifest+json" {
			t.Fatalf("manifest: status %d, Content-Type %q", rec.Code, got)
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
	}
	for path, want := range tests {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Body.String(); got != want {
			t.Errorf("GET %s: body = %q, want %q", path, got, want)
		}
	}

	// Secret links keep no page block: their head is the link preview, placed inside <head>.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/join/tok", nil))
	body := rec.Body.String()
	if strings.Contains(body, "OTHER") || strings.Contains(body, "HOME") ||
		!strings.HasPrefix(body, "<head><title>") || !strings.HasSuffix(body, "</head><div id=\"app\"></div>") ||
		!strings.Contains(body, `<meta property="og:image" content="https://app.example.com/og/link.png" />`) {
		t.Errorf("GET /join/tok: body = %q", body)
	}
}

// linkPreviewEnv is a full router with an SPA index, one group with an invite link and one
// itemized bill with a share link.
type linkPreviewEnv struct {
	handler     http.Handler
	reshare     func() string
	shareToken  string
	inviteToken string
	// A second bill paid by a member whose name the preview font cannot draw.
	undrawablePayerShareToken string
}

const hostileBillTitle = `Umi </title><script>alert(1)</script> "Sushi" & <b>`

func newLinkPreviewEnv(t *testing.T) linkPreviewEnv {
	t.Helper()
	env := newItemizedTestEnv(t, nil, 0)
	distFS := fstest.MapFS{"index.html": {Data: []byte(
		"<!doctype html><html><head><!--page other-->HOME TAGS<!--/page--></head><body>Receipt Club</body></html>")}}
	env.handler = NewRouter(env.st, config.Config{AppEnv: "test", BaseURL: "https://split.example.com"}, distFS)

	alice := env.registerUser(t, "Alice Smith", "alice@example.com", "venmo", "@alice")
	group := env.createGroup(t, alice, "Test group", "USD", []string{"Bob Jones", "王小明"})
	createBill := func(title, payer string) string {
		rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", map[string]any{
			"title":             title,
			"paid_by_member_id": memberIDByName(t, group.Members, payer),
			"items":             []map[string]any{{"description": "Omakase", "quantity": 1, "amount_minor": 8123}},
		}, alice.headers(), alice.cookie)
		var detail itemizedDetailResponse
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &detail) != nil {
			t.Fatalf("create expense (%d): %s", rec.Code, rec.Body)
		}
		return detail.Expense.ID
	}
	shareBill := func(expenseID string, reset bool) string {
		rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expenseID+"/share-link",
			map[string]any{"reset": reset}, alice.headers(), alice.cookie)
		var link shareLinkResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &link) != nil {
			t.Fatalf("share link (%d): %s", rec.Code, rec.Body)
		}
		return link.ShareToken
	}
	billID := createBill(hostileBillTitle, "Alice Smith")
	share := func(reset bool) string { return shareBill(billID, reset) }
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	if invRec.Code != http.StatusOK || json.Unmarshal(invRec.Body.Bytes(), &inv) != nil {
		t.Fatalf("get invite (%d): %s", invRec.Code, invRec.Body)
	}
	return linkPreviewEnv{
		handler:                   env.handler,
		reshare:                   func() string { return share(true) },
		shareToken:                share(false),
		inviteToken:               inv.InviteToken,
		undrawablePayerShareToken: shareBill(createBill("Dinner", "王小明"), false),
	}
}

func (e linkPreviewEnv) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d", target, rec.Code)
	}
	return rec
}

func metaContent(body, property string) string {
	_, rest, ok := strings.Cut(body, `property="`+property+`" content="`)
	if !ok {
		return ""
	}
	value, _, _ := strings.Cut(rest, `"`)
	return value
}

func TestLinkPreviews_PerLinkHeadTags(t *testing.T) {
	env := newLinkPreviewEnv(t)
	escapedTitle := html.EscapeString(hostileBillTitle)

	for _, path := range []string{"/e/" + env.shareToken, "/claim/" + env.shareToken + "/"} {
		rec := env.get(t, path)
		body := rec.Body.String()
		if strings.Contains(body, "HOME TAGS") || strings.Contains(body, "<script>") || strings.Contains(body, "<b>") {
			t.Fatalf("GET %s: hostile title or home tags leaked into the page: %s", path, body)
		}
		if got := metaContent(body, "og:title"); got != escapedTitle {
			t.Errorf("GET %s: og:title = %q, want %q", path, got, escapedTitle)
		}
		if !strings.Contains(body, "<title>"+escapedTitle+"</title>") {
			t.Errorf("GET %s: missing escaped <title>: %s", path, body)
		}
		if got := metaContent(body, "og:image"); got != "https://split.example.com/og/e/"+env.shareToken+".png" {
			t.Errorf("GET %s: og:image = %q", path, got)
		}
		if got := metaContent(body, "og:image:alt"); !strings.HasPrefix(got, "Alice paid for ") {
			t.Errorf("GET %s: og:image:alt = %q, want the payer's first name", path, got)
		}
		// One canonical share URL for both the /e/ and /claim/ forms, with no query.
		shareURL := "https://split.example.com/e/" + env.shareToken
		if got := metaContent(body, "og:url"); got != shareURL {
			t.Errorf("GET %s: og:url = %q, want %q", path, got, shareURL)
		}
		// Only the payer's first name, never a surname, anyone else, an amount or the token as text.
		visible := strings.ReplaceAll(strings.ReplaceAll(body, env.shareToken+".png", ""), shareURL, "")
		for _, secret := range []string{"Smith", "Bob", "Jones", "王", "81.23", "8123", env.shareToken} {
			if strings.Contains(visible, secret) {
				t.Errorf("GET %s: page leaks %q: %s", path, secret, body)
			}
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("GET %s: Cache-Control = %q", path, got)
		}
		if rec.Header().Get("Last-Modified") != "" || rec.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Errorf("GET %s: headers = %v", path, rec.Header())
		}
	}

	join := env.get(t, "/join/"+env.inviteToken).Body.String()
	if got := metaContent(join, "og:title"); got != "Join Test group" {
		t.Errorf("join og:title = %q", got)
	}
	if got := metaContent(join, "og:image"); got != "https://split.example.com/og/join/"+env.inviteToken+".png" {
		t.Errorf("join og:image = %q", got)
	}
	if got := metaContent(join, "og:url"); got != "https://split.example.com/join/"+env.inviteToken {
		t.Errorf("join og:url = %q", got)
	}

	// The image cannot draw 王小明, so the alt text must not name them either: both use the
	// nameless wording.
	undrawn := env.get(t, "/e/"+env.undrawablePayerShareToken).Body.String()
	if got := metaContent(undrawn, "og:image:alt"); got != "Split the bill for Dinner" || strings.Contains(undrawn, "王") {
		t.Errorf("undrawable payer: og:image:alt = %q, page names the payer: %v", got, strings.Contains(undrawn, "王"))
	}
	if strings.Contains(join, "Alice") || strings.Contains(join, "Bob") {
		t.Errorf("join preview names a member: %s", join)
	}

	// Scan links are never looked up and share the generic card.
	generic := env.get(t, "/join/unknownToken123").Body.String()
	if got := metaContent(generic, "og:image"); got != "https://split.example.com/og/link.png" {
		t.Errorf("unknown token og:image = %q", got)
	}
	if strings.Contains(generic, "og:url") {
		t.Errorf("generic card names a URL: %s", generic)
	}
	if got := env.get(t, "/scan/anything").Body.String(); got != generic {
		t.Errorf("scan page differs from the generic card:\n%s\n%s", got, generic)
	}
}

func TestLinkPreviews_ResetLinkIsIndistinguishableFromUnknown(t *testing.T) {
	env := newLinkPreviewEnv(t)
	liveImage := env.get(t, "/og/e/"+env.shareToken+".png")
	old := env.shareToken
	env.reshare()

	page := env.get(t, "/e/"+old)
	unknownPage := env.get(t, "/e/neverIssuedToken")
	if page.Body.String() != unknownPage.Body.String() || strings.Contains(page.Body.String(), "Sushi") {
		t.Fatalf("reset link page differs from an unknown one:\n%s\n%s", page.Body, unknownPage.Body)
	}

	deadImage := env.get(t, "/og/e/"+old+".png")
	unknownImage := env.get(t, "/og/e/neverIssuedToken.png")
	genericImage := env.get(t, "/og/link.png")
	if !bytes.Equal(deadImage.Body.Bytes(), unknownImage.Body.Bytes()) || !bytes.Equal(deadImage.Body.Bytes(), genericImage.Body.Bytes()) {
		t.Fatal("reset link image differs from the generic image")
	}
	if bytes.Equal(liveImage.Body.Bytes(), deadImage.Body.Bytes()) {
		t.Fatal("live link image is the generic image")
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{"live": liveImage, "dead": deadImage, "unknown": unknownImage} {
		h := rec.Header()
		if h.Get("Content-Type") != "image/png" || h.Get("Cache-Control") != "private, no-store" ||
			h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Errorf("%s image headers = %v", name, h)
		}
	}
	img, err := png.Decode(bytes.NewReader(liveImage.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 1200 || img.Bounds().Dy() != 630 {
		t.Fatalf("live image is not a 1200x630 PNG: %v", err)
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
		name        string
		path        string
		wantBeacon  bool
		wantNoindex bool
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
		{name: "group invite token", path: "/join/inv_tok_abc", wantNoindex: true},
		{name: "group invite token trailing slash", path: "/join/inv_tok_abc/", wantNoindex: true},
		{name: "uppercase invite token", path: "/JOIN/inv_tok_abc", wantNoindex: true},
		{name: "bare join prefix", path: "/join", wantNoindex: true},
		{name: "expense share token", path: "/e/shr_tok_abc", wantNoindex: true},
		{name: "uppercase share token", path: "/E/shr_tok_abc", wantNoindex: true},
		{name: "expense claim token", path: "/claim/shr_tok_abc", wantNoindex: true},
		{name: "uppercase claim token", path: "/CLAIM/shr_tok_abc", wantNoindex: true},
		{name: "scan handoff token", path: "/scan/secret", wantNoindex: true},
		{name: "unclean traversal share path", path: "/foo/../e/shr_tok_abc", wantNoindex: true},
		{name: "stray link preview image path", path: "/og/e/shr_tok_abc", wantNoindex: true},
		{name: "asset", path: "/assets/app-abc123.js"},
		{name: "robots.txt", path: "/robots.txt"},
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
			gotRobots := rec.Header().Get("X-Robots-Tag")
			if tc.wantNoindex && gotRobots != "noindex, nofollow" {
				t.Errorf("GET %s: X-Robots-Tag = %q, want %q", tc.path, gotRobots, "noindex, nofollow")
			}
			if !tc.wantNoindex && gotRobots != "" {
				t.Errorf("GET %s: X-Robots-Tag = %q, want unset", tc.path, gotRobots)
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

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/join/secret_invite", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /join/secret_invite: expected 200, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "cloudflareinsights.com") {
			t.Fatalf("GET /join/secret_invite: leaked beacon onto secret route: %q", rec.Body.String())
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Fatalf("GET /join/secret_invite: expected X-Robots-Tag noindex, nofollow, got %q", got)
		}
	})
}
