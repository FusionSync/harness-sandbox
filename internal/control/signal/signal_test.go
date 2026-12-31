package signal

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
)

func TestEmbeddedWSHubEndToEnd(t *testing.T) {
	hub, err := NewEmbeddedWSHub(WSHubConfig{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.Handler())
	defer srv.Close()
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")
	hub.SetPublicWSURL(wsBase)

	nodeKey := ids.NodeKey{Owner: ids.Owner{TenantID: "t1", UserID: "u1"}, NodeID: "desk-1"}
	wsURL, tok, _, err := hub.IssueChannelToken(context.Background(), nodeKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if wsURL != wsBase {
		t.Fatalf("unexpected wsURL %q", wsURL)
	}

	// Dial raw TCP and perform RFC 6455 client handshake.
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(srv.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, err = fmt.Fprintf(conn,
		"GET /?token=%s HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+
			"Sec-WebSocket-Version: 13\r\n\r\n", tok)
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("expected 101 Switching Protocols, got %q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}

	// Wait briefly until subscriber is registered.
	deadline := time.Now().Add(time.Second)
	for hub.SubscriberCount(nodeKey) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.SubscriberCount(nodeKey) != 1 {
		t.Fatalf("expected 1 subscriber, got %d", hub.SubscriberCount(nodeKey))
	}

	// Publish envelope and read it back over WS frame.
	want := Envelope{
		ID:      "sig-1",
		From:    ids.NodeKey{Owner: nodeKey.Owner, NodeID: "desk-2"},
		To:      nodeKey,
		Kind:    "offer",
		Payload: json.RawMessage(`{"sdp":"v=0"}`),
	}
	if err := hub.Publish(context.Background(), nodeKey, want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	op, payload, err := readWSFrame(br)
	if err != nil {
		t.Fatalf("readWSFrame: %v", err)
	}
	if op != wsOpText {
		t.Fatalf("expected text frame (1), got %d", op)
	}
	var got Envelope
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if got.ID != want.ID || got.Kind != "offer" || string(got.Payload) != `{"sdp":"v=0"}` {
		t.Fatalf("unexpected envelope: %+v", got)
	}
}
