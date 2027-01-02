package api

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// NewSPAHandler returns an http.Handler that serves static files from distFS,
// sets immutable cache headers for /assets/*, returns JSON 404 for unmatched /api/*
// routes, and falls back to index.html for client-side SPA routes. Public pages get a
// canonical Link header under baseURL.
func NewSPAHandler(distFS fs.FS, baseURL string) http.Handler {
	return NewSPAHandlerWithAnalytics(distFS, baseURL, "")
}

// NewSPAHandlerWithAnalytics behaves like NewSPAHandler and, when cloudflareToken is
// a valid Cloudflare Web Analytics site token, injects the Cloudflare Web Analytics
// beacon script into index.html responses for non-secret routes only. Secret-token
// routes (/join/*, /e/*, /claim/*) never receive the beacon so bearer tokens are
// never sent to analytics. Secret-token routes get the generic link preview card.
func NewSPAHandlerWithAnalytics(distFS fs.FS, baseURL, cloudflareToken string) http.Handler {
	return newSPAHandler(distFS, baseURL, cloudflareToken, NewLinkPreviews(nil, baseURL, ""))
}

// newSPAHandler serves the SPA, with previews supplying the head tags of secret-token routes.
func newSPAHandler(distFS fs.FS, baseURL, cloudflareToken string, previews *LinkPreviews) http.Handler {
	fileServer := http.FileServer(http.FS(distFS))
	beaconTag := buildCloudflareBeaconTag(cloudflareToken)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := path.Clean("/" + r.URL.Path)

		if cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found","message":"API endpoint not found"}`))
			return
		}

		if distFS == nil {
			http.NotFound(w, r)
			return
		}

		relPath := strings.TrimPrefix(cleanPath, "/")
		if relPath == "" || relPath == "index.html" {
			setCanonical(w, baseURL, "/")
			serveIndex(w, r, distFS, "/", beaconTag, nil)
			return
		}

		info, err := fs.Stat(distFS, relPath)
		if err == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			// Not in Go's built-in MIME table, and the runtime image has no /etc/mime.types.
			if path.Ext(relPath) == ".webmanifest" {
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// Fallback to index.html for SPA client-side routes (/groups/..., /join/..., /login, etc.).
		if isSecretShareRoute(cleanPath) {
			// index.html ships <meta name="robots" content="index, follow">; this header
			// overrides it so leaked or discovered secret links never land in search results.
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			// Never inject analytics on secret-token routes so invite and share tokens
			// are never transmitted to Cloudflare Web Analytics.
			serveIndex(w, r, distFS, cleanPath, nil, previews.headTags(r, cleanPath))
			return
		}
		switch cleanPath {
		case "/how-it-works", "/terms", "/privacy":
			setCanonical(w, baseURL, cleanPath)
		}
		serveIndex(w, r, distFS, cleanPath, beaconTag, nil)
	})
}

// setCanonical points search engines at one address when the same page is reachable from
// several hosts. It is a header, not a tag, because every route shares one index.html.
func setCanonical(w http.ResponseWriter, baseURL, canonicalPath string) {
	w.Header().Set("Link", "<"+baseURL+canonicalPath+`>; rel="canonical"`)
}

// secretSharePrefixes are paths whose final segment is a bearer secret (group invite tokens,
// expense share tokens, phone-camera handoff tokens, and the link preview images under /og/,
// whose stray paths fall through to the SPA). Keep in sync with route matchers in
// web/src/App.svelte and with redactLogPath. web/public/robots.txt deliberately does not
// block them: crawlers must fetch a page to see its noindex header, and chat apps that honour
// robots.txt would drop the preview.
var secretSharePrefixes = []string{"/join/", "/e/", "/claim/", "/scan/", "/og/"}

func isSecretShareRoute(cleanPath string) bool {
	lower := strings.ToLower(cleanPath)
	for _, prefix := range secretSharePrefixes {
		if strings.HasPrefix(lower, prefix) || lower == strings.TrimSuffix(prefix, "/") {
			return true
		}
	}
	return false
}

// pageBlock matches the per-page head tags and crawler copy that web/landingHtml.ts writes into
// index.html. Only the requested page's block is served, so no route claims another's content.
// Secret-token routes ask for linkPageKey, which matches no block: their head tags come from
// LinkPreviews instead.
var pageBlock = regexp.MustCompile(`(?s)<!--page (\S+?)-->(.*?)<!--/page-->`)

const linkPageKey = "link"

func selectPageBlocks(index []byte, cleanPath string, linkPage bool) []byte {
	key := "other"
	switch {
	case linkPage:
		key = linkPageKey
	case cleanPath == "/" || cleanPath == "/how-it-works":
		key = cleanPath
	}
	return pageBlock.ReplaceAllFunc(index, func(block []byte) []byte {
		if m := pageBlock.FindSubmatch(block); string(m[1]) == key {
			return m[2]
		}
		return nil
	})
}

// buildCloudflareBeaconTag returns the external Cloudflare Web Analytics <script> tag
// when token contains only safe identifier characters ([A-Za-z0-9_-], up to 128 chars),
// or nil when empty or invalid.
func buildCloudflareBeaconTag(token string) []byte {
	tok := strings.TrimSpace(token)
	if tok == "" || len(tok) > 128 {
		return nil
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum && c != '-' && c != '_' {
			return nil
		}
	}
	return []byte(fmt.Sprintf(
		`<script type="module" src="https://static.cloudflareinsights.com/beacon.min.js" data-cf-beacon='{"token":"%s"}'></script>`,
		tok,
	))
}

func injectBeforeClosingBody(html, snippet []byte) []byte {
	if len(snippet) == 0 {
		return html
	}
	if idx := bytes.LastIndex(html, []byte("</body>")); idx >= 0 {
		out := make([]byte, 0, len(html)+len(snippet)+1)
		out = append(out, html[:idx]...)
		out = append(out, snippet...)
		out = append(out, '\n')
		out = append(out, html[idx:]...)
		return out
	}
	out := make([]byte, 0, len(html)+len(snippet)+1)
	out = append(out, html...)
	out = append(out, '\n')
	out = append(out, snippet...)
	return out
}

func injectBeforeClosingHead(html, snippet []byte) []byte {
	idx := bytes.Index(html, []byte("</head>"))
	if idx < 0 {
		return html
	}
	out := make([]byte, 0, len(html)+len(snippet))
	out = append(out, html[:idx]...)
	out = append(out, snippet...)
	return append(out, html[idx:]...)
}

// serveIndex serves index.html for cleanPath. linkHead, when set, replaces every page block's
// head tags for a secret-token route: that page depends on the token's current state, so it is
// never stored by any cache and has no validator a cache could revalidate against after a reset.
func serveIndex(w http.ResponseWriter, r *http.Request, distFS fs.FS, cleanPath string, beaconTag, linkHead []byte) {
	f, err := distFS.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "failed to read index.html", http.StatusInternalServerError)
		return
	}
	data = selectPageBlocks(data, cleanPath, linkHead != nil)
	if len(beaconTag) > 0 {
		data = injectBeforeClosingBody(data, beaconTag)
	}

	var modTime time.Time
	cacheControl := "no-cache"
	if linkHead != nil {
		data = injectBeforeClosingHead(data, linkHead)
		cacheControl = "private, no-store"
	} else if info, err := f.Stat(); err == nil {
		modTime = info.ModTime()
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, "index.html", modTime, bytes.NewReader(data))
}
