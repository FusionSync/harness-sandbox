package dsh

import (
	"net/http"

	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
)

// Options configures wiring the pluggable DSH extension into harness-control.
type Options struct {
	Policy          *policy.Engine
	Providers       *instance.ProviderRegistry
	Hosts           *instance.HostRegistry
	I18n            *ctli18n.Catalog
	SupervisorToken string
	HTTPClient      *http.Client
}

// Register wires all DSH extension components into harness-control:
//  1. Registers the "dsh" capability catalog and DSH DomainHandler into policy.Engine.
//  2. Loads localized en / zh-CN DSH capability strings into the i18n catalog.
//  3. Registers the "sandbox_slot" supervisor provider (with dsh-home mount) into instance.ProviderRegistry.
func Register(opts Options) error {
	if opts.Policy != nil {
		if err := RegisterPolicy(opts.Policy); err != nil {
			return err
		}
	}
	if opts.I18n != nil {
		if err := RegisterI18n(opts.I18n); err != nil {
			return err
		}
	}
	if opts.Providers != nil {
		opts.Providers.Register(
			store.ProviderSandboxSlot,
			NewSandboxSlotProvider(opts.Hosts, opts.SupervisorToken, opts.HTTPClient),
		)
	}
	return nil
}
