package autoscale

import (
	"context"
	"time"

	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
)

// DeletionCostAnnotation is the Kubernetes Pod annotation written for scale-in ordering.
const DeletionCostAnnotation = "controller.kubernetes.io/pod-deletion-cost"

// PodSample is one Pod's capacity.
type PodSample struct {
	Pod      string
	Capacity supervisorv1.Capacity
}

// Snapshot is the cluster-wide capacity picture.
type Snapshot struct {
	Pods    []PodSample
	TakenAt time.Time
}

// Watermark is the scaling policy.
type Watermark struct {
	MinWarmSlots           int
	TargetUtilization      float64
	ScaleDownStabilization time.Duration
	SlotsPerPod            int
}

// Source provides snapshots.
type Source interface {
	Snapshot(ctx context.Context) (Snapshot, error)
}

// Calculator is pure: snapshot + policy -> KEDA payload.
type Calculator interface {
	Metrics(s Snapshot, w Watermark) controlv1.ScalerMetrics
	// DeletionCost = active_slots*100 + active_turns*1000.
	DeletionCost(c supervisorv1.Capacity) int
}

// DeletionCostWriter patches Pod annotations.
type DeletionCostWriter interface {
	Write(ctx context.Context, namespace, pod string, cost int) error
}
