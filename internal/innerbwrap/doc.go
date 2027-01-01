// Package innerbwrap is the pure argv-rewriting core of cmd/fusion-inner-bwrap.
//
// Responsibility: given a bwrap argv produced by an in-slot program for a nested
// sandbox, insert masking mounts immediately before the LAST "--" so inner
// child processes cannot read sensitive host/slot files or see /run/fusion.
//
// Red lines:
//   - standard library only; MUST NOT import any other internal package
//     (the wrapper binary must stay tiny and auditable);
//   - Rewrite is a pure function: no I/O, golden-tested in testdata/;
//   - never drop or reorder the caller's arguments; never emit mounts under /proc;
//   - on any doubt return an error (the binary then fails closed with "bwrap: ...").
package innerbwrap
