package signal

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// ErrChannelUnauthorized is returned when a signaling WS channel token is invalid or expired.
var ErrChannelUnauthorized = errors.New("signal: invalid or expired channel token")

// Envelope is one real-time signaling message pushed over WebSocket to a node.
type Envelope struct {
	From         string          `json:"from"`
	To           string          `json:"to"`
	TargetBootID string          `json:"targetBootId,omitempty"`
	Kind         string          `json:"kind"`
	Payload      json.RawMessage `json:"payload"`
	CreatedAt    time.Time       `json:"createdAt"`
}

type channelClaims struct {
	NodeID  string `json:"nid"`
	OwnerID string `json:"oid"`
	jwt.RegisteredClaims
}

type wsClient struct {
	id      uint64
	nodeID  uuid.UUID
	ownerID uuid.UUID
	conn    *websocket.Conn
	wmu     sync.Mutex
	closed  bool
}

func (c *wsClient) sendText(data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return errors.New("signal: ws closed")
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.conn.WriteMessage(websocket.TextMessage, data)
}

func (c *wsClient) closeWithCode(code int, reason string) {
	c.wmu.Lock()
	if c.closed {
		c.wmu.Unlock()
		return
	}
	c.closed = true
	if code > 0 {
		msg := websocket.FormatCloseMessage(code, reason)
		_ = c.conn.WriteControl(websocket.CloseMessage, msg, time.Now().Add(150*time.Millisecond))
	}
	c.wmu.Unlock()
	_ = c.conn.Close()
}

// Hub is a gorilla/websocket signaling hub with golang-jwt/jwt/v5 channel tokens.
type Hub struct {
	upgrader    websocket.Upgrader
	publicWSURL string
	signingKey  []byte
	clk         clock.Clock

	mu     sync.RWMutex
	nextID uint64
	subs   map[uuid.UUID]map[uint64]*wsClient
}

// NewHub constructs a gorilla/websocket signaling Hub.
func NewHub(publicWSURL string, signingKey []byte, clk clock.Clock) (*Hub, error) {
	if clk == nil {
		clk = clock.Real()
	}
	if len(signingKey) == 0 {
		signingKey = make([]byte, 32)
		if _, err := rand.Read(signingKey); err != nil {
			return nil, fmt.Errorf("signal: generate key: %w", err)
		}
	}
	if publicWSURL == "" {
		publicWSURL = "/v1/signal/ws"
	}
	return &Hub{
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     func(_ *http.Request) bool { return true },
		},
		publicWSURL: publicWSURL,
		signingKey:  append([]byte(nil), signingKey...),
		clk:         clk,
		subs:        make(map[uuid.UUID]map[uint64]*wsClient),
	}, nil
}

// SetPublicWSURL updates the advertised WebSocket URL.
func (h *Hub) SetPublicWSURL(u string) {
	h.mu.Lock()
	h.publicWSURL = u
	h.mu.Unlock()
}

// IssueChannelToken signs a channel JWT bound to nodeID and ownerID.
func (h *Hub) IssueChannelToken(nodeID, ownerID uuid.UUID, ttl time.Duration) (string, string, time.Time, error) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	now := h.clk.Now().UTC()
	exp := now.Add(ttl)
	claims := channelClaims{
		NodeID:  nodeID.String(),
		OwnerID: ownerID.String(),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   nodeID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(h.signingKey)
	if err != nil {
		return "", "", time.Time{}, err
	}
	h.mu.RLock()
	wsURL := h.publicWSURL
	h.mu.RUnlock()
	return wsURL, signed, exp, nil
}

// VerifyChannelToken validates a signaling channel JWT.
func (h *Hub) VerifyChannelToken(tok string) (uuid.UUID, uuid.UUID, error) {
	var claims channelClaims
	parsed, err := jwt.ParseWithClaims(strings.TrimSpace(tok), &claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected alg: %v", token.Header["alg"])
		}
		return h.signingKey, nil
	}, jwt.WithTimeFunc(func() time.Time { return h.clk.Now().UTC() }))
	if err != nil || !parsed.Valid {
		return uuid.Nil, uuid.Nil, ErrChannelUnauthorized
	}
	nid, err := uuid.Parse(claims.NodeID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrChannelUnauthorized
	}
	oid, _ := uuid.Parse(claims.OwnerID)
	return nid, oid, nil
}

// Publish pushes an Envelope JSON text frame to all active WebSocket connections for nodeID.
func (h *Hub) Publish(ctx context.Context, nodeID uuid.UUID, env Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if env.CreatedAt.IsZero() {
		env.CreatedAt = h.clk.Now().UTC()
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}

	h.mu.RLock()
	m := h.subs[nodeID]
	targets := make([]*wsClient, 0, len(m))
	for _, c := range m {
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	var failed []*wsClient
	for _, c := range targets {
		if err := c.sendText(data); err != nil {
			failed = append(failed, c)
		}
	}
	for _, c := range failed {
		h.unregister(c)
		c.closeWithCode(websocket.CloseGoingAway, "write_error")
	}
	return nil
}

// Disconnect closes all active signaling WS connections for nodeID (e.g. code 1008 on archive).
func (h *Hub) Disconnect(nodeID uuid.UUID, closeCode int) int {
	h.mu.Lock()
	m := h.subs[nodeID]
	delete(h.subs, nodeID)
	h.mu.Unlock()
	for _, c := range m {
		c.closeWithCode(closeCode, "disconnected")
	}
	return len(m)
}

// SubscriberCount reports live WebSocket connections for nodeID.
func (h *Hub) SubscriberCount(nodeID uuid.UUID) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs[nodeID])
}

// ServeHTTP handles GET /v1/signal/ws upgrades using gorilla/websocket.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok := extractToken(r)
	nodeID, ownerID, err := h.VerifyChannelToken(tok)
	if err != nil {
		http.Error(w, `{"code":"unauthenticated","message":"invalid signaling channel token"}`, http.StatusUnauthorized)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := h.register(nodeID, ownerID, conn)
	defer func() {
		h.unregister(client)
		client.closeWithCode(websocket.CloseNormalClosure, "")
	}()

	conn.SetPingHandler(func(appData string) error {
		client.wmu.Lock()
		defer client.wmu.Unlock()
		if client.closed {
			return nil
		}
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(5*time.Second))
	})

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (h *Hub) register(nodeID, ownerID uuid.UUID, conn *websocket.Conn) *wsClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	c := &wsClient{id: h.nextID, nodeID: nodeID, ownerID: ownerID, conn: conn}
	if h.subs[nodeID] == nil {
		h.subs[nodeID] = make(map[uint64]*wsClient)
	}
	h.subs[nodeID][c.id] = c
	return c
}

func (h *Hub) unregister(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m, ok := h.subs[c.nodeID]; ok {
		delete(m, c.id)
		if len(m) == 0 {
			delete(h.subs, c.nodeID)
		}
	}
}

func extractToken(r *http.Request) string {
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
