package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPromRegistry(t *testing.T) {
	reg := NewRegistry()
	c := reg.Counter("test_requests_total", "Total requests")
	c.Add(2, Labels{"slot": "0", "state": "Ready"})
	c.Add(3, Labels{"state": "Ready", "slot": "0"})

	g := reg.Gauge("test_slots_used", "Used slots")
	g.Set(4, nil)

	h := reg.Histogram("test_duration_seconds", "Duration", []float64{0.5, 1.0, 2.0})
	h.Observe(0.4, nil)
	h.Observe(1.5, nil)

	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/metrics", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP test_requests_total Total requests",
		"# TYPE test_requests_total counter",
		`test_requests_total{slot="0",state="Ready"} 5`,
		"test_slots_used 4",
		`test_duration_seconds_bucket{le="0.5"} 1`,
		`test_duration_seconds_bucket{le="1"} 1`,
		`test_duration_seconds_bucket{le="2"} 2`,
		`test_duration_seconds_bucket{le="+Inf"} 2`,
		"test_duration_seconds_sum 1.9",
		"test_duration_seconds_count 2",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}
