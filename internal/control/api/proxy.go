package api

import (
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

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
)

// RFC 6455 unmasked server->client Close frame with status code 1008 (Policy Violation: 0x03F0).
var wsCloseFrame1008 = []byte{0x88, 0x02, 0x03, 0xF0}

type trackedProxyConn struct {
	id           uint64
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
	srv    *Server
	nextID atomic.Uint64
	mu     sync.Mutex
	byBox  map[string]map[uint64]*trackedProxyConn
	dialer net.Dialer
}

func newDataPlaneProxy(srv *Server) *dataPlaneProxy {
	return &dataPlaneProxy{
		srv:    srv,
		byBox:  make(map[string]map[uint64]*trackedProxyConn),
		dialer: net.Dialer{Timeout: 5 * time.Second},
	}
}

func (p *dataPlaneProxy) register(instanceID string, tc *trackedProxyConn) {
	p.mu.Lock()
	if p.byBox[instanceID] == nil {
		p.byBox[instanceID] = make(map[uint64]*trackedProxyConn)
	}
	p.byBox[instanceID][tc.id] = tc
	p.mu.Unlock()
}

func (p *dataPlaneProxy) unregister(instanceID string, id uint64) {
	p.mu.Lock()
	if m, ok := p.byBox[instanceID]; ok {
		delete(m, id)
		if len(m) == 0 {
			delete(p.byBox, instanceID)
		}
	}
	p.mu.Unlock()
}

func (p *dataPlaneProxy) CloseAll(instanceID string) int {
	p.mu.Lock()
	m := p.byBox[instanceID]
	delete(p.byBox, instanceID)
	p.mu.Unlock()
	for _, tc := range m {
		tc.close(true)
	}
	return len(m)
}

func (p *dataPlaneProxy) ServeProxy(c *gin.Context, principal auth.Principal, instanceID uuid.UUID, subPath string) {
	proxyBase, err := p.srv.deps.Instances.ResolveOrWakeForProxy(c.Request.Context(), principal, instanceID)
	if err != nil {
		mapDomainErr(c, err)
		return
	}
	targetBase, err := url.Parse(proxyBase)
	if err != nil || targetBase.Host == "" {
		writeErr(c, http.StatusBadGateway, "bad_gateway", "invalid supervisor proxy base")
		return
	}
	if isWebSocketUpgrade(c.Request) {
		p.serveWS(c.Writer, c.Request, instanceID.String(), targetBase, subPath)
		return
	}
	p.serveHTTPStream(c.Writer, c.Request, instanceID.String(), targetBase, subPath)
}

func (p *dataPlaneProxy) serveWS(w http.ResponseWriter, r *http.Request, instanceID string, targetBase *url.URL, subPath string) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	upstreamConn, err := p.dialer.DialContext(r.Context(), "tcp", targetBase.Host)
	if err != nil {
		http.Error(w, "dial supervisor failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}

	tc := &trackedProxyConn{
		id:           p.nextID.Add(1),
		isWS:         true,
		clientConn:   clientConn,
		upstreamConn: upstreamConn,
	}
	p.register(instanceID, tc)
	defer func() {
		tc.close(false)
		p.unregister(instanceID, tc.id)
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

func (p *dataPlaneProxy) serveHTTPStream(w http.ResponseWriter, r *http.Request, instanceID string, targetBase *url.URL, subPath string) {
	reqCtx, cancel := context.WithCancel(r.Context())
	tc := &trackedProxyConn{
		id:     p.nextID.Add(1),
		isWS:   false,
		cancel: cancel,
	}
	p.register(instanceID, tc)
	defer func() {
		tc.close(false)
		p.unregister(instanceID, tc.id)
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
			http.Error(rw, "supervisor upstream error: "+err.Error(), http.StatusBadGateway)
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
	if tok := strings.TrimSpace(p.srv.deps.SupervisorToken); tok != "" {
		out.Set("Authorization", "Bearer "+tok)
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
