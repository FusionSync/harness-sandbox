package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/console"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
)

type apiMemMeshRepo struct {
	nodes map[ids.NodeKey]mesh.Node
}

func (m *apiMemMeshRepo) Get(_ context.Context, k ids.NodeKey) (mesh.Node, error) {
	n, ok := m.nodes[k]
	if !ok {
		return mesh.Node{}, mesh.ErrNotFound
	}
	return n, nil
}
func (m *apiMemMeshRepo) Put(_ context.Context, n mesh.Node) error {
	m.nodes[n.Key] = n
	return nil
}
func (m *apiMemMeshRepo) List(_ context.Context, owner ids.Owner, _ mesh.ListFilter) ([]mesh.Node, error) {
	var out []mesh.Node
	for k, n := range m.nodes {
		if k.Owner == owner {
			out = append(out, n)
		}
	}
	return out, nil
}
func (m *apiMemMeshRepo) Delete(_ context.Context, k ids.NodeKey) error {
	delete(m.nodes, k)
	return nil
}
func (m *apiMemMeshRepo) GetByExternalID(_ context.Context, tenant ids.TenantID, extID ids.ExternalID) (mesh.Node, error) {
	for k, n := range m.nodes {
		if k.Owner.TenantID == tenant && n.ExternalID == extID {
			return n, nil
		}
	}
	return mesh.Node{}, mesh.ErrNotFound
}
func (m *apiMemMeshRepo) GetByDeviceNetID(_ context.Context, dnID ids.DeviceNetID) (mesh.Node, error) {
	for _, n := range m.nodes {
		if n.DeviceNetID == dnID {
			return n, nil
		}
	}
	return mesh.Node{}, mesh.ErrNotFound
}
func (m *apiMemMeshRepo) ListByTenant(_ context.Context, tenant ids.TenantID) ([]mesh.Node, error) {
	var out []mesh.Node
	for k, n := range m.nodes {
		if k.Owner.TenantID == tenant {
			out = append(out, n)
		}
	}
	return out, nil
}
func (m *apiMemMeshRepo) BatchGet(_ context.Context, tenant ids.TenantID, owner *ids.Owner, q mesh.BatchQuery) ([]mesh.Node, error) {
	nSet := make(map[ids.NodeID]struct{}, len(q.NodeIDs))
	for _, id := range q.NodeIDs {
		nSet[id] = struct{}{}
	}
	eSet := make(map[ids.ExternalID]struct{}, len(q.ExternalIDs))
	for _, id := range q.ExternalIDs {
		eSet[id] = struct{}{}
	}
	var out []mesh.Node
	for k, n := range m.nodes {
		if tenant != "" && k.Owner.TenantID != tenant {
			continue
		}
		if owner != nil && k.Owner != *owner {
			continue
		}
		_, okN := nSet[k.NodeID]
		_, okE := eSet[n.ExternalID]
		if okN || (n.ExternalID != "" && okE) {
			out = append(out, n)
		}
	}
	return out, nil
}

type apiMemGrantRepo struct {
	grants map[string]grant.Grant
}

func (m *apiMemGrantRepo) Put(_ context.Context, g grant.Grant) error { m.grants[g.ID] = g; return nil }
func (m *apiMemGrantRepo) Delete(_ context.Context, id string) error {
	delete(m.grants, id)
	return nil
}
func (m *apiMemGrantRepo) ListByResource(_ context.Context, res ids.NodeKey) ([]grant.Grant, error) {
	var out []grant.Grant
	for _, g := range m.grants {
		if g.Resource == res {
			out = append(out, g)
		}
	}
	return out, nil
}
func (m *apiMemGrantRepo) ListByGrantee(_ context.Context, grantee ids.Owner) ([]grant.Grant, error) {
	var out []grant.Grant
	for _, g := range m.grants {
		if g.Grantee == grantee {
			out = append(out, g)
		}
	}
	return out, nil
}
func (m *apiMemGrantRepo) ListAll(_ context.Context) ([]grant.Grant, error) {
	out := make([]grant.Grant, 0, len(m.grants))
	for _, g := range m.grants {
		out = append(out, g)
	}
	return out, nil
}
func (m *apiMemGrantRepo) GetByExternalRef(_ context.Context, tenant ids.TenantID, ref string) (grant.Grant, error) {
	for _, g := range m.grants {
		if g.ExternalRef == ref && (g.CreatedBy.TenantID == tenant || g.Resource.Owner.TenantID == tenant || (g.Subject != nil && g.Subject.TenantID == tenant)) {
			return g, nil
		}
	}
	return grant.Grant{}, grant.ErrNotFound
}
func (m *apiMemGrantRepo) DeleteByExternalRef(_ context.Context, tenant ids.TenantID, ref string) error {
	for id, g := range m.grants {
		if g.ExternalRef == ref && (g.CreatedBy.TenantID == tenant || g.Resource.Owner.TenantID == tenant || (g.Subject != nil && g.Subject.TenantID == tenant)) {
			delete(m.grants, id)
		}
	}
	return nil
}
func (m *apiMemGrantRepo) DeleteByResource(_ context.Context, res ids.NodeKey) (int, error) {
	n := 0
	for id, g := range m.grants {
		if g.Resource == res || (g.Selector != nil && g.Selector.NodeKey == res) {
			delete(m.grants, id)
			n++
		}
	}
	return n, nil
}

