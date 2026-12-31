package lease

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// -----------------------------------------------------------------------------
// In-process Mock RESP2 TCP Server (pure Go stdlib, zero external dependencies)
// -----------------------------------------------------------------------------

type mockEntry struct {
	val       string
	hasExpiry bool
	expiresAt time.Time
}

type mockRESPServer struct {
	ln       net.Listener
	clk      clock.Clock
	password string
	username string

	mu    sync.Mutex
	dbs   map[int]map[string]mockEntry
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

func startMockRESPServer(t *testing.T, clk clock.Clock, username, password string) *mockRESPServer {
	t.Helper()
	if clk == nil {
		clk = clock.Real()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock RESP2 server: %v", err)
	}
	s := &mockRESPServer{
		ln:       ln,
		clk:      clk,
		username: username,
		password: password,
		dbs:      make(map[int]map[string]mockEntry),
		conns:    make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	t.Cleanup(s.Close)
	return s
}

func (s *mockRESPServer) Addr() string {
	return s.ln.Addr().String()
}

func (s *mockRESPServer) Close() {
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *mockRESPServer) ForceDisconnectAll() {
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
}

func (s *mockRESPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *mockRESPServer) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	br := bufio.NewReader(conn)
	bw := bufio.NewWriter(conn)
	authed := (s.password == "" && s.username == "")
	curDB := 0

	for {
		cmd, err := readRESPCommand(br)
		if err != nil {
			return
		}
		if len(cmd) == 0 {
			continue
		}
		op := strings.ToUpper(cmd[0])

		if op == "AUTH" {
			ok := false
			if len(cmd) == 2 && s.username == "" && cmd[1] == s.password {
				ok = true
			} else if len(cmd) == 3 && cmd[1] == s.username && cmd[2] == s.password {
				ok = true
			}
			if ok {
				authed = true
				_, _ = bw.WriteString("+OK\r\n")
			} else {
				_, _ = bw.WriteString("-WRONGPASS invalid username-password pair\r\n")
			}
			_ = bw.Flush()
			continue
		}

		if !authed {
			_, _ = bw.WriteString("-NOAUTH Authentication required.\r\n")
			_ = bw.Flush()
			continue
		}

		switch op {
		case "PING":
			_, _ = bw.WriteString("+PONG\r\n")
		case "SELECT":
			if len(cmd) != 2 {
				_, _ = bw.WriteString("-ERR wrong number of arguments for 'select'\r\n")
			} else if db, err := strconv.Atoi(cmd[1]); err != nil || db < 0 {
				_, _ = bw.WriteString("-ERR invalid DB index\r\n")
			} else {
				curDB = db
				_, _ = bw.WriteString("+OK\r\n")
			}
		case "GET":
			s.mu.Lock()
			v, ok := s.getLocked(curDB, cmd[1])
			s.mu.Unlock()
			if !ok {
				_, _ = bw.WriteString("$-1\r\n")
			} else {
				writeBulk(bw, v)
			}
		case "SET":
			s.mu.Lock()
			ok := s.handleSetLocked(curDB, cmd[1:])
			s.mu.Unlock()
			if ok {
				_, _ = bw.WriteString("+OK\r\n")
			} else {
				_, _ = bw.WriteString("$-1\r\n")
			}
		case "DEL":
			s.mu.Lock()
			n := s.delLocked(curDB, cmd[1:])
			s.mu.Unlock()
			_, _ = bw.WriteString(fmt.Sprintf(":%d\r\n", n))
		case "INCR":
			s.mu.Lock()
			n := s.incrLocked(curDB, cmd[1])
			s.mu.Unlock()
			_, _ = bw.WriteString(fmt.Sprintf(":%d\r\n", n))
		case "EVAL":
			s.handleEval(bw, curDB, cmd[1:])
		default:
			_, _ = bw.WriteString("-ERR unknown command '" + op + "'\r\n")
		}
		if err := bw.Flush(); err != nil {
			return
		}
	}
}

func (s *mockRESPServer) dbLocked(db int) map[string]mockEntry {
	m := s.dbs[db]
	if m == nil {
		m = make(map[string]mockEntry)
		s.dbs[db] = m
	}
	return m
}

func (s *mockRESPServer) getEntryLocked(db int, key string) (mockEntry, bool) {
	m := s.dbLocked(db)
	e, ok := m[key]
	if !ok {
		return mockEntry{}, false
	}
	if e.hasExpiry && !s.clk.Now().UTC().Before(e.expiresAt) {
		delete(m, key)
		return mockEntry{}, false
	}
	return e, true
}

func (s *mockRESPServer) getLocked(db int, key string) (string, bool) {
	e, ok := s.getEntryLocked(db, key)
	return e.val, ok
}

func (s *mockRESPServer) pttlLocked(db int, key string) int64 {
	e, ok := s.getEntryLocked(db, key)
	if !ok {
		return -2
	}
	if !e.hasExpiry {
		return -1
	}
	rem := e.expiresAt.Sub(s.clk.Now().UTC()).Milliseconds()
	if rem < 0 {
		rem = 0
	}
	return rem
}

func (s *mockRESPServer) setLocked(db int, key, val string, ttlMs int64) {
	m := s.dbLocked(db)
	e := mockEntry{val: val}
	if ttlMs > 0 {
		e.hasExpiry = true
		e.expiresAt = s.clk.Now().UTC().Add(time.Duration(ttlMs) * time.Millisecond)
	}
	m[key] = e
}

func (s *mockRESPServer) handleSetLocked(db int, args []string) bool {
	if len(args) < 2 {
		return false
	}
	key, val := args[0], args[1]
	nx := false
	var ttlMs int64
	for i := 2; i < len(args); i++ {
		switch strings.ToUpper(args[i]) {
		case "NX":
			nx = true
		case "PX":
			if i+1 < len(args) {
				ttlMs, _ = strconv.ParseInt(args[i+1], 10, 64)
				i++
			}
		}
	}
	if nx {
		if _, exists := s.getEntryLocked(db, key); exists {
			return false
		}
	}
	s.setLocked(db, key, val, ttlMs)
	return true
}

func (s *mockRESPServer) delLocked(db int, keys []string) int64 {
	m := s.dbLocked(db)
	var removed int64
	for _, k := range keys {
		if _, ok := s.getEntryLocked(db, k); ok {
			delete(m, k)
			removed++
		}
	}
	return removed
}

func (s *mockRESPServer) incrLocked(db int, key string) int64 {
	cur, ok := s.getLocked(db, key)
	var n int64
	if ok {
		n, _ = strconv.ParseInt(cur, 10, 64)
	}
	n++
	s.setLocked(db, key, strconv.FormatInt(n, 10), 0)
	return n
}

func (s *mockRESPServer) pexpireLocked(db int, key string, ttlMs int64) bool {
	e, ok := s.getEntryLocked(db, key)
	if !ok {
		return false
	}
	e.hasExpiry = true
	e.expiresAt = s.clk.Now().UTC().Add(time.Duration(ttlMs) * time.Millisecond)
	s.dbLocked(db)[key] = e
	return true
}

func (s *mockRESPServer) handleEval(bw *bufio.Writer, db int, args []string) {
	if len(args) < 2 {
		_, _ = bw.WriteString("-ERR wrong number of arguments for 'eval'\r\n")
		return
	}
	script := args[0]
	numKeys, err := strconv.Atoi(args[1])
	if err != nil || len(args) < 2+numKeys {
		_, _ = bw.WriteString("-ERR invalid numkeys\r\n")
		return
	}
	keys := args[2 : 2+numKeys]
	argv := args[2+numKeys:]

	s.mu.Lock()
	defer s.mu.Unlock()

	switch script {
	case luaAcquireLease:
		holder := argv[0]
		ttlMs, _ := strconv.ParseInt(argv[1], 10, 64)
		if cur, ok := s.getLocked(db, keys[0]); ok {
			epStr, curHolder, hasSep := strings.Cut(cur, ":")
			if hasSep {
				curEpoch, _ := strconv.ParseInt(epStr, 10, 64)
				if curHolder == holder {
					s.pexpireLocked(db, keys[0], ttlMs)
					_, _ = bw.WriteString(fmt.Sprintf("*2\r\n:1\r\n:%d\r\n", curEpoch))
					return
				}
				_, _ = bw.WriteString(fmt.Sprintf("*2\r\n:0\r\n:%d\r\n", curEpoch))
				return
			}
		}
		nextEpoch := s.incrLocked(db, keys[1])
		s.setLocked(db, keys[0], fmt.Sprintf("%d:%s", nextEpoch, holder), ttlMs)
		_, _ = bw.WriteString(fmt.Sprintf("*2\r\n:1\r\n:%d\r\n", nextEpoch))

	case luaPreemptLease:
		holder := argv[0]
		ttlMs, _ := strconv.ParseInt(argv[1], 10, 64)
		nextEpoch := s.incrLocked(db, keys[1])
		s.setLocked(db, keys[0], fmt.Sprintf("%d:%s", nextEpoch, holder), ttlMs)
		_, _ = bw.WriteString(fmt.Sprintf(":%d\r\n", nextEpoch))

	case luaRenewLease:
		holder := argv[0]
		wantEpoch, _ := strconv.ParseInt(argv[1], 10, 64)
		ttlMs, _ := strconv.ParseInt(argv[2], 10, 64)
		var last int64
		if lStr, ok := s.getLocked(db, keys[1]); ok {
			last, _ = strconv.ParseInt(lStr, 10, 64)
		}
		if wantEpoch < last {
			_, _ = bw.WriteString(":-2\r\n")
			return
		}
		cur, ok := s.getLocked(db, keys[0])
		if !ok {
			_, _ = bw.WriteString(":-1\r\n")
			return
		}
		epStr, curHolder, hasSep := strings.Cut(cur, ":")
		if !hasSep {
			_, _ = bw.WriteString(":-1\r\n")
			return
		}
		curEpoch, _ := strconv.ParseInt(epStr, 10, 64)
		if curEpoch != wantEpoch {
			_, _ = bw.WriteString(":-2\r\n")
			return
		}
		if curHolder != holder {
			_, _ = bw.WriteString(":-1\r\n")
			return
		}
		s.pexpireLocked(db, keys[0], ttlMs)
		_, _ = bw.WriteString(":1\r\n")

	case luaReleaseLease:
		holder := argv[0]
		wantEpoch, _ := strconv.ParseInt(argv[1], 10, 64)
		var last int64
		if lStr, ok := s.getLocked(db, keys[1]); ok {
			last, _ = strconv.ParseInt(lStr, 10, 64)
		}
		if wantEpoch < last {
			_, _ = bw.WriteString(":-2\r\n")
			return
		}
		cur, ok := s.getLocked(db, keys[0])
		if !ok {
			_, _ = bw.WriteString(":1\r\n")
			return
		}
		epStr, curHolder, hasSep := strings.Cut(cur, ":")
		if !hasSep {
			_, _ = bw.WriteString(":1\r\n")
			return
		}
		curEpoch, _ := strconv.ParseInt(epStr, 10, 64)
		if curEpoch != wantEpoch {
			_, _ = bw.WriteString(":-2\r\n")
			return
		}
		if curHolder != holder {
			_, _ = bw.WriteString(":-1\r\n")
			return
		}
		s.delLocked(db, []string{keys[0]})
		_, _ = bw.WriteString(":1\r\n")

	case luaGetLease:
		cur, ok := s.getLocked(db, keys[0])
		if !ok {
			_, _ = bw.WriteString("$-1\r\n")
			return
		}
		pttl := s.pttlLocked(db, keys[0])
		_, _ = bw.WriteString("*2\r\n")
		writeBulk(bw, cur)
		_, _ = bw.WriteString(fmt.Sprintf(":%d\r\n", pttl))

	case luaUnlockCAS:
		cur, ok := s.getLocked(db, keys[0])
		if ok && cur == argv[0] {
			n := s.delLocked(db, []string{keys[0]})
			_, _ = bw.WriteString(fmt.Sprintf(":%d\r\n", n))
			return
		}
		_, _ = bw.WriteString(":0\r\n")

	case luaTouchPresence:
		boot := argv[0]
		ttlMs, _ := strconv.ParseInt(argv[1], 10, 64)
		state := "online"
		if cur, ok := s.getLocked(db, keys[0]); ok {
			if st, _, hasSep := strings.Cut(cur, "|"); hasSep && st != "" {
				state = st
			}
		}
		s.setLocked(db, keys[0], state+"|"+boot, ttlMs)
		_, _ = bw.WriteString(":1\r\n")

	case luaSetPresence:
		presence := argv[0]
		boot := ""
		if cur, ok := s.getLocked(db, keys[0]); ok {
			_, boot, _ = strings.Cut(cur, "|")
		}
		pttl := s.pttlLocked(db, keys[0])
		if presence == "online" && pttl > 0 {
			s.setLocked(db, keys[0], presence+"|"+boot, pttl)
		} else {
			s.setLocked(db, keys[0], presence+"|"+boot, 0)
		}
		_, _ = bw.WriteString(":1\r\n")

	default:
		_, _ = bw.WriteString("-ERR unsupported eval script\r\n")
	}
}

func writeBulk(bw *bufio.Writer, s string) {
	_, _ = bw.WriteString(fmt.Sprintf("$%d\r\n%s\r\n", len(s), s))
}

func readRESPCommand(br *bufio.Reader) ([]string, error) {
	val, err := readRESPValue(br)
	if err != nil {
		return nil, err
	}
	if val.kind != respArray {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]string, len(val.array))
	for i, item := range val.array {
		out[i] = item.str
	}
	return out, nil
}

