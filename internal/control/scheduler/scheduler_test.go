package scheduler

import (
	"testing"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func TestBinPackerFillsFullestHealthyPodFirst(t *testing.T) {
	packer := NewBinPacker()
	pods := []PodCapacity{
		{
			Pod: "sup-2",
			Capacity: supervisorv1.Capacity{
				SlotsTotal:     4,
				SlotsUsed:      0,
				SlotsWarm:      4,
				IsolationLevel: supervisorv1.IsolationL1,
			},
		},
		{
			Pod: "sup-1",
			Capacity: supervisorv1.Capacity{
				SlotsTotal:     4,
				SlotsUsed:      2,
				SlotsWarm:      2,
				IsolationLevel: supervisorv1.IsolationL1,
			},
		},
		{
			Pod: "sup-draining",
			Capacity: supervisorv1.Capacity{
				SlotsTotal:     4,
				SlotsUsed:      3,
				SlotsWarm:      1,
				Draining:       true,
				IsolationLevel: supervisorv1.IsolationL1,
			},
		},
	}

	chosen, err := packer.Place(Intent{Mode: supervisorv1.ModeCloudHost}, pods)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	if chosen != "sup-1" {
		t.Fatalf("expected bin-packing to pick sup-1 (used=2), got %s", chosen)
	}

	// Reject L3 pod for autonomous_agent.
	l3Only := []PodCapacity{
		{
			Pod: "sup-l3",
			Capacity: supervisorv1.Capacity{
				SlotsTotal:     4,
				SlotsUsed:      0,
				SlotsWarm:      4,
				IsolationLevel: supervisorv1.IsolationL3,
			},
		},
	}
	if _, err := packer.Place(Intent{Mode: supervisorv1.ModeAutonomousAgent}, l3Only); err != ErrNoCapacity {
		t.Fatalf("expected ErrNoCapacity for autonomous_agent on L3 pod, got %v", err)
	}
}