func TestAPIPairingHealthMetricsAndGrantTicket(t *testing.T) {
	clk := clock.Real()
	rev := secret.NewRevealer()
	bp, err := auth.NewBuiltinProvider(auth.WithClock(clk), auth.WithRevealer(rev))
	if err != nil {
		t.Fatal(err)
	}
	userTok, err := bp.Issue(context.Background(), auth.Principal{
		TenantID: "t1", UserID: "alice", Subject: "alice", Roles: []string{auth.RoleUser},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	mRepo := &apiMemMeshRepo{nodes: make(map[ids.NodeKey]mesh.Node)}
	gRepo := &apiMemGrantRepo{grants: make(map[string]grant.Grant)}
	signer, err := grant.NewEd25519Signer(nil, nil, clk)
	if err != nil {
		t.Fatal(err)
	}
	grantSvc := grant.NewService(gRepo, signer, clk)
	meshReg := mesh.NewRegistry(mRepo, nil, lease.NewMemoryStore(clk), mesh.WithClock(clk), mesh.WithSharedNodeLister(grantSvc))
	hub, err := signal.NewEmbeddedWSHub(signal.WSHubConfig{Revealer: rev, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	router := signal.NewRouter(meshReg, hub, signal.WithClock(clk))
	reg := pkgmetrics.NewRegistry()
	reg.Gauge("harness_control_up", "Control plane liveness").Set(1, nil)

	srv := NewServer(Deps{
		Auth:    bp,
		Mesh:    meshReg,
		ICE:     ice.NewIssuer(ice.IssuerConfig{Clock: clk}),
		Grants:  grantSvc,
		Signal:  router,
		Hub:     hub,
		Scaler:  autoscale.NewCalculator(),
		Metrics: reg,
	}, WithPairing(bp), WithConsole(console.Handler()))

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz, /readyz, /metrics, /console.
	for _, path := range []string{"/healthz", "/readyz", "/metrics", "/v1/metrics", "/console", "/console/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: resp=%v err=%v", path, resp, err)
		}
		if strings.Contains(path, "metrics") {
			var buf bytes.Buffer
			_, _ = buf.ReadFrom(resp.Body)
			if !strings.Contains(buf.String(), "harness_control_up 1") {
				t.Fatalf("unexpected metrics body: %s", buf.String())
			}
		}
		resp.Body.Close()
	}

	// 2. Device pairing (--pair) start + exchange -> usable node JWT.
	reqStart, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/pair/start", bytes.NewReader([]byte(`{"ttlSeconds":120}`)))
	reqStart.Header.Set("Authorization", "Bearer "+userTok)
	respStart, err := http.DefaultClient.Do(reqStart)
	if err != nil || respStart.StatusCode != http.StatusOK {
		t.Fatalf("pair/start failed: resp=%v err=%v", respStart, err)
	}
	var startOut struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(respStart.Body).Decode(&startOut)
	respStart.Body.Close()
	if startOut.Code == "" {
		t.Fatal("expected non-empty pairing code")
	}

	exBody, _ := json.Marshal(map[string]any{"code": startOut.Code, "nodeId": "byo-server-1"})
	respEx, err := http.Post(ts.URL+"/v1/pair/exchange", "application/json", bytes.NewReader(exBody))
	if err != nil || respEx.StatusCode != http.StatusOK {
		t.Fatalf("pair/exchange failed: resp=%v err=%v", respEx, err)
	}
	var exOut struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(respEx.Body).Decode(&exOut)
	respEx.Body.Close()
	if exOut.Token == "" {
		t.Fatal("expected minted node token")
	}

	// Verify minted node token authenticates /v1/nodes.
	reqNodes, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/nodes", nil)
	reqNodes.Header.Set("Authorization", "Bearer "+exOut.Token)
	respNodes, err := http.DefaultClient.Do(reqNodes)
	if err != nil || respNodes.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/nodes with paired token failed: resp=%v err=%v", respNodes, err)
	}
	respNodes.Body.Close()

	// 3. Grant ticket issuance & Ed25519 verification.
	tBody, _ := json.Marshal(map[string]any{"nodeId": "byo-server-1", "sessionId": "s-1"})
	reqTicket, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/grants/ticket", bytes.NewReader(tBody))
	reqTicket.Header.Set("Authorization", "Bearer "+userTok)
	respTicket, err := http.DefaultClient.Do(reqTicket)
	if err != nil || respTicket.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/grants/ticket failed: resp=%v err=%v", respTicket, err)
	}
	var tOut struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(respTicket.Body).Decode(&tOut)
	respTicket.Body.Close()
	claims, err := signer.Verify(tOut.Ticket)
	if err != nil || claims.Role != grant.RoleOwner || claims.DecisionID == "" {
		t.Fatalf("verify issued ticket failed: claims=%+v err=%v", claims, err)
	}
}

