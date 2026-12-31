package controlv1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPClientV2Routes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == RouteInstances:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(InstanceView{ID: "inst-1", Provider: "sandbox_slot", Phase: "suspended", LeaseEpoch: 1})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/instances/inst-1/start":
			_ = json.NewEncoder(w).Encode(InstanceView{ID: "inst-1", Provider: "sandbox_slot", Phase: "running", LeaseEpoch: 2})
		case r.Method == http.MethodGet && r.URL.Path == RouteNodes:
			_ = json.NewEncoder(w).Encode(map[string]any{"nodes": []NodeView{{ID: "node-1", Status: "active"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/nodes/node-1/archive":
			_ = json.NewEncoder(w).Encode(NodeView{ID: "node-1", Status: "archived"})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"nope"}`))
		}
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, WithBearerToken("tok"))
	ctx := context.Background()

	inst, err := c.CreateInstance(ctx, CreateInstanceRequest{Provider: "sandbox_slot"})
	if err != nil || inst.ID != "inst-1" {
		t.Fatalf("CreateInstance: %+v err=%v", inst, err)
	}
	started, err := c.StartInstance(ctx, "inst-1")
	if err != nil || started.Phase != "running" || started.LeaseEpoch != 2 {
		t.Fatalf("StartInstance: %+v err=%v", started, err)
	}
	nodes, err := c.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].ID != "node-1" {
		t.Fatalf("ListNodes: %+v err=%v", nodes, err)
	}
	archived, err := c.ArchiveNode(ctx, "node-1")
	if err != nil || archived.Status != "archived" {
		t.Fatalf("ArchiveNode: %+v err=%v", archived, err)
	}
	if got := c.TunnelBase("inst-1"); got != srv.URL+"/v1/instances/inst-1/proxy" {
		t.Fatalf("unexpected TunnelBase: %s", got)
	}
}
