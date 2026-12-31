package logredact

import "io"

// Rule is one redaction pattern (Go RE2 syntax). Matches are replaced by Replacement.
type Rule struct {
	Name        string
	Pattern     string
	Replacement string
}

// DefaultRules is the frozen minimum rule set.
var DefaultRules = []Rule{
	{Name: "query-token", Pattern: `(?i)(token=)[^&\s"']+`, Replacement: "${1}[REDACTED]"},
	{Name: "bearer", Pattern: `(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`, Replacement: "${1}[REDACTED]"},
	{Name: "cookie", Pattern: `(?i)(cookie:\s*)[^\r\n]+`, Replacement: "${1}[REDACTED]"},
	{Name: "dsh-auth-cookie", Pattern: `(dsh-auth-[A-Za-z0-9_-]*=)[^;\s]+`, Replacement: "${1}[REDACTED]"},
}

// Redactor scrubs byte streams line by line.
type Redactor interface {
	Redact(line []byte) []byte
	// Wrap returns a writer that redacts complete lines before writing to w.
	Wrap(w io.Writer) io.WriteCloser
}
