package console

import (
	"bytes"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

//go:embed all:dist
var embeddedDist embed.FS

// Mount registers the embedded /console web application on the Gin engine:
//   - GET /                   -> 302 redirect to /console/
//   - GET /console            -> 302 redirect to /console/
//   - GET /console/*filepath  -> serves static assets with Cache-Control headers,
//     falling back to index.html for client-side SPA routes.
func Mount(r *gin.Engine) {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		panic("console: embedded dist sub-fs: " + err.Error())
	}

	indexBytes, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		panic("console: missing embedded dist/index.html: " + err.Error())
	}

	serveIndex := func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Data(http.StatusOK, "text/html; charset=utf-8", indexBytes)
	}

	r.GET("/", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/console/")
	})

	r.GET("/console", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/console/")
	})

	r.GET("/console/*filepath", func(c *gin.Context) {
		clean := strings.TrimPrefix(path.Clean("/"+c.Param("filepath")), "/")
		if clean == "" || clean == "." || clean == "index.html" {
			serveIndex(c)
			return
		}

		if info, statErr := fs.Stat(sub, clean); statErr == nil && !info.IsDir() {
			data, readErr := fs.ReadFile(sub, clean)
			if readErr != nil {
				c.Status(http.StatusInternalServerError)
				return
			}
			if strings.HasPrefix(clean, "assets/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				c.Header("Cache-Control", "public, max-age=300")
			}
			if ct := mime.TypeByExtension(path.Ext(clean)); ct != "" {
				c.Header("Content-Type", ct)
			}
			http.ServeContent(c.Writer, c.Request, path.Base(clean), time.Time{}, bytes.NewReader(data))
			return
		}

		// Never mask missing static assets as index.html.
		if strings.HasPrefix(clean, "assets/") || hasStaticAssetExt(clean) {
			c.Status(http.StatusNotFound)
			return
		}

		serveIndex(c)
	})
}

func hasStaticAssetExt(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".js", ".mjs", ".css", ".map", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".woff", ".woff2", ".ttf", ".json":
		return true
	default:
		return false
	}
}
