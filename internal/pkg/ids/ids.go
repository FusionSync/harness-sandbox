// Package ids defines typed identifiers shared by internal domain packages.
// Wire DTOs in pkg/sdk keep plain strings; conversion happens at API edges.
package ids

// SandboxID identifies a sandbox (stable across Pods and generations).
type SandboxID string

// NodeID identifies a MeshNode (equals the legacy terminal_id).
type NodeID string

// DeviceNetID is the device-network peer identity derived from the device key.
type DeviceNetID string

// ExternalID is the customer business ledger device identifier mapped to a MeshNode.
type ExternalID string

// TenantID identifies a tenant.
type TenantID string

// UserID identifies a user within a tenant.
type UserID string

// BootID identifies one boot generation of a node (rotated on every start).
type BootID string

// PodName identifies a supervisor Pod.
type PodName string

// SlotIndex is the 0-based slot number inside one supervisor.
type SlotIndex int

// Owner is the (tenant, user) pair owning a resource.
type Owner struct {
	TenantID TenantID
	UserID   UserID
}

// NodeKey is the primary key of a MeshNode: (tenantId, userId, nodeId).
type NodeKey struct {
	Owner  Owner
	NodeID NodeID
}
