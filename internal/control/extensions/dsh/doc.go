// Package dsh implements the pluggable DSH extension for harness-control.
//
// It cleanly encapsulates all DSH- and harness-supervisor-specific control-plane
// logic outside the core policy, mesh, i18n, and generic instance packages:
//   - "dsh" capability catalog registration & dshDomainHandler callbacks
//   - Localized English / Simplified Chinese DSH capability strings
//   - SandboxSlotProvider (dsh-home mount + supervisorv1 client bridge)
//
// The extension can be enabled or disabled cleanly via HARNESS_ENABLE_DSH_EXTENSION.
package dsh
