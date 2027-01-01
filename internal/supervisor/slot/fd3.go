package slot

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

// PipeSecretDeliverer writes profile-configured JSON secrets once to w and closes w.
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

// Deliver serializes the secrets configured in spec into a JSON object, writes
// it once to w, zeroizes temporary buffers, and closes w immediately so the child reads EOF.
func (d *PipeSecretDeliverer) Deliver(w io.WriteCloser, spec profilesv1.Fd3Spec, s Secrets, socket string, port int) error {
	defer w.Close()

	ver := spec.Version
	if ver <= 0 {
		ver = 1
	}
	payload := map[string]any{
		"v": ver,
	}

	var toZero [][]byte
	defer func() {
		for _, b := range toZero {
			secret.Zeroize(b)
		}
	}()

	revealNamed := func(name string) (string, error) {
		var sec secret.Secret
		switch name {
		case profilesv1.SecretIngressToken:
			sec = s.GatekeeperToken
		case profilesv1.SecretSupervisorToken:
			sec = s.SupervisorToken
		case profilesv1.SecretInternalToken:
			sec = s.InternalToken
		default:
			return "", fmt.Errorf("slot: unknown fd3 secret %q", name)
		}
		b := d.revealer.Reveal(sec)
		toZero = append(toZero, b)
		return string(b), nil
	}

	for _, f := range spec.Fields {
		val, err := revealNamed(f.Secret)
		if err != nil {
			return err
		}
		payload[f.Key] = val
	}
	if spec.IncludeSocket && socket != "" {
		payload["socket"] = socket
	}
	if spec.IncludePort && port > 0 {
		payload["port"] = port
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
