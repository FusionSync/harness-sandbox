package webhook

import (
	"context"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
)

// Signer computes delivery signatures.
type Signer interface {
	Sign(timestamp string, body []byte) (string, error)
}

// Dispatcher enqueues events for asynchronous delivery.
type Dispatcher interface {
	Emit(ctx context.Context, ev controlv1.WebhookEvent) error
	Run(ctx context.Context) error
}
