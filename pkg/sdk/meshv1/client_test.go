package meshv1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMeshV1HTTPClientDualPrefix(t *testing.T) {
	var lastPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case PrefixV1 + PathDevices, PrefixCompat + PathDevices:
			_ = json.NewEncoder(w).Encode(DevicesResponse{
				Devices: []Device{{TerminalID: "d1", Kind: "desktop", Online: true, Presence: "online"}},
			})
		case PrefixCompat + PathReportHeartbeat:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"stale_boot"}`))
		}
	}))
	defer srv.Close()

	c1 := NewHTTPClient(srv.URL, PrefixV1, WithBearerToken("tok"))
	res, err := c1.Devices(context.Background())
	if err != nil || len(res.Devices) != 1 || lastPath != "/v1/mesh/devicenet/devices" {
		t.Fatalf("PrefixV1 Devices failed: res=%+v path=%q err=%v", res, lastPath, err)
	}

	c2 := NewHTTPClient(srv.URL, PrefixCompat, WithBearerToken("tok"))
	if _, err := c2.ReportHeartbeat(context.Background(), ReportHeartbeatRequest{TerminalID: "d1", BootID: "old"}); err == nil {
		t.Fatal("expected 409 error on stale boot")
	} else if apiErr, ok := err.(*APIError); !ok || apiErr.StatusCode != http.StatusConflict {
		t.Fatalf("expected APIError 409, got %v", err)
	}
}
