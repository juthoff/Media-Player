package api

import (
	"net/http"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// GetHealth reports that the server is alive.
//
// It reads two fields of Server and touches nothing else: not the index, not
// the mount, not the network. That is the contract's requirement rather than an
// optimisation — a healthy response here means the process is up and serving,
// and deliberately does not mean the library is scanned or the NAS is
// reachable. The add-on supervisor probes this endpoint to decide whether to
// restart the container, so making it depend on the mount would turn a NAS
// reboot into a restart loop.
//
// It is one of the four operations the contract leaves unauthenticated, because
// the supervisor has no device token. The others are streamMedia, which carries
// its own signature, and the two pairing operations a device reaches before it
// has a token to send.
func (s *Server) GetHealth(w http.ResponseWriter, r *http.Request) {
	status := gen.HealthStatus{
		Status:        gen.Ok,
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
	}
	// Omitted rather than empty when the build has no version to report, which
	// is every build made outside a release pipeline.
	if s.version != "" {
		status.Version = &s.version
	}

	s.writeJSON(w, r, http.StatusOK, status)
}
