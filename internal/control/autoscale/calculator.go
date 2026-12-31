package autoscale

import (
	"math"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// Frozen deletion-cost weights (docs/architecture/08 §4.4 & §5.6).
const (
	WeightActiveSlot = 100
	WeightActiveTurn = 1000
)

// PoolSummary is the detailed cluster autoscale status reported on /v1/autoscale/*.
type PoolSummary struct {
	TotalSlots      int            `json:"totalSlots"`
	UsedSlots       int            `json:"usedSlots"`
	FreeWarmSlots   int            `json:"freeWarmSlots"`
	ActiveTurns     int            `json:"activeTurns"`
	PendingWakes    int            `json:"pendingWakes"`
	DesiredReplicas int            `json:"desiredReplicas"`
	ScaleDeficit    int            `json:"scaleDeficit"`
	DeletionCosts   map[string]int `json:"deletionCosts"`
}

// DefaultCalculator implements Calculator as a pure function over Snapshot and Watermark.
type DefaultCalculator struct{}

// NewCalculator creates a DefaultCalculator.
func NewCalculator() *DefaultCalculator {
	return &DefaultCalculator{}
}

// DeletionCost computes active_slots*100 + active_turns*1000 for a supervisor Pod.
func (c *DefaultCalculator) DeletionCost(cap supervisorv1.Capacity) int {
	return cap.SlotsUsed*WeightActiveSlot + cap.ActiveTurns*WeightActiveTurn
}

// Metrics computes the KEDA metrics-api payload from Snapshot and Watermark.
func (c *DefaultCalculator) Metrics(s Snapshot, w Watermark) controlv1.ScalerMetrics {
	return c.MetricsWithPending(s, w, 0)
}

// MetricsWithPending computes KEDA ScalerMetrics factoring in pending Click-to-Wake requests.
func (c *DefaultCalculator) MetricsWithPending(s Snapshot, w Watermark, pendingWakes int) controlv1.ScalerMetrics {
	var total, used, warm, activeTurns int
	slotsPerPod := w.SlotsPerPod
	for _, ps := range s.Pods {
		if ps.Capacity.Draining {
			continue
		}
		total += ps.Capacity.SlotsTotal
		used += ps.Capacity.SlotsUsed
		podWarm := ps.Capacity.SlotsWarm
		if podWarm == 0 && ps.Capacity.SlotsTotal > ps.Capacity.SlotsUsed {
			podWarm = ps.Capacity.SlotsTotal - ps.Capacity.SlotsUsed
		}
		warm += podWarm
		activeTurns += ps.Capacity.ActiveTurns
		if slotsPerPod <= 0 && ps.Capacity.SlotsTotal > 0 {
			slotsPerPod = ps.Capacity.SlotsTotal
		}
	}
	if slotsPerPod <= 0 {
		slotsPerPod = 4
	}
	targetUtil := w.TargetUtilization
	if targetUtil <= 0 || targetUtil > 1 {
		targetUtil = 0.75
	}

	effectiveDemand := used + pendingWakes
	byWarm := int(math.Ceil(float64(effectiveDemand+w.MinWarmSlots) / float64(slotsPerPod)))
	byUtil := int(math.Ceil(float64(effectiveDemand) / (float64(slotsPerPod) * targetUtil)))
	desired := byWarm
	if byUtil > desired {
		desired = byUtil
	}
	if desired < 1 && (w.MinWarmSlots > 0 || effectiveDemand > 0) {
		desired = 1
	}

	return controlv1.ScalerMetrics{
		Value:          float64(desired),
		SlotsTotal:     total,
		SlotsUsed:      used,
		SlotsWarm:      warm,
		ActiveTurns:    activeTurns,
		DesiredReplica: desired,
	}
}

// Summarize computes a complete PoolSummary including per-Pod deletion costs and warm-slot deficit.
func (c *DefaultCalculator) Summarize(s Snapshot, w Watermark, pendingWakes int) PoolSummary {
	m := c.MetricsWithPending(s, w, pendingWakes)
	costs := make(map[string]int, len(s.Pods))
	for _, ps := range s.Pods {
		costs[ps.Pod] = c.DeletionCost(ps.Capacity)
	}
	deficit := (w.MinWarmSlots + pendingWakes) - m.SlotsWarm
	if deficit < 0 {
		deficit = 0
	}
	return PoolSummary{
		TotalSlots:      m.SlotsTotal,
		UsedSlots:       m.SlotsUsed,
		FreeWarmSlots:   m.SlotsWarm,
		ActiveTurns:     m.ActiveTurns,
		PendingWakes:    pendingWakes,
		DesiredReplicas: m.DesiredReplica,
		ScaleDeficit:    deficit,
		DeletionCosts:   costs,
	}
}
