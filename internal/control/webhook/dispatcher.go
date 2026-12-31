package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
)

// Target configures one outbound webhook subscriber.
type Target struct {
	URL    string
	Secret secret.Secret
	Events []controlv1.WebhookEventType // empty subscribes to all events
}

// DispatcherConfig configures AsyncDispatcher.
type DispatcherConfig struct {
	Targets     []Target
	QueueSize   int
	MaxAttempts int
	BaseBackoff time.Duration
	HTTPClient  *http.Client
	Revealer    secret.Revealer
	Clock       clock.Clock
}

// AsyncDispatcher implements Dispatcher with bounded async queue and exponential retry.
type AsyncDispatcher struct {
	mu          sync.RWMutex
	targets     []Target
	queue       chan controlv1.WebhookEvent
	maxAttempts int
	baseBackoff time.Duration
	httpClient  *http.Client
	revealer    secret.Revealer
	clk         clock.Clock
}

// NewDispatcher creates an AsyncDispatcher.
func NewDispatcher(cfg DispatcherConfig) *AsyncDispatcher {
	qSize := cfg.QueueSize
	if qSize <= 0 {
		qSize = 256
	}
	maxAtt := cfg.MaxAttempts
	if maxAtt <= 0 {
		maxAtt = 3
	}
	backoff := cfg.BaseBackoff
	if backoff <= 0 {
		backoff = 100 * time.Millisecond
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	rev := cfg.Revealer
	if rev == nil {
		rev = secret.NewRevealer()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &AsyncDispatcher{
		targets:     append([]Target(nil), cfg.Targets...),
		queue:       make(chan controlv1.WebhookEvent, qSize),
		maxAttempts: maxAtt,
		baseBackoff: backoff,
		httpClient:  hc,
		revealer:    rev,
		clk:         clk,
	}
}

// AddTarget dynamically registers a webhook subscriber.
func (d *AsyncDispatcher) AddTarget(t Target) {
	d.mu.Lock()
	d.targets = append(d.targets, t)
	d.mu.Unlock()
}

// Emit enqueues ev for asynchronous signed delivery.
func (d *AsyncDispatcher) Emit(ctx context.Context, ev controlv1.WebhookEvent) error {
	if ev.ID == "" {
		buf := make([]byte, 8)
		_, _ = rand.Read(buf)
		ev.ID = "evt_" + hex.EncodeToString(buf)
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = d.clk.Now().UTC()
	}
	select {
	case d.queue <- ev:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run processes queued events until ctx is cancelled.
func (d *AsyncDispatcher) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev := <-d.queue:
			d.deliverAll(ctx, ev)
		}
	}
}

func (d *AsyncDispatcher) deliverAll(ctx context.Context, ev controlv1.WebhookEvent) {
	d.mu.RLock()
	targets := append([]Target(nil), d.targets...)
	d.mu.RUnlock()

	if len(targets) == 0 {
		return
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	ts := strconv.FormatInt(d.clk.Now().UTC().Unix(), 10)

	for _, t := range targets {
		if !targetAccepts(t, ev.Type) {
			continue
		}
		d.deliverTarget(ctx, t, ev.ID, ts, body)
	}
}

func (d *AsyncDispatcher) deliverTarget(ctx context.Context, t Target, id, ts string, body []byte) {
	var sig string
	if !t.Secret.IsZero() {
		signer := NewHMACSigner(t.Secret, d.revealer)
		s, err := signer.Sign(ts, body)
		if err == nil {
			sig = s
		}
	}

	backoff := d.baseBackoff
	for attempt := 1; attempt <= d.maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(controlv1.HeaderWebhookID, id)
		req.Header.Set(controlv1.HeaderWebhookTimestamp, ts)
		if sig != "" {
			req.Header.Set(controlv1.HeaderWebhookSignature, sig)
		}

		resp, err := d.httpClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
		}
		if attempt < d.maxAttempts {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				backoff *= 2
			}
		}
	}
}

func targetAccepts(t Target, typ controlv1.WebhookEventType) bool {
	if len(t.Events) == 0 {
		return true
	}
	for _, e := range t.Events {
		if e == typ {
			return true
		}
	}
	return false
}
