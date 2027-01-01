package slot

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by the slot package and mapped to HTTP codes by api.
var (
	ErrNotFound          = errors.New("slot: sandbox not found")
	ErrNoCapacity        = errors.New("slot: no free slots available")
	ErrConflict          = errors.New("slot: sandbox state or generation conflict")
	ErrStaleEpoch        = errors.New("slot: lease epoch is stale")
	ErrModeRejected      = errors.New("slot: isolation level insufficient for requested mode")
	ErrInvalidMount      = errors.New("slot: invalid mount configuration")
	ErrInvalidProfile    = errors.New("slot: invalid or unknown runtime profile")
	ErrDraining          = errors.New("slot: supervisor is draining")
	ErrInvalidTransition = errors.New("slot: illegal state machine transition")
	ErrInvalidSandboxID  = errors.New("slot: invalid sandbox id")
	ErrNotReady          = errors.New("slot: sandbox is not ready")
)

// CanTransition reports whether from -> to is permitted by AllowedTransitions.
func CanTransition(from, to State) bool {
	allowed, ok := AllowedTransitions[from]
	if !ok {
		return false
	}
	for _, candidate := range allowed {
		if candidate == to {
			return true
		}
	}
	return false
}

// ValidateTransition returns nil if from -> to is allowed, or a wrapped ErrInvalidTransition.
func ValidateTransition(from, to State) error {
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return nil
}
