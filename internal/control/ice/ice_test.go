package ice

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

func TestCOTURNCredentialGenerationAndVerify(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	fakeClk := clock.NewFake(now)
	rev := secret.NewRevealer()
	rawSecret := []byte("coturn-shared-auth-secret-xyz")

	iss := NewIssuer(IssuerConfig{
		TURNURLs: []string{
			"stun:stun.harness.local:3478",
			"turn:turn.harness.local:3478?transport=udp",
			"turns:turn.harness.local:5349?transport=tcp",
		},
		Relays: []RelayService{
			{ID: "relay-1", Multiaddrs: []string{"/dns4/relay.harness.local/tcp/443/wss/p2p/12D3KooWRelay1"}},
		},
		SecretSource: NewStaticSecretSource(rev.FromBytes(rawSecret), "k1"),
		Clock:        fakeClk,
		DefaultTTL:   time.Hour,
	})

	servers, err := iss.ICEServers(context.Background(), "node-42", time.Hour)
	if err != nil {
		t.Fatalf("ICEServers: %v", err)
	}
	if len(servers) != 2 {
		t.Fatalf("expected 2 server entries (STUN + TURN), got %d", len(servers))
	}
	if servers[0].Username != "" || len(servers[0].URLs) != 1 {
		t.Fatalf("unexpected STUN entry: %+v", servers[0])
	}
	turn := servers[1]
	if !strings.HasSuffix(turn.Username, ":node-42") {
		t.Fatalf("expected '<exp>:node-42', got %q", turn.Username)
	}
	if !VerifyTURNCredential(rawSecret, turn.Username, turn.Credential, now) {
		t.Fatalf("TURN HMAC-SHA1 credential failed verification: %+v", turn)
	}
	if VerifyTURNCredential(rawSecret, turn.Username, turn.Credential, now.Add(2*time.Hour)) {
		t.Fatal("expected expired TURN credential to fail verification")
	}

	relays, err := iss.Relays(context.Background(), "node-42")
	if err != nil || len(relays) != 1 || relays[0].ID != "relay-1" {
		t.Fatalf("unexpected relays: %+v err=%v", relays, err)
	}
}
