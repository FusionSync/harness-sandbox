package metrics

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type metricKind string

const (
	kindCounter   metricKind = "counter"
	kindGauge     metricKind = "gauge"
	kindHistogram metricKind = "histogram"
)

// PromRegistry is a zero-dependency thread-safe Prometheus text exposition Registry.
type PromRegistry struct {
	mu      sync.RWMutex
	metrics map[string]*metricFamily
}

type metricFamily struct {
	name    string
	help    string
	kind    metricKind
	counter *promCounter
	gauge   *promGauge
	hist    *promHistogram
}

// NewRegistry creates a new dependency-free Prometheus metrics registry.
func NewRegistry() *PromRegistry {
	return &PromRegistry{
		metrics: make(map[string]*metricFamily),
	}
}

// Counter registers or retrieves a counter metric.
func (r *PromRegistry) Counter(name, help string) Counter {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.metrics[name]; ok && f.kind == kindCounter {
		return f.counter
	}
	c := &promCounter{values: make(map[string]*labeledFloat)}
	r.metrics[name] = &metricFamily{name: name, help: help, kind: kindCounter, counter: c}
	return c
}

// Gauge registers or retrieves a gauge metric.
func (r *PromRegistry) Gauge(name, help string) Gauge {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.metrics[name]; ok && f.kind == kindGauge {
		return f.gauge
	}
	g := &promGauge{values: make(map[string]*labeledFloat)}
	r.metrics[name] = &metricFamily{name: name, help: help, kind: kindGauge, gauge: g}
	return g
}

// Histogram registers or retrieves a histogram metric.
func (r *PromRegistry) Histogram(name, help string, buckets []float64) Histogram {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.metrics[name]; ok && f.kind == kindHistogram {
		return f.hist
	}
	bs := make([]float64, len(buckets))
	copy(bs, buckets)
	sort.Float64s(bs)
	h := &promHistogram{
		buckets: bs,
		values:  make(map[string]*labeledHist),
	}
	r.metrics[name] = &metricFamily{name: name, help: help, kind: kindHistogram, hist: h}
	return h
}

// ServeHTTP writes all registered metrics in Prometheus text exposition format 0.0.4.
func (r *PromRegistry) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	var buf bytes.Buffer
	r.WriteText(&buf)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// WriteText serializes the registry into Prometheus text format.
func (r *PromRegistry) WriteText(buf *bytes.Buffer) {
	r.mu.RLock()
	names := make([]string, 0, len(r.metrics))
	for name := range r.metrics {
		names = append(names, name)
	}
	sort.Strings(names)
	families := make([]*metricFamily, len(names))
	for i, name := range names {
		families[i] = r.metrics[name]
	}
	r.mu.RUnlock()

	for _, f := range families {
		fmt.Fprintf(buf, "# HELP %s %s\n", f.name, escapeHelp(f.help))
		fmt.Fprintf(buf, "# TYPE %s %s\n", f.name, f.kind)
		switch f.kind {
		case kindCounter:
			f.counter.write(buf, f.name)
		case kindGauge:
			f.gauge.write(buf, f.name)
		case kindHistogram:
			f.hist.write(buf, f.name)
		}
	}
}

type labeledFloat struct {
	labels string
	val    float64
}

type promCounter struct {
	mu     sync.Mutex
	values map[string]*labeledFloat
}

func (c *promCounter) Add(delta float64, l Labels) {
	if delta < 0 {
		return
	}
	key := canonicalLabels(l)
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.values[key]
	if !ok {
		entry = &labeledFloat{labels: key}
		c.values[key] = entry
	}
	entry.val += delta
}

func (c *promCounter) write(buf *bytes.Buffer, name string) {
	c.mu.Lock()
	keys := make([]string, 0, len(c.values))
	for k := range c.values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]labeledFloat, len(keys))
	for i, k := range keys {
		entries[i] = *c.values[k]
	}
	c.mu.Unlock()

	for _, e := range entries {
		if e.labels == "" {
			fmt.Fprintf(buf, "%s %s\n", name, formatFloat(e.val))
		} else {
			fmt.Fprintf(buf, "%s{%s} %s\n", name, e.labels, formatFloat(e.val))
		}
	}
}

