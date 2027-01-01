package proxy

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/slot"
)

type mockSlotMgr struct {
	sockPath string
	token    secret.Secret
	mode     southboundv1.Mode
}

func (m *mockSlotMgr) Ensure(context.Context, southboundv1.EnsureRequest) (slot.Slot, error) {
	return slot.Slot{}, nil
}
func (m *mockSlotMgr) Get(id string) (slot.Slot, bool) {
	if id != "sb1" {
		return slot.Slot{}, false
	}
	return slot.Slot{SandboxID: id, Mode: m.mode, State: southboundv1.SlotReady}, true
}
func (m *mockSlotMgr) List() []slot.Slot                                  { return nil }
func (m *mockSlotMgr) Drain(context.Context, string, time.Duration) error { return nil }
func (m *mockSlotMgr) Revoke(context.Context, string) error               { return nil }
func (m *mockSlotMgr) Control(string) (slot.ControlClient, error)         { return nil, slot.ErrNotFound }
func (m *mockSlotMgr) Capacity() southboundv1.Capacity                    { return southboundv1.Capacity{} }
func (m *mockSlotMgr) Transitions() <-chan slot.Transition                { return nil }
func (m *mockSlotMgr) Dialer(id string) (func(context.Context) (net.Conn, error), error) {
	if id != "sb1" {
		return nil, slot.ErrNotFound
	}
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", m.sockPath)
	}, nil
}
func (m *mockSlotMgr) GatekeeperToken(id string) (secret.Secret, error) {
	if id != "sb1" {
		return secret.Secret{}, slot.ErrNotFound
	}
	return m.token, nil
}

func startTestUDSBackend(t *testing.T, expectedToken string) (string, func()) {
	t.Helper()
	sockDir, err := os.MkdirTemp("/tmp", "hspx-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "gk.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("X-Harness-Spoof") != "" {
			http.Error(w, "header not stripped", http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Got-Role", r.Header.Get(HeaderRole))
		fmt.Fprintf(w, "hello:%s", r.URL.RawQuery)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		key := r.Header.Get("Sec-WebSocket-Key")
		h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		accept := base64.StdEncoding.EncodeToString(h[:])

		hj := w.(http.Hijacker)
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
		_ = rw.Flush()
		// Echo raw bytes back until closed.
		_, _ = io.Copy(conn, rw)
	})

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	return sockPath, func() {
		_ = srv.Close()
		_ = os.Remove(sockPath)
	}
}

func TestProxyHTTPStripAndWebSocketClose1008(t *testing.T) {
	rev := secret.NewRevealer()
	tok := rev.FromBytes([]byte("gk-slot-token-0123456789"))
	sockPath, stop := startTestUDSBackend(t, "gk-slot-token-0123456789")
	defer stop()

	p := New(&mockSlotMgr{
		sockPath: sockPath,
		token:    tok,
		mode:     southboundv1.ModeAutonomousAgent,
	})
	ts := httptest.NewServer(p.Handler())
	defer ts.Close()

	// 1. HTTP request: verify inbound Authorization, Cookie, X-Harness-Spoof are stripped
	// and gatekeeperToken + X-Harness-Role=app_locked are injected.
	req, _ := http.NewRequest("GET", ts.URL+"/v1/slots/sb1/proxy/echo?q=ok", nil)
	req.Header.Set("Authorization", "Bearer caller-secret")
	req.Header.Set("Cookie", "session=evil")
	req.Header.Set("X-Harness-Spoof", "admin")
	req.Header.Set("X-Harness-Role", "owner")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "hello:q=ok" {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
	if gotRole := resp.Header.Get("X-Got-Role"); gotRole != string(RoleAppLocked) {
		t.Fatalf("role = %q, want %q", gotRole, RoleAppLocked)
	}

	// 2. WebSocket Upgrade + bidirectional echo + CloseAll sends WS Close 1008!
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(ts.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial ts: %v", err)
	}
	defer conn.Close()

	upgradeReq := "GET /v1/slots/sb1/proxy/ws HTTP/1.1\r\n" +
		"Host: localhost\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(upgradeReq)); err != nil {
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

	// Bidirectional traffic works.
	if _, err := conn.Write([]byte("PING_FRAME")); err != nil {
		t.Fatal(err)
	}
	echoBuf := make([]byte, 10)
	if _, err := io.ReadFull(br, echoBuf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(echoBuf) != "PING_FRAME" {
		t.Fatalf("echo = %q", echoBuf)
	}

	if st := p.Stats("sb1"); st.LiveWS != 1 {
		t.Fatalf("expected LiveWS=1, got %+v", st)
	}

	// CloseAll must send RFC 6455 close code 1008 (0x88 0x02 0x03 0xF0) and cut the stream immediately.
	closed := p.CloseAll("sb1")
	if closed != 1 {
		t.Fatalf("CloseAll = %d, want 1", closed)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	closeFrame := make([]byte, 4)
	if _, err := io.ReadFull(br, closeFrame); err != nil {
		t.Fatalf("read WS close frame: %v", err)
	}
	if closeFrame[0] != 0x88 || closeFrame[1] != 0x02 || closeFrame[2] != 0x03 || closeFrame[3] != 0xF0 {
		t.Fatalf("unexpected WS close frame: %x (want 880203f0 = code 1008)", closeFrame)
	}
}
