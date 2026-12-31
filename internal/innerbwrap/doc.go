// Package innerbwrap is the pure argv-rewriting core of cmd/harness-inner-bwrap
// (docs/architecture/08 §1.4, Stage 2A).
//
// Responsibility: given the bwrap argv DSH produced for its inner Agent
// sandbox, insert masking mounts immediately before the LAST "--" so the
// Agent cannot read the DSH credential store or see /run/harness.
//
// Red lines:
//   - standard library only; MUST NOT import any other internal package
//     (the wrapper binary must stay tiny and auditable);
//   - Rewrite is a pure function: no I/O, golden-tested in testdata/;
//   - never drop or reorder DSH's own arguments; never emit mounts under /proc;
//   - on any doubt return an error (the binary then fails closed with "bwrap: ...").
package innerbwrap
