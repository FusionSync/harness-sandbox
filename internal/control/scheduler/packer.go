package scheduler

import (
	"sort"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// BinPacker implements Packer using bin-packing: among healthy, non-draining
// supervisor Pods that have at least one warm slot and satisfy the intent's
// isolation requirements, it selects the fullest Pod first so trailing Pods
// stay empty (deletion-cost == 0) for clean scale-in.
type BinPacker struct{}

// NewBinPacker creates the default bin-packing Packer.
func NewBinPacker() *BinPacker {
	return &BinPacker{}
}

// Place selects the optimal Pod for intent in among pods.
func (p *BinPacker) Place(in Intent, pods []PodCapacity) (ids.PodName, error) {
	candidates := make([]PodCapacity, 0, len(pods))
	for _, pc := range pods {
		if pc.Capacity.Draining {
			continue
		}
		warm := pc.Capacity.SlotsWarm
		if warm <= 0 && pc.Capacity.SlotsTotal > 0 {
			warm = pc.Capacity.SlotsTotal - pc.Capacity.SlotsUsed
		}
		if warm <= 0 {
			continue
		}
		if in.Mode == supervisorv1.ModeAutonomousAgent && pc.Capacity.IsolationLevel == supervisorv1.IsolationL3 {
			continue
		}
		if in.Limits.MemoryMiB > 0 && pc.Capacity.MemoryAvailableBytes > 0 {
			needBytes := int64(in.Limits.MemoryMiB) << 20
			if pc.Capacity.MemoryAvailableBytes < needBytes {
				continue
			}
		}
		candidates = append(candidates, pc)
	}
	if len(candidates) == 0 {
		return "", ErrNoCapacity
	}

	sort.Slice(candidates, func(i, j int) bool {
		// 1. Prefer fullest pod (highest SlotsUsed) to pack tightly and leave tail pods empty.
		if candidates[i].Capacity.SlotsUsed != candidates[j].Capacity.SlotsUsed {
			return candidates[i].Capacity.SlotsUsed > candidates[j].Capacity.SlotsUsed
		}
		// 2. Prefer fewest remaining warm slots.
		if candidates[i].Capacity.SlotsWarm != candidates[j].Capacity.SlotsWarm {
			return candidates[i].Capacity.SlotsWarm < candidates[j].Capacity.SlotsWarm
		}
		// 3. Deterministic tie-breaker by Pod name.
		return candidates[i].Pod < candidates[j].Pod
	})

	return candidates[0].Pod, nil
}
