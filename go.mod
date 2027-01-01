module github.com/harness-sandbox/harness-sandbox

// Go 1.23 execution-only repository (harness-supervisor + harness-inner-bwrap).
// Consumes the versioned southbound executor contract from harness-control.
go 1.23.0

toolchain go1.23.12

require (
	github.com/FusionSync/harness-control v0.0.0
	github.com/gorilla/websocket v1.5.3
)

// Temporary local workspace replace while harness-control is developed alongside
// harness-sandbox; replace with a tagged release version once published.
replace github.com/FusionSync/harness-control => ../harness-control
