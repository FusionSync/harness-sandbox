package compat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

func TestCompatMaps202SignalTo200OKAndForwardsLegacyToken(t *testing.T) {
	var seenAuth string
	fakeMesh := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if r.URL.Path == meshv1.PathSignal {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(meshv1.SignalResponse{
				OK:           true,
				Waking:       true,
				RetryAfterMs: 1500,
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"devices":[]}`))
	})

	mux := http.NewServeMux()
	m := NewMounter(nil)
	if err := m.Mount(mux, fakeMesh, Options{Prefixes: []string{DefaultPrefix}, ShadowCompare: true}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/client/devicenet/signal", nil)
	req.Header.Set("X-Access-Token", "legacy-tok")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected compat 200 OK for waking signal, got %d", rec.Code)
	}
	if seenAuth != "Bearer legacy-tok" {
		t.Fatalf("expected legacy token normalized to Bearer, got %q", seenAuth)
	}
	var resp meshv1.SignalResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Waking || resp.RetryAfterMs != 0 {
		t.Fatalf("expected plain {ok:true} on compat prefix, got %+v", resp)
	}
}
