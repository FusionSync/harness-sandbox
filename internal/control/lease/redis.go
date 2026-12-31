package lease

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// PresenceState holds live runtime presence metadata cached in Redis or memory.
type PresenceState struct {
	Presence   string    `json:"presence"` // online | offline | suspended | waking
	BootID     string    `json:"bootId,omitempty"`
	Endpoints  []string  `json:"endpoints,omitempty"`
	LastSeenAt time.Time `json:"lastSeenAt"`
}

// RedisConfig configures the go-redis/v9 distributed lease, lock & presence driver.
type RedisConfig struct {
	URL       string // redis://... or host:port
	Password  string
	DB        int
	KeyPrefix string
	Clock     clock.Clock
}

// RedisManager implements Store, Locker, and live node presence using github.com/redis/go-redis/v9.
type RedisManager struct {
	client *redis.Client
	prefix string
	clk    clock.Clock
}

var (
	// Atomically acquires a single-writer lease and bumps monotonic fencing epoch on new holder.
	// KEYS[1] = lease key, KEYS[2] = epoch counter key
	// ARGV[1] = holder, ARGV[2] = ttlMs
	luaAcquireLease = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if cur then
  local sep = string.find(cur, "|", 1, true)
  local curHolder = cur
  local curEpoch = "0"
  if sep then
    curEpoch = string.sub(cur, 1, sep - 1)
    curHolder = string.sub(cur, sep + 1)
  end
  if curHolder ~= ARGV[1] then
    return {"ERR_HELD", curEpoch, curHolder}
  end
  redis.call("PEXPIRE", KEYS[1], tonumber(ARGV[2]))
  return {"OK", curEpoch, curHolder}
end
local nextEpoch = tostring(redis.call("INCR", KEYS[2]))
redis.call("SET", KEYS[1], nextEpoch .. "|" .. ARGV[1], "PX", tonumber(ARGV[2]))
return {"OK", nextEpoch, ARGV[1]}
`)

	// Atomically renews a lease only if epoch and holder match.
	luaRenewLease = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if not cur then
  return "ERR_NOT_HOLDER"
end
local expected = ARGV[1] .. "|" .. ARGV[2]
if cur ~= expected then
  local sep = string.find(cur, "|", 1, true)
  if sep then
    local curHolder = string.sub(cur, sep + 1)
    if curHolder == ARGV[2] then
      return "ERR_STALE_EPOCH"
    end
  end
  return "ERR_NOT_HOLDER"
end
redis.call("PEXPIRE", KEYS[1], tonumber(ARGV[3]))
return "OK"
`)

	// Atomically releases a lease only if epoch and holder match.
	luaReleaseLease = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if not cur then
  return "OK"
end
local expected = ARGV[1] .. "|" .. ARGV[2]
if cur ~= expected then
  return "ERR_NOT_HOLDER"
