// Package grant manages cross-user sharing grants and issues short-lived
// signed role tickets (Owner / App-Locked / Guest) that the supervisor proxy
// forwards as X-Harness-Role headers for Gatekeeper to verify. Layer L2.
// Allowed deps: auth, internal/pkg/**.
package grant
