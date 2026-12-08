package hostname

import (
	"net/netip"
	"slices"
	"strings"
)

// lanOnlySuffixes are the zones under which no name can be resolved through
// public DNS: .local is multicast DNS (RFC 6762), .home.arpa is reserved for
// home networks (RFC 8375), and .internal is reserved by ICANN for private use.
// A rebinding page's name has to be one its owner can publish, so none of
// these can be it.
var lanOnlySuffixes = []string{".local", ".home.arpa", ".internal"}

// privateTLDs are top-level labels that routers and home networks use and that
// are not delegated in the public root zone, so no outside party can publish a
// name under them. home, corp and mail are ones ICANN has declined to delegate;
// test, example, invalid and localhost are reserved by RFC 2606 and RFC 6761;
// lan, localdomain, intranet and private are simply undelegated conventions.
// The labels lanOnlySuffixes end in are left out: UnderPublicTLD asks that
// list itself, and a name under one of its zones never needs an entry.
var privateTLDs = map[string]bool{
	"lan": true, "home": true, "corp": true, "mail": true, "localdomain": true,
	"intranet": true, "private": true, "test": true, "example": true,
	"invalid": true, "localhost": true,
}

// Lower lowercases the ASCII letters in s and leaves every other byte as it
// is.
//
// Not strings.ToLower, and comparisons are not strings.EqualFold: Unicode case
// mapping turns U+212A KELVIN SIGN into k, so a Host spelling a configured
// name with one would be called that name while a resolver looks up a
// different one, and a configured entry holding one would become ASCII before
// internal/config could refuse it. A browser sends a name in ASCII, punycode
// for anything else, so ASCII is the only case that legitimately differs.
func Lower(s string) string {
	for i := 0; i < len(s); i++ {
		if 'A' <= s[i] && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// Normalize returns host in the spelling a configured name is stored and
// looked up in: one trailing root dot dropped and its ASCII letters
// lowercased, as Lower does it. That is the spelling internal/api reduces a
// request's Host to, so a name normalised here matches a request for it with
// a plain comparison.
//
// Nothing else is touched: surrounding space, a port or a second trailing dot
// is the caller's to trim or to refuse.
func Normalize(host string) string {
	return Lower(strings.TrimSuffix(host, "."))
}

// LANOnlySuffixes returns the zones LANOnly accepts every name under, each
// with its leading dot — .local, .home.arpa and .internal, in that order — for
// a caller that has to list them. internal/config's advice about an
// http.allowedHosts entry written as a suffix is the one that does.
//
// Each call returns a new slice, so nothing a caller does to the result can
// change the rule for anyone else.
func LANOnlySuffixes() []string {
	return slices.Clone(lanOnlySuffixes)
}

// LANOnly reports whether name, already lowercased and without its port, IPv6
// brackets or trailing root dot, is one public DNS could not have handed a
// browser: an IP address, localhost, a single label, or a name under one of
// LANOnlySuffixes.
//
// An address is safe because a browser never resolves one — the origin is the
// address itself, which a page on the internet cannot be served from while
// also naming this server. A single label is safe because no registrable name
// lacks a dot.
func LANOnly(name string) bool {
	if _, err := netip.ParseAddr(WithoutZone(name)); err == nil {
		return true
	}
	// Single labels are an accepted residual: a resolver's search suffix could
	// resolve one through someone else's zone. ADR 0017, Consequences.
	if name == "localhost" || !strings.Contains(name, ".") {
		return true
	}
	return underLANOnlySuffix(name)
}

// underLANOnlySuffix reports whether name ends in one of lanOnlySuffixes, dot
// included, so evil.notlocal is under none of them and neither is a zone's own
// apex, home.arpa.
func underLANOnlySuffix(name string) bool {
	return slices.ContainsFunc(lanOnlySuffixes, func(suffix string) bool {
		return strings.HasSuffix(name, suffix)
	})
}

// WithoutZone returns an IPv6 literal without its zone, or name unchanged when
// it is not one.
//
// The zone is dropped before an address is parsed because netip.ParseAddr
// refuses an empty one and the zone does not change which host is addressed.
// Only a name with a colon can be an IPv6 literal, so no other name loses
// anything after a %.
func WithoutZone(name string) string {
	if !strings.Contains(name, ":") {
		return name
	}
	address, _, _ := strings.Cut(name, "%")
	return address
}

// UnderPublicTLD reports whether host, an http.allowedHosts entry as
// internal/config normalised it, sits under a top-level domain an outside
// party can publish names in — the case where listing it reopens DNS
// rebinding for that name. That is every name with a dot that is neither
// under one of LANOnlySuffixes nor ends in one of privateTLDs. An address or
// a single label is never under a TLD at all.
func UnderPublicTLD(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	dot := strings.LastIndexByte(host, '.')
	if dot < 0 {
		return false
	}
	return !underLANOnlySuffix(host) && !privateTLDs[host[dot+1:]]
}