end
redis.call("DEL", KEYS[1])
return "OK"
`)

	// Atomically releases a distributed mutex only if token matches.
	luaUnlock = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)
)

// NewRedisManager creates a go-redis/v9 backed RedisManager.
func NewRedisManager(cfg RedisConfig) (*RedisManager, error) {
	raw := strings.TrimSpace(cfg.URL)
	if raw == "" {
		return nil, errors.New("lease: redis URL or address is required")
	}
	var opts *redis.Options
	if strings.HasPrefix(raw, "redis://") || strings.HasPrefix(raw, "rediss://") {
		parsed, err := redis.ParseURL(raw)
		if err != nil {
			return nil, fmt.Errorf("lease: parse redis url: %w", err)
		}
		opts = parsed
	} else {
		opts = &redis.Options{Addr: raw}
	}
	if cfg.Password != "" && opts.Password == "" {
		opts.Password = cfg.Password
	}
	if cfg.DB > 0 && opts.DB == 0 {
		opts.DB = cfg.DB
	}

	prefix := strings.TrimRight(strings.TrimSpace(cfg.KeyPrefix), ":")
	if prefix == "" {
		prefix = "harness"
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &RedisManager{
		client: redis.NewClient(opts),
		prefix: prefix,
		clk:    clk,
	}, nil
}

// Client returns the underlying go-redis/v9 client.
func (m *RedisManager) Client() *redis.Client {
	return m.client
}

// Ping checks Redis connectivity.
func (m *RedisManager) Ping(ctx context.Context) error {
	return m.client.Ping(ctx).Err()
}

// Close closes the underlying go-redis/v9 connection pool.
func (m *RedisManager) Close() error {
	if m == nil || m.client == nil {
		return nil
	}
	return m.client.Close()
}

func (m *RedisManager) leaseKey(key string) string     { return m.prefix + ":lease:" + key }
func (m *RedisManager) epochKey(key string) string     { return m.prefix + ":epoch:" + key }
func (m *RedisManager) lockKey(name string) string     { return m.prefix + ":lock:" + name }
func (m *RedisManager) presenceKey(id string) string   { return m.prefix + ":presence:" + id }
func (m *RedisManager) pairCodeKey(code string) string { return m.prefix + ":pair:" + code }

// Acquire acquires a single-writer lease or renews it if already held by holder.
func (m *RedisManager) Acquire(ctx context.Context, key, holder string, ttl time.Duration) (Lease, error) {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 1
	}
	res, err := luaAcquireLease.Run(ctx, m.client, []string{m.leaseKey(key), m.epochKey(key)}, holder, ttlMs).StringSlice()
	if err != nil {
		return Lease{}, fmt.Errorf("lease: redis acquire: %w", err)
	}
	if len(res) < 3 {
		return Lease{}, fmt.Errorf("lease: unexpected redis acquire response: %v", res)
	}
	if res[0] == "ERR_HELD" {
		return Lease{}, ErrHeld
	}
	ep, err := strconv.ParseInt(res[1], 10, 64)
	if err != nil {
		return Lease{}, fmt.Errorf("lease: invalid epoch %q: %w", res[1], err)
	}
	return Lease{
		Key:       key,
		Holder:    holder,
		Epoch:     Epoch(ep),
		ExpiresAt: m.clk.Now().UTC().Add(ttl),
	}, nil
}

// Renew extends an active lease if holder and epoch still match.
func (m *RedisManager) Renew(ctx context.Context, l Lease, ttl time.Duration) (Lease, error) {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 1
	}
	res, err := luaRenewLease.Run(ctx, m.client, []string{m.leaseKey(l.Key)}, strconv.FormatInt(int64(l.Epoch), 10), l.Holder, ttlMs).Text()
	if err != nil {
		return Lease{}, fmt.Errorf("lease: redis renew: %w", err)
	}
	switch res {
	case "OK":
		l.ExpiresAt = m.clk.Now().UTC().Add(ttl)
		return l, nil
	case "ERR_STALE_EPOCH":
		return Lease{}, ErrStaleEpoch
	default:
		return Lease{}, ErrNotHolder
	}
}

// Release releases a lease if holder and epoch still match.
func (m *RedisManager) Release(ctx context.Context, l Lease) error {
	res, err := luaReleaseLease.Run(ctx, m.client, []string{m.leaseKey(l.Key)}, strconv.FormatInt(int64(l.Epoch), 10), l.Holder).Text()
	if err != nil {
		return fmt.Errorf("lease: redis release: %w", err)
	}
	if res == "ERR_NOT_HOLDER" {
		return ErrNotHolder
	}
	return nil
}

// Get inspects the current lease state.
func (m *RedisManager) Get(ctx context.Context, key string) (Lease, bool, error) {
	pipe := m.client.Pipeline()
	valCmd := pipe.Get(ctx, m.leaseKey(key))
	ttlCmd := pipe.PTTL(ctx, m.leaseKey(key))
	_, err := pipe.Exec(ctx)
	if errors.Is(err, redis.Nil) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, fmt.Errorf("lease: redis get: %w", err)
	}
	val, err := valCmd.Result()
	if errors.Is(err, redis.Nil) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	parts := strings.SplitN(val, "|", 2)
	if len(parts) != 2 {
		return Lease{}, false, fmt.Errorf("lease: corrupt value %q", val)
	}
	ep, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return Lease{}, false, err
	}
	pttl := ttlCmd.Val()
	if pttl < 0 {
		pttl = 0
	}
	return Lease{
		Key:       key,
		Holder:    parts[1],
		Epoch:     Epoch(ep),
		ExpiresAt: m.clk.Now().UTC().Add(pttl),
	}, true, nil
}

// Lock acquires a short-lived distributed mutex with a random ownership token.
func (m *RedisManager) Lock(ctx context.Context, name string, ttl time.Duration) (Unlock, error) {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	var tokBytes [16]byte
	if _, err := rand.Read(tokBytes[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(tokBytes[:])
	ok, err := m.client.SetNX(ctx, m.lockKey(name), token, ttl).Result()
	if err != nil {
		return nil, fmt.Errorf("lease: redis lock: %w", err)
	}
	if !ok {
		return nil, ErrHeld
	}
	return func(uCtx context.Context) error {
		return luaUnlock.Run(uCtx, m.client, []string{m.lockKey(name)}, token).Err()
	}, nil
}

// SetPresence stores live node presence in Redis with optional TTL (0 = 24h for suspended/offline).
func (m *RedisManager) SetPresence(ctx context.Context, nodeID string, st PresenceState, ttl time.Duration) error {
	if st.LastSeenAt.IsZero() {
		st.LastSeenAt = m.clk.Now().UTC()
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.client.Set(ctx, m.presenceKey(nodeID), raw, ttl).Err()
}

// GetPresence retrieves live node presence from Redis.
func (m *RedisManager) GetPresence(ctx context.Context, nodeID string) (PresenceState, bool, error) {
	raw, err := m.client.Get(ctx, m.presenceKey(nodeID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return PresenceState{Presence: "offline"}, false, nil
	}
	if err != nil {
		return PresenceState{}, false, err
	}
	var st PresenceState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PresenceState{}, false, err
	}
	return st, true, nil
}

// SetPairingCode stores a one-time pairing payload with TTL.
func (m *RedisManager) SetPairingCode(ctx context.Context, code string, value []byte, ttl time.Duration) error {
	return m.client.Set(ctx, m.pairCodeKey(code), value, ttl).Err()
}

// TakePairingCode atomically reads and deletes a one-time pairing payload.
func (m *RedisManager) TakePairingCode(ctx context.Context, code string) ([]byte, bool, error) {
	raw, err := m.client.GetDel(ctx, m.pairCodeKey(code)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return raw, true, nil
}