// -----------------------------------------------------------------------------
// Unit & Concurrency Tests
// -----------------------------------------------------------------------------

func TestParseRedisAddress(t *testing.T) {
	c1, err := ParseRedisAddress("127.0.0.1:6379")
	if err != nil || c1.Addr != "127.0.0.1:6379" || c1.DB != 0 || c1.Password != "" {
		t.Fatalf("plain host:port failed: %+v err=%v", c1, err)
	}
	c2, err := ParseRedisAddress("redis://alice:s3cr3t@example.com:6380/3")
	if err != nil || c2.Addr != "example.com:6380" || c2.Username != "alice" || c2.Password != "s3cr3t" || c2.DB != 3 {
		t.Fatalf("redis url failed: %+v err=%v", c2, err)
	}
	c3, err := ParseRedisAddress("redis://:onlypass@127.0.0.1/1")
	if err != nil || c3.Addr != "127.0.0.1:6379" || c3.Username != "" || c3.Password != "onlypass" || c3.DB != 1 {
		t.Fatalf("password-only url failed: %+v err=%v", c3, err)
	}
	if _, err := ParseRedisAddress("http://127.0.0.1:6379"); err == nil {
		t.Fatal("expected error for non-redis scheme")
	}
}

func TestRedisManagerAuthDBMonotonicEpochRenewAndTakeover(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	srv := startMockRESPServer(t, fakeClk, "ctl-user", "top-secret-pw")

	// Wrong password must fail Ping.
	badMgr, err := NewRedisManager(RedisConfig{
		Addr:     "redis://ctl-user:wrong@" + srv.Addr() + "/2",
		PoolSize: 2,
		Clock:    fakeClk,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer badMgr.Close()
	if err := badMgr.Ping(context.Background()); err == nil {
		t.Fatal("expected auth failure for wrong password")
	}

	// Two independent control-plane replicas sharing the same Redis DB.
	urlStr := "redis://ctl-user:top-secret-pw@" + srv.Addr() + "/2"
	replica1, err := NewRedisManager(RedisConfig{Addr: urlStr, KeyPrefix: "test", PoolSize: 4, Clock: fakeClk})
	if err != nil {
		t.Fatal(err)
	}
	defer replica1.Close()
	replica2, err := NewRedisManager(RedisConfig{Addr: urlStr, KeyPrefix: "test", PoolSize: 4, Clock: fakeClk})
	if err != nil {
		t.Fatal(err)
	}
	defer replica2.Close()

	ctx := context.Background()
	if err := replica1.Ping(ctx); err != nil {
		t.Fatalf("replica1 Ping: %v", err)
	}
	if err := replica2.Ping(ctx); err != nil {
		t.Fatalf("replica2 Ping: %v", err)
	}

	// 1. Replica 1 acquires epoch 1.
	l1, err := replica1.Acquire(ctx, "sb-redis-1", "pod-a", 10*time.Second)
	if err != nil || l1.Epoch != 1 || l1.Holder != "pod-a" {
		t.Fatalf("unexpected l1: %+v err=%v", l1, err)
	}

	// 2. Replica 2 sees active lease via Get and cannot steal it while unexpired.
	got, ok, err := replica2.Get(ctx, "sb-redis-1")
	if err != nil || !ok || got.Epoch != 1 || got.Holder != "pod-a" {
		t.Fatalf("replica2 Get mismatch: got=%+v ok=%v err=%v", got, ok, err)
	}
	if _, err := replica2.Acquire(ctx, "sb-redis-1", "pod-b", 10*time.Second); !errors.Is(err, ErrHeld) {
		t.Fatalf("expected ErrHeld from replica2, got %v", err)
	}

	// 3. Same holder renews idempotently without bumping epoch.
	fakeClk.Advance(5 * time.Second)
	l1Renewed, err := replica1.Renew(ctx, l1, 10*time.Second)
	if err != nil || l1Renewed.Epoch != 1 {
		t.Fatalf("Renew failed: %+v err=%v", l1Renewed, err)
	}
	// Still held at t+12s (since renewed at t+5s for 10s -> expires at t+15s).
	fakeClk.Advance(7 * time.Second)
	if _, err := replica2.Acquire(ctx, "sb-redis-1", "pod-b", 10*time.Second); !errors.Is(err, ErrHeld) {
		t.Fatalf("expected renewed lease to still hold at t+12s, got %v", err)
	}

	// 4. Simulate replica 1 crash: lease expires at t+15s -> replica 2 takes over at t+16s with epoch 2!
	fakeClk.Advance(4 * time.Second)
	l2, err := replica2.Acquire(ctx, "sb-redis-1", "pod-b", 10*time.Second)
	if err != nil || l2.Epoch != 2 || l2.Holder != "pod-b" {
		t.Fatalf("expected takeover epoch 2, got %+v err=%v", l2, err)
	}

	// 5. Zombie replica 1 with stale epoch 1 must be fenced on both Renew and Release.
	if _, err := replica1.Renew(ctx, l1, 10*time.Second); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on zombie renew, got %v", err)
	}
	if err := replica1.Release(ctx, l1); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on zombie release, got %v", err)
	}

	// 6. Verify connection pool auto-recovers after server drops idle connections.
	srv.ForceDisconnectAll()
	if err := replica2.Release(ctx, l2); err != nil {
		t.Fatalf("Release after server disconnect should auto-reconnect: %v", err)
	}

	// 7. Re-acquire after clean release still bumps epoch strictly to 3.
	l3, err := replica1.Acquire(ctx, "sb-redis-1", "pod-b", 10*time.Second)
	if err != nil || l3.Epoch != 3 {
		t.Fatalf("expected epoch 3 after release, got %+v err=%v", l3, err)
	}

	// 8. Preempt transfers to pod-c with epoch 4.
	l4, err := replica2.Preempt(ctx, "sb-redis-1", "pod-c", 10*time.Second)
	if err != nil || l4.Epoch != 4 || l4.Holder != "pod-c" {
		t.Fatalf("expected preempt epoch 4, got %+v err=%v", l4, err)
	}
}

