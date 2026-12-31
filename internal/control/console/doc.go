// Package console embeds the zero-dependency open-source `/console` web UI
// directly into the `harness-control` single binary via `//go:embed`.
//
// It serves static HTML5/CSS3/ES-Module assets only, never bypasses auth, and
// consumes exclusively public `/v1/*` control-plane APIs.
// Layer L5 (stdlib only).
package console
