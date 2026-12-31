// Package compat mounts the device-mesh wire protocol (pkg/sdk/meshv1) under
// legacy prefixes (default "/client") so already-shipped clients and upstream
// thin proxies work unchanged. Payloads are byte-for-byte identical to
// /v1/mesh; differences are limited to: legacy token pass-through to
// auth.Provider, HTTP 202 Click-to-Wake mapped to a plain ok body, and
// optional shadow-traffic comparison logging. Layer L5.
//
// Allowed deps: api (shared meshv1 handlers), auth, pkg/sdk/meshv1, internal/pkg/**.
package compat
