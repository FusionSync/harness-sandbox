package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/grant"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	pkgmetrics "github.com/harness-sandbox/harness-sandbox/internal/pkg/metrics"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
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
	}, WithPairing(bp))

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz, /readyz, /metrics.
	for _, path := range []string{"/healthz", "/readyz", "/metrics", "/v1/metrics"} {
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
	if err != nil || claims.Role != grant.RoleOwner {
		t.Fatalf("verify issued ticket failed: claims=%+v err=%v", claims, err)
	}
}
