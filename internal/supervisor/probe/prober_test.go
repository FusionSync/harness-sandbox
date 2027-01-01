package probe

import (
	"testing"

	southboundv1 "github.com/FusionSync/harness-control/pkg/southbound/v1"
	"github.com/harness-sandbox/harness-sandbox/internal/supervisor/config"
)

func TestDerivePolicies(t *testing.T) {
	cfg := config.Defaults()

	// Full nested bwrap without cgroup -> L1 + R2, both modes allowed.
	res := Derive(cfg, Capabilities{
		UserNS:      true,
		FreshProc:   true,
		NestedBwrap: true,
		Pasta:       true,
	}, false)
	if res.Level != southboundv1.IsolationL1 || res.Tier != TierR2 {
		t.Fatalf("got level=%q tier=%q", res.Level, res.Tier)
	}
	if !IsModeAllowed(res, southboundv1.ModeAutonomousAgent) || !IsModeAllowed(res, southboundv1.ModeCloudHost) {
		t.Fatalf("expected both modes allowed, got %v", res.AllowedModes)
	}
	if !res.NetnsAvailable {
		t.Fatal("expected NetnsAvailable=true")
	}

	// With cgroup writable -> L1+ and R1.
	resR1 := Derive(cfg, Capabilities{
		UserNS:         true,
		FreshProc:      true,
		NestedBwrap:    true,
		CgroupWritable: true,
	}, false)
	if resR1.Level != southboundv1.IsolationL1Plus || resR1.Tier != TierR1 {
		t.Fatalf("got level=%q tier=%q", resR1.Level, resR1.Tier)
	}

	// No bwrap + no fallback -> fail-closed for ALL modes.
	resClosed := Derive(cfg, Capabilities{LandlockABI: 3}, false)
	if len(resClosed.AllowedModes) != 0 {
		t.Fatalf("expected fail-closed (no allowed modes), got %v", resClosed.AllowedModes)
	}
	if len(resClosed.Reasons) == 0 {
		t.Fatal("expected failure reasons")
	}

	// Fallback enabled + landlock -> cloud_host only, autonomous_agent STILL rejected!
	cfgFallback := cfg
	cfgFallback.AllowLandlockFallback = true
	resFB := Derive(cfgFallback, Capabilities{LandlockABI: 3}, false)
	if resFB.Level != southboundv1.IsolationL3 {
		t.Fatalf("expected L3, got %q", resFB.Level)
	}
	if !IsModeAllowed(resFB, southboundv1.ModeCloudHost) {
		t.Fatal("expected cloud_host allowed under fallback")
	}
	if IsModeAllowed(resFB, southboundv1.ModeAutonomousAgent) {
		t.Fatal("autonomous_agent MUST be rejected under L3 fallback")
	}
}
