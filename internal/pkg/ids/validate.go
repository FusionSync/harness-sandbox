package ids

import (
	"errors"
	"fmt"
	"strings"
)

// MaxIDLength caps identifier length to protect paths, labels, and headers.
const MaxIDLength = 128

// Sentinel validation errors.
var (
	ErrEmpty          = errors.New("ids: empty identifier")
	ErrTooLong        = errors.New("ids: identifier exceeds max length")
	ErrInvalidChars   = errors.New("ids: identifier contains invalid characters")
	ErrInvalidNodeKey = errors.New("ids: invalid node key")
)

func validateToken(kind, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s: %w", kind, ErrEmpty)
	}
	if len(raw) > MaxIDLength {
		return fmt.Errorf("%s: %w", kind, ErrTooLong)
	}
	if strings.Contains(raw, "..") {
		return fmt.Errorf("%s: %w", kind, ErrInvalidChars)
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		extra := c == '_' || c == '-' || c == '.' || c == ':'
		if i == 0 && !alnum {
			return fmt.Errorf("%s: %w", kind, ErrInvalidChars)
		}
		if !alnum && !extra {
			return fmt.Errorf("%s: %w", kind, ErrInvalidChars)
		}
	}
	return nil
}

// ValidateSandboxID checks that id is safe for filesystem paths and URL segments.
func ValidateSandboxID(id SandboxID) error { return validateToken("sandboxId", string(id)) }

// ValidateNodeID checks that id is a valid node identifier.
func ValidateNodeID(id NodeID) error { return validateToken("nodeId", string(id)) }

// ValidateExternalID checks that id is a valid customer external device identifier.
func ValidateExternalID(id ExternalID) error { return validateToken("externalId", string(id)) }

// ValidateTenantID checks that id is a valid tenant identifier.
func ValidateTenantID(id TenantID) error { return validateToken("tenantId", string(id)) }

// ValidateUserID checks that id is a valid user identifier.
func ValidateUserID(id UserID) error { return validateToken("userId", string(id)) }

// ValidatePodName checks that name is a valid pod identifier.
func ValidatePodName(name PodName) error { return validateToken("podName", string(name)) }

// ValidateOwner checks both tenant and user IDs.
func ValidateOwner(o Owner) error {
	if err := ValidateTenantID(o.TenantID); err != nil {
		return err
	}
	return ValidateUserID(o.UserID)
}

// ValidateNodeKey checks owner and nodeId.
func ValidateNodeKey(k NodeKey) error {
	if err := ValidateOwner(k.Owner); err != nil {
		return err
	}
	return ValidateNodeID(k.NodeID)
}

// String formats Owner as "tenantId/userId".
func (o Owner) String() string {
	return string(o.TenantID) + "/" + string(o.UserID)
}

// String formats NodeKey as "tenantId/userId/nodeId".
func (k NodeKey) String() string {
	return string(k.Owner.TenantID) + "/" + string(k.Owner.UserID) + "/" + string(k.NodeID)
}

// ParseNodeKey parses "tenantId/userId/nodeId".
func ParseNodeKey(raw string) (NodeKey, error) {
	parts := strings.Split(raw, "/")
	if len(parts) != 3 {
		return NodeKey{}, fmt.Errorf("%w: %q", ErrInvalidNodeKey, raw)
	}
	k := NodeKey{
		Owner: Owner{
			TenantID: TenantID(parts[0]),
			UserID:   UserID(parts[1]),
		},
		NodeID: NodeID(parts[2]),
	}
	if err := ValidateNodeKey(k); err != nil {
		return NodeKey{}, fmt.Errorf("%w: %v", ErrInvalidNodeKey, err)
	}
	return k, nil
}
