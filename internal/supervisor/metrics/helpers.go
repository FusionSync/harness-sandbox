package metrics

// PodDeletionCostValue computes the KEDA/K8s pod deletion cost annotation value.
func PodDeletionCostValue(activeSlots, activeTurns int) float64 {
	return float64(activeSlots*DeletionCostPerActiveSlot + activeTurns*DeletionCostPerActiveTurn)
}
