package webdist

import (
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:dist
var embeddedDist embed.FS

// DistFS returns the embedded web/dist filesystem rooted at dist/.
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedDist, "dist")
}

// NewSPAHandler serves static assets from the embedded React/Vite bundle and falls back to index.html
// for client-side SPA routes (never intercepting /api/* or /healthz).
func NewSPAHandler() http.Handler {
	subFS, err := DistFS()
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(subFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" || r.URL.Path == "/healthz" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" {
			serveIndexHTML(w, r, subFS)
			return
		}

		// If the exact static file exists (and is not a directory), serve it directly with cache headers.
		if info, statErr := fs.Stat(subFS, cleanPath); statErr == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			if ct := mime.TypeByExtension(filepath.Ext(cleanPath)); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// If path looks like a missing static asset (has file extension under assets/), return 404 rather than HTML.
		if strings.HasPrefix(cleanPath, "assets/") {
			http.NotFound(w, r)
			return
		}

		// SPA client-side routing fallback -> index.html
		serveIndexHTML(w, r, subFS)
	})
}

func serveIndexHTML(w http.ResponseWriter, r *http.Request, subFS fs.FS) {
	f, err := subFS.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, f)
	}
}
