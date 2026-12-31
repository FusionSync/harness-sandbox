package ids

import (
	"strings"
	"testing"
)

func TestValidateIDs(t *testing.T) {
	if err := ValidateSandboxID("host_t1_u42_env7"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, bad := range []SandboxID{"", "../escape", "a/b", ".hidden", "has space", SandboxID(strings.Repeat("a", MaxIDLength+1))} {
		if err := ValidateSandboxID(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}

	k, err := ParseNodeKey("t1/u42/node-1")
	if err != nil {
		t.Fatalf("ParseNodeKey: %v", err)
	}
	if k.String() != "t1/u42/node-1" {
		t.Fatalf("got %q", k.String())
	}
	if _, err := ParseNodeKey("bad/key"); err == nil {
		t.Fatal("expected error for malformed node key")
	}

	if err := ValidateExternalID("asset:prod-gpu-01"); err != nil {
		t.Fatalf("ValidateExternalID valid: %v", err)
	}
	for _, bad := range []ExternalID{"", "../escape", "a/b", ".hidden", "has space", ExternalID(strings.Repeat("x", MaxIDLength+1))} {
		if err := ValidateExternalID(bad); err == nil {
			t.Fatalf("expected error for externalId %q", bad)
		}
	}
}
