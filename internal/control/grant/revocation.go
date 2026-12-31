package grant

import (
	"fmt"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

// RevocationStore implements the sub-2s Kill Switch backing L2 revocation:
//   - Monotonic `revoked_before[tenant:user]` timestamps that override unexpired JWTs
//     whose `iat <= revoked_before` (or tokens lacking `iat`).
//   - Short-TTL `jti` denylist for immediate per-token revocation.
type RevocationStore struct {
	mu            sync.RWMutex
	revokedBefore map[ids.Owner]time.Time
	revokedJTIs   map[string]time.Time
}

// NewRevocationStore constructs an empty in-memory RevocationStore.
func NewRevocationStore() *RevocationStore {
	return &RevocationStore{
		revokedBefore: make(map[ids.Owner]time.Time),
		revokedJTIs:   make(map[string]time.Time),
	}
}

// RevokePrincipal monotonically advances revoked_before[owner] to at.
func (s *RevocationStore) RevokePrincipal(owner ids.Owner, at time.Time) time.Time {
	at = at.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.revokedBefore[owner]; ok && cur.After(at) {
		return cur
	}
	s.revokedBefore[owner] = at
	return at
}

// RevokeJTI adds a JWT ID to the denylist until expiresAt.
func (s *RevocationStore) RevokeJTI(jti string, expiresAt time.Time) {
	if jti == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokedJTIs[jti] = expiresAt.UTC()
}

// RevokedBefore returns the monotonic revocation cutoff for owner, if any.
func (s *RevocationStore) RevokedBefore(owner ids.Owner) (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ts, ok := s.revokedBefore[owner]
	return ts, ok
}

// IsRevoked reports whether principal p has been revoked as of now.
func (s *RevocationStore) IsRevoked(p auth.Principal, now time.Time) (bool, string) {
	if s == nil {
		return false, ""
	}
	now = now.UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()

	if p.TokenID != "" {
		if exp, ok := s.revokedJTIs[p.TokenID]; ok {
			if exp.IsZero() || now.Before(exp) {
				return true, fmt.Sprintf("token jti %s revoked", p.TokenID)
			}
		}
	}

	if cutoff, ok := s.revokedBefore[p.Owner()]; ok {
		// Tokens issued strictly after the revocation cutoff are valid; older or undated
		// credentials (including unexpired JWTs issued before revocation) are immediately denied.
		if p.IssuedAt.IsZero() || !p.IssuedAt.After(cutoff) {
			return true, fmt.Sprintf("principal %s revoked at %s", p.Owner().String(), cutoff.Format(time.RFC3339))
		}
	}
	return false, ""
}

// PruneExpiredJTIs removes expired JTI denylist entries.
func (s *RevocationStore) PruneExpiredJTIs(now time.Time) int {
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for jti, exp := range s.revokedJTIs {
		if !exp.IsZero() && !now.Before(exp) {
			delete(s.revokedJTIs, jti)
			removed++
		}
	}
	return removed
}