func TestRedisManagerConcurrentMultiReplicaRace(t *testing.T) {
	srv := startMockRESPServer(t, clock.Real(), "", "")
	ctx := context.Background()

	const replicas = 12
	mgrs := make([]*RedisManager, replicas)
	for i := 0; i < replicas; i++ {
		m, err := NewRedisManager(RedisConfig{Addr: srv.Addr(), PoolSize: 2})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		mgrs[i] = m
	}

	// Race all 12 replicas concurrently for the same sandbox key.
	start := make(chan struct{})
	var winners atomic.Int32
	var heldCount atomic.Int32
	var winnerLease Lease
	var winMu sync.Mutex
	var wg sync.WaitGroup

	for i := 0; i < replicas; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			l, err := mgrs[idx].Acquire(ctx, "sb-race", fmt.Sprintf("replica-%d", idx), 5*time.Second)
			if err == nil {
				winners.Add(1)
				winMu.Lock()
				winnerLease = l
				winMu.Unlock()
			} else if errors.Is(err, ErrHeld) {
				heldCount.Add(1)
			} else {
				t.Errorf("replica-%d unexpected error: %v", idx, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 || heldCount.Load() != replicas-1 {
		t.Fatalf("expected exactly 1 winner and %d ErrHeld, got winners=%d held=%d", replicas-1, winners.Load(), heldCount.Load())
	}
	if winnerLease.Epoch != 1 {
		t.Fatalf("expected winning epoch 1, got %d", winnerLease.Epoch)
	}
}

func TestRedisManagerNamedLockAndPresenceTable(t *testing.T) {
	fakeClk := clock.NewFake(time.Date(2026, 12, 31, 9, 30, 0, 0, time.UTC))
	srv := startMockRESPServer(t, fakeClk, "", "")

	mgr, err := NewRedisManager(RedisConfig{Addr: srv.Addr(), Clock: fakeClk})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	ctx := context.Background()

	// Named mutex: SET NX PX + Lua CAS unlock.
	unlock1, err := mgr.Lock(ctx, "node:t1/u1/n1", 5*time.Second)
	if err != nil {
		t.Fatalf("Lock #1: %v", err)
	}
	if _, err := mgr.Lock(ctx, "node:t1/u1/n1", 5*time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld, got %v", err)
	}
	// Advance past TTL: another caller acquires, and old unlock1 MUST NOT delete the new lock!
	fakeClk.Advance(6 * time.Second)
	unlock2, err := mgr.Lock(ctx, "node:t1/u1/n1", 5*time.Second)
	if err != nil {
		t.Fatalf("Lock #2 after expiry: %v", err)
	}
	if err := unlock1(ctx); err != nil {
		t.Fatalf("stale unlock1: %v", err)
	}
	if _, err := mgr.Lock(ctx, "node:t1/u1/n1", 5*time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("stale unlock1 must not release lock2, got %v", err)
	}
	if err := unlock2(ctx); err != nil {
		t.Fatalf("unlock2: %v", err)
	}

	// Distributed online presence table.
	if err := mgr.TouchPresence(ctx, "t1/u1/sb-1", "boot-1", 60*time.Second); err != nil {
		t.Fatalf("TouchPresence: %v", err)
	}
	p, boot, err := mgr.GetPresence(ctx, "t1/u1/sb-1")
	if err != nil || p != "online" || boot != "boot-1" {
		t.Fatalf("GetPresence = (%q, %q, %v)", p, boot, err)
	}

	// SetPresence("suspended") keeps bootID and stays visible even after 60s.
	if err := mgr.SetPresence(ctx, "t1/u1/sb-1", "suspended"); err != nil {
		t.Fatalf("SetPresence: %v", err)
	}
	fakeClk.Advance(120 * time.Second)
	p, boot, err = mgr.GetPresence(ctx, "t1/u1/sb-1")
	if err != nil || p != "suspended" || boot != "boot-1" {
		t.Fatalf("expected persistent suspended presence, got (%q, %q, %v)", p, boot, err)
	}

	// Online node expires back to offline when heartbeat TTL elapses.
	if err := mgr.TouchPresence(ctx, "t1/u1/desk-1", "boot-d1", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	fakeClk.Advance(31 * time.Second)
	p, boot, err = mgr.GetPresence(ctx, "t1/u1/desk-1")
	if err != nil || p != "offline" || boot != "" {
		t.Fatalf("expected expired presence offline, got (%q, %q, %v)", p, boot, err)
	}
}

// Optional live Redis integration test (runs when HARNESS_TEST_REDIS_ADDR is set).
func TestRedisManagerLiveServer(t *testing.T) {
	addr := strings.TrimSpace(os.Getenv("HARNESS_TEST_REDIS_ADDR"))
	if addr == "" {
		t.Skip("HARNESS_TEST_REDIS_ADDR not set; skipping live Redis test")
	}
	prefix := fmt.Sprintf("harness-live-%d", time.Now().UnixNano())
	r1, err := NewRedisManager(RedisConfig{Addr: addr, KeyPrefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	defer r1.Close()
	r2, err := NewRedisManager(RedisConfig{Addr: addr, KeyPrefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()

	ctx := context.Background()
	if err := r1.Ping(ctx); err != nil {
		t.Fatalf("live Redis Ping: %v", err)
	}

	l1, err := r1.Acquire(ctx, "sb-live", "pod-1", 150*time.Millisecond)
	if err != nil || l1.Epoch != 1 {
		t.Fatalf("live Acquire #1: %+v err=%v", l1, err)
	}
	if _, err := r2.Acquire(ctx, "sb-live", "pod-2", 150*time.Millisecond); !errors.Is(err, ErrHeld) {
		t.Fatalf("expected ErrHeld on live Redis, got %v", err)
	}

	// Wait for real Redis PX TTL expiration and takeover with epoch 2!
	time.Sleep(220 * time.Millisecond)
	l2, err := r2.Acquire(ctx, "sb-live", "pod-2", 2*time.Second)
	if err != nil || l2.Epoch != 2 || l2.Holder != "pod-2" {
		t.Fatalf("live takeover failed: %+v err=%v", l2, err)
	}
	if _, err := r1.Renew(ctx, l1, time.Second); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on live Redis, got %v", err)
	}
	if err := r2.Release(ctx, l2); err != nil {
		t.Fatalf("live Release: %v", err)
	}

	// Live named lock + presence check.
	unlock, err := r1.Lock(ctx, "live-lock", 2*time.Second)
	if err != nil {
		t.Fatalf("live Lock: %v", err)
	}
	if _, err := r2.Lock(ctx, "live-lock", 2*time.Second); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("expected ErrLockHeld on live Redis, got %v", err)
	}
	if err := unlock(ctx); err != nil {
		t.Fatalf("live Unlock: %v", err)
	}
	if err := r1.TouchPresence(ctx, "t1/u1/n1", "b1", 2*time.Second); err != nil {
		t.Fatalf("live TouchPresence: %v", err)
	}
	p, b, err := r2.GetPresence(ctx, "t1/u1/n1")
	if err != nil || p != "online" || b != "b1" {
		t.Fatalf("live GetPresence mismatch: %q %q %v", p, b, err)
	}
}
