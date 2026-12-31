package console

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestConsoleHandlerServesEmbeddedConsoleBundleOffline(t *testing.T) {
	h := Handler()

	// 1. Verify SPA entry routes return 200 HTML with Vite-bundled assets under /console/assets/.
	var indexBody string
	for _, p := range []string{"/console", "/console/", "/console/topology", "/console/permissions"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: got status %d, want 200", p, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s: Content-Type=%q, want text/html", p, rec.Header().Get("Content-Type"))
		}
		body := rec.Body.String()
		if !strings.Contains(body, "harness-control Console") || !strings.Contains(body, `id="root"`) {
			t.Fatalf("GET %s: unexpected HTML body", p)
		}
		for _, forbidden := range []string{"https://cdn.", "unpkg.com", "jsdelivr.net", "fonts.googleapis.com"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("GET %s: violates zero-CDN offline rule (%q found)", p, forbidden)
			}
		}
		indexBody = body
	}

	// 2. Verify every referenced /console/assets/* JS and CSS asset is embedded and served 200 OK.
	assetRe := regexp.MustCompile(`(/console/assets/[^"'<> )]+)`)
	matches := assetRe.FindAllStringSubmatch(indexBody, -1)
	if len(matches) == 0 {
		t.Fatalf("expected Vite-built /console/assets/* references in index.html, got:\n%s", indexBody)
	}
	seen := make(map[string]bool)
	for _, m := range matches {
		assetPath := m[1]
		if seen[assetPath] {
			continue
		}
		seen[assetPath] = true
		req := httptest.NewRequest(http.MethodGet, assetPath, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s: got status %d len=%d, want 200 non-empty", assetPath, rec.Code, rec.Body.Len())
		}
	}

	// 3. Unknown static file with extension returns 404; non-GET/HEAD returns 405.
	missRec := httptest.NewRecorder()
	h.ServeHTTP(missRec, httptest.NewRequest(http.MethodGet, "/console/assets/does-not-exist.js", nil))
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("GET missing asset: got %d, want 404", missRec.Code)
	}

	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/console", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /console: got %d, want 405", postRec.Code)
	}
}
