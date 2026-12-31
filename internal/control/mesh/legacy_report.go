package mesh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// Compile-time check that DefaultRegistry satisfies LegacyReporter for compat routes.
var _ LegacyReporter = (*DefaultRegistry)(nil)

// ReportRegister handles legacy `/terminal/report/register` bootstrapping (assigns
// or rebinds a terminal_id with boot_id without requiring DeviceNet key proof yet).
//
// This hostname-reusing compatibility path is intentionally isolated from core
// mesh.Register, which strictly requires cryptographic key-possession proof and
// never merges devices by hostname.
func (r *DefaultRegistry) ReportRegister(ctx context.Context, p auth.Principal, bootID ids.BootID, hostname string) (Node, time.Duration, error) {
	if bootID == "" {
		return Node{}, 0, fmt.Errorf("mesh: boot_id is required")
	}
	owner := p.Owner()
	if err := ids.ValidateOwner(owner); err != nil {
		return Node{}, 0, ErrScopeViolation
	}

	// Legacy compatibility: reuse existing desktop/byo_server with matching hostname for this owner.
	var nodeID ids.NodeID
	existingList, err := r.repo.List(ctx, owner, ListFilter{})
	if err == nil && hostname != "" {
		for _, n := range existingList {
			if n.Hostname == hostname && (n.Kind == KindDesktop || n.Kind == KindBYOServer) {
				if n.Banned {
					return Node{}, 0, ErrBanned
				}
				nodeID = n.Key.NodeID
				break
			}
		}
	}
	if nodeID == "" {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		nodeID = ids.NodeID("term_" + hex.EncodeToString(raw))
	}

	key := ids.NodeKey{Owner: owner, NodeID: nodeID}
	unlock, err := r.lockNode(ctx, key)
	if err != nil {
		return Node{}, 0, err
	}
	defer func() { _ = unlock(ctx) }()

	now := r.clk.Now().UTC()
	var prevPresence Presence
	node, err := r.repo.Get(ctx, key)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return Node{}, 0, err
		}
		node = Node{
			Key:               key,
			Kind:              KindDesktop,
			Hostname:          hostname,
			DisplayName:       hostname,
			AllowRemoteAccess: true,
			ConfigVersion:     1,
		}
	} else {
		if node.Banned {
			return Node{}, 0, ErrBanned
		}
		prevPresence = node.Presence
		node.ConfigVersion++
		if hostname != "" {
			node.Hostname = hostname
		}
	}
	node.BootID = bootID
	node.Presence = PresenceOnline
	node.LastSeenAt = now
	node.LeaseExpiresAt = now.Add(r.presenceTTL)

	if err := r.repo.Put(ctx, node); err != nil {
		return Node{}, 0, err
	}
	if r.presence != nil {
		_ = r.presence.Touch(ctx, key, bootID, r.presenceTTL)
		_ = r.presence.Set(ctx, key, PresenceOnline)
	}
	r.notifyState(ctx, node, prevPresence)
	return node, r.heartbeatInterval, nil
}

// CloseByBoot closes any node owned by p matching bootID (for legacy `/terminal/report/close`).
func (r *DefaultRegistry) CloseByBoot(ctx context.Context, p auth.Principal, boot ids.BootID) error {
	nodes, err := r.repo.List(ctx, p.Owner(), ListFilter{})
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.BootID == boot {
			if err := r.Close(ctx, p, n.Key.NodeID, boot); err != nil {
				return err
			}
		}
	}
	return nil
}
