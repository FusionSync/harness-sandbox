package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	southboundv1 "github.com/FusionSync/fusion-control/pkg/southbound/v1"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/clock"
	pkgmetrics "github.com/FusionSync/fusion-supervisor/internal/pkg/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/pkg/secret"
	supmetrics "github.com/FusionSync/fusion-supervisor/internal/supervisor/metrics"
	"github.com/FusionSync/fusion-supervisor/internal/supervisor/slot"
	profilesv1 "github.com/FusionSync/fusion-supervisor/profiles/v1"
)

type proxyTargetProvider interface {
	ProxyTarget(sandboxID string) (slot.ProxyTarget, error)
}

// RFC 6455 unmasked server->client Close frame with status code 1008 (Policy Violation: 0x03F0).
var wsCloseFrame1008 = []byte{0x88, 0x02, 0x03, 0xF0}

// Option customizes UDSProxy.
type Option func(*UDSProxy)

// WithClock injects a clock.Clock.
func WithClock(clk clock.Clock) Option {
	return func(p *UDSProxy) {
		if clk != nil {
			p.clk = clk
		}
	}
}

// WithMetrics attaches the metrics registry for fusion_live_streams.
func WithMetrics(reg pkgmetrics.Registry) Option {
	return func(p *UDSProxy) {
		if reg != nil {
			p.mLiveStreams = reg.Gauge(supmetrics.LiveStreams, "Live HTTP streams and WebSocket connections")
		}
	}
}

// WithRevealer injects a secret.Revealer.
func WithRevealer(rev secret.Revealer) Option {
	return func(p *UDSProxy) {
		if rev != nil {
			p.revealer = rev
		}
	}
}

type liveConn struct {
	id           uint64
	isWS         bool
	cancel       context.CancelFunc
	clientConn   net.Conn
	upstreamConn net.Conn
	mu           sync.Mutex
	closed       bool
}

func (lc *liveConn) close(sendWSClose bool) {
	lc.mu.Lock()
	if lc.closed {
		lc.mu.Unlock()
		return
	}
	lc.closed = true
	client := lc.clientConn
	upstream := lc.upstreamConn
	cancel := lc.cancel
	lc.mu.Unlock()

	if sendWSClose && lc.isWS && client != nil {
		_ = client.SetWriteDeadline(time.Now().Add(25 * time.Millisecond))
		_, _ = client.Write(wsCloseFrame1008)
	}
	if cancel != nil {
		cancel()
	}
	if client != nil {
		_ = client.Close()
	}
	if upstream != nil {
		_ = upstream.Close()
	}
}

type sandboxTracker struct {
	mu           sync.Mutex
	conns        map[uint64]*liveConn
	inflightHTTP int64
	liveWS       int64
	bytesIn      int64
	bytesOut     int64
	lastByteAt   time.Time
}

// UDSProxy implements Proxy for both streaming HTTP and native WebSocket Upgrade over UDS.
type UDSProxy struct {
	slots        slot.Manager
	clk          clock.Clock
	revealer     secret.Revealer
	mLiveStreams pkgmetrics.Gauge

	nextConnID atomic.Uint64
	totalLive  atomic.Int64
	mu         sync.Mutex
	bySandbox  map[string]*sandboxTracker
}

