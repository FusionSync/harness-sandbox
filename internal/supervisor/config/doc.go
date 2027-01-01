// Package config loads fusion-supervisor configuration from environment
// variables and an optional file, once at startup. Layer L1 (leaf).
//
// Input: process environment + optional YAML/JSON file path (FUSION_SUPERVISOR_CONFIG).
// Output: an immutable Config value passed down by cmd/fusion-supervisor.
// Allowed deps: standard library, pkg/southbound/v1 (enum types).
package config
