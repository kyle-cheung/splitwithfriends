package api

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// NewSPAHandler returns an http.Handler that serves static files from distFS,
// sets immutable cache headers for /assets/*, returns JSON 404 for unmatched /api/*
// routes, and falls back to index.html for client-side SPA routes.
func NewSPAHandler(distFS fs.FS) http.Handler {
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
			serveIndex(w, r, distFS)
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
		serveIndex(w, r, distFS)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, distFS fs.FS) {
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

	var modTime time.Time
	if info, err := f.Stat(); err == nil {
		modTime = info.ModTime()
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", modTime, bytes.NewReader(data))
}
