module github.com/FusionSync/fusion-supervisor

// Go 1.23 execution-only repository (fusion-supervisor + fusion-inner-bwrap).
// Consumes the versioned southbound executor contract from fusion-control.
go 1.23.0

toolchain go1.23.12

require (
	github.com/FusionSync/fusion-control v0.1.0
	github.com/gorilla/websocket v1.5.3
	gopkg.in/yaml.v3 v3.0.1
)
