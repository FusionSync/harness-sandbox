package console_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/harness-sandbox/harness-sandbox/internal/control/console"
)

func TestConsoleMountAndSPAFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	console.Mount(r)

	// 1. GET / redirects to /console/
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/console/" {
		t.Fatalf("GET / expected 302 -> /console/, got %d loc=%q", w.Code, w.Header().Get("Location"))
	}

	// 2. GET /console redirects to /console/
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/console", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/console/" {
		t.Fatalf("GET /console expected 302 -> /console/, got %d loc=%q", w.Code, w.Header().Get("Location"))
	}

	// 3. GET /console/ returns index.html with no-cache headers
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/console/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /console/ expected 200, got %d", w.Code)
	}
	html := w.Body.String()
	if !strings.Contains(html, `<div id="root"></div>`) {
		t.Fatalf("GET /console/ missing root mount div: %q", html)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("GET /console/ expected no-cache Cache-Control, got %q", cc)
	}

	// 4. SPA fallback for single- and multi-segment client-side routes
	for _, route := range []string{
		"/console/nodes",
		"/console/mesh/connections",
		"/console/mesh/topology",
		"/console/mesh/relays",
		"/console/compute/instances",
		"/console/compute/hosts",
		"/console/access/policies",
		"/console/access/capabilities",
		"/console/users",
		"/console/login",
	} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200 SPA fallback, got %d", route, w.Code)
		}
		if !strings.Contains(w.Body.String(), `<div id="root"></div>`) {
			t.Fatalf("GET %s did not return index.html", route)
		}
	}

	// 5. Embedded JS and CSS assets referenced in index.html return 200 with immutable cache headers
	assetRe := regexp.MustCompile(`(?:src|href)="(/console/assets/[^"]+)"`)
	matches := assetRe.FindAllStringSubmatch(html, -1)
	if len(matches) < 2 {
		t.Fatalf("expected embedded JS and CSS assets in index.html, found %d: %q", len(matches), html)
	}
	var sawJS, sawCSS bool
	for _, m := range matches {
		assetURL := m[1]
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, assetURL, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", assetURL, w.Code)
		}
		if w.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", assetURL)
		}
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Fatalf("GET %s expected immutable Cache-Control, got %q", assetURL, cc)
		}
		if strings.HasSuffix(assetURL, ".js") {
			sawJS = true
		}
		if strings.HasSuffix(assetURL, ".css") {
			sawCSS = true
		}
	}
	if !sawJS || !sawCSS {
		t.Fatalf("expected both JS (saw=%v) and CSS (saw=%v) assets in index.html", sawJS, sawCSS)
	}

	// 6. Missing static asset returns 404 (not index.html)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/console/assets/nonexistent.js", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET missing asset expected 404, got %d", w.Code)
	}
}
