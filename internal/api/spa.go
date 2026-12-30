package api

import (
	"bytes"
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
	fileServer := http.FileServer(http.FS(distFS))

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
			serveIndex(w, r, distFS, "/")
			return
		}

		info, err := fs.Stat(distFS, relPath)
		if err == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// Fallback to index.html for SPA client-side routes (/groups/..., /join/..., /login, etc.).
		if isSecretShareRoute(cleanPath) {
			// index.html ships <meta name="robots" content="index, follow">; this header
			// overrides it so leaked or discovered secret links never land in search results.
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		}
		switch cleanPath {
		case "/how-it-works", "/terms", "/privacy":
			setCanonical(w, baseURL, cleanPath)
		}
		serveIndex(w, r, distFS, cleanPath)
	})
}

// setCanonical points search engines at one address when the same page is reachable from
// several hosts. It is a header, not a tag, because every route shares one index.html.
func setCanonical(w http.ResponseWriter, baseURL, canonicalPath string) {
	w.Header().Set("Link", "<"+baseURL+canonicalPath+`>; rel="canonical"`)
}

// secretSharePrefixes are SPA routes whose final path segment is a bearer secret
// (group invite tokens and expense share tokens). Keep in sync with the joinToken and
// sharedToken route matchers in web/src/App.svelte and with web/public/robots.txt.
var secretSharePrefixes = []string{"/join/", "/e/", "/claim/"}

func isSecretShareRoute(cleanPath string) bool {
	for _, prefix := range secretSharePrefixes {
		if strings.HasPrefix(cleanPath, prefix) {
			return true
		}
	}
	return false
}

// pageBlock matches the per-page head tags and crawler copy that web/landingHtml.ts writes into
// index.html. Only the requested page's block is served, so no route claims another's content.
var pageBlock = regexp.MustCompile(`(?s)<!--page (\S+?)-->(.*?)<!--/page-->`)

func selectPageBlocks(index []byte, cleanPath string) []byte {
	key := "other"
	if cleanPath == "/" || cleanPath == "/how-it-works" {
		key = cleanPath
	}
	return pageBlock.ReplaceAllFunc(index, func(block []byte) []byte {
		if m := pageBlock.FindSubmatch(block); string(m[1]) == key {
			return m[2]
		}
		return nil
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, distFS fs.FS, cleanPath string) {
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

	data = selectPageBlocks(data, cleanPath)

	var modTime time.Time
	if info, err := f.Stat(); err == nil {
		modTime = info.ModTime()
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", modTime, bytes.NewReader(data))
}
