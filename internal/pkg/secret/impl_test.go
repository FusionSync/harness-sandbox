package secret

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestSecretRedaction(t *testing.T) {
	rev := NewRevealer()
	raw := []byte("super-secret-value-12345")
	s := rev.FromBytes(raw)
	raw[0] = 'X' // ensure defensive copy

	if got := fmt.Sprintf("%s", s); got != Redacted {
		t.Fatalf("%%s = %q, want %q", got, Redacted)
	}
	if got := fmt.Sprintf("%v", s); got != Redacted {
		t.Fatalf("%%v = %q, want %q", got, Redacted)
	}
	if got := fmt.Sprintf("%#v", s); got != Redacted {
		t.Fatalf("%%#v = %q, want %q", got, Redacted)
	}
	if got := fmt.Sprintf("%q", s); got != `"`+Redacted+`"` {
		t.Fatalf("%%q = %q", got)
	}

	b, err := json.Marshal(struct {
		Tok Secret `json:"tok"`
	}{Tok: s})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(b), "super-secret") {
		t.Fatalf("json leaked secret: %s", b)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	logger.Info("check", "token", s)
	if strings.Contains(buf.String(), "super-secret") {
		t.Fatalf("slog leaked secret: %s", buf.String())
	}

	revealed := rev.Reveal(s)
	if string(revealed) != "super-secret-value-12345" {
		t.Fatalf("revealed = %q", revealed)
	}
	revealed[0] = 'Y'
	if string(rev.Reveal(s)) != "super-secret-value-12345" {
		t.Fatalf("mutating revealed slice mutated Secret")
	}
}

func TestGeneratorAndEqual(t *testing.T) {
	gen := NewGenerator()
	rev := NewRevealer()

	s1, err := gen.Generate(context.Background(), DefaultTokenBytes)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	s2, err := gen.Generate(context.Background(), DefaultTokenBytes)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if s1.IsZero() || s1.Len() != DefaultTokenBytes*2 {
		t.Fatalf("unexpected generated len %d", s1.Len())
	}
	if s1.Equal(s2) {
		t.Fatalf("two random secrets collided")
	}
	if !s1.Equal(rev.FromBytes(rev.Reveal(s1))) {
		t.Fatalf("Equal failed for identical secret")
	}
	if !s1.EqualBytes(rev.Reveal(s1)) {
		t.Fatalf("EqualBytes failed for matching bytes")
	}
	if s1.EqualBytes([]byte("wrong")) {
		t.Fatalf("EqualBytes returned true for wrong bytes")
	}

	if _, err := gen.Generate(context.Background(), 0); err == nil {
		t.Fatalf("expected error for zero length")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := gen.Generate(ctx, DefaultTokenBytes); err == nil {
		t.Fatalf("expected error for cancelled context")
	}
}