func TestStage5APIBatchStatusBanDeleteTopologySimulatorAndKillSwitch(t *testing.T) {
	clk := clock.Real()
	rev := secret.NewRevealer()
	bp, err := auth.NewBuiltinProvider(auth.WithClock(clk), auth.WithRevealer(rev))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adminTok, _ := bp.Issue(ctx, auth.Principal{TenantID: "acme", UserID: "ops", Roles: []string{auth.RoleAdmin, auth.RoleService}}, time.Hour)
	aliceTok, _ := bp.Issue(ctx, auth.Principal{TenantID: "acme", UserID: "alice", Roles: []string{auth.RoleUser}}, time.Hour)
	bobTok, _ := bp.Issue(ctx, auth.Principal{
		TenantID: "acme", UserID: "bob", Roles: []string{auth.RoleUser}, Groups: []string{"team-eng"}, TokenID: "jti-bob-1",
	}, time.Hour)

	mRepo := &apiMemMeshRepo{nodes: make(map[ids.NodeKey]mesh.Node)}
	gRepo := &apiMemGrantRepo{grants: make(map[string]grant.Grant)}
	signer, _ := grant.NewEd25519Signer(nil, nil, clk)
	grantSvc := grant.NewService(gRepo, signer, clk)
	meshReg := mesh.NewRegistry(mRepo, nil, lease.NewMemoryStore(clk), mesh.WithClock(clk), mesh.WithSharedNodeLister(grantSvc))
	hub, _ := signal.NewEmbeddedWSHub(signal.WSHubConfig{Revealer: rev, Clock: clk})
	router := signal.NewRouter(meshReg, hub, signal.WithClock(clk))

	srv := NewServer(Deps{
		Auth:   bp,
		Mesh:   meshReg,
		ICE:    ice.NewIssuer(ice.IssuerConfig{Clock: clk}),
		Grants: grantSvc,
		Signal: router,
		Hub:    hub,
	}, WithConsole(console.Handler()))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	adminClient := controlv1.NewHTTPClient(ts.URL, controlv1.WithBearerToken(adminTok))
	aliceMesh := meshv1.NewHTTPClient(ts.URL, meshv1.PrefixV1, meshv1.WithBearerToken(aliceTok))

	// 1. Register Alice's node with ExternalID, Labels, Capabilities, and valid derived DeviceNetID.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dnID, _ := mesh.DeriveDeviceNetID(pub)
	ch, err := aliceMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: "gpu-node-1"})
	if err != nil {
		t.Fatalf("Challenge: %v", err)
	}
	nonce, _ := base64.StdEncoding.DecodeString(ch.Nonce)
	if _, err := aliceMesh.Register(ctx, meshv1.RegisterRequest{
		TerminalID:   "gpu-node-1",
		ExternalID:   "cmdb-gpu-01",
		DeviceNetID:  string(dnID),
		PublicKey:    base64.StdEncoding.EncodeToString(pub),
		Nonce:        ch.Nonce,
		Signature:    base64.StdEncoding.EncodeToString(ed25519.Sign(priv, nonce)),
		BootID:       "boot-1",
		Kind:         "byo_server",
		Capabilities: []string{"dsh.v2", "tcp"},
		Labels:       map[string]string{"env": "prod"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// 2. Batch status by externalId.
	batchRes, err := adminClient.BatchNodeStatus(ctx, controlv1.BatchNodeStatusRequest{
		ExternalIDs: []string{"cmdb-gpu-01", "cmdb-missing"},
	})
	if err != nil || len(batchRes.Nodes) != 1 || batchRes.Nodes[0].ExternalID != "cmdb-gpu-01" || len(batchRes.NotFoundExternalIDs) != 1 {
		t.Fatalf("BatchNodeStatus unexpected: %+v err=%v", batchRes, err)
	}

	// 3. Topology endpoint returns visible node.
	topo, err := adminClient.Topology(ctx)
	if err != nil || len(topo.Nodes) != 1 || topo.Nodes[0].NodeID != "gpu-node-1" {
		t.Fatalf("Topology unexpected: %+v err=%v", topo, err)
	}

	// 4. L2 idempotent PUT /v1/grants/by-ref/{ref} granting team-eng collaborator on label env=prod, then simulate!
	putBody, _ := json.Marshal(map[string]any{
		"subject":  map[string]any{"tenantId": "acme", "type": "group", "id": "team-eng"},
		"selector": map[string]any{"labels": map[string]string{"env": "prod"}},
		"preset":   "collaborator",
		"revision": 1,
	})
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/v1/grants/by-ref/crm-share-1", bytes.NewReader(putBody))
	putReq.Header.Set("Authorization", "Bearer "+adminTok)
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /v1/grants/by-ref failed: resp=%v err=%v", putResp, err)
	}
	putResp.Body.Close()

	simAllow, err := adminClient.SimulatePolicy(ctx, controlv1.PolicySimulateRequest{
		Principal:  &controlv1.PolicySimulatePrincipal{TenantID: "acme", UserID: "bob", Groups: []string{"team-eng"}},
		ExternalID: "cmdb-gpu-01",
		Capability: "files.write",
		Protocol:   "dsh.v2",
	})
	if err != nil || !simAllow.Allowed || simAllow.Preset != "collaborator" || simAllow.AllowTerminal {
		t.Fatalf("SimulatePolicy allow unexpected: %+v err=%v", simAllow, err)
	}
	simDenyTerm, err := adminClient.SimulatePolicy(ctx, controlv1.PolicySimulateRequest{
		Principal:  &controlv1.PolicySimulatePrincipal{TenantID: "acme", UserID: "bob", Groups: []string{"team-eng"}},
		ExternalID: "cmdb-gpu-01",
		Capability: "terminal.exec",
	})
	if err != nil || simDenyTerm.Allowed {
		t.Fatalf("SimulatePolicy terminal.exec should be denied for collaborator: %+v err=%v", simDenyTerm, err)
	}

	// 5. Sub-2s Kill Switch revokes Bob's unexpired JWT immediately!
	revRes, err := adminClient.RevokePrincipal(ctx, "bob", controlv1.PrincipalRevokeRequest{
		TenantID: "acme",
		JTI:      "jti-bob-1",
		Reason:   "offboarding",
	})
	if err != nil || !revRes.OK {
		t.Fatalf("RevokePrincipal failed: %+v err=%v", revRes, err)
	}
	bobReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/nodes", nil)
	bobReq.Header.Set("Authorization", "Bearer "+bobTok)
	bobResp, err := http.DefaultClient.Do(bobReq)
	if err != nil || bobResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected revoked Bob JWT to return 401 immediately, got resp=%v err=%v", bobResp, err)
	}
	bobResp.Body.Close()

	// 6. Ban by externalId rejects Challenge immediately; Delete by externalId removes node & grants.
	banReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/nodes/by-external/cmdb-gpu-01/ban", nil)
	banReq.Header.Set("Authorization", "Bearer "+adminTok)
	banResp, err := http.DefaultClient.Do(banReq)
	if err != nil || banResp.StatusCode != http.StatusOK {
		t.Fatalf("POST ban by-external failed: resp=%v err=%v", banResp, err)
	}
	banResp.Body.Close()

	if _, err := aliceMesh.Challenge(ctx, meshv1.ChallengeRequest{TerminalID: "gpu-node-1"}); err == nil {
		t.Fatal("expected Challenge to fail for banned node")
	}

	if err := adminClient.DeleteNodeByExternalID(ctx, "cmdb-gpu-01"); err != nil {
		t.Fatalf("DeleteNodeByExternalID failed: %v", err)
	}
	if _, err := adminClient.GetNodeByExternalID(ctx, "cmdb-gpu-01"); err == nil {
		t.Fatal("expected 404 after DeleteNodeByExternalID")
	}
}
