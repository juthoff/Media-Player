package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// lanOnlySuffixes are the zones under which no name can be resolved through
// public DNS: .local is multicast DNS (RFC 6762), .home.arpa is reserved for
// home networks (RFC 8375), and .internal is reserved by ICANN for private use.
// A rebinding page's name has to be one its owner can publish, so none of
// these can be it.
var lanOnlySuffixes = []string{".local", ".home.arpa", ".internal"}

// checkHost refuses a request naming a host this server does not answer to,
// before anything else looks at it.
//
// This is the server's half of the LAN-only boundary (ADR 0006, ADR 0017). A
// page on the internet can re-point its own name at this server's address, and
// a browser then sends that page's requests here as same-origin and lets it
// read the answers. The name is the one thing such a request cannot change, so
// a name public DNS could have produced is refused with 421, ahead of the
// route, the credential and the pairing limits — a refused request reveals
// nothing about any of them and costs the caller nothing against them.
//
// r.Host is the name the request carries. net/http fills it from the request
// line when that is in absolute form and from the Host header otherwise, so it
// is the authority the client actually addressed.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.answersTo(r.Host) {
			s.misdirected(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// answersTo reports whether host, as a request carries it, names this server:
// a name public DNS could not have produced, or one the operator configured.
func (s *Server) answersTo(host string) bool {
	name, ok := hostName(host)
	if !ok {
		return false
	}
	if lanOnlyName(name) {
		return true
	}
	_, configured := s.allowedHosts[name]
	return configured
}

// hostName reduces a Host value to the name it carries: the port and any IPv6
// brackets removed, ASCII letters lowercased, and one trailing root dot
// dropped. ok is false for a value that names nothing — empty, a lone port, an
// unbalanced bracket, brackets around anything but an IPv6 address, a name
// with an empty label, or a zone outside brackets.
//
// An IPv6 literal keeps its zone, still percent-encoded as a URL carries it;
// lanOnlyName parses past it.
func hostName(host string) (name string, ok bool) {
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return "", false
		}
		rest := host[end+1:]
		if rest != "" && !strings.HasPrefix(rest, ":") {
			return "", false
		}
		// Brackets exist only to set an IPv6 literal apart from its port, so
		// anything else inside them is refused rather than judged as a name.
		name = asciiLower(host[1:end])
		if _, err := netip.ParseAddr(withoutZone(name)); err != nil || !strings.Contains(name, ":") {
			return "", false
		}
		return name, true
	}
	// A zone belongs to an IPv6 literal, which is always bracketed in a Host;
	// outside brackets a % would only let a name like evil.example%.local end
	// in a suffix it is not under.
	if strings.ContainsAny(host, "]%") {
		return "", false
	}

	name = host
	// SplitHostPort fails on a value with no port and on an unbracketed IPv6
	// literal; either way the whole value is the name.
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.TrimSuffix(name, ".")
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return "", false
	}
	return asciiLower(name), true
}

// lanOnlyName reports whether name, as hostName returns it, is one public DNS
// could not have handed a browser: an IP address, localhost, a single label,
// or a name under one of lanOnlySuffixes.
//
// An address is safe because a browser never resolves one — the origin is the
// address itself, which a page on the internet cannot be served from while
// also naming this server. A single label is safe because no registrable name
// lacks a dot.
func lanOnlyName(name string) bool {
	if _, err := netip.ParseAddr(withoutZone(name)); err == nil {
		return true
	}
	// Single labels are an accepted residual: a resolver's search suffix could
	// resolve one through someone else's zone. ADR 0017, Consequences.
	if name == "localhost" || !strings.Contains(name, ".") {
		return true
	}
	for _, suffix := range lanOnlySuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// withoutZone returns an IPv6 literal without its zone, or name unchanged when
// it is not one.
//
// The zone is dropped before an address is parsed because netip.ParseAddr
// refuses an empty one and the zone does not change which host is addressed.
// Only a name with a colon can be an IPv6 literal, so no other name loses
// anything after a %.
func withoutZone(name string) string {
	if !strings.Contains(name, ":") {
		return name
	}
	if zone := strings.IndexByte(name, '%'); zone >= 0 {
		return name[:zone]
	}
	return name
}

// asciiLower lowercases the ASCII letters in s and leaves every other byte as
// it is.
//
// Not strings.ToLower, and comparisons are not strings.EqualFold: Unicode case
// folding maps U+212A KELVIN SIGN to k, so a Host spelling a configured name
// with one would be called that name while a resolver looks up a different
// one. A browser sends a name in ASCII, punycode for anything else, so ASCII
// is the only case that legitimately differs.
//
// internal/config has its own copy, which normalises http.allowedHosts before
// New sees it; this package does not import config, so the two must be kept
// lowercasing the same bytes by hand. New normalises again regardless, since
// Options has callers that never went through config.
func asciiLower(s string) string {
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