// New creates a northbound data-plane UDSProxy.
func New(slots slot.Manager, opts ...Option) *UDSProxy {
	p := &UDSProxy{
		slots:     slots,
		clk:       clock.Real(),
		revealer:  secret.NewRevealer(),
		bySandbox: make(map[string]*sandboxTracker),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Handler returns the http.Handler serving /v1/slots/{id}/proxy/* requests.
func (p *UDSProxy) Handler() http.Handler {
	return http.HandlerFunc(p.serveHTTP)
}

// Stats returns a snapshot of live proxy counters for sandboxID.
func (p *UDSProxy) Stats(sandboxID string) Stats {
	p.mu.Lock()
	tr, ok := p.bySandbox[sandboxID]
	p.mu.Unlock()
	if !ok {
		return Stats{}
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return Stats{
		InflightHTTP: tr.inflightHTTP,
		LiveWS:       tr.liveWS,
		BytesIn:      tr.bytesIn,
		BytesOut:     tr.bytesOut,
		LastByteAt:   tr.lastByteAt,
	}
}

// CloseAll immediately closes every live HTTP stream and WebSocket connection
// belonging to sandboxID (sending WS close code 1008 to WebSocket clients).
func (p *UDSProxy) CloseAll(sandboxID string) int {
	p.mu.Lock()
	tr, ok := p.bySandbox[sandboxID]
	p.mu.Unlock()
	if !ok {
		return 0
	}

	tr.mu.Lock()
	toClose := make([]*liveConn, 0, len(tr.conns))
	for _, lc := range tr.conns {
		toClose = append(toClose, lc)
	}
	tr.mu.Unlock()

	for _, lc := range toClose {
		lc.close(true)
	}
	return len(toClose)
}

func (p *UDSProxy) tracker(sandboxID string) *sandboxTracker {
	p.mu.Lock()
	defer p.mu.Unlock()
	tr, ok := p.bySandbox[sandboxID]
	if !ok {
		tr = &sandboxTracker{conns: make(map[uint64]*liveConn)}
		p.bySandbox[sandboxID] = tr
	}
	return tr
}

func (p *UDSProxy) registerConn(sandboxID string, lc *liveConn) *sandboxTracker {
	tr := p.tracker(sandboxID)
	tr.mu.Lock()
	tr.conns[lc.id] = lc
	if lc.isWS {
		tr.liveWS++
	} else {
		tr.inflightHTTP++
	}
	tr.lastByteAt = p.clk.Now()
	tr.mu.Unlock()

	total := p.totalLive.Add(1)
	if p.mLiveStreams != nil {
		p.mLiveStreams.Set(float64(total), nil)
	}
	return tr
}

func (p *UDSProxy) unregisterConn(tr *sandboxTracker, lc *liveConn) {
	tr.mu.Lock()
	if _, ok := tr.conns[lc.id]; ok {
		delete(tr.conns, lc.id)
		if lc.isWS {
			tr.liveWS--
		} else {
			tr.inflightHTTP--
		}
		tr.mu.Unlock()
		total := p.totalLive.Add(-1)
		if p.mLiveStreams != nil {
			p.mLiveStreams.Set(float64(total), nil)
		}
		return
	}
	tr.mu.Unlock()
}

func (p *UDSProxy) recordBytes(tr *sandboxTracker, inBytes, outBytes int64) {
	now := p.clk.Now()
	tr.mu.Lock()
	tr.bytesIn += inBytes
	tr.bytesOut += outBytes
	tr.lastByteAt = now
	tr.mu.Unlock()
}

func (p *UDSProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	sandboxID, subPath, ok := extractProxyRoute(r.URL.Path)
	if !ok {
		writeProxyError(w, http.StatusBadRequest, southboundv1.ErrorCodeNotFound, "invalid proxy path")
		return
	}

	var (
		dialer           func(ctx context.Context) (net.Conn, error)
		gkToken          secret.Secret
		injectAuth       bool
		injectRoleHeader bool
		role             Role
	)

	if ptp, ok := p.slots.(proxyTargetProvider); ok {
		pt, err := ptp.ProxyTarget(sandboxID)
		if err != nil {
			status := http.StatusNotFound
			code := southboundv1.ErrorCodeNotFound
			if errors.Is(err, slot.ErrNotReady) {
				status = http.StatusServiceUnavailable
				code = southboundv1.ErrorCodeDraining
			}
			writeProxyError(w, status, code, err.Error())
			return
		}
		dialer = pt.Dialer
		gkToken = pt.Token
		injectAuth = pt.Auth == profilesv1.IngressAuthBearer && !pt.Token.IsZero()
		injectRoleHeader = pt.InjectRoleHeader
		if pt.Mode == southboundv1.ModeAutonomousAgent {
			role = RoleAppLocked
		} else {
			role = RoleOwner
		}
	} else {
		var err error
		dialer, err = p.slots.Dialer(sandboxID)
		if err != nil {
			status := http.StatusNotFound
			code := southboundv1.ErrorCodeNotFound
			if errors.Is(err, slot.ErrNotReady) {
				status = http.StatusServiceUnavailable
				code = southboundv1.ErrorCodeDraining
			}
			writeProxyError(w, status, code, err.Error())
			return
		}

		gkToken, err = p.slots.GatekeeperToken(sandboxID)
		if err != nil {
			writeProxyError(w, http.StatusServiceUnavailable, southboundv1.ErrorCodeDraining, err.Error())
			return
		}
		injectAuth = !gkToken.IsZero()
		injectRoleHeader = injectAuth
		role = p.roleForSandbox(sandboxID)
	}

	if isWebSocketUpgrade(r) {
		p.serveWebSocket(w, r, sandboxID, subPath, dialer, gkToken, injectAuth, injectRoleHeader, role)
		return
	}
	p.serveHTTPStream(w, r, sandboxID, subPath, dialer, gkToken, injectAuth, injectRoleHeader, role)
}

func (p *UDSProxy) roleForSandbox(sandboxID string) Role {
	if s, ok := p.slots.Get(sandboxID); ok && s.Mode == southboundv1.ModeAutonomousAgent {
		return RoleAppLocked
	}
	return RoleOwner
}

func (p *UDSProxy) serveWebSocket(
	w http.ResponseWriter,
	r *http.Request,
	sandboxID, subPath string,
	dialer func(context.Context) (net.Conn, error),
	gkToken secret.Secret,
	injectAuth bool,
	injectRoleHeader bool,
	role Role,
) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		writeProxyError(w, http.StatusInternalServerError, southboundv1.ErrorCodeInternal, "response writer does not support hijack")
		return
	}

	upstreamConn, err := dialer(r.Context())
	if err != nil {
		writeProxyError(w, http.StatusBadGateway, southboundv1.ErrorCodeInternal, "dial slot uds failed: "+err.Error())
		return
	}

	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}

	lc := &liveConn{
		id:           p.nextConnID.Add(1),
		isWS:         true,
		clientConn:   clientConn,
		upstreamConn: upstreamConn,
	}
	tr := p.registerConn(sandboxID, lc)
	defer func() {
		lc.close(false)
		p.unregisterConn(tr, lc)
	}()

	// Build sanitized upgrade request targeting the slot's Gatekeeper UDS.
	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.URL.Scheme = ""
	outReq.URL.Host = ""
	outReq.URL.Path = subPath
	outReq.Host = "slot.local"
	outReq.Header = sanitizeAndInjectHeaders(r.Header, p.revealer, gkToken, injectAuth, injectRoleHeader, role)

	if err := outReq.Write(upstreamConn); err != nil {
		return
	}

	// Bidirectional byte stream pump between hijacked client connection and slot UDS.
	var wg sync.WaitGroup
	wg.Add(2)

	// Client -> Upstream
	go func() {
		defer wg.Done()
		var src io.Reader = clientConn
		if clientRW != nil && clientRW.Reader.Buffered() > 0 {
			src = io.MultiReader(clientRW.Reader, clientConn)
		}
		buf := make([]byte, 32*1024)
		for {
			n, rerr := src.Read(buf)
			if n > 0 {
				p.recordBytes(tr, int64(n), 0)
				if _, werr := upstreamConn.Write(buf[:n]); werr != nil {
					break
				}
			}
			if rerr != nil {
				break
			}
		}
		lc.close(false)
	}()

	// Upstream -> Client
	go func() {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, rerr := upstreamConn.Read(buf)
			if n > 0 {
				p.recordBytes(tr, 0, int64(n))
				if _, werr := clientConn.Write(buf[:n]); werr != nil {
					break
				}
			}
			if rerr != nil {
				break
			}
		}
		lc.close(false)
	}()

	wg.Wait()
}

func (p *UDSProxy) serveHTTPStream(
	w http.ResponseWriter,
	r *http.Request,
	sandboxID, subPath string,
	dialer func(context.Context) (net.Conn, error),
	gkToken secret.Secret,
	injectAuth bool,
	injectRoleHeader bool,
	role Role,
) {
	reqCtx, cancel := context.WithCancel(r.Context())
	lc := &liveConn{
		id:     p.nextConnID.Add(1),
		isWS:   false,
		cancel: cancel,
	}
	tr := p.registerConn(sandboxID, lc)
	defer func() {
		lc.close(false)
		p.unregisterConn(tr, lc)
	}()

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialer(ctx)
			if err != nil {
				return nil, err
			}
			wrapped := &countingConn{
				Conn: conn,
				onRead: func(n int) {
					p.recordBytes(tr, 0, int64(n))
				},
				onWrite: func(n int) {
					p.recordBytes(tr, int64(n), 0)
				},
			}
			lc.mu.Lock()
			if lc.closed {
				lc.mu.Unlock()
				_ = wrapped.Close()
				return nil, net.ErrClosed
			}
			lc.upstreamConn = wrapped
			lc.mu.Unlock()
			return wrapped, nil
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // immediate flush for SSE / chunked streams
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "slot.local"
			pr.Out.URL.Path = subPath
			pr.Out.URL.RawPath = ""
			pr.Out.Host = "slot.local"
			pr.Out.Header = sanitizeAndInjectHeaders(pr.In.Header, p.revealer, gkToken, injectAuth, injectRoleHeader, role)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeProxyError(rw, http.StatusBadGateway, southboundv1.ErrorCodeInternal, "upstream slot error: "+err.Error())
		},
	}

	rp.ServeHTTP(w, r.WithContext(reqCtx))
}

type countingConn struct {
	net.Conn
	onRead  func(int)
	onWrite func(int)
}

func (c *countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 && c.onRead != nil {
		c.onRead(n)
	}
	return n, err
}

func (c *countingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 && c.onWrite != nil {
		c.onWrite(n)
	}
	return n, err
}

// sanitizeAndInjectHeaders strips every header matching StripInbound and
// optionally injects the slot's bearer token and role header as configured by
// the active runtime profile.
func sanitizeAndInjectHeaders(in http.Header, rev secret.Revealer, gkToken secret.Secret, injectAuth, injectRoleHeader bool, role Role) http.Header {
	out := make(http.Header, len(in)+2)
	for k, vals := range in {
		if shouldStripHeader(k) {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}

	if injectAuth {
		tok := rev.Reveal(gkToken)
		defer secret.Zeroize(tok)
		out.Set("Authorization", "Bearer "+string(tok))
	}
	if injectRoleHeader {
		out.Set(HeaderRole, string(role))
	}
	return out
}

func shouldStripHeader(name string) bool {
	lower := strings.ToLower(name)
	for _, rule := range StripInbound {
		rLower := strings.ToLower(rule)
		if strings.HasSuffix(rLower, "-") {
			if strings.HasPrefix(lower, rLower) {
				return true
			}
		} else if lower == rLower {
			return true
		}
	}
	return false
}

func extractProxyRoute(path string) (sandboxID, subPath string, ok bool) {
	const prefix = "/v1/slots/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(path, prefix)
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return "", "", false
	}
	sandboxID = rest[:slash]
	afterID := rest[slash:]
	if afterID == "/proxy" || afterID == "/proxy/" {
		return sandboxID, "/", true
	}
	if strings.HasPrefix(afterID, "/proxy/") {
		return sandboxID, strings.TrimPrefix(afterID, "/proxy"), true
	}
	return "", "", false
}

func isWebSocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	for _, val := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(val, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				return true
			}
		}
	}
	return false
}

func writeProxyError(w http.ResponseWriter, status int, code southboundv1.ErrorCode, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(southboundv1.Error{Code: code, Message: msg})
}

// DrainReader is unused helper marker; ensure bufio is imported for clientRW type clarity.
var _ *bufio.ReadWriter
