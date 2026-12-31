package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"gorm.io/datatypes"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	if pgDSN := os.Getenv("TEST_POSTGRES_DSN"); pgDSN != "" {
		db, err := Open(ctx, DBConfig{Driver: DriverPostgres, DSN: pgDSN, QuietLog: true})
		if err != nil {
			t.Fatalf("open test postgres: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	db, err := Open(ctx, DBConfig{Driver: DriverSQLite, DSN: ":memory:", QuietLog: true})
	if err != nil {
		t.Fatalf("open test sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestGooseMigrationsAnd6TableConstraints(t *testing.T) {
	db := openTestDB(t)
	g := db.GORM

	// 1. users: local user with password succeeds; external user with password MUST fail CHECK constraint!
	uname := "admin_" + NewUUIDv7().String()[:8]
	pw := "$2a$10$dummyhashvalue"
	localUser := User{
		AuthProvider: AuthProviderLocal,
		AuthSubject:  uname,
		Username:     &uname,
		PasswordHash: &pw,
		PlatformRole: PlatformRoleAdmin,
		DisplayName:  "Admin",
		Status:       UserStatusActive,
	}
	if err := g.Create(&localUser).Error; err != nil {
		t.Fatalf("create local user: %v", err)
	}

	badExtUser := User{
		AuthProvider: "oidc",
		AuthSubject:  "sub-" + NewUUIDv7().String(),
		PasswordHash: &pw, // forbidden by CHECK (auth_provider = 'local' OR password_hash IS NULL)
		PlatformRole: PlatformRoleMember,
		Status:       UserStatusActive,
	}
	if err := g.Create(&badExtUser).Error; err == nil {
		t.Fatal("expected CHECK constraint failure when external user sets password_hash")
	}

	goodExtUser := User{
		AuthProvider: "oidc",
		AuthSubject:  "sub-" + NewUUIDv7().String(),
		PlatformRole: PlatformRoleMember,
		DisplayName:  "OIDC User",
		Status:       UserStatusActive,
	}
	if err := g.Create(&goodExtUser).Error; err != nil {
		t.Fatalf("create external user: %v", err)
	}

	// 2. nodes: 32-byte Ed25519 key succeeds; wrong key length fails; archive keeps row.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	node := Node{
		DeviceNetID:  "dn_" + NewUUIDv7().String()[:16],
		PublicKey:    pub,
		OwnerID:      localUser.ID,
		DisplayName:  "Test Node",
		Capabilities: datatypes.JSON([]byte(`["dsh-v2"]`)),
		Status:       NodeStatusActive,
	}
	if err := g.Create(&node).Error; err != nil {
		t.Fatalf("create node: %v", err)
	}
	badNode := Node{
		DeviceNetID: "dn_bad_" + NewUUIDv7().String()[:8],
		PublicKey:   []byte("too-short"),
		OwnerID:     localUser.ID,
		Status:      NodeStatusActive,
	}
	if err := g.Create(&badNode).Error; err == nil {
		t.Fatal("expected CHECK constraint failure for non-32-byte public_key")
	}
	if err := g.Model(&node).Update("status", NodeStatusArchived).Error; err != nil {
		t.Fatalf("archive node: %v", err)
	}

	// 3. relay_endpoints: encrypted auth_config roundtrip
	cipher, err := NewAuthConfigCipher([]byte("test-key"))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := cipher.Encrypt([]byte(`{"secret":"turn-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	relay := RelayEndpoint{
		Name:       "Primary TURN",
		Kind:       RelayKindTURN,
		Endpoint:   "turn:turn-" + NewUUIDv7().String()[:8] + ".example.com:3478",
		Region:     "us-east",
		AuthConfig: enc,
		Weight:     100,
		Enabled:    true,
	}
	if err := g.Create(&relay).Error; err != nil {
		t.Fatalf("create relay: %v", err)
	}
	dec, err := cipher.Decrypt(relay.AuthConfig)
	if err != nil || string(dec) != `{"secret":"turn-secret"}` {
		t.Fatalf("decrypt auth_config failed: %q err=%v", string(dec), err)
	}

	// 4. connection_records: partitioned insert & query
	rtt := 12
	connRec := ConnectionRecord{
		StartedAt:    time.Now().UTC(),
		ConnectionID: "conn-" + NewUUIDv7().String(),
		SrcNodeID:    node.ID,
		SrcOwnerID:   localUser.ID,
		DstNodeID:    node.ID,
		DstOwnerID:   localUser.ID,
		Capability:   "dsh-v2",
		PathKind:     PathKindP2P,
		RTTMs:        &rtt,
		Status:       ConnStatusActive,
	}
	if err := g.Create(&connRec).Error; err != nil {
		t.Fatalf("create connection record: %v", err)
	}

	// 5. instances: zero FK to nodes — can link any node_id or nil, partial unique enforces 1:1 non-null.
	inst := Instance{
		OwnerID:      localUser.ID,
		NodeID:       &node.ID,
		Provider:     ProviderSandboxSlot,
		ProviderRef:  "sup-01/slot_0",
		DesiredState: DesiredRunning,
		Phase:        PhaseRunning,
		LeaseEpoch:   1,
	}
	if err := g.Create(&inst).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	// Duplicate non-null node_id MUST fail partial unique index!
	dupInst := Instance{
		OwnerID:      localUser.ID,
		NodeID:       &node.ID,
		Provider:     ProviderSandboxSlot,
		DesiredState: DesiredRunning,
		Phase:        PhasePending,
	}
	if err := g.Create(&dupInst).Error; err == nil {
		t.Fatal("expected partial unique index violation for duplicate instances.node_id")
	}

	// 6. policy_rules: open domain/action strings (e.g. dsh + route:terminal/*) + 7-col unique index.
	rule := PolicyRule{
		Source:       PolicySourceAdmin,
		Domain:       "dsh",
		SubjectType:  PolicySubjectUser,
		SubjectID:    goodExtUser.ID.String(),
		ResourceType: PolicyResourceNode,
		ResourceID:   node.ID.String(),
		Action:       "route:terminal/*",
		Effect:       PolicyEffectDeny,
		Conditions:   datatypes.JSON([]byte(`{"readonly":true}`)),
	}
	if err := g.Create(&rule).Error; err != nil {
		t.Fatalf("create policy rule: %v", err)
	}
	// Same 7-column key from different source ('owner') MUST succeed (cross-source isolated)!
	ownerRule := rule
	ownerRule.BaseModel = BaseModel{}
	ownerRule.Source = PolicySourceOwner
	ownerRule.Effect = PolicyEffectAllow
	if err := g.Create(&ownerRule).Error; err != nil {
		t.Fatalf("expected cross-source policy rule to succeed: %v", err)
	}
}
