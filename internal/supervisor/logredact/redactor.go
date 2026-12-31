package logredact

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"sync"
)

type compiledRule struct {
	name string
	re   *regexp.Regexp
	repl []byte
}

// RegexpRedactor implements Redactor using compiled RE2 rules.
type RegexpRedactor struct {
	rules []compiledRule
}

// New compiles DefaultRules followed by any extra rules.
func New(extra ...Rule) (*RegexpRedactor, error) {
	all := make([]Rule, 0, len(DefaultRules)+len(extra))
	all = append(all, DefaultRules...)
	all = append(all, extra...)

	compiled := make([]compiledRule, 0, len(all))
	for _, r := range all {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("logredact: compile rule %q: %w", r.Name, err)
		}
		compiled = append(compiled, compiledRule{
			name: r.Name,
			re:   re,
			repl: []byte(r.Replacement),
		})
	}
	return &RegexpRedactor{rules: compiled}, nil
}

// NewDefault returns a Redactor initialized with DefaultRules.
func NewDefault() Redactor {
	r, err := New()
	if err != nil {
		panic(err)
	}
	return r
}

// Redact applies every redaction rule in order to line.
func (r *RegexpRedactor) Redact(line []byte) []byte {
	out := make([]byte, len(line))
	copy(out, line)
	for _, rule := range r.rules {
		out = rule.re.ReplaceAll(out, rule.repl)
	}
	return out
}

// Wrap returns an io.WriteCloser that buffers and redacts complete lines before writing to w.
func (r *RegexpRedactor) Wrap(w io.Writer) io.WriteCloser {
	return &lineWriter{
		redactor: r,
		dst:      w,
	}
}

type lineWriter struct {
	mu       sync.Mutex
	redactor *RegexpRedactor
	dst      io.Writer
	buf      bytes.Buffer
	closed   bool
}

func (lw *lineWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if lw.closed {
		return 0, io.ErrClosedPipe
	}
	lw.buf.Write(p)
	for {
		data := lw.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		line := make([]byte, idx+1)
		copy(line, data[:idx+1])
		lw.buf.Next(idx + 1)
		redacted := lw.redactor.Redact(line)
		if _, err := lw.dst.Write(redacted); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (lw *lineWriter) Close() error {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if lw.closed {
		return nil
	}
	lw.closed = true
	if lw.buf.Len() > 0 {
		rem := lw.redactor.Redact(lw.buf.Bytes())
		lw.buf.Reset()
		if _, err := lw.dst.Write(rem); err != nil {
			return err
		}
	}
	return nil
}
