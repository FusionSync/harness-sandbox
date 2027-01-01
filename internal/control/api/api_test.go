package api_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	dshext "github.com/harness-sandbox/harness-sandbox/internal/control/extensions/dsh"
	ctli18n "github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

type testEnv struct {
	srv          *api.Server
	ts           *httptest.Server
	db           *store.DB
	redisMgr     *lease.RedisManager
	policyEngine *policy.Engine
	hosts        *instance.HostRegistry
}

type testEnvOptions struct {
	enableDSH bool
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvWithOptions(t, testEnvOptions{enableDSH: true})
}

func newTestEnvWithOptions(t *testing.T, opts testEnvOptions) *testEnv {
	t.Helper()
	ctx := context.Background()
	clk := clock.Real()

	var (
		db  *store.DB
		err error
	)
	if pgDSN := os.Getenv("TEST_POSTGRES_DSN"); pgDSN != "" {
		db, err = store.Open(ctx, store.DBConfig{Driver: store.DriverPostgres, DSN: pgDSN, QuietLog: true})
		if err != nil {
			t.Fatalf("open test postgres: %v", err)
		}
		// Clean tables for isolated test run on shared postgres test DB.
		for _, tbl := range []string{"policy_rules", "instances", "connection_records", "relay_endpoints", "nodes", "users"} {
			if err := db.GORM.Exec("DELETE FROM " + tbl).Error; err != nil {
				t.Fatalf("clean table %s: %v", tbl, err)
			}
		}
	} else {
		db, err = store.Open(ctx, store.DBConfig{Driver: store.DriverSQLite, DSN: ":memory:", QuietLog: true})
		if err != nil {
			t.Fatalf("open test sqlite: %v", err)
		}
	}
	t.Cleanup(func() { _ = db.Close() })

	memPresence := lease.NewMemoryPresence(clk)
	var (
		leaseStore    lease.Store         = lease.NewMemoryStore(clk)
		presenceStore lease.PresenceStore = memPresence
		pairingStore  lease.PairingStore  = memPresence
		redisMgr      *lease.RedisManager
	)
	if rURL := os.Getenv("TEST_REDIS_URL"); rURL != "" {
		redisMgr, err = lease.NewRedisManager(lease.RedisConfig{
			URL:       rURL,
			KeyPrefix: "htest_" + store.NewUUIDv7().String()[:8],
			Clock:     clk,
		})
		if err != nil {
			t.Fatalf("init test redis: %v", err)
		}
		if err := redisMgr.Ping(ctx); err != nil {
			t.Fatalf("ping test redis: %v", err)
		}
		t.Cleanup(func() { _ = redisMgr.Close() })
		leaseStore = redisMgr
		presenceStore = redisMgr
		pairingStore = redisMgr
	}

	authSvc, err := auth.NewService(auth.Config{
		DB:        db.GORM,
		JWTSecret: []byte("test-jwt-secret-32-bytes-minimum"),
		Pairing:   pairingStore,
		Clock:     clk,
	})
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := store.NewAuthConfigCipher([]byte("test-relay-key"))
	if err != nil {
		t.Fatal(err)
	}
	iceSvc, err := ice.NewService(db.GORM, cipher, time.Hour, clk)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := policy.NewTicketSigner(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	polEngine := policy.NewEngine(db.GORM, policy.NewRegistry(), signer, clk)
	i18nCat := ctli18n.NewCatalog()
	sigHub, err := signal.NewHub("/v1/signal/ws", []byte("test-signal-secret"), clk)
	if err != nil {
		t.Fatal(err)
	}
	meshSvc := mesh.NewService(db.GORM, presenceStore, polEngine, sigHub, clk)
	if err := meshSvc.RegisterPolicy(polEngine); err != nil {
		t.Fatal(err)
	}
	if err := instance.RegisterPolicy(polEngine); err != nil {
		t.Fatal(err)
	}
	hosts := instance.NewHostRegistry(clk)
	provReg := instance.NewProviderRegistry()
	if opts.enableDSH {
		if err := dshext.Register(dshext.Options{
			Policy:    polEngine,
			Providers: provReg,
			Hosts:     hosts,
			I18n:      i18nCat,
		}); err != nil {
			t.Fatal(err)
		}
	}
	instSvc := instance.NewService(instance.Config{
		DB:               db.GORM,
		Leases:           leaseStore,
		Hosts:            hosts,
		ProviderRegistry: provReg,
		Mesh:             meshSvc,
		Policy:           polEngine,
		Hub:              sigHub,
		Clock:            clk,
	})

	srv := api.NewServer(api.Deps{
		Auth:           authSvc,
		Mesh:           meshSvc,
		ICE:            iceSvc,
		Policy:         polEngine,
		Signal:         sigHub,
		Instances:      instSvc,
		Hosts:          hosts,
		I18n:           i18nCat,
		CompatPrefixes: []string{"/client"},
		Readiness: func(rctx context.Context) error {
			if err := db.Ping(rctx); err != nil {
				return err
			}
			if redisMgr != nil {
				return redisMgr.Ping(rctx)
			}
			return nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	sigHub.SetPublicWSURL("ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/signal/ws")

	return &testEnv{
		srv:          srv,
		ts:           ts,
		db:           db,
		redisMgr:     redisMgr,
		policyEngine: polEngine,
		hosts:        hosts,
	}
}

func doJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func registerTestNode(t *testing.T, baseURL, token, terminalID, instanceID string) (nodeID string, deviceNetID string, regResp meshv1.RegisterResponse) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dn, _, err := mesh.DeriveDeviceNetID(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	st, chMap := doJSON(t, http.MethodPost, baseURL+"/v1/mesh/devicenet/challenge", token, map[string]any{
		"terminal_id":   terminalID,
		"device_net_id": dn,
		"public_key":    pubB64,
	})
	if st != http.StatusOK {
		t.Fatalf("challenge status=%d body=%v", st, chMap)
	}
	nonceB64 := chMap["nonce"].(string)
	nonceBytes, _ := base64.StdEncoding.DecodeString(nonceB64)
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, nonceBytes))

	rawBody, _ := json.Marshal(map[string]any{
		"terminal_id":   terminalID,
		"instance_id":   instanceID,
		"device_net_id": dn,
		"public_key":    pubB64,
		"nonce":         nonceB64,
		"signature":     sigB64,
		"boot_id":       "boot-" + terminalID,
		"kind":          "desktop",
		"display_name":  "Device " + terminalID,
		"capabilities":  []string{"dsh-v2"},
	})
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/mesh/devicenet/register", bytes.NewReader(rawBody))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("register status=%v err=%v", resp.StatusCode, err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&regResp); err != nil {
		t.Fatal(err)
	}
	return regResp.NodeID, dn, regResp
}

func TestFullV2ControlPlaneLifecycleAndInvariants(t *testing.T) {
	env := newTestEnv(t)
	base := env.ts.URL

	// 0. Health & readiness
	st, _ := doJSON(t, http.MethodGet, base+"/healthz", "", nil)
	if st != http.StatusOK {
		t.Fatalf("healthz: %d", st)
	}
	st, _ = doJSON(t, http.MethodGet, base+"/readyz", "", nil)
	if st != http.StatusOK {
		t.Fatalf("readyz: %d", st)
	}

	// 1. Auth: setup-status -> setup -> 409 lock -> login -> me -> change password
	st, body := doJSON(t, http.MethodGet, base+"/v1/auth/setup-status", "", nil)
	if st != http.StatusOK || body["initialized"] != false {
		t.Fatalf("expected initialized=false before setup: %d %v", st, body)
	}
	st, setupResp := doJSON(t, http.MethodPost, base+"/v1/auth/setup", "", map[string]any{
		"username":    "rootadmin",
		"password":    "Secret123!",
		"displayName": "Root Admin",
	})
	if st != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", st, setupResp)
	}
	adminTok := setupResp["token"].(string)
	adminID := setupResp["user"].(map[string]any)["id"].(string)

	// Second setup MUST return 409 Conflict
	st, _ = doJSON(t, http.MethodPost, base+"/v1/auth/setup", "", map[string]any{
		"username": "second",
		"password": "Secret123!",
	})
	if st != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate setup, got %d", st)
	}

	// Login & change password
	st, loginResp := doJSON(t, http.MethodPost, base+"/v1/auth/login", "", map[string]any{
		"username": "rootadmin",
		"password": "Secret123!",
	})
	if st != http.StatusOK || loginResp["token"] == "" {
		t.Fatalf("login failed: %d %v", st, loginResp)
	}
	st, _ = doJSON(t, http.MethodPut, base+"/v1/auth/password", adminTok, map[string]any{
		"oldPassword": "Secret123!",
		"newPassword": "NewSecret456!",
	})
	if st != http.StatusOK {
		t.Fatalf("change password failed: %d", st)
	}
	st, _ = doJSON(t, http.MethodPost, base+"/v1/auth/login", "", map[string]any{
		"username": "rootadmin",
		"password": "NewSecret456!",
	})
	if st != http.StatusOK {
		t.Fatalf("login with new password failed: %d", st)
	}

	// 2. Users: create local member Bob, upsert external OIDC shadow user Carol, reject password reset for external user.
	st, bobUser := doJSON(t, http.MethodPost, base+"/v1/users", adminTok, map[string]any{
		"username":    "bob",
		"password":    "BobPass123!",
		"displayName": "Bob Member",
	})
	if st != http.StatusCreated {
		t.Fatalf("create bob failed: %d %v", st, bobUser)
	}
	bobID := bobUser["id"].(string)
	_, bobLogin := doJSON(t, http.MethodPost, base+"/v1/auth/login", "", map[string]any{
		"username": "bob",
		"password": "BobPass123!",
	})
	bobTok := bobLogin["token"].(string)

	st, extUser := doJSON(t, http.MethodPut, base+"/v1/users/external", adminTok, map[string]any{
		"authProvider": "oidc",
		"authSubject":  "oidc-sub-carol",
		"displayName":  "Carol External",
	})
	if st != http.StatusOK {
		t.Fatalf("upsert external user failed: %d %v", st, extUser)
	}
	carolID := extUser["id"].(string)
	// Idempotent upsert returns same UUID
	st, extUser2 := doJSON(t, http.MethodPut, base+"/v1/users/external", adminTok, map[string]any{
		"authProvider": "oidc",
		"authSubject":  "oidc-sub-carol",
		"displayName":  "Carol Updated",
	})
	if st != http.StatusOK || extUser2["id"].(string) != carolID {
		t.Fatalf("external user upsert not idempotent: %v vs %v", carolID, extUser2)
	}
	// Reset password on external user MUST fail 400
	st, _ = doJSON(t, http.MethodPost, base+"/v1/users/"+carolID+"/reset-password", adminTok, map[string]any{
		"newPassword": "CannotSetPassword123",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 when resetting password on external user, got %d", st)
	}

	// 3. Relays: create TURN (encrypted auth_config) + STUN + Relay -> verify dynamic ice_servers coturn HMAC-SHA1!
	st, relayResp := doJSON(t, http.MethodPost, base+"/v1/relays", adminTok, map[string]any{
		"name":     "Primary TURN",
		"kind":     "turn",
		"endpoint": "turn:turn.example.com:3478?transport=udp",
		"region":   "ap-east",
		"weight":   200,
		"authConfig": map[string]any{
			"sharedSecret": "super-coturn-secret",
		},
	})
	if st != http.StatusCreated || relayResp["hasAuthConfig"] != true {
		t.Fatalf("create turn relay failed: %d %v", st, relayResp)
	}
	if _, leaked := relayResp["authConfig"]; leaked {
		t.Fatal("relay response must NEVER leak plaintext authConfig")
	}

	// 4. Nodes + DeviceNet + WS Signaling + Archive (never hard delete)
	aliceNodeID, _, aliceReg := registerTestNode(t, base, adminTok, "alice-desk", "")
	if len(aliceReg.ICEServers) == 0 || aliceReg.ICEServers[0].Username == "" {
		t.Fatalf("expected dynamic TURN credentials from relay_endpoints: %+v", aliceReg.ICEServers)
	}
	if !ice.VerifyTURNCredential([]byte("super-coturn-secret"), aliceReg.ICEServers[0].Username, aliceReg.ICEServers[0].Credential, time.Now().UTC()) {
		t.Fatalf("coturn TURN HMAC-SHA1 verification failed for %+v", aliceReg.ICEServers[0])
	}
	bobNodeID, _, _ := registerTestNode(t, base, bobTok, "bob-desk", "")

	// Connect Alice to gorilla/websocket signaling hub
	wsConn, _, err := websocket.DefaultDialer.Dial(aliceReg.ControlPlane.WebsocketURL+"?token="+aliceReg.ControlPlane.Token, nil)
	if err != nil {
		t.Fatalf("dial signal ws: %v", err)
	}
	defer wsConn.Close()

	// 5. Policy Center: 4 Iron Laws + Source Priority + Dynamic DSH Capability Registry + Signed Ticket
	// Before any policy rule, Bob (non-owner) is DENIED signaling Alice's node (Iron Law #4)
	st, _ = doJSON(t, http.MethodPost, base+"/v1/mesh/devicenet/signal", bobTok, map[string]any{
		"from_terminal_id": "bob-desk",
		"to_terminal_id":   "alice-desk",
		"kind":             "offer",
		"payload":          map[string]string{"sdp": "denied"},
	})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 default deny before policy allow, got %d", st)
	}

	// Alice (owner) grants Bob mesh:connect
	st, allowRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "owner",
		"domain":       "mesh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "connect",
		"effect":       "allow",
	})
	if st != http.StatusOK {
		t.Fatalf("create owner allow rule failed: %d %v", st, allowRule)
	}

	// Now Bob CAN signal Alice, and Alice receives it live over gorilla/websocket!
	st, _ = doJSON(t, http.MethodPost, base+"/v1/mesh/devicenet/signal", bobTok, map[string]any{
		"from_terminal_id": "bob-desk",
		"to_terminal_id":   "alice-desk",
		"kind":             "offer",
		"payload":          map[string]string{"sdp": "allowed-offer"},
	})
	if st != http.StatusOK {
		t.Fatalf("expected 200 signal after allow policy, got %d", st)
	}
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msgBytes, err := wsConn.ReadMessage()
	if err != nil || !strings.Contains(string(msgBytes), "allowed-offer") {
		t.Fatalf("expected WS signal delivery, got %q err=%v", string(msgBytes), err)
	}

	// Admin creates a DENY rule with extra.reason -> Iron Law #2 (Deny ALWAYS overrides, even over owner allow!)
	st, denyRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "admin",
		"domain":       "mesh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "connect",
		"effect":       "deny",
		"extra":        map[string]any{"reason": "security_quarantine"},
	})
	if st != http.StatusOK {
		t.Fatalf("create admin deny rule failed: %d %v", st, denyRule)
	}
	denyRuleID := denyRule["id"].(string)

	// Bob (lower source) CANNOT delete admin's rule (403)!
	st, _ = doJSON(t, http.MethodDelete, base+"/v1/policies/"+denyRuleID, bobTok, nil)
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 when lower source tries to delete admin rule, got %d", st)
	}

	// Bob's signal is now denied with reason "security_quarantine"!
	st, errBody := doJSON(t, http.MethodPost, base+"/v1/mesh/devicenet/signal", bobTok, map[string]any{
		"from_terminal_id": "bob-desk",
		"to_terminal_id":   "alice-desk",
		"kind":             "offer",
		"payload":          map[string]string{"sdp": "blocked"},
	})
	if st != http.StatusForbidden || !strings.Contains(errBody["message"].(string), "security_quarantine") {
		t.Fatalf("expected 403 with security_quarantine reason, got %d %v", st, errBody)
	}

	// Dynamic Policy Capability Registration + Fine-Grained DSH Route Rules + Signed Ticket!
	st, capsBody := doJSON(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, nil)
	if st != http.StatusOK || len(capsBody["domains"].([]any)) < 3 {
		t.Fatalf("expected >=3 built-in domains (mesh, compute, dsh), got %d %v", st, capsBody)
	}
	// Register a new custom plugin domain dynamically at runtime!
	st, _ = doJSON(t, http.MethodPost, base+"/v1/policy/capabilities", adminTok, map[string]any{
		"domain":      "gpu_notebook",
		"description": "Custom GPU notebook plugin capabilities",
		"capabilities": []map[string]any{
			{"action": "kernel:execute", "description": "Execute notebook cells"},
		},
	})
	if st != http.StatusOK {
		t.Fatalf("dynamic capability registration failed: %d", st)
	}
	// Grant Bob DSH read-only file access with path restriction, but explicitly DENY terminal!
	_, _ = doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "owner",
		"domain":       "dsh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "route:sidebar/files/read",
		"effect":       "allow",
		"conditions":   map[string]any{"paths": []string{"/workspace/docs", "/workspace/src"}, "readonly": true},
	})
	_, _ = doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "external",
		"domain":       "dsh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "route:sidebar/files/read",
		"effect":       "allow",
		"conditions":   map[string]any{"paths": []string{"/workspace/docs/public"}},
	})
	_, _ = doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "admin",
		"domain":       "dsh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "route:terminal/*",
		"effect":       "deny",
		"extra":        map[string]any{"reason": "no_pty_for_guests"},
	})

	// Bob requests a signed DSH policy ticket for Alice's node -> verify EdDSA signature & strictest intersection!
	st, ticketResp := doJSON(t, http.MethodPost, base+"/v1/policy/ticket", bobTok, map[string]any{
		"nodeId":    aliceNodeID,
		"domain":    "dsh",
		"sessionId": "sess-99",
	})
	if st != http.StatusOK {
		t.Fatalf("issue policy ticket failed: %d %v", st, ticketResp)
	}
	claims, err := env.policyEngine.Signer().Verify(ticketResp["ticket"].(string))
	if err != nil {
		t.Fatalf("verify Ed25519 policy ticket failed: %v", err)
	}
	if claims.Domain != "dsh" || claims.IsOwner {
		t.Fatalf("unexpected ticket claims: %+v", claims)
	}
	// Strictest path intersection of [/workspace/docs, /workspace/src] ∩ [/workspace/docs/public] = [/workspace/docs/public]!
	if len(claims.Conditions.Paths) != 1 || claims.Conditions.Paths[0] != "/workspace/docs/public" {
		t.Fatalf("expected intersected path [/workspace/docs/public], got %+v", claims.Conditions.Paths)
	}
	if claims.Conditions.ReadOnly == nil || !*claims.Conditions.ReadOnly {
		t.Fatalf("expected intersected readonly=true, got %+v", claims.Conditions)
	}

	// 6. Real Connection Audit: both /v1/connections/report and /v1/mesh/devicenet/audit/report write to connection_records!
	rtt := 18
	st, connRec := doJSON(t, http.MethodPost, base+"/v1/connections/report", adminTok, map[string]any{
		"connectionId": "conn-audit-1",
		"srcNodeId":    bobNodeID,
		"srcOwnerId":   bobID,
		"dstNodeId":    aliceNodeID,
		"dstOwnerId":   adminID,
		"capability":   "dsh-v2",
		"pathKind":     "p2p",
		"rttMs":        rtt,
		"status":       "active",
	})
	if st != http.StatusCreated || connRec["connectionId"] != "conn-audit-1" {
		t.Fatalf("report connection failed: %d %v", st, connRec)
	}
	// Close it via DeviceNet wire audit/report!
	st, _ = doJSON(t, http.MethodPost, base+"/v1/mesh/devicenet/audit/report", adminTok, map[string]any{
		"terminal_id": "bob-desk",
		"event":       "connection_closed",
		"detail": map[string]any{
			"connection_id": "conn-audit-1",
			"close_reason":  "idle_timeout",
		},
	})
	if st != http.StatusOK {
		t.Fatalf("mesh audit report failed: %d", st)
	}
	st, connsResp := doJSON(t, http.MethodGet, base+"/v1/connections?status=closed&path_kind=p2p", adminTok, nil)
	if st != http.StatusOK || len(connsResp["connections"].([]any)) != 1 {
		t.Fatalf("expected 1 closed p2p connection record, got %d %v", st, connsResp)
	}

	// 7. Instances: create instance, register node carrying instance_id -> auto-backfills instances.node_id (zero DB FK!),
	// then DELETE instance -> archives the node (status='archived', row preserved!).
	st, instResp := doJSON(t, http.MethodPost, base+"/v1/instances", adminTok, map[string]any{
		"provider":     "sandbox_slot",
		"desiredState": "running",
		"spec": map[string]any{
			"limits":               map[string]any{"cpu_milli": 2000, "memory_mib": 2048, "pids": 512},
			"idle_suspend_seconds": 900,
		},
	})
	if st != http.StatusCreated {
		t.Fatalf("create instance failed: %d %v", st, instResp)
	}
	instID := instResp["id"].(string)

	// Register a node carrying instance_id -> automatically backfills instances.node_id!
	instNodeID, _, _ := registerTestNode(t, base, adminTok, "slot-term-1", instID)
	st, instCheck := doJSON(t, http.MethodGet, base+"/v1/instances/"+instID, adminTok, nil)
	if st != http.StatusOK || instCheck["nodeId"] != instNodeID {
		t.Fatalf("expected instances.node_id auto-backfilled to %s, got %d %v", instNodeID, st, instCheck)
	}

	// Delete instance -> must archive instNodeID (NOT hard delete!)
	st, _ = doJSON(t, http.MethodDelete, base+"/v1/instances/"+instID, adminTok, nil)
	if st != http.StatusOK {
		t.Fatalf("delete instance failed: %d", st)
	}
	st, archivedNode := doJSON(t, http.MethodGet, base+"/v1/nodes/"+instNodeID, adminTok, nil)
	if st != http.StatusOK || archivedNode["status"] != store.NodeStatusArchived {
		t.Fatalf("expected node %s to be preserved with status='archived', got %d %v", instNodeID, st, archivedNode)
	}

	// Also test explicit POST /v1/nodes/:id/archive preserves row and refuses re-registration!
	st, archAlice := doJSON(t, http.MethodPost, base+"/v1/nodes/"+aliceNodeID+"/archive", adminTok, nil)
	if st != http.StatusOK || archAlice["status"] != store.NodeStatusArchived {
		t.Fatalf("archive alice node failed: %d %v", st, archAlice)
	}
	// Reserved provider returns 501 cleanly
	st, k8sInst := doJSON(t, http.MethodPost, base+"/v1/instances", adminTok, map[string]any{
		"provider": "k8s_container",
	})
	if st != http.StatusCreated {
		t.Fatalf("create k8s_container instance failed: %d", st)
	}
	st, _ = doJSON(t, http.MethodPost, base+"/v1/instances/"+k8sInst["id"].(string)+"/start", adminTok, nil)
	if st != http.StatusNotImplemented {
		t.Fatalf("expected 501 for reserved k8s_container provider start, got %d", st)
	}

	// Verify UUIDv7 format on generated IDs
	if parsed, err := uuid.Parse(aliceNodeID); err != nil || parsed.Version() != 7 {
		t.Fatalf("expected UUIDv7 for node id %q, got version %v", aliceNodeID, parsed.Version())
	}
}

func TestEmbeddedConsoleServingAndAPIIsolation(t *testing.T) {
	env := newTestEnv(t)
	base := env.ts.URL

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// GET / redirects to /console/
	resp, err := noRedirect.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/console/" {
		t.Fatalf("GET / expected 302 -> /console/, got %d loc=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// GET /console/ returns embedded index.html
	resp, err = http.Get(base + "/console/")
	if err != nil {
		t.Fatal(err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), `<div id="root"></div>`) {
		t.Fatalf("GET /console/ unexpected status=%d body=%q", resp.StatusCode, string(htmlBytes))
	}

	// GET /console/nodes SPA fallback returns 200 index.html
	resp, err = http.Get(base + "/console/nodes")
	if err != nil {
		t.Fatal(err)
	}
	spaBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(spaBytes), `<div id="root"></div>`) {
		t.Fatalf("GET /console/nodes expected 200 SPA index.html, got %d", resp.StatusCode)
	}

	// Embedded JS and CSS assets return 200
	assetRe := regexp.MustCompile(`(?:src|href)="(/console/assets/[^"]+)"`)
	matches := assetRe.FindAllStringSubmatch(string(htmlBytes), -1)
	if len(matches) < 2 {
		t.Fatalf("expected embedded JS & CSS references in /console/ HTML, got %d", len(matches))
	}
	for _, m := range matches {
		ar, err := http.Get(base + m[1])
		if err != nil {
			t.Fatal(err)
		}
		ab, _ := io.ReadAll(ar.Body)
		ar.Body.Close()
		if ar.StatusCode != http.StatusOK || len(ab) == 0 {
			t.Fatalf("GET %s expected 200 non-empty asset, got %d len=%d", m[1], ar.StatusCode, len(ab))
		}
	}

	// Ensure /v1/*, /healthz, /readyz remain unaffected
	st, _ := doJSON(t, http.MethodGet, base+"/healthz", "", nil)
	if st != http.StatusOK {
		t.Fatalf("healthz status=%d", st)
	}
	st, _ = doJSON(t, http.MethodGet, base+"/readyz", "", nil)
	if st != http.StatusOK {
		t.Fatalf("readyz status=%d", st)
	}
	st, setupStatus := doJSON(t, http.MethodGet, base+"/v1/auth/setup-status", "", nil)
	if st != http.StatusOK || setupStatus["initialized"] != false {
		t.Fatalf("setup-status unexpected: %d %v", st, setupStatus)
	}
}

func TestPolicyRulePatchLifecycleAndGuards(t *testing.T) {
	env := newTestEnv(t)
	base := env.ts.URL

	// Setup admin + member Bob
	st, setupResp := doJSON(t, http.MethodPost, base+"/v1/auth/setup", "", map[string]any{
		"username":    "policyadmin",
		"password":    "Secret123!",
		"displayName": "Policy Admin",
	})
	if st != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", st, setupResp)
	}
	adminTok := setupResp["token"].(string)

	st, bobUser := doJSON(t, http.MethodPost, base+"/v1/users", adminTok, map[string]any{
		"username":    "policybob",
		"password":    "BobPass123!",
		"displayName": "Policy Bob",
	})
	if st != http.StatusCreated {
		t.Fatalf("create bob failed: %d %v", st, bobUser)
	}
	bobID := bobUser["id"].(string)
	_, bobLogin := doJSON(t, http.MethodPost, base+"/v1/auth/login", "", map[string]any{
		"username": "policybob",
		"password": "BobPass123!",
	})
	bobTok := bobLogin["token"].(string)

	aliceNodeID, _, _ := registerTestNode(t, base, adminTok, "patch-alice-node", "")
	bobNodeID, _, _ := registerTestNode(t, base, bobTok, "patch-bob-node", "")

	// 1. Admin creates an admin rule with expiration
	expStr := time.Now().UTC().Add(4 * time.Hour).Format(time.RFC3339)
	st, adminRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "admin",
		"domain":       "mesh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "connect",
		"effect":       "allow",
		"expiresAt":    expStr,
	})
	if st != http.StatusOK {
		t.Fatalf("create admin rule failed: %d %v", st, adminRule)
	}
	adminRuleID := adminRule["id"].(string)

	// 2. Non-admin (owner) CANNOT patch an admin rule -> 403 Forbidden
	st, _ = doJSON(t, http.MethodPatch, base+"/v1/policies/"+adminRuleID, bobTok, map[string]any{
		"effect": "deny",
	})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 when member patches admin rule, got %d", st)
	}

	// 3. Admin creates an external rule on Bob's node -> Bob CANNOT patch external rule (50 > 10) -> 403
	st, extRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "external",
		"domain":       "mesh",
		"subjectType":  "any",
		"subjectId":    "*",
		"resourceType": "node",
		"resourceId":   bobNodeID,
		"action":       "signal",
		"effect":       "allow",
	})
	if st != http.StatusOK {
		t.Fatalf("create external rule failed: %d %v", st, extRule)
	}
	st, _ = doJSON(t, http.MethodPatch, base+"/v1/policies/"+extRule["id"].(string), bobTok, map[string]any{
		"effect": "deny",
	})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 when member patches external rule, got %d", st)
	}

	// 4. Admin updates adminRule: changes domain/action/effect/conditions/extra and clears expiresAt=null
	st, patched := doJSON(t, http.MethodPatch, base+"/v1/policies/"+adminRuleID, adminTok, map[string]any{
		"domain":     "dsh",
		"action":     "route:sidebar/files/read",
		"effect":     "deny",
		"conditions": map[string]any{"paths": []string{"/workspace/docs"}, "readonly": true},
		"expiresAt":  nil,
		"extra":      map[string]any{"reason": "updated_restriction"},
	})
	if st != http.StatusOK {
		t.Fatalf("admin PATCH rule failed: %d %v", st, patched)
	}
	if patched["domain"] != "dsh" || patched["action"] != "route:sidebar/files/read" || patched["effect"] != "deny" {
		t.Fatalf("unexpected patched fields: %v", patched)
	}
	if _, hasExp := patched["expiresAt"]; hasExp && patched["expiresAt"] != nil {
		t.Fatalf("expected expiresAt cleared to null/omitted, got %v", patched["expiresAt"])
	}
	extraMap, _ := patched["extra"].(map[string]any)
	if extraMap["reason"] != "updated_restriction" {
		t.Fatalf("expected updated extra.reason, got %v", extraMap)
	}

	// 5. Unique 7-column key conflict returns 409 Conflict
	st, secondRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "admin",
		"domain":       "dsh",
		"subjectType":  "user",
		"subjectId":    bobID,
		"resourceType": "node",
		"resourceId":   aliceNodeID,
		"action":       "route:terminal/*",
		"effect":       "allow",
	})
	if st != http.StatusOK {
		t.Fatalf("create second rule failed: %d %v", st, secondRule)
	}
	st, _ = doJSON(t, http.MethodPatch, base+"/v1/policies/"+secondRule["id"].(string), adminTok, map[string]any{
		"action": "route:sidebar/files/read",
	})
	if st != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on 7-column key collision, got %d", st)
	}

	// 6. Member CAN create and edit their own owner rule on their own node, but CANNOT retarget it to Alice's node
	st, bobRule := doJSON(t, http.MethodPost, base+"/v1/policies", bobTok, map[string]any{
		"source":       "owner",
		"domain":       "mesh",
		"subjectType":  "any",
		"subjectId":    "*",
		"resourceType": "node",
		"resourceId":   bobNodeID,
		"action":       "connect",
		"effect":       "deny",
		"extra":        map[string]any{"reason": "paused"},
	})
	if st != http.StatusOK {
		t.Fatalf("bob create owner rule failed: %d %v", st, bobRule)
	}
	bobRuleID := bobRule["id"].(string)

	st, bobPatched := doJSON(t, http.MethodPatch, base+"/v1/policies/"+bobRuleID, bobTok, map[string]any{
		"effect": "allow",
		"extra":  map[string]any{},
	})
	if st != http.StatusOK || bobPatched["effect"] != "allow" {
		t.Fatalf("bob patch own rule failed: %d %v", st, bobPatched)
	}

	st, _ = doJSON(t, http.MethodPatch, base+"/v1/policies/"+bobRuleID, bobTok, map[string]any{
		"resourceId": aliceNodeID,
	})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 when member retargets rule to another user's node, got %d", st)
	}

	// 7. Unknown rule UUID returns 404
	st, _ = doJSON(t, http.MethodPatch, base+"/v1/policies/"+uuid.New().String(), adminTok, map[string]any{
		"effect": "deny",
	})
	if st != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown policy rule id, got %d", st)
	}
}

func TestDSHExtensionDisabledBareBaseAndDynamicRegistration(t *testing.T) {
	env := newTestEnvWithOptions(t, testEnvOptions{enableDSH: false})
	base := env.ts.URL

	st, setupResp := doJSON(t, http.MethodPost, base+"/v1/auth/setup", "", map[string]any{
		"username":    "bareadmin",
		"password":    "Secret123!",
		"displayName": "Bare Admin",
	})
	if st != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", st, setupResp)
	}
	adminTok := setupResp["token"].(string)

	st, guestUser := doJSON(t, http.MethodPost, base+"/v1/users", adminTok, map[string]any{
		"username":    "bareguest",
		"password":    "GuestPass123!",
		"displayName": "Bare Guest",
	})
	if st != http.StatusCreated {
		t.Fatalf("create guest failed: %d %v", st, guestUser)
	}
	guestID := guestUser["id"].(string)
	_, guestLogin := doJSON(t, http.MethodPost, base+"/v1/auth/login", "", map[string]any{
		"username": "bareguest",
		"password": "GuestPass123!",
	})
	guestTok := guestLogin["token"].(string)

	// 1. Bare base exposes ONLY mesh and compute (0 dsh).
	st, capsBody := doJSON(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, nil)
	if st != http.StatusOK {
		t.Fatalf("list capabilities: %d %v", st, capsBody)
	}
	rawDomains := capsBody["domains"].([]any)
	domainNames := make([]string, 0, len(rawDomains))
	for _, item := range rawDomains {
		domainNames = append(domainNames, item.(map[string]any)["domain"].(string))
	}
	if len(domainNames) != 2 || domainNames[0] != "compute" || domainNames[1] != "mesh" {
		t.Fatalf("expected ONLY [compute mesh] when DSH extension disabled, got %v", domainNames)
	}

	// 2. Creating sandbox_slot instance fails cleanly (400) because DSH extension is disabled.
	st, errBody := doJSON(t, http.MethodPost, base+"/v1/instances", adminTok, map[string]any{
		"provider": "sandbox_slot",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 when sandbox_slot provider is disabled, got %d %v", st, errBody)
	}

	// 3. Register a node and verify POST /v1/policy/ticket rejects missing/empty domain with HTTP 400!
	nodeID, _, _ := registerTestNode(t, base, adminTok, "bare-node-1", "")
	st, missingDom := doJSON(t, http.MethodPost, base+"/v1/policy/ticket", adminTok, map[string]any{
		"nodeId": nodeID,
	})
	if st != http.StatusBadRequest || missingDom["code"] != "validation_error" {
		t.Fatalf("expected 400 validation_error when domain omitted on ticket, got %d %v", st, missingDom)
	}

	// 4. Dynamically register "dsh" via POST /v1/policy/capabilities (twice to verify idempotency!).
	dshSpec := map[string]any{
		"domain":      "dsh",
		"description": "Dynamically registered DSH Gatekeeper capabilities",
		"capabilities": []map[string]any{
			{"action": "*", "label": "Full DSH Access", "conditions": []string{"paths", "readonly", "session_id"}},
			{"action": "route:sidebar/files/read", "label": "Read Files", "conditions": []string{"paths", "readonly"}},
			{"action": "route:terminal/*", "label": "Terminals", "conditions": []string{"paths"}},
		},
	}
	for i := 0; i < 2; i++ {
		st, regResp := doJSON(t, http.MethodPost, base+"/v1/policy/capabilities", adminTok, dshSpec)
		if st != http.StatusOK || regResp["domain"] != "dsh" {
			t.Fatalf("dynamic dsh registration attempt %d failed: %d %v", i+1, st, regResp)
		}
	}

	// Now GET /v1/policy/capabilities includes dsh!
	st, capsAfter := doJSON(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, nil)
	if st != http.StatusOK || len(capsAfter["domains"].([]any)) != 3 {
		t.Fatalf("expected 3 domains after dynamic dsh registration, got %d %v", st, capsAfter)
	}

	// 5. Create dsh rule + issue signed Ed25519 ticket using generic base evaluator (no Go DomainHandler).
	st, ruleResp := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "owner",
		"domain":       "dsh",
		"subjectType":  "user",
		"subjectId":    guestID,
		"resourceType": "node",
		"resourceId":   nodeID,
		"action":       "route:sidebar/files/read",
		"effect":       "allow",
		"conditions":   map[string]any{"paths": []string{"/workspace/docs"}, "readonly": true},
	})
	if st != http.StatusOK {
		t.Fatalf("create dynamic dsh rule failed: %d %v", st, ruleResp)
	}

	st, ticketResp := doJSON(t, http.MethodPost, base+"/v1/policy/ticket", guestTok, map[string]any{
		"nodeId": nodeID,
		"domain": "dsh",
	})
	if st != http.StatusOK {
		t.Fatalf("issue ticket for dynamically registered dsh domain failed: %d %v", st, ticketResp)
	}
	claims, err := env.policyEngine.Signer().Verify(ticketResp["ticket"].(string))
	if err != nil {
		t.Fatalf("verify ticket: %v", err)
	}
	if claims.Domain != "dsh" || len(claims.Allow) != 1 || claims.Allow[0] != "route:sidebar/files/read" {
		t.Fatalf("unexpected ticket claims on dynamic dsh domain: %+v", claims)
	}
	// Because the Go DSH extension is disabled, no Go DomainHandler ran EnrichTicket.
	if len(claims.DomainClaims) != 0 {
		t.Fatalf("expected no Go extension domain_claims when DSH extension disabled, got %+v", claims.DomainClaims)
	}
}

func TestDSHExtensionEnabledTicketEnrichmentAndValidation(t *testing.T) {
	env := newTestEnvWithOptions(t, testEnvOptions{enableDSH: true})
	base := env.ts.URL

	st, setupResp := doJSON(t, http.MethodPost, base+"/v1/auth/setup", "", map[string]any{
		"username":    "dshadmin",
		"password":    "Secret123!",
		"displayName": "DSH Admin",
	})
	if st != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", st, setupResp)
	}
	adminTok := setupResp["token"].(string)
	nodeID, _, _ := registerTestNode(t, base, adminTok, "dsh-node-1", "")

	// ValidateRule rejects invalid dsh action via HTTP 400.
	st, badRule := doJSON(t, http.MethodPost, base+"/v1/policies", adminTok, map[string]any{
		"source":       "admin",
		"domain":       "dsh",
		"subjectType":  "any",
		"subjectId":    "*",
		"resourceType": "node",
		"resourceId":   nodeID,
		"action":       "not_a_route",
		"effect":       "allow",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 from dshDomainHandler.ValidateRule, got %d %v", st, badRule)
	}

	// Ticket issued with DSH extension enabled carries enriched domain_claims verified under Ed25519.
	st, ticketResp := doJSON(t, http.MethodPost, base+"/v1/policy/ticket", adminTok, map[string]any{
		"nodeId": nodeID,
		"domain": "dsh",
	})
	if st != http.StatusOK {
		t.Fatalf("issue dsh ticket failed: %d %v", st, ticketResp)
	}
	claims, err := env.policyEngine.Signer().Verify(ticketResp["ticket"].(string))
	if err != nil {
		t.Fatalf("verify ticket: %v", err)
	}
	if claims.DomainClaims["pep"] != "dsh-gatekeeper" || claims.DomainClaims["role"] != "owner" || claims.DomainClaims["scope"] != "full" {
		t.Fatalf("expected enriched DSH domain_claims, got %+v", claims.DomainClaims)
	}
}
