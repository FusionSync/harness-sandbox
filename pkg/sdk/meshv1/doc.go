// Package meshv1 defines the device-mesh wire protocol between edge plugins
// (harness-mesh ControlPlaneAdapter) and harness-control.
//
// The same snake_case payloads are served under two prefixes and MUST be
// byte-for-byte identical:
//
//	PrefixV1     = "/v1/mesh"   native harness-control prefix
//	PrefixCompat = "/client"    legacy prefix kept for already-shipped clients
//
// Field sets below are the frozen minimum documented in
// docs/architecture/08 §5.1. Stage 3A MUST complete them against recorded
// shadow-traffic fixtures (test/fixtures/mesh/) before compat goes live;
// adding fields is allowed, renaming is not.
package meshv1