type promGauge struct {
	mu     sync.Mutex
	values map[string]*labeledFloat
}

func (g *promGauge) Set(v float64, l Labels) {
	key := canonicalLabels(l)
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.values[key]
	if !ok {
		entry = &labeledFloat{labels: key}
		g.values[key] = entry
	}
	entry.val = v
}

func (g *promGauge) write(buf *bytes.Buffer, name string) {
	g.mu.Lock()
	keys := make([]string, 0, len(g.values))
	for k := range g.values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]labeledFloat, len(keys))
	for i, k := range keys {
		entries[i] = *g.values[k]
	}
	g.mu.Unlock()

	for _, e := range entries {
		if e.labels == "" {
			fmt.Fprintf(buf, "%s %s\n", name, formatFloat(e.val))
		} else {
			fmt.Fprintf(buf, "%s{%s} %s\n", name, e.labels, formatFloat(e.val))
		}
	}
}

type labeledHist struct {
	labels string
	counts []uint64
	total  uint64
	sum    float64
}

type promHistogram struct {
	mu      sync.Mutex
	buckets []float64
	values  map[string]*labeledHist
}

func (h *promHistogram) Observe(v float64, l Labels) {
	key := canonicalLabels(l)
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.values[key]
	if !ok {
		entry = &labeledHist{
			labels: key,
			counts: make([]uint64, len(h.buckets)),
		}
		h.values[key] = entry
	}
	for i, b := range h.buckets {
		if v <= b {
			entry.counts[i]++
		}
	}
	entry.total++
	entry.sum += v
}

func (h *promHistogram) write(buf *bytes.Buffer, name string) {
	h.mu.Lock()
	keys := make([]string, 0, len(h.values))
	for k := range h.values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type snap struct {
		labels string
		counts []uint64
		total  uint64
		sum    float64
	}
	snaps := make([]snap, len(keys))
	for i, k := range keys {
		e := h.values[k]
		cp := make([]uint64, len(e.counts))
		copy(cp, e.counts)
		snaps[i] = snap{labels: e.labels, counts: cp, total: e.total, sum: e.sum}
	}
	buckets := h.buckets
	h.mu.Unlock()

	for _, s := range snaps {
		for i, b := range buckets {
			le := formatFloat(b)
			if s.labels == "" {
				fmt.Fprintf(buf, "%s_bucket{le=\"%s\"} %d\n", name, le, s.counts[i])
			} else {
				fmt.Fprintf(buf, "%s_bucket{%s,le=\"%s\"} %d\n", name, s.labels, le, s.counts[i])
			}
		}
		if s.labels == "" {
			fmt.Fprintf(buf, "%s_bucket{le=\"+Inf\"} %d\n", name, s.total)
			fmt.Fprintf(buf, "%s_sum %s\n", name, formatFloat(s.sum))
			fmt.Fprintf(buf, "%s_count %d\n", name, s.total)
		} else {
			fmt.Fprintf(buf, "%s_bucket{%s,le=\"+Inf\"} %d\n", name, s.labels, s.total)
			fmt.Fprintf(buf, "%s_sum{%s} %s\n", name, s.labels, formatFloat(s.sum))
			fmt.Fprintf(buf, "%s_count{%s} %d\n", name, s.labels, s.total)
		}
	}
}

func canonicalLabels(l Labels) string {
	if len(l) == 0 {
		return ""
	}
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteString(`="`)
		b.WriteString(escapeLabelValue(l[k]))
		b.WriteByte('"')
	}
	return b.String()
}

func escapeHelp(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

func escapeLabelValue(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func formatFloat(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	if math.IsInf(v, -1) {
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
