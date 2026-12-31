// Package config loads harness-control configuration once at startup. Layer L1 (leaf).
//
// Input: environment + optional file (HARNESS_CONTROL_CONFIG). Secrets (DSNs,
// TURN shared secret, webhook secrets, API keys) are referenced by file path,
// never by inline value, and are never logged.
// Allowed deps: standard library, pkg/sdk/**.
package config
