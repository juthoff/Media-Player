// Package hostname holds the rules for the name a request addresses the server
// by: the spelling two names are compared in, the zones public DNS cannot
// answer for, and which configured names sit under a top-level domain it can.
//
// Three packages ask them, and a fourth borrows the spelling (see below).
// internal/api reduces a request's Host to a name, answers a LAN-only one
// without configuration and looks any other up among the configured names
// (ADR 0017). internal/config brings each
// http.allowedHosts entry to the same spelling before the server is built,
// and names the LAN-only zones in the advice for an entry that needs none.
// cmd/mediaserver warns at boot about a configured name under a public
// top-level domain. The rules live here so the three cannot drift apart: a
// configuration that accepted a spelling the host check refuses would lock
// the operator out by the very name they added. It is a leaf, importing
// nothing internal, because api.Options carries no dependency on
// internal/config and internal/config has no business importing the HTTP
// layer.
//
// # The spelling
//
// A name is compared with its ASCII letters lowercased and one trailing root
// dot dropped (Normalize). Lowercasing is ASCII-only on purpose (Lower): a
// browser sends a name in ASCII, punycode for anything else, and Unicode case
// mapping would turn a different name into a configured one.
//
// internal/scanner folds file names by Lower too, for the same reason one
// step removed (#90): the poster, sidecar, subtitle and media-extension names
// it recognises are ASCII, and Unicode case mapping would take a look-alike
// such as a Kelvin sign for one of their letters.
//
// # The zones
//
// A name under .local, .home.arpa or .internal is one no outside party can
// publish, so LANOnly accepts it beside an address, localhost and a single
// label. The list is LANOnlySuffixes, and UnderPublicTLD reads the same one,
// so a name the host check answers without an entry is never one the boot
// warning reports.
//
// # Not covered
//
// Taking a name out of a Host header — the port, the brackets around an IPv6
// literal, the shapes that name nothing — is internal/api's, which is the
// only package handed one. Whether a configured entry is a well-formed name
// at all is internal/config's.
package hostname
