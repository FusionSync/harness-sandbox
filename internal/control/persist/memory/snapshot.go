package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

type snapshotPayload struct {
	Version    int                                   `json:"version"`
	Nodes      map[string]mesh.Node                  `json:"nodes"`
	Grants     map[string]grant.Grant                `json:"grants"`
	Intents    map[ids.SandboxID]scheduler.Intent    `json:"intents"`
	Placements map[ids.SandboxID]scheduler.Placement `json:"placements"`
	Leases     lease.SnapshotState                   `json:"leases"`
}

func (s *Store) persistIfEnabled() error {
	if s.snapshotPath == "" {
		return nil
	}
	return s.SaveSnapshot()
}

// SaveSnapshot atomically writes the store's durable state to snapshotPath (tmp + fsync + rename).
func (s *Store) SaveSnapshot() error {
	if s.snapshotPath == "" {
		return nil
	}
	s.mu.RLock()
	payload := snapshotPayload{
		Version:    1,
		Nodes:      make(map[string]mesh.Node, len(s.nodes)),
		Grants:     make(map[string]grant.Grant, len(s.grants)),
		Intents:    make(map[ids.SandboxID]scheduler.Intent, len(s.intents)),
		Placements: make(map[ids.SandboxID]scheduler.Placement, len(s.placements)),
		Leases:     s.leases.ExportSnapshot(),
	}
	for k, v := range s.nodes {
		payload.Nodes[k.String()] = cloneNode(v)
	}
	for k, v := range s.grants {
		payload.Grants[k] = v
	}
	for k, v := range s.intents {
		payload.Intents[k] = v
	}
	for k, v := range s.placements {
		payload.Placements[k] = v
	}
	s.mu.RUnlock()

	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("persist/memory: marshal snapshot: %w", err)
	}

	dir := filepath.Dir(s.snapshotPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("persist/memory: mkdir snapshot dir: %w", err)
	}
	tmpPath := s.snapshotPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("persist/memory: create temp snapshot: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("persist/memory: write snapshot: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("persist/memory: sync snapshot: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.snapshotPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("persist/memory: rename snapshot: %w", err)
	}
	return nil
}

// LoadSnapshot restores state from snapshotPath if it exists.
func (s *Store) LoadSnapshot() error {
	if s.snapshotPath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.snapshotPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("persist/memory: read snapshot: %w", err)
	}
	var payload snapshotPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("persist/memory: decode snapshot: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for kStr, node := range payload.Nodes {
		nk, err := ids.ParseNodeKey(kStr)
		if err != nil {
			continue
		}
		node.Key = nk
		s.nodes[nk] = node
	}
	for k, g := range payload.Grants {
		s.grants[k] = g
	}
	for k, in := range payload.Intents {
		s.intents[k] = in
	}
	for k, pl := range payload.Placements {
		s.placements[k] = pl
	}
	s.leases.ImportSnapshot(payload.Leases)
	return nil
}
