// Command harness-control is the stateless, horizontally scalable unified
// control center (Stage 3): Mesh node registry / signaling / ICE+Relay,
// sandbox scheduling with dual-lock drift, Click-to-Wake via signal
// interception, KEDA watermark autoscaling and pluggable AuthProvider.
//
// Wiring order (see ARCHITECTURE_DIRECTORY.md §3.3 and docs/architecture/08 §5):
//
//  1. config            load configuration
//  2. auth.Provider     builtin | oidc | jwt-jwks | introspect
//  3. persist/*         storage adapters implementing domain Repository ports
//  4. lease             single-writer leases + fencing epoch
//  5. mesh, ice, grant  node registry, TURN/Relay credentials, share grants
//  6. signal + wake     signal hub; wake.Coordinator installed as signal.Interceptor
//  7. scheduler         RuntimeBackend(SharedPool via pkg/sdk/supervisorv1 | AgentSandbox)
//  8. autoscale         KEDA metrics-api endpoint + pod-deletion-cost writer
//  9. webhook           signed outbound events
//
// 10. api + compat      /v1/* northbound router and legacy wire-protocol prefixes
//
// This file is an entrypoint skeleton only; it intentionally contains no logic.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "harness-control: architecture skeleton only (Stage 3 not implemented); see ARCHITECTURE_DIRECTORY.md")
	os.Exit(2)
}
