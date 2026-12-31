package lease

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// Compile-time interface assertions.
var (
	_ Store           = (*RedisManager)(nil)
	_ PreemptingStore = (*RedisManager)(nil)
	_ Locker          = (*RedisManager)(nil)
)

// RedisConfig configures the zero-dependency RESP2 Redis lease & presence manager.
type RedisConfig struct {
	// Addr is either "host:port" or a "redis://[user:pass@]host:port[/db]" URL.
	Addr        string
	Username    string
	Password    string
	DB          int
	KeyPrefix   string
	PoolSize    int
	DialTimeout time.Duration
	IOTimeout   time.Duration
	Clock       clock.Clock
}

// RedisError represents a RESP2 server error response ('-...').
type RedisError struct {
	Message string
}

func (e *RedisError) Error() string {
	return "lease/redis: " + e.Message
}

// ParseRedisAddress parses either a "redis://[user:pass@]host:port[/db]" URL
// or a plain "host:port" address into RedisConfig fields.
func ParseRedisAddress(raw string) (RedisConfig, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return RedisConfig{}, errors.New("lease/redis: address is empty")
	}
	if !strings.Contains(s, "://") {
		host, port, err := net.SplitHostPort(s)
		if err != nil || host == "" || port == "" {
			return RedisConfig{}, fmt.Errorf("lease/redis: invalid host:port %q", s)
		}
		return RedisConfig{Addr: net.JoinHostPort(host, port)}, nil
	}

	u, err := url.Parse(s)
	if err != nil {
		return RedisConfig{}, fmt.Errorf("lease/redis: parse url: %w", err)
	}
	if u.Scheme != "redis" {
		return RedisConfig{}, fmt.Errorf("lease/redis: unsupported scheme %q (only redis:// is supported)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return RedisConfig{}, errors.New("lease/redis: missing host in url")
	}
	port := u.Port()
	if port == "" {
		port = "6379"
	}
	cfg := RedisConfig{
		Addr: net.JoinHostPort(host, port),
	}
	if u.User != nil {
		cfg.Username = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			cfg.Password = pw
		}
	}
	if p := strings.TrimPrefix(u.Path, "/"); p != "" {
		db, err := strconv.Atoi(p)
		if err != nil || db < 0 {
			return RedisConfig{}, fmt.Errorf("lease/redis: invalid db index %q", p)
		}
		cfg.DB = db
	}
	return cfg, nil
}

