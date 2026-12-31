package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// RFC 6455 unmasked server->client Close frame with status code 1008 (Policy Violation: 0x03F0).
var wsCloseFrame1008 = []byte{0x88, 0x02, 0x03, 0xF0}

type trackedProxyConn struct {
	id           uint64
	owner        ids.Owner
	isWS         bool
	cancel       context.CancelFunc
	clientConn   net.Conn
	upstreamConn net.Conn
	mu           sync.Mutex
	closed       bool
}

func (tc *trackedProxyConn) close(sendWSClose bool) {
	tc.mu.Lock()
	if tc.closed {
		tc.mu.Unlock()
		return
	}
	tc.closed = true
	client := tc.clientConn
	upstream := tc.upstreamConn
	cancel := tc.cancel
	tc.mu.Unlock()

	if sendWSClose && tc.isWS && client != nil {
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

type dataPlaneProxy struct {
	srv    *HTTPServer
	nextID atomic.Uint64
	mu     sync.Mutex
	byBox  map[string]map[uint64]*trackedProxyConn
	dialer net.Dialer
}

func newDataPlaneProxy(srv *HTTPServer) *dataPlaneProxy {
	return &dataPlaneProxy{
		srv:    srv,
		byBox:  make(map[string]map[uint64]*trackedProxyConn),
		dialer: net.Dialer{Timeout: 5 * time.Second},
	}
}

func (p *dataPlaneProxy) register(sandboxID string, tc *trackedProxyConn) {
	p.mu.Lock()
	if p.byBox[sandboxID] == nil {
		p.byBox[sandboxID] = make(map[uint64]*trackedProxyConn)
	}
	p.byBox[sandboxID][tc.id] = tc
	p.mu.Unlock()
}

func (p *dataPlaneProxy) unregister(sandboxID string, id uint64) {
	p.mu.Lock()
	if m, ok := p.byBox[sandboxID]; ok {
		delete(m, id)
		if len(m) == 0 {
			delete(p.byBox, sandboxID)
		}
	}
	p.mu.Unlock()
}

// CloseAll immediately closes all live HTTP streams and WebSockets routed through
// harness-control for sandboxID.
func (p *dataPlaneProxy) CloseAll(sandboxID string) int {
	p.mu.Lock()
	m := p.byBox[sandboxID]
	delete(p.byBox, sandboxID)
	p.mu.Unlock()

	for _, tc := range m {
		tc.close(true)
	}
	return len(m)
}

// CloseByOwner immediately closes all live HTTP streams and WebSockets opened by
// owner across all sandboxes (used by the sub-2s principal revocation kill switch).
func (p *dataPlaneProxy) CloseByOwner(owner ids.Owner) int {
	var victims []*trackedProxyConn
	p.mu.Lock()
	for boxID, m := range p.byBox {
		for id, tc := range m {
			if tc.owner == owner {
				victims = append(victims, tc)
				delete(m, id)
			}
		}
		if len(m) == 0 {
			delete(p.byBox, boxID)
		}
	}
	p.mu.Unlock()

	for _, tc := range victims {
		tc.close(true)
	}
	return len(victims)
}

// ServeProxy authorizes the caller, auto-wakes a suspended sandbox if needed,
// locates the supervisor Pod holding the active lease, and transparently proxies
// HTTP streaming or WebSocket Upgrade traffic.
func (p *dataPlaneProxy) ServeProxy(w http.ResponseWriter, r *http.Request, sandboxID ids.SandboxID, subPath string) {
	principal, _ := auth.FromContext(r.Context())

	// 1. Authorization: owner, service/admin, or active cross-user grant.
	if err := p.authorizeProxy(r.Context(), principal, sandboxID); err != nil {
		mapDomainError(w, err)
		return
	}

	// 2. Locate active placement; if suspended, auto-wake transparently via WakeHelper / Scheduler.
	pl, err := p.resolveOrWakePlacement(r.Context(), sandboxID)
	if err != nil {
		mapDomainError(w, err)
		return
	}

	targetBase, err := url.Parse(pl.ProxyBase)
	if err != nil || targetBase.Host == "" {
		writeError(w, http.StatusBadGateway, "bad_gateway", "invalid supervisor proxy base")
		return
	}

	if isWebSocketUpgrade(r) {
		p.serveWS(w, r, principal.Owner(), string(sandboxID), targetBase, subPath)
		return
	}
	p.serveHTTPStream(w, r, principal.Owner(), string(sandboxID), targetBase, subPath)
}

func (p *dataPlaneProxy) authorizeProxy(ctx context.Context, principal auth.Principal, sandboxID ids.SandboxID) error {
	if principal.HasRole(auth.RoleService) || principal.HasRole(auth.RoleAdmin) {
		return nil
	}
	ds, ok := p.srv.deps.Scheduler.(*scheduler.DefaultScheduler)
	if !ok {
		return nil
	}
	in, err := ds.GetIntent(ctx, sandboxID)
	if err != nil {
		return err
	}
	if in.Desired == scheduler.DesiredRevoked {
		return scheduler.ErrRevoked
	}
	nodeID := ids.NodeID(p.srv.resolveSandboxNodeID(ctx, in, sandboxID))
	if nodeID == "" {
		nodeID = ids.NodeID(sandboxID)
	}
	nodeKey := ids.NodeKey{Owner: in.Owner, NodeID: nodeID}
	res := grant.ResourceDesc{
		NodeKey:    nodeKey,
		ExternalID: in.ExternalID,
		Labels:     in.Labels,
	}
	if p.srv.deps.Mesh != nil {
		if n, nerr := p.srv.deps.Mesh.Get(ctx, nodeKey); nerr == nil {
			res.ExternalID = n.ExternalID
			res.Kind = string(n.Kind)
			res.Labels = n.Labels
			res.Capabilities = n.Capabilities
			res.Banned = n.Banned
		}
	}
	if gs, ok := p.srv.deps.Grants.(*grant.DefaultService); ok {
		dec, aerr := gs.CheckAccessPrincipal(ctx, principal, res)
		if aerr == nil && dec.Allowed {
			return nil
		}
		return auth.ErrForbidden
	}
	if in.Owner == principal.Owner() {
		return nil
	}
	return auth.ErrForbidden
}

func (p *dataPlaneProxy) resolveOrWakePlacement(ctx context.Context, sandboxID ids.SandboxID) (scheduler.Placement, error) {
	if ds, ok := p.srv.deps.Scheduler.(*scheduler.DefaultScheduler); ok {
		if pl, found, err := ds.GetPlacement(ctx, sandboxID); err == nil && found {
			return pl, nil
		}
	}
	if p.srv.wake != nil {
		return p.srv.wake.WakeSandbox(ctx, sandboxID)
	}
	return p.srv.deps.Scheduler.Ensure(ctx, sandboxID)
}

func (p *dataPlaneProxy) serveWS(w http.ResponseWriter, r *http.Request, caller ids.Owner, sandboxID string, targetBase *url.URL, subPath string) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal", "hijack unsupported")
		return
	}

	upstreamConn, err := p.dialer.DialContext(r.Context(), "tcp", targetBase.Host)
	if err != nil {
		writeError(w, http.StatusBadGateway, "bad_gateway", "dial supervisor failed: "+err.Error())
		return
	}

	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}

	tc := &trackedProxyConn{
		id:           p.nextID.Add(1),
		owner:        caller,
		isWS:         true,
		clientConn:   clientConn,
		upstreamConn: upstreamConn,
	}
	p.register(sandboxID, tc)
	defer func() {
		tc.close(false)
		p.unregister(sandboxID, tc.id)
	}()

	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.URL.Scheme = ""
	outReq.URL.Host = ""
	outReq.URL.Path = joinProxyPath(targetBase.Path, subPath)
	outReq.Host = targetBase.Host
	outReq.Header = p.buildSupervisorHeaders(r.Header)

	if err := outReq.Write(upstreamConn); err != nil {
		return
	}

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		var src io.Reader = clientConn
		if clientRW != nil && clientRW.Reader.Buffered() > 0 {
			src = io.MultiReader(clientRW.Reader, clientConn)
		}
		_, _ = io.Copy(upstreamConn, src)
		tc.close(false)
	}()

	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstreamConn)
		tc.close(false)
	}()

	wg.Wait()
}

