package autoscale

import (
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

func TestCalculatorDeletionCostAndWatermarks(t *testing.T) {
	calc := NewCalculator()

	// Formula: active_slots*100 + active_turns*1000
	if got := calc.DeletionCost(supervisorv1.Capacity{SlotsUsed: 3, ActiveTurns: 2}); got != 2300 {
		t.Fatalf("expected deletion cost 2300, got %d", got)
	}
	if got := calc.DeletionCost(supervisorv1.Capacity{SlotsUsed: 0, ActiveTurns: 0}); got != 0 {
		t.Fatalf("expected empty pod deletion cost 0, got %d", got)
	}

	snap := Snapshot{
		TakenAt: time.Now(),
		Pods: []PodSample{
			{Pod: "sup-1", Capacity: supervisorv1.Capacity{SlotsTotal: 4, SlotsUsed: 4, SlotsWarm: 0, ActiveTurns: 1}},
			{Pod: "sup-2", Capacity: supervisorv1.Capacity{SlotsTotal: 4, SlotsUsed: 0, SlotsWarm: 4, ActiveTurns: 0}},
		},
	}
	summary := calc.Summarize(snap, Watermark{
		MinWarmSlots:      2,
		TargetUtilization: 0.75,
		SlotsPerPod:       4,
	}, 1)

	if summary.TotalSlots != 8 || summary.UsedSlots != 4 || summary.FreeWarmSlots != 4 || summary.ActiveTurns != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.DeletionCosts["sup-1"] != 1400 || summary.DeletionCosts["sup-2"] != 0 {
		t.Fatalf("unexpected deletion costs: %+v", summary.DeletionCosts)
	}
	// Effective demand = 4 + 1 = 5; 5 + 2 warm = 7 -> 2 pods; 5 / (4*0.75) = 1.67 -> 2 pods.
	if summary.DesiredReplicas != 2 {
		t.Fatalf("expected desiredReplicas=2, got %d", summary.DesiredReplicas)
	}
}
