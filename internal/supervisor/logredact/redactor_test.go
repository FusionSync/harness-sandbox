package logredact

import (
	"bytes"
	"strings"
	"testing"
)

func TestRedactDefaultAndProfileRules(t *testing.T) {
	r, err := New(Rule{
		Name:        "app-auth-cookie",
		Pattern:     `(app-auth-[A-Za-z0-9_-]*=)[^;\s]+`,
		Replacement: "${1}[REDACTED]",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cases := []struct {
		in      string
		forbid  string
		contain string
	}{
		{"url=http://127.0.0.1:9999/?token=abc123XYZ&foo=1", "abc123XYZ", "token=[REDACTED]&foo=1"},
		{"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret", "eyJhbGciOiJIUzI1NiJ9", "Bearer [REDACTED]"},
		{"Cookie: session=topsecret; other=val\n", "topsecret", "Cookie: [REDACTED]"},
		{"set app-auth-main=deadbeef0123; Path=/", "deadbeef0123", "app-auth-main=[REDACTED]"},
	}

	for _, tc := range cases {
		got := string(r.Redact([]byte(tc.in)))
		if strings.Contains(got, tc.forbid) {
			t.Fatalf("leaked %q in %q", tc.forbid, got)
		}
		if !strings.Contains(got, tc.contain) {
			t.Fatalf("got %q, expected to contain %q", got, tc.contain)
		}
	}
}

func TestWrapStreamsLines(t *testing.T) {
	r := NewDefault()
	var out bytes.Buffer
	w := r.Wrap(&out)
	_, _ = w.Write([]byte("line1 Authorization: Bear"))
	_, _ = w.Write([]byte("er SECRET_TOK_1\nline2 token=SECRET_TOK_2"))
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got := out.String()
	if strings.Contains(got, "SECRET_TOK_1") || strings.Contains(got, "SECRET_TOK_2") {
		t.Fatalf("leaked secret in wrapped output: %q", got)
	}
	if !strings.Contains(got, "Bearer [REDACTED]\n") || !strings.Contains(got, "token=[REDACTED]") {
		t.Fatalf("unexpected wrapped output: %q", got)
	}
}
