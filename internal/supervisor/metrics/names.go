package metrics

// Metric names (frozen; renaming breaks KEDA triggers and dashboards).
const (
	SlotsTotal          = "harness_slots_total"
	SlotsUsed           = "harness_slots_used"
	SlotsWarm           = "harness_slots_warm"
	SlotState           = "harness_slot_state" // label: state
	ActiveTurns         = "harness_active_turns"
	LiveStreams         = "harness_live_streams"
	SlotMemoryBytes     = "harness_slot_memory_bytes"       // label: slot
	SlotPids            = "harness_slot_pids"               // label: slot
	SlotCPUSecondsTotal = "harness_slot_cpu_seconds_total"  // label: slot
	IsolationLevel      = "harness_isolation_level"         // label: level
	StartDuration       = "harness_start_duration_seconds"  // histogram
	RevokeDuration      = "harness_revoke_duration_seconds" // histogram
	PodDeletionCost     = "harness_pod_deletion_cost"       // active_slots*100 + active_turns*1000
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
