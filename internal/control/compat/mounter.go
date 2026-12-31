package compat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

// DefaultMounter implements Mounter, mounting the shared meshv1 handler under
// legacy prefixes (e.g. "/client") with transparent HTTP 202 -> 200 ok mapping
// for Click-to-Wake and legacy auth header pass-through.
type DefaultMounter struct {
	logger *slog.Logger
}

// NewMounter creates a DefaultMounter.
func NewMounter(logger *slog.Logger) *DefaultMounter {
	if logger == nil {
		logger = slog.Default()
	}
	return &DefaultMounter{logger: logger}
}

// Mount registers mesh under each configured prefix on mux.
func (m *DefaultMounter) Mount(mux *http.ServeMux, mesh http.Handler, opts Options) error {
	if mux == nil || mesh == nil {
		return fmt.Errorf("compat: mux and mesh handler are required")
	}
	prefixes := opts.Prefixes
	if len(prefixes) == 0 {
		prefixes = []string{DefaultPrefix}
	}
	for _, raw := range prefixes {
		prefix := strings.TrimRight(strings.TrimSpace(raw), "/")
		if prefix == "" || !strings.HasPrefix(prefix, "/") {
			return fmt.Errorf("compat: invalid prefix %q", raw)
		}
		wrapped := m.wrapHandler(prefix, mesh, opts.ShadowCompare)
		mux.Handle(prefix+"/", http.StripPrefix(prefix, wrapped))
	}
	return nil
}

func (m *DefaultMounter) wrapHandler(prefix string, mesh http.Handler, shadowCompare bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Normalize legacy token headers so existing clients work without changes.
		if r.Header.Get("Authorization") == "" {
			if tok := strings.TrimSpace(r.Header.Get("X-Access-Token")); tok != "" {
				r = r.Clone(r.Context())
				r.Header.Set("Authorization", "Bearer "+tok)
			} else if tok := strings.TrimSpace(r.Header.Get("X-Auth-Token")); tok != "" {
				r = r.Clone(r.Context())
				r.Header.Set("Authorization", "Bearer "+tok)
			}
		}

		// For /devicenet/signal, intercept HTTP 202 (Click-to-Wake) and map to
		// legacy 200 OK `{"ok":true}` so shipped desktop clients stay compatible.
		if r.URL.Path == meshv1.PathSignal {
			rec := &bufferedResponseWriter{header: make(http.Header)}
			mesh.ServeHTTP(rec, r)
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			body := rec.buf.Bytes()

			if status == http.StatusAccepted {
				if shadowCompare {
					m.logger.Info("compat shadow diff: mapped 202 waking to 200 ok",
						"prefix", prefix, "path", r.URL.Path)
				}
				copyHeaders(w.Header(), rec.header)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(meshv1.SignalResponse{OK: true})
				return
			}

			copyHeaders(w.Header(), rec.header)
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}

		mesh.ServeHTTP(w, r)
	})
}

type bufferedResponseWriter struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (b *bufferedResponseWriter) Header() http.Header { return b.header }

func (b *bufferedResponseWriter) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferedResponseWriter) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.buf.Write(p)
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
}
