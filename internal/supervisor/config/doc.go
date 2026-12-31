// Package config loads harness-supervisor configuration from environment
// variables and an optional file, once at startup. Layer L1 (leaf).
//
// Input: process environment + optional YAML/JSON file path (HARNESS_SUPERVISOR_CONFIG).
// Output: an immutable Config value passed down by cmd/harness-supervisor.
// Allowed deps: standard library, pkg/sdk/supervisorv1 (enum types).
package config