// Lua scripts executed atomically on Redis via EVAL.
const (
	// KEYS[1] = lease key, KEYS[2] = epoch counter key
	// ARGV[1] = holder, ARGV[2] = ttlMs
	// Returns {1, epoch} on acquire/same-holder renew, {0, curEpoch} when held by another holder.
	luaAcquireLease = `
local cur = redis.call('GET', KEYS[1])
if cur then
  local sep = string.find(cur, ':', 1, true)
  if sep then
    local curEpoch = tonumber(string.sub(cur, 1, sep - 1))
    local curHolder = string.sub(cur, sep + 1)
    if curHolder == ARGV[1] then
      redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[2]))
      return {1, curEpoch}
    end
    return {0, curEpoch}
  end
end
local nextEpoch = redis.call('INCR', KEYS[2])
redis.call('SET', KEYS[1], tostring(nextEpoch) .. ':' .. ARGV[1], 'PX', tonumber(ARGV[2]))
return {1, nextEpoch}
`

	// KEYS[1] = lease key, KEYS[2] = epoch counter key
	// ARGV[1] = newHolder, ARGV[2] = ttlMs
	// Unconditionally bumps epoch and transfers ownership.
	luaPreemptLease = `
local nextEpoch = redis.call('INCR', KEYS[2])
redis.call('SET', KEYS[1], tostring(nextEpoch) .. ':' .. ARGV[1], 'PX', tonumber(ARGV[2]))
return nextEpoch
`

	// KEYS[1] = lease key, KEYS[2] = epoch counter key
	// ARGV[1] = holder, ARGV[2] = expectedEpoch, ARGV[3] = ttlMs
	// Returns 1 on success, -2 on stale epoch, -1 on not holder / expired.
	luaRenewLease = `
local last = tonumber(redis.call('GET', KEYS[2]) or '0')
local wantEpoch = tonumber(ARGV[2])
if wantEpoch < last then
  return -2
end
local cur = redis.call('GET', KEYS[1])
if not cur then
  return -1
end
local sep = string.find(cur, ':', 1, true)
if not sep then
  return -1
end
local curEpoch = tonumber(string.sub(cur, 1, sep - 1))
local curHolder = string.sub(cur, sep + 1)
if curEpoch ~= wantEpoch then
  return -2
end
if curHolder ~= ARGV[1] then
  return -1
end
redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[3]))
return 1
`

	// KEYS[1] = lease key, KEYS[2] = epoch counter key
	// ARGV[1] = holder, ARGV[2] = expectedEpoch
	// Returns 1 on release (or already absent), -2 on stale epoch, -1 on not holder.
	luaReleaseLease = `
local last = tonumber(redis.call('GET', KEYS[2]) or '0')
local wantEpoch = tonumber(ARGV[2])
if wantEpoch < last then
  return -2
end
local cur = redis.call('GET', KEYS[1])
if not cur then
  return 1
end
local sep = string.find(cur, ':', 1, true)
if not sep then
  return 1
end
local curEpoch = tonumber(string.sub(cur, 1, sep - 1))
local curHolder = string.sub(cur, sep + 1)
if curEpoch ~= wantEpoch then
  return -2
end
if curHolder ~= ARGV[1] then
  return -1
end
redis.call('DEL', KEYS[1])
return 1
`

	// KEYS[1] = lease key
	// Returns {value, pttlMs} or nil if absent/expired.
	luaGetLease = `
local cur = redis.call('GET', KEYS[1])
if not cur then
  return nil
end
local pttl = redis.call('PTTL', KEYS[1])
return {cur, pttl}
`

	// KEYS[1] = lock key, ARGV[1] = lock token
	luaUnlockCAS = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`

	// KEYS[1] = presence key, ARGV[1] = bootID, ARGV[2] = ttlMs
	// Preserves existing presence state if non-empty (defaults to "online"), updates bootID, refreshes TTL.
	luaTouchPresence = `
local cur = redis.call('GET', KEYS[1])
local state = 'online'
if cur then
  local sep = string.find(cur, '|', 1, true)
  if sep and sep > 1 then
    state = string.sub(cur, 1, sep - 1)
  end
end
redis.call('SET', KEYS[1], state .. '|' .. ARGV[1], 'PX', tonumber(ARGV[2]))
return 1
`

	// KEYS[1] = presence key, ARGV[1] = presence
	// Preserves existing bootID; keeps remaining PTTL when setting "online" if one exists,
	// and persists without short expiry for suspended/offline/waking states.
	luaSetPresence = `
local cur = redis.call('GET', KEYS[1])
local boot = ''
if cur then
  local sep = string.find(cur, '|', 1, true)
  if sep then
    boot = string.sub(cur, sep + 1)
  end
end
local pttl = redis.call('PTTL', KEYS[1])
if ARGV[1] == 'online' and pttl > 0 then
  redis.call('SET', KEYS[1], ARGV[1] .. '|' .. boot, 'PX', pttl)
else
  redis.call('SET', KEYS[1], ARGV[1] .. '|' .. boot)
end
return 1
`
)

// RedisManager implements Store, PreemptingStore, Locker, and distributed online
// presence table primitives over a pure-stdlib RESP2 Redis connection pool.
type RedisManager struct {
	client    *respClient
	keyPrefix string
	clk       clock.Clock
}

// NewRedisManager constructs a RedisManager from cfg.
func NewRedisManager(cfg RedisConfig) (*RedisManager, error) {
	parsed, err := ParseRedisAddress(cfg.Addr)
	if err != nil {
		return nil, err
	}
	if cfg.Username != "" {
		parsed.Username = cfg.Username
	}
	if cfg.Password != "" {
		parsed.Password = cfg.Password
	}
	if cfg.DB != 0 {
		parsed.DB = cfg.DB
	}
	if cfg.KeyPrefix != "" {
		parsed.KeyPrefix = strings.TrimRight(cfg.KeyPrefix, ":")
	} else {
		parsed.KeyPrefix = "harness"
	}
	if cfg.PoolSize > 0 {
		parsed.PoolSize = cfg.PoolSize
	} else {
		parsed.PoolSize = 8
	}
	if cfg.DialTimeout > 0 {
		parsed.DialTimeout = cfg.DialTimeout
	} else {
		parsed.DialTimeout = 3 * time.Second
	}
	if cfg.IOTimeout > 0 {
		parsed.IOTimeout = cfg.IOTimeout
	} else {
		parsed.IOTimeout = 3 * time.Second
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	return &RedisManager{
		client:    newRESPClient(parsed),
		keyPrefix: parsed.KeyPrefix,
		clk:       clk,
	}, nil
}

// Ping verifies connectivity, authentication, and DB selection against Redis.
func (m *RedisManager) Ping(ctx context.Context) error {
	val, err := m.client.do(ctx, "PING")
	if err != nil {
		return err
	}
	if !strings.EqualFold(val.str, "PONG") {
		return fmt.Errorf("lease/redis: unexpected PING reply %q", val.str)
	}
	return nil
}

// Close closes all idle pooled connections and prevents further commands.
func (m *RedisManager) Close() error {
	return m.client.close()
}

func (m *RedisManager) leaseKey(key string) string {
	return m.keyPrefix + ":lease:" + key
}

func (m *RedisManager) epochKey(key string) string {
	return m.keyPrefix + ":epoch:" + key
}

func (m *RedisManager) lockKey(name string) string {
	return m.keyPrefix + ":lock:" + name
}

func (m *RedisManager) presenceKey(key string) string {
	return m.keyPrefix + ":presence:" + key
}

// Acquire obtains or idempotently renews a single-writer distributed lease for key.
// When an expired or absent lease is acquired, Redis atomically INCRs the fencing epoch.
func (m *RedisManager) Acquire(ctx context.Context, key, holder string, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if key == "" || holder == "" {
		return Lease{}, errors.New("lease: key and holder are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	ttlMs := durationToPositiveMillis(ttl)

	now := m.clk.Now().UTC()
	val, err := m.client.do(
		ctx,
		"EVAL", luaAcquireLease, "2",
		m.leaseKey(key), m.epochKey(key),
		holder, strconv.FormatInt(ttlMs, 10),
	)
	if err != nil {
		return Lease{}, err
	}
	if val.kind != respArray || len(val.array) < 2 {
		return Lease{}, fmt.Errorf("lease/redis: unexpected acquire reply: %+v", val)
	}
	if val.array[0].integer == 0 {
		return Lease{}, ErrHeld
	}
	return Lease{
		Key:       key,
		Holder:    holder,
		Epoch:     Epoch(val.array[1].integer),
		ExpiresAt: now.Add(time.Duration(ttlMs) * time.Millisecond),
	}, nil
}

// Preempt forcibly transfers ownership of key to newHolder while strictly bumping Epoch.
func (m *RedisManager) Preempt(ctx context.Context, key, newHolder string, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if key == "" || newHolder == "" {
		return Lease{}, errors.New("lease: key and holder are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	ttlMs := durationToPositiveMillis(ttl)

	now := m.clk.Now().UTC()
	val, err := m.client.do(
		ctx,
		"EVAL", luaPreemptLease, "2",
		m.leaseKey(key), m.epochKey(key),
		newHolder, strconv.FormatInt(ttlMs, 10),
	)
	if err != nil {
		return Lease{}, err
	}
	if val.kind != respInteger {
		return Lease{}, fmt.Errorf("lease/redis: unexpected preempt reply: %+v", val)
	}
	return Lease{
		Key:       key,
		Holder:    newHolder,
		Epoch:     Epoch(val.integer),
		ExpiresAt: now.Add(time.Duration(ttlMs) * time.Millisecond),
	}, nil
}

// Renew performs an atomic Lua CAS renewal requiring matching holder and fencing epoch.
func (m *RedisManager) Renew(ctx context.Context, l Lease, ttl time.Duration) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, err
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	ttlMs := durationToPositiveMillis(ttl)

	now := m.clk.Now().UTC()
	val, err := m.client.do(
		ctx,
		"EVAL", luaRenewLease, "2",
		m.leaseKey(l.Key), m.epochKey(l.Key),
		l.Holder, strconv.FormatInt(int64(l.Epoch), 10), strconv.FormatInt(ttlMs, 10),
	)
	if err != nil {
		return Lease{}, err
	}
	switch val.integer {
	case 1:
		l.ExpiresAt = now.Add(time.Duration(ttlMs) * time.Millisecond)
		return l, nil
	case -2:
		return Lease{}, ErrStaleEpoch
	default:
		return Lease{}, ErrNotHolder
	}
}

// Release performs an atomic Lua CAS release verifying holder and fencing epoch,
// deleting only the active lease key while preserving the monotonic epoch counter.
func (m *RedisManager) Release(ctx context.Context, l Lease) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	val, err := m.client.do(
		ctx,
		"EVAL", luaReleaseLease, "2",
		m.leaseKey(l.Key), m.epochKey(l.Key),
		l.Holder, strconv.FormatInt(int64(l.Epoch), 10),
	)
	if err != nil {
		return err
	}
	switch val.integer {
	case 1:
		return nil
	case -2:
		return ErrStaleEpoch
	default:
		return ErrNotHolder
	}
}

// Get fetches the active lease for key atomically along with its remaining TTL.
func (m *RedisManager) Get(ctx context.Context, key string) (Lease, bool, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, false, err
	}
	now := m.clk.Now().UTC()
	val, err := m.client.do(ctx, "EVAL", luaGetLease, "1", m.leaseKey(key))
	if err != nil {
		return Lease{}, false, err
	}
	if val.isNil {
		return Lease{}, false, nil
	}
	if val.kind != respArray || len(val.array) < 2 {
		return Lease{}, false, fmt.Errorf("lease/redis: unexpected get reply: %+v", val)
	}
	raw := val.array[0].str
	pttlMs := val.array[1].integer
	if pttlMs == -2 {
		return Lease{}, false, nil
	}
	epochStr, holder, ok := strings.Cut(raw, ":")
	if !ok {
		return Lease{}, false, fmt.Errorf("lease/redis: malformed lease payload %q", raw)
	}
	ep, err := strconv.ParseInt(epochStr, 10, 64)
	if err != nil {
		return Lease{}, false, fmt.Errorf("lease/redis: invalid epoch in %q: %w", raw, err)
	}
	var expiresAt time.Time
	if pttlMs > 0 {
		expiresAt = now.Add(time.Duration(pttlMs) * time.Millisecond)
	}
	return Lease{
		Key:       key,
		Holder:    holder,
		Epoch:     Epoch(ep),
		ExpiresAt: expiresAt,
	}, true, nil
}

// Lock acquires a short-lived distributed named mutex using SET NX PX and returns
// an atomic Lua CAS Unlock function.
func (m *RedisManager) Lock(ctx context.Context, name string, ttl time.Duration) (Unlock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New("lease: lock name is required")
	}
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	ttlMs := durationToPositiveMillis(ttl)
	token, err := randomTokenHex(16)
	if err != nil {
		return nil, err
	}

	k := m.lockKey(name)
	val, err := m.client.do(ctx, "SET", k, token, "NX", "PX", strconv.FormatInt(ttlMs, 10))
	if err != nil {
		return nil, err
	}
	if val.isNil || !strings.EqualFold(val.str, "OK") {
		return nil, ErrLockHeld
	}

	var once sync.Once
	return func(uctx context.Context) error {
		var uerr error
		once.Do(func() {
			if uctx == nil {
				uctx = context.Background()
			}
			_, uerr = m.client.do(uctx, "EVAL", luaUnlockCAS, "1", k, token)
		})
		return uerr
	}, nil
}

// TouchPresence refreshes a node's online presence TTL and bootID in Redis.
func (m *RedisManager) TouchPresence(ctx context.Context, key, bootID string, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	ttlMs := durationToPositiveMillis(ttl)
	_, err := m.client.do(
		ctx,
		"EVAL", luaTouchPresence, "1",
		m.presenceKey(key),
		bootID, strconv.FormatInt(ttlMs, 10),
	)
	return err
}

// SetPresence updates a node's presence state while preserving its bootID.
func (m *RedisManager) SetPresence(ctx context.Context, key, presence string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := m.client.do(
		ctx,
		"EVAL", luaSetPresence, "1",
		m.presenceKey(key),
		presence,
	)
	return err
}

// GetPresence retrieves a node's distributed presence state and bootID.
// Returns ("offline", "", nil) when missing or expired.
func (m *RedisManager) GetPresence(ctx context.Context, key string) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	val, err := m.client.do(ctx, "GET", m.presenceKey(key))
	if err != nil {
		return "", "", err
	}
	if val.isNil {
		return "offline", "", nil
	}
	presence, bootID, ok := strings.Cut(val.str, "|")
	if !ok {
		return val.str, "", nil
	}
	if presence == "" {
		presence = "offline"
	}
	return presence, bootID, nil
}

func durationToPositiveMillis(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms <= 0 {
		return 1
	}
	return ms
}

func randomTokenHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// -----------------------------------------------------------------------------
// Minimal, strict RESP2 client with connection pool, AUTH, SELECT, and timeouts
// -----------------------------------------------------------------------------

type respKind int

const (
	respSimpleString respKind = iota + 1
	respError
	respInteger
	respBulkString
	respArray
)

type respValue struct {
	kind    respKind
	str     string
	integer int64
	array   []respValue
	isNil   bool
}

type respConn struct {
	netConn net.Conn
	br      *bufio.Reader
	bw      *bufio.Writer
}

func (c *respConn) close() {
	if c.netConn != nil {
		_ = c.netConn.Close()
	}
}

type respClient struct {
	cfg    RedisConfig
	dialer net.Dialer

	mu     sync.Mutex
	idle   []*respConn
	closed bool
}

func newRESPClient(cfg RedisConfig) *respClient {
	return &respClient{
		cfg:    cfg,
		dialer: net.Dialer{Timeout: cfg.DialTimeout},
		idle:   make([]*respConn, 0, cfg.PoolSize),
	}
}

func (c *respClient) close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	conns := c.idle
	c.idle = nil
	c.mu.Unlock()

	for _, rc := range conns {
		rc.close()
	}
	return nil
}

func (c *respClient) popIdle() (*respConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("lease/redis: client closed")
	}
	n := len(c.idle)
	if n == 0 {
		return nil, nil
	}
	rc := c.idle[n-1]
	c.idle = c.idle[:n-1]
	return rc, nil
}

func (c *respClient) putIdle(rc *respConn) {
	if rc == nil {
		return
	}
	c.mu.Lock()
	if c.closed || len(c.idle) >= c.cfg.PoolSize {
		c.mu.Unlock()
		rc.close()
		return
	}
	c.idle = append(c.idle, rc)
	c.mu.Unlock()
}

func (c *respClient) dialAndInit(ctx context.Context) (*respConn, error) {
	dctx, cancel := c.withDeadline(ctx, c.cfg.DialTimeout)
	defer cancel()

	nc, err := c.dialer.DialContext(dctx, "tcp", c.cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("lease/redis: dial %s: %w", c.cfg.Addr, err)
	}
	rc := &respConn{
		netConn: nc,
		br:      bufio.NewReaderSize(nc, 16*1024),
		bw:      bufio.NewWriterSize(nc, 16*1024),
	}

	if c.cfg.Password != "" || c.cfg.Username != "" {
		var authArgs []string
		if c.cfg.Username != "" {
			authArgs = []string{"AUTH", c.cfg.Username, c.cfg.Password}
		} else {
			authArgs = []string{"AUTH", c.cfg.Password}
		}
		if _, err := c.roundTrip(ctx, rc, authArgs); err != nil {
			rc.close()
			return nil, fmt.Errorf("lease/redis: auth failed: %w", err)
		}
	}

	if c.cfg.DB > 0 {
		if _, err := c.roundTrip(ctx, rc, []string{"SELECT", strconv.Itoa(c.cfg.DB)}); err != nil {
			rc.close()
			return nil, fmt.Errorf("lease/redis: select db %d failed: %w", c.cfg.DB, err)
		}
	}
	return rc, nil
}

func (c *respClient) do(ctx context.Context, args ...string) (respValue, error) {
	if err := ctx.Err(); err != nil {
		return respValue{}, err
	}

	rc, err := c.popIdle()
	if err != nil {
		return respValue{}, err
	}
	reused := rc != nil
	if rc == nil {
		rc, err = c.dialAndInit(ctx)
		if err != nil {
			return respValue{}, err
		}
	}

	val, err := c.roundTrip(ctx, rc, args)
	if err != nil {
		var redisErr *RedisError
		if errors.As(err, &redisErr) {
			// Protocol-level error leaves the TCP stream clean; connection can be reused.
			c.putIdle(rc)
			return respValue{}, err
		}
		rc.close()
		if reused && ctx.Err() == nil {
			// Stale pooled connection closed by server; dial a fresh connection once.
			rc2, derr := c.dialAndInit(ctx)
			if derr != nil {
				return respValue{}, derr
			}
			val2, err2 := c.roundTrip(ctx, rc2, args)
			if err2 != nil {
				if errors.As(err2, &redisErr) {
					c.putIdle(rc2)
				} else {
					rc2.close()
				}
				return respValue{}, err2
			}
			c.putIdle(rc2)
			return val2, nil
		}
		return respValue{}, err
	}

	c.putIdle(rc)
	return val, nil
}

func (c *respClient) roundTrip(ctx context.Context, rc *respConn, args []string) (respValue, error) {
	deadline := time.Now().Add(c.cfg.IOTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := rc.netConn.SetDeadline(deadline); err != nil {
		return respValue{}, err
	}
	defer func() {
		_ = rc.netConn.SetDeadline(time.Time{})
	}()

	if err := writeRESPCommand(rc.bw, args); err != nil {
		return respValue{}, err
	}
	if err := rc.bw.Flush(); err != nil {
		return respValue{}, err
	}
	val, err := readRESPValue(rc.br)
	if err != nil {
		return respValue{}, err
	}
	if val.kind == respError {
		return respValue{}, &RedisError{Message: val.str}
	}
	return val, nil
}

func (c *respClient) withDeadline(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func writeRESPCommand(bw *bufio.Writer, args []string) error {
	if _, err := bw.WriteString("*" + strconv.Itoa(len(args)) + "\r\n"); err != nil {
		return err
	}
	for _, arg := range args {
		if _, err := bw.WriteString("$" + strconv.Itoa(len(arg)) + "\r\n"); err != nil {
			return err
		}
		if _, err := bw.WriteString(arg); err != nil {
			return err
		}
		if _, err := bw.WriteString("\r\n"); err != nil {
			return err
		}
	}
	return nil
}

func readRESPValue(br *bufio.Reader) (respValue, error) {
	prefix, err := br.ReadByte()
	if err != nil {
		return respValue{}, err
	}
	line, err := readRESPLine(br)
	if err != nil {
		return respValue{}, err
	}

	switch prefix {
	case '+':
		return respValue{kind: respSimpleString, str: line}, nil
	case '-':
		return respValue{kind: respError, str: line}, nil
	case ':':
		n, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return respValue{}, fmt.Errorf("lease/redis: invalid integer %q: %w", line, err)
		}
		return respValue{kind: respInteger, integer: n}, nil
	case '$':
		n, err := strconv.Atoi(line)
		if err != nil {
			return respValue{}, fmt.Errorf("lease/redis: invalid bulk length %q: %w", line, err)
		}
		if n < 0 {
			return respValue{kind: respBulkString, isNil: true}, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(br, buf); err != nil {
			return respValue{}, err
		}
		if buf[n] != '\r' || buf[n+1] != '\n' {
			return respValue{}, errors.New("lease/redis: malformed bulk string terminator")
		}
		return respValue{kind: respBulkString, str: string(buf[:n])}, nil
	case '*':
		n, err := strconv.Atoi(line)
		if err != nil {
			return respValue{}, fmt.Errorf("lease/redis: invalid array length %q: %w", line, err)
		}
		if n < 0 {
			return respValue{kind: respArray, isNil: true}, nil
		}
		items := make([]respValue, n)
		for i := 0; i < n; i++ {
			item, err := readRESPValue(br)
			if err != nil {
				return respValue{}, err
			}
			items[i] = item
		}
		return respValue{kind: respArray, array: items}, nil
	default:
		return respValue{}, fmt.Errorf("lease/redis: unexpected RESP2 prefix %q", prefix)
	}
}

func readRESPLine(br *bufio.Reader) (string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return "", fmt.Errorf("lease/redis: malformed RESP2 line terminator %q", line)
	}
	return line[:len(line)-2], nil
}
