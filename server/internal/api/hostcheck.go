package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/hostname"
)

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
	if hostname.LANOnly(name) {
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
// hostname.LANOnly parses past it. The lowercasing is hostname.Lower, the one
// New's hostname.Normalize brings each configured name to, so a name from
// here is looked up among them as it stands.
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
		name = hostname.Lower(host[1:end])
		_, err := netip.ParseAddr(hostname.WithoutZone(name))
		if err != nil || !strings.Contains(name, ":") {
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
	return hostname.Lower(name), true
}
