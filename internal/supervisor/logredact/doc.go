// Package logredact scrubs slot stdout/stderr before it reaches the
// supervisor log (token=, Bearer, Cookie, plus any extra rules declared by the
// active runtime profile). Layer L1 (leaf, standard library only).
package logredact