func (p *dataPlaneProxy) serveHTTPStream(w http.ResponseWriter, r *http.Request, caller ids.Owner, sandboxID string, targetBase *url.URL, subPath string) {
	reqCtx, cancel := context.WithCancel(r.Context())
	tc := &trackedProxyConn{
		id:     p.nextID.Add(1),
		owner:  caller,
		isWS:   false,
		cancel: cancel,
	}
	p.register(sandboxID, tc)
	defer func() {
		tc.close(false)
		p.unregister(sandboxID, tc.id)
	}()

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := p.dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			tc.mu.Lock()
			if tc.closed {
				tc.mu.Unlock()
				_ = conn.Close()
				return nil, net.ErrClosed
			}
			tc.upstreamConn = conn
			tc.mu.Unlock()
			return conn, nil
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = targetBase.Scheme
			pr.Out.URL.Host = targetBase.Host
			pr.Out.URL.Path = joinProxyPath(targetBase.Path, subPath)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = targetBase.Host
			pr.Out.Header = p.buildSupervisorHeaders(pr.In.Header)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeError(rw, http.StatusBadGateway, "bad_gateway", "supervisor upstream error: "+err.Error())
		},
	}

	rp.ServeHTTP(w, r.WithContext(reqCtx))
}

func (p *dataPlaneProxy) buildSupervisorHeaders(in http.Header) http.Header {
	out := make(http.Header, len(in)+1)
	for k, vals := range in {
		if strings.EqualFold(k, "Authorization") {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	if !p.srv.supBearer.IsZero() {
		raw := p.srv.revealer.Reveal(p.srv.supBearer)
		out.Set("Authorization", "Bearer "+string(raw))
		secret.Zeroize(raw)
	}
	return out
}

func joinProxyPath(basePath, subPath string) string {
	base := strings.TrimRight(basePath, "/")
	if subPath == "" || subPath == "/" {
		return base + "/"
	}
	if !strings.HasPrefix(subPath, "/") {
		subPath = "/" + subPath
	}
	return base + subPath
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

var _ *bufio.ReadWriter
