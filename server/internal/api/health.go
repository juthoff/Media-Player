package api

import (
	"net/http"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// GetHealth reports that the server is alive.
//
// It reads no field of Server at all and touches nothing else: not the index,
// not the mount, not the network. That is the contract's requirement rather than
// an optimisation — a healthy response here means the process is up and serving,
// and deliberately does not mean the library is scanned or the NAS is reachable.
// The add-on supervisor probes this endpoint to decide whether to restart the
// container, so making it depend on the mount would turn a NAS reboot into a
// restart loop.
//
// It is one of the five operations the contract leaves unauthenticated, because
// the supervisor has no device token. The others are streamMedia and getImage,
// each of which carries a credential in its URL rather than in a header — a
// signature for the first, a keyed HMAC of the id itself for the second (ADR
// 0010) — and the two pairing operations a device reaches before it has a token
// to send.
//
// Being unauthenticated is why the body is a status and nothing else. Whatever
// this answers is answered to whoever can reach the port, and an exact build
// string is the first step in matching a published advisory to a host. The
// version, the uptime and whether the server can sign a stream URL are on
// GetServerInfo below, behind the admin token.
func (s *Server) GetHealth(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, gen.HealthStatus{Status: gen.Ok})
}

// GetServerInfo reports which build is running, how long it has been up, and
// whether it can currently stream anything.
//
// The other half of GetHealth, kept next to it so that the line between them
// stays visible: neither reads the index or the mount, and what separates them
// is who may read the answer. Adding a field here is a decision about what an
// operator sees; adding one above is a decision about what the whole LAN sees.
//
// The admin token rather than a device token, and therefore a path under
// /api/v1/admin, which is what the middleware classifies on. A build string is
// operator-facing: it says what is deployed and, with the uptime beside it, how
// long that has been true.
//
// StreamingUnsigned reads Streamer.Unsigned rather than anything reachable
// from GetHealth, and that asymmetry is the point of issue #105: a server
// with no usable signing key still answers /healthz with 200, on purpose, so
// this is the only place a monitor can tell "up and cannot stream" from "up".
//
// UptimeSeconds is measured with s.now, which is time.Now outside a test, and
// floored at zero rather than reported as the subtraction gives it. That
// subtraction is immune to the wall clock stepping — a startedAt built from
// time.Now(), as the running server's always is, carries a monotonic reading,
// and Time.Sub subtracts monotonic readings when both sides have one, ignoring
// the wall clock entirely; connLimiterClockStart's own doc
// records the same guarantee for the same reason (#92). What can still go
// negative is startedAt itself losing that reading before it reaches here:
// Options.StartedAt is exported, and a Time decoded from JSON or YAML, or one
// that has been through UTC, Round or Truncate, carries no monotonic reading
// at all — nothing about that is a bug in the caller, only a shape the field
// happens to accept, so this floors the result rather than trusting every
// future caller to know the difference.
func (s *Server) GetServerInfo(w http.ResponseWriter, r *http.Request) {
	info := gen.ServerInfo{
		UptimeSeconds:     max(int64(s.now().Sub(s.startedAt)/time.Second), 0),
		StreamingUnsigned: s.stream.Unsigned(),
	}
	// Omitted rather than empty when the build has no version to report, which
	// is every build made outside a release pipeline.
	if s.version != "" {
		info.Version = &s.version
	}

	s.writeJSON(w, r, http.StatusOK, info)
}
