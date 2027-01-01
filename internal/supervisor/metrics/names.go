package metrics

// Metric names (frozen; renaming breaks KEDA triggers and dashboards).
const (
	SlotsTotal          = "fusion_slots_total"
	SlotsUsed           = "fusion_slots_used"
	SlotsWarm           = "fusion_slots_warm"
	SlotState           = "fusion_slot_state" // label: state
	ActiveTurns         = "fusion_active_turns"
	LiveStreams         = "fusion_live_streams"
	SlotMemoryBytes     = "fusion_slot_memory_bytes"       // label: slot
	SlotPids            = "fusion_slot_pids"               // label: slot
	SlotCPUSecondsTotal = "fusion_slot_cpu_seconds_total"  // label: slot
	IsolationLevel      = "fusion_isolation_level"         // label: level
	StartDuration       = "fusion_start_duration_seconds"  // histogram
	RevokeDuration      = "fusion_revoke_duration_seconds" // histogram
	PodDeletionCost     = "fusion_pod_deletion_cost"       // active_slots*100 + active_turns*1000
)

// Label keys (bounded cardinality only).
const (
	LabelSlot  = "slot"
	LabelState = "state"
	LabelLevel = "level"
)

// Pod deletion cost weights.
const (
	DeletionCostPerActiveSlot = 100
	DeletionCostPerActiveTurn = 1000
)

// StartBuckets / RevokeBuckets are histogram buckets in seconds.
var (
	StartBuckets  = []float64{0.5, 1, 1.5, 2, 3, 5, 10}
	RevokeBuckets = []float64{0.1, 0.25, 0.5, 1, 1.5, 2, 5}
)
