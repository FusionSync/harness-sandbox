package slot

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// PipeSecretDeliverer writes Fd3Payload JSON once to w and closes w.
type PipeSecretDeliverer struct {
	revealer secret.Revealer
}

// NewSecretDeliverer returns a SecretDeliverer backed by revealer.
func NewSecretDeliverer(revealer secret.Revealer) *PipeSecretDeliverer {
	if revealer == nil {
		revealer = secret.NewRevealer()
	}
	return &PipeSecretDeliverer{revealer: revealer}
}

// Deliver serializes Secrets into Fd3Payload, writes it to w, zeroizes temporary
// buffers, and closes w immediately so the child reads EOF.
func (d *PipeSecretDeliverer) Deliver(w io.WriteCloser, s Secrets, socket string) error {
	defer w.Close()

	gk := d.revealer.Reveal(s.GatekeeperToken)
	defer secret.Zeroize(gk)
	sup := d.revealer.Reveal(s.SupervisorToken)
	defer secret.Zeroize(sup)
	internal := d.revealer.Reveal(s.InternalToken)
	defer secret.Zeroize(internal)

	payload := Fd3Payload{
		V:               1,
		GatekeeperToken: string(gk),
		SupervisorToken: string(sup),
		InternalToken:   string(internal),
		Socket:          socket,
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("slot: marshal fd3 payload: %w", err)
	}
	defer secret.Zeroize(raw)

	for len(raw) > 0 {
		n, err := w.Write(raw)
		if err != nil {
			return fmt.Errorf("slot: write fd3 payload: %w", err)
		}
		raw = raw[n:]
	}
	return w.Close()
}
