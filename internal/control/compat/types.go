package compat

import "net/http"

// DefaultPrefix is the legacy wire prefix.
const DefaultPrefix = "/client"

// Options configures compat mounting.
type Options struct {
	Prefixes []string
	// ShadowCompare logs field-level diffs against a recorded/mirrored upstream response.
	ShadowCompare bool
}

// Mounter registers compat routes on a mux using the shared mesh handlers.
type Mounter interface {
	Mount(mux *http.ServeMux, mesh http.Handler, opts Options) error
}
