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
// It is one of the four operations the contract leaves unauthenticated, because
// the supervisor has no device token. The others are streamMedia, which carries
// its own signature, and the two pairing operations a device reaches before it
// has a token to send.
//
// Being unauthenticated is why the body is a status and nothing else. Whatever
// this answers is answered to whoever can reach the port, and an exact build
// string is the first step in matching a published advisory to a host. The
// version and the uptime are on GetServerInfo below, behind the admin token.
func (s *Server) GetHealth(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, gen.HealthStatus{Status: gen.Ok})
}

// GetServerInfo reports which build is running and how long it has been up.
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
func (s *Server) GetServerInfo(w http.ResponseWriter, r *http.Request) {
	info := gen.ServerInfo{
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
	}
	// Omitted rather than empty when the build has no version to report, which
	// is every build made outside a release pipeline.
	if s.version != "" {
		info.Version = &s.version
	}

	s.writeJSON(w, r, http.StatusOK, info)
}
