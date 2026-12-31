// Package webhook delivers signed outbound events (controlv1.WebhookEvent) to
// configured subscribers with retry and at-least-once semantics.
// Signature = hex(HMAC-SHA256(secret, timestamp + "." + body)). Layer L3.
// Allowed deps: pkg/sdk/controlv1, internal/pkg/**.
package webhook
