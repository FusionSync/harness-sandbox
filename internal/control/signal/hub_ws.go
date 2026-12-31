package signal

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// WebSocket opcodes (RFC 6455).
const (
	wsOpContinuation = 0x0
	wsOpText         = 0x1
	wsOpBinary       = 0x2
	wsOpClose        = 0x8
	wsOpPing         = 0x9
	wsOpPong         = 0xA
)

// ErrChannelUnauthorized is returned when a WS channel token is invalid or expired.
var ErrChannelUnauthorized = errors.New("signal: invalid or expired channel token")

type wsSub struct {
	id     uint64
	node   ids.NodeKey
	conn   net.Conn
	wmu    sync.Mutex
	closed bool
}

func (s *wsSub) writeFrame(opcode byte, payload []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return writeWSFrame(s.conn, opcode, payload)
}

func (s *wsSub) close(statusCode uint16) {
	s.wmu.Lock()
	if s.closed {
		s.wmu.Unlock()
		return
	}
	s.closed = true
	if statusCode > 0 {
		var body [2]byte
		binary.BigEndian.PutUint16(body[:], statusCode)
		_ = s.conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		_ = writeWSFrame(s.conn, wsOpClose, body[:])
	}
	conn := s.conn
	s.wmu.Unlock()
	_ = conn.Close()
}

// EmbeddedWSHub is a zero-dependency RFC 6455 WebSocket signaling Hub.
type EmbeddedWSHub struct {
	publicWSURL string
	signingKey  secret.Secret
	revealer    secret.Revealer
	clk         clock.Clock

	mu     sync.RWMutex
	nextID uint64
	subs   map[ids.NodeKey]map[uint64]*wsSub
}

// WSHubConfig configures EmbeddedWSHub.
type WSHubConfig struct {
	// PublicWSURL is the full WebSocket endpoint advertised to nodes
	// (e.g. "ws://127.0.0.1:8080/v1/signal/ws").
	PublicWSURL string
	SigningKey  secret.Secret
	Revealer    secret.Revealer
	Clock       clock.Clock
}

// NewEmbeddedWSHub builds an in-process RFC 6455 WebSocket signaling Hub.
func NewEmbeddedWSHub(cfg WSHubConfig) (*EmbeddedWSHub, error) {
	rev := cfg.Revealer
	if rev == nil {
		rev = secret.NewRevealer()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	key := cfg.SigningKey
	if key.IsZero() {
		var err error
		key, err = secret.NewGenerator().Generate(context.Background(), 32)
		if err != nil {
			return nil, fmt.Errorf("signal: generate ws signing key: %w", err)
		}
	}
	wsURL := cfg.PublicWSURL
	if wsURL == "" {
		wsURL = "/v1/signal/ws"
	}
	return &EmbeddedWSHub{
		publicWSURL: wsURL,
		signingKey:  key,
		revealer:    rev,
		clk:         clk,
		subs:        make(map[ids.NodeKey]map[uint64]*wsSub),
	}, nil
}

// SetPublicWSURL updates the advertised WebSocket URL (useful when binding an ephemeral test port).
func (h *EmbeddedWSHub) SetPublicWSURL(u string) {
	h.mu.Lock()
	h.publicWSURL = u
	h.mu.Unlock()
}

// Kind implements Hub.
func (h *EmbeddedWSHub) Kind() BackendKind { return BackendEmbeddedWS }

type channelTokenPayload struct {
	NodeKey string `json:"k"`
	Exp     int64  `json:"exp"`
}

// IssueChannelToken mints an HMAC-SHA256 signed WebSocket channel token bound to node.
func (h *EmbeddedWSHub) IssueChannelToken(_ context.Context, node ids.NodeKey, ttl time.Duration) (string, string, time.Time, error) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	exp := h.clk.Now().UTC().Add(ttl)
	raw, err := json.Marshal(channelTokenPayload{
		NodeKey: node.String(),
		Exp:     exp.Unix(),
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	b64 := base64.RawURLEncoding.EncodeToString(raw)
	keyBytes := h.revealer.Reveal(h.signingKey)
	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(b64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	secret.Zeroize(keyBytes)

	h.mu.RLock()
	wsURL := h.publicWSURL
	h.mu.RUnlock()

	return wsURL, b64 + "." + sig, exp, nil
}

// VerifyChannelToken validates a channel token and returns the bound NodeKey.
func (h *EmbeddedWSHub) VerifyChannelToken(tok string) (ids.NodeKey, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}
	keyBytes := h.revealer.Reveal(h.signingKey)
	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	secret.Zeroize(keyBytes)
	if !hmac.Equal(expected, sig) {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}

	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}
	var payload channelTokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}
	if h.clk.Now().UTC().Unix() >= payload.Exp {
		return ids.NodeKey{}, ErrChannelUnauthorized
	}
	return ids.ParseNodeKey(payload.NodeKey)
}

// Publish serializes env as JSON and pushes a text WebSocket frame to every live
// connection subscribed to `to`.
func (h *EmbeddedWSHub) Publish(ctx context.Context, to ids.NodeKey, env Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("signal: marshal envelope: %w", err)
	}

	h.mu.RLock()
	nodeSubs := h.subs[to]
	targets := make([]*wsSub, 0, len(nodeSubs))
	for _, s := range nodeSubs {
		targets = append(targets, s)
	}
	h.mu.RUnlock()

	var failed []*wsSub
	for _, s := range targets {
		if err := s.writeFrame(wsOpText, data); err != nil {
			failed = append(failed, s)
		}
	}
	for _, s := range failed {
		h.unregister(s)
		s.close(1001)
	}
	return nil
}

