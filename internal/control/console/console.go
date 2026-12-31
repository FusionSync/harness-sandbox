package console

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embeddedDist embed.FS

// Handler returns an http.Handler serving the embedded React + Tailwind + Radix UI +
// @antv/x6 `/console` single-page open-source web console compiled from `web/console/`.
// It serves static assets only; all control-plane operations authenticate via
// standard Bearer API keys or JWTs against public `/v1/*` APIs.
func Handler() http.Handler {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		panic("console: missing embedded dist: " + err.Error())
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Normalize paths whether mounted at /console, /console/, or stripped.
		p := r.URL.Path
		p = strings.TrimPrefix(p, "/console")
		p = strings.TrimPrefix(p, "/")
		if p == "" || !strings.Contains(path.Base(p), ".") {
			p = "index.html"
		}
		p = path.Clean(p)
		if strings.HasPrefix(p, "..") || strings.HasPrefix(p, "/") {
			http.NotFound(w, r)
			return
		}

		raw, err := fs.ReadFile(sub, p)
		if err != nil {
			http.NotFound(w, r)
			return
		}

		ct := contentTypeFor(p)
		w.Header().Set("Content-Type", ct)
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(raw)
		}
	})
}

func contentTypeFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	default:
		if mt := mime.TypeByExtension(path.Ext(name)); mt != "" {
			return mt
		}
		return "application/octet-stream"
	}
}
