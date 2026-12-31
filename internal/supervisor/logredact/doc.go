// Package logredact scrubs slot stdout/stderr before it reaches the
// supervisor log (token=, Bearer, Cookie, dsh-auth-*, launch-token URLs).
// It is a safety net: overlay sets printUrl:false so tokens should never be
// printed in the first place. Layer L1 (leaf, standard library only).
package logredact
