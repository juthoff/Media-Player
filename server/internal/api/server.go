package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// Scanner is the part of internal/scanner the two admin operations drive.
//
// It is an interface rather than *scanner.Scanner because every branch those
// handlers have is a sentinel Start returns — a scan already running, a library
// the index does not hold, a server on its way down — and reaching all three
// through the real type would mean a real mount, a real ffprobe and a race with
// a background goroutine for each one.
type Scanner interface {
	// Start admits a scan and returns without waiting for it, or refuses it.
	Start(ctx context.Context, req scanner.Request) (scanner.Status, error)
	// Status reports the run in flight, or the most recent one.
	Status() scanner.Status
}

// Server implements the generated HTTP surface.
//
// It is safe for concurrent use. Every field is set once by New and never
// written again, which is what lets net/http run its handlers on a goroutine
// per request without any locking here; a mutable field added later would
// break that silently. The two dependencies below are themselves safe for
// concurrent use: storage.DB is a pair of pools, and the scanner guards its run
// state with a mutex.
type Server struct {
	// logger records requests and panics.
	logger *slog.Logger
	// db is the index every library operation reads and progress is written to.
	//
	// GetHealth deliberately does not touch it. The contract requires /healthz
	// to answer whether or not the index is reachable, because the add-on
	// supervisor probes it to decide the container is alive — an answer that
	// depended on a query would turn a slow disk into a restart loop.
	db *storage.DB
	// scan is what the admin operations trigger and report on.
	scan Scanner
	// version is the build's version string, empty for a build made outside a
	// release pipeline.
	version string
	// startedAt is when the process began serving, which is what the health
	// response reports an uptime against.
	startedAt time.Time
}

// Options configures New.
type Options struct {
	// Logger receives request and panic records. Required.
	Logger *slog.Logger
	// DB is the open index. Required.
	DB *storage.DB
	// Scanner is what the admin operations drive. Required.
	Scanner Scanner
	// Version is reported by the health endpoint. An empty value is omitted
	// from the response, which is what the contract specifies for a build with
	// no version to report.
	Version string
	// StartedAt is the instant uptime is measured from. Zero means now.
	StartedAt time.Time
}

// Compile-time proof that every operation in the contract has a handler. When
// the contract grows an operation, this is what fails first, and it fails at
// build time rather than on the first request to the missing route.
var _ gen.ServerInterface = (*Server)(nil)

// New returns a Server ready to serve.
//
// The index and the scanner are required rather than optional, even though
// /healthz needs neither. A Server built without them would answer every
// library operation with a panic or a 500 while still reporting itself healthy,
// which is a worse failure than refusing to start.
func New(opts Options) (*Server, error) {
	if opts.Logger == nil {
		return nil, errors.New("api: a logger is required")
	}
	if opts.DB == nil {
		return nil, errors.New("api: an index is required")
	}
	if opts.Scanner == nil {
		return nil, errors.New("api: a scanner is required")
	}
	startedAt := opts.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	return &Server{
		logger:    opts.Logger,
		db:        opts.DB,
		scan:      opts.Scanner,
		version:   opts.Version,
		startedAt: startedAt,
	}, nil
}

// Handler returns the fully wired HTTP handler: the generated routing table, a
// fallback for paths that match nothing, and the middleware chain.
//
// The chain is ordered outermost first. Request logging is outermost so that
// its deferred record covers a panicking request too; panic recovery is next,
// where the writer it sees is the recorder and it can tell whether a response
// has already begun; the write deadline is innermost because it only concerns
// handlers that write.
//
// A path matching no route is answered by the fallback below rather than by
// net/http, so a 404 still goes through the whole chain and still carries the
// contract's error shape. One consequence worth knowing: because "/" matches
// every method, ServeMux never gets to answer 405 for a wrong method on a real
// route — the contract describes no 405, so this loses nothing today.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// The returned handler is discarded on purpose: HandlerWithOptions
	// registers every route on the mux it was given and returns that same mux.
	// Keeping the mux is what lets the fallback below be registered afterwards.
	gen.HandlerWithOptions(s, gen.StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: s.handleBindError,
	})

	// "/" matches everything the generated patterns did not. Without it,
	// net/http answers with a plain-text body that no client of this API is
	// written to parse.
	mux.HandleFunc("/", s.notFound)

	return s.logRequest(s.recoverPanic(s.writeDeadline(mux)))
}