// SubscriberCount reports active WebSocket connections for a node.
func (h *EmbeddedWSHub) SubscriberCount(node ids.NodeKey) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs[node])
}

// Disconnect closes all active signaling WebSocket connections for node.
func (h *EmbeddedWSHub) Disconnect(node ids.NodeKey, statusCode uint16) {
	h.mu.Lock()
	nodeSubs := h.subs[node]
	delete(h.subs, node)
	h.mu.Unlock()
	for _, s := range nodeSubs {
		s.close(statusCode)
	}
}

// DisconnectOwner closes all active signaling WebSocket connections belonging to owner
// (used by the sub-2s principal revocation kill switch).
func (h *EmbeddedWSHub) DisconnectOwner(owner ids.Owner, statusCode uint16) int {
	h.mu.Lock()
	var victims []*wsSub
	for k, nodeSubs := range h.subs {
		if k.Owner == owner {
			for _, s := range nodeSubs {
				victims = append(victims, s)
			}
			delete(h.subs, k)
		}
	}
	h.mu.Unlock()
	for _, s := range victims {
		s.close(statusCode)
	}
	return len(victims)
}

// ConnectedNodes returns all NodeKeys currently maintaining a live signaling WebSocket.
func (h *EmbeddedWSHub) ConnectedNodes() []ids.NodeKey {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]ids.NodeKey, 0, len(h.subs))
	for k, subs := range h.subs {
		if len(subs) > 0 {
			out = append(out, k)
		}
	}
	return out
}

// Handler returns the HTTP handler serving RFC 6455 WebSocket upgrades.
func (h *EmbeddedWSHub) Handler() http.Handler {
	return http.HandlerFunc(h.serveWS)
}

func (h *EmbeddedWSHub) serveWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok := extractWSToken(r)
	nodeKey, err := h.VerifyChannelToken(tok)
	if err != nil {
		http.Error(w, `{"code":"unauthenticated","message":"invalid signaling channel token"}`, http.StatusUnauthorized)
		return
	}

	if !isWSUpgradeRequest(r) {
		http.Error(w, "websocket upgrade required", http.StatusUpgradeRequired)
		return
	}
	wsKey := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if wsKey == "" {
		http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}

	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}

	sum := sha1.Sum([]byte(wsKey + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	handshake := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := rw.WriteString(handshake); err != nil {
		_ = conn.Close()
		return
	}
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return
	}

	sub := h.register(nodeKey, conn)
	defer func() {
		h.unregister(sub)
		sub.close(1000)
	}()

	// Read loop handles client pings, pongs, and close frames cleanly.
	reader := rw.Reader
	for {
		opcode, payload, err := readWSFrame(reader)
		if err != nil {
			return
		}
		switch opcode {
		case wsOpPing:
			if err := sub.writeFrame(wsOpPong, payload); err != nil {
				return
			}
		case wsOpClose:
			return
		case wsOpPong, wsOpText, wsOpBinary, wsOpContinuation:
			// Client-to-server signaling uses HTTP POST /devicenet/signal.
		}
	}
}

func (h *EmbeddedWSHub) register(node ids.NodeKey, conn net.Conn) *wsSub {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	sub := &wsSub{id: h.nextID, node: node, conn: conn}
	if h.subs[node] == nil {
		h.subs[node] = make(map[uint64]*wsSub)
	}
	h.subs[node][sub.id] = sub
	return sub
}

func (h *EmbeddedWSHub) unregister(sub *wsSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m, ok := h.subs[sub.node]; ok {
		delete(m, sub.id)
		if len(m) == 0 {
			delete(h.subs, sub.node)
		}
	}
}

func extractWSToken(r *http.Request) string {
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
		return q
	}
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	if proto := r.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
		for _, p := range strings.Split(proto, ",") {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, "token.") {
				return strings.TrimPrefix(p, "token.")
			}
		}
	}
	return ""
}

func isWSUpgradeRequest(r *http.Request) bool {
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

// writeWSFrame writes an unmasked RFC 6455 server->client frame.
func writeWSFrame(w io.Writer, opcode byte, payload []byte) error {
	var hdr [10]byte
	hdr[0] = 0x80 | (opcode & 0x0F)
	n := len(payload)
	var hdrLen int
	switch {
	case n < 126:
		hdr[1] = byte(n)
		hdrLen = 2
	case n <= 0xFFFF:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hdrLen = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hdrLen = 10
	}
	if _, err := w.Write(hdr[:hdrLen]); err != nil {
		return err
	}
	if n > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// readWSFrame reads a single RFC 6455 frame (supports masked client frames and unmasked server frames).
func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode := hdr[0] & 0x0F
	masked := (hdr[1] & 0x80) != 0
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	const maxFrameBytes = 4 << 20
	if length > maxFrameBytes {
		return 0, nil, errors.New("signal: ws frame exceeds max size")
	}
	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(r, maskKey[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}
	return opcode, payload, nil
}

// AppendTokenQuery returns wsURL with ?token=<tok> safely attached.
func AppendTokenQuery(wsURL, tok string) string {
	u, err := url.Parse(wsURL)
	if err != nil {
		return wsURL + "?token=" + url.QueryEscape(tok)
	}
	q := u.Query()
	q.Set("token", tok)
	u.RawQuery = q.Encode()
	return u.String()
}
