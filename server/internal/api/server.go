package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
	"github.com/juthoff/Media-Player/server/internal/webui"
)

// Scanner is the part of internal/scanner the two admin scan operations drive.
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
// break that silently. The dependencies below are themselves safe for
// concurrent use: storage.DB is a pair of pools, the scanner guards its run
// state with a mutex, the streamer holds nothing mutable at all, and the
// authenticator and the rate limiter each guard the one map they keep.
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
	// scan is what the two admin scan operations trigger and report on.
	scan Scanner
	// stream mints the signed URLs createStreamUrl hands out and serves the
	// bytes behind them.
	//
	// The concrete type rather than an interface, unlike Scanner above. Every
	// branch it has is reachable with a temporary directory and the same
	// migrated index these tests already build, so a fake would only prove that
	// the fake returned what the test put in it — and the two seams a stub would
	// otherwise exist for, the clock and the URL lifetime, are options on the
	// real thing.
	stream *streaming.Streamer
	// auth checks the credential on every request and runs the pairing flow that
	// issues one. The concrete type for the same reason as stream.
	auth *auth.Service
	// pairingLimit bounds how often one address may open, claim or approve a
	// pairing. It is the one field here that is mutable, and it guards itself.
	pairingLimit *limiter
	// version is the build's version string, empty for a build made outside a
	// release pipeline. GetServerInfo reports it, behind the admin token, and
	// hands its address to the JSON encoder — so the set-once rule above is a
	// requirement of this field rather than a habit: writing it after New would
	// race every request in flight.
	version string
	// startedAt is when the process began serving, which is what GetServerInfo
	// reports an uptime against.
	startedAt time.Time
	// now is the clock GetServerInfo measures that uptime with: Options.Now,
	// or time.Now when that was nil.
	now func() time.Time
	// thumbnailDir is where GetImage reads a cached frame from, one file per
	// image id, under the name cachefile.Thumbnails gives it, which is the name
	// the scanner writes it under.
	thumbnailDir string
	// subtitleDir is where GetSubtitle reads a cached WebVTT file from, one
	// file per subtitle id, under the name cachefile.Subtitles gives it, which
	// is the name the scanner writes it under.
	subtitleDir string
	// ownerCheckOverride is the owner predicate serveCachedFile asks of a cache
	// directory before it serves anything from it (#708), or nil for
	// cachefile.ForeignOwner — which is what New leaves it as. A field only so
	// an internal test can stand in a directory owned by a third uid, which a
	// test process cannot create; see ownerCheck.
	ownerCheckOverride ownerPredicate
	// foreignCacheLogged records which cache directories' foreign-owner fault
	// serveCachedFile has already logged (#770). Mutable, like pairingLimit, and
	// it guards itself.
	foreignCacheLogged faultOnce
	// libraries is the set of library identifiers the catalog is held to, never
	// nil. LibraryRepo.Sync never removes a root, so a library taken out of the
	// configuration keeps its rows in the index, and streaming refuses to play
	// anything under it (#126); a catalog that still listed those titles would
	// offer a row that answers 404 on every play (#350). The two cache routes
	// are held to it too, through the rows that carry a cached id (#639). See
	// configured.
	libraries map[string]struct{}
	// allowedHosts are the names, lowercased and without a trailing dot, that
	// the operator configured on top of the ones checkHost answers to without
	// configuration. Never nil.
	allowedHosts map[string]struct{}
	// trustedProxies are the prefixes whose X-Forwarded-For header pairingAddr
	// reads, a copy of Options.TrustedProxies. Empty when none are.
	trustedProxies []netip.Prefix
	// trustedHops are the prefixes pairingAddr skips as hops inside a trusted
	// proxy's X-Forwarded-For header without ever believing a header they send
	// themselves, a copy of Options.TrustedHops. Empty when none are.
	trustedHops []netip.Prefix
	// identityProxies are the prefixes ingressUser believes the Home Assistant
	// identity headers from, a copy of Options.IdentityProxies. Empty when none
	// are, and no request then carries an identity.
	identityProxies []netip.Prefix
	// webui serves the embedded web client's files, handing a miss to notFound.
	// Nil when Options.WebUI was, and fallback then answers 404 alone.
	webui http.Handler
}

// Options configures New.
type Options struct {
	// Logger receives request and panic records. Required.
	Logger *slog.Logger
	// DB is the open index. Required.
	DB *storage.DB
	// Scanner is what the two admin scan operations drive. Required.
	Scanner Scanner
	// Streamer issues signed URLs and serves media bytes. Required.
	Streamer *streaming.Streamer
	// Auth checks credentials and runs the pairing flow. Required.
	Auth *auth.Service
	// Now is the clock the pairing rate limit measures its window against and
	// GetServerInfo measures uptime with. Nil means time.Now, and a test supplies
	// its own so that asserting a limit does not mean sleeping through one, nor
	// an uptime depend on how long the test took to reach the request.
	Now func() time.Time
	// Version is reported by GetServerInfo. An empty value is omitted from the
	// response, which is what the contract specifies for a build with no version
	// to report.
	Version string
	// StartedAt is the instant uptime is measured from. Zero means now, read
	// from Now.
	StartedAt time.Time
	// ThumbnailDir is where GetImage reads a cached frame from. Required — the
	// same directory the scanner was given as its own ThumbnailDir, so the two
	// agree on what a live thumbnail is named.
	ThumbnailDir string
	// SubtitleDir is where GetSubtitle reads a cached WebVTT file from.
	// Required — the same directory the scanner was given as its own
	// SubtitleDir, so the two agree on what a live subtitle is named.
	SubtitleDir string
	// LibraryIDs are the identifiers of the library roots this boot was
	// configured with — the rows LibraryRepo.Sync returned, which are the same
	// roots streaming.Options.Roots and the scanner were given. The catalog
	// shows only titles under one of them. Nil or empty means no library is
	// configured and the catalog is empty, the same reading streaming gives an
	// empty set of roots.
	LibraryIDs []string
	// AllowedHosts are further host names the server answers to, matched
	// exactly, ignoring ASCII case and a trailing dot. An IP address,
	// localhost, a single-label name and a name under .local, .home.arpa or
	// .internal need no entry; any other name a request carries is answered
	// 421. Nil or empty means only those. See checkHost.
	AllowedHosts []string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header a
	// pairing request is attributed through. Nil or empty means none, and the
	// header is ignored, which is right for a server reached directly on the
	// LAN. See pairingAddr and ADR 0029.
	TrustedProxies []netip.Prefix
	// TrustedHops are addresses that appear as hops in a trusted proxy's
	// X-Forwarded-For header but are never trusted as the connecting peer: an
	// entry inside one is skipped like a trusted proxy's, and a connection from
	// one is attributed to its own address whatever header it carries. Without
	// TrustedProxies they have no effect, since no header is read. The add-on
	// lists Home Assistant Core here (#765, ADR 0029).
	TrustedHops []netip.Prefix
	// IdentityProxies are the proxies whose X-Remote-User-Id and
	// X-Remote-User-Name headers name the Home Assistant user a request is
	// from. Nil or empty means none: the headers are ignored from every peer.
	// It is read apart from TrustedProxies, which grants no identity, and an
	// entry here has no X-Forwarded-For read unless it is listed there too.
	// The add-on lists the Supervisor alone. See ingressUser and ADR 0040.
	IdentityProxies []netip.Prefix
	// WebUI is the built web client, served from every path no API route
	// claims. Nil means none, and such a path answers 404 as it always has.
	// See fallback.
	WebUI fs.FS
}

// Compile-time proof that every operation in the contract has a handler. When
// the contract grows an operation, this is what fails first, and it fails at
// build time rather than on the first request to the missing route.
var _ gen.ServerInterface = (*Server)(nil)

// New returns a Server ready to serve.
//
// The index, the scanner and the streamer are required rather than optional,
// even though /healthz needs none of them. A Server built without them would
// answer every library operation with a panic or a 500 while still reporting
// itself healthy, which is a worse failure than refusing to start.
//
// A streamer with no usable signing key is a different matter and is not refused here:
// internal/streaming builds one deliberately, and playback rather than the
// server is what fails.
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
	if opts.Streamer == nil {
		return nil, errors.New("api: a streamer is required")
	}
	if opts.Auth == nil {
		return nil, errors.New("api: an authenticator is required")
	}
	// Required to be named, but deliberately not stat'ed: the scanner creates
	// each directory only once a scan has something to cache in it, so a server
	// booted before then still starts.
	if opts.ThumbnailDir == "" {
		return nil, errors.New("api: a thumbnail directory is required")
	}
	if opts.SubtitleDir == "" {
		return nil, errors.New("api: a subtitle directory is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	// Read from the same clock GetServerInfo subtracts it from, so a test that
	// injects Now without a StartedAt measures an uptime of zero rather than
	// the distance between its fake clock and the real one.
	startedAt := opts.StartedAt
	if startedAt.IsZero() {
		startedAt = now()
	}
	// Copied rather than kept, so a caller reusing its slice cannot change what
	// a running server shows; and an empty set is a server with no library
	// rather than a refusal, as it is for streaming.
	libraries := make(map[string]struct{}, len(opts.LibraryIDs))
	for _, id := range opts.LibraryIDs {
		libraries[id] = struct{}{}
	}
	// Copied for the same reason, and normalised once here into the spelling
	// hostName gives a request's name, so the check is a plain lookup.
	// internal/config normalises http.allowedHosts the same way before it gets
	// here; it is done regardless, since Options has callers that never went
	// through config.
	allowedHosts := make(map[string]struct{}, len(opts.AllowedHosts))
	for _, host := range opts.AllowedHosts {
		allowedHosts[hostname.Normalize(host)] = struct{}{}
	}
	s := &Server{
		logger:       opts.Logger,
		db:           opts.DB,
		scan:         opts.Scanner,
		stream:       opts.Streamer,
		auth:         opts.Auth,
		pairingLimit: newLimiter(now),
		version:      opts.Version,
		startedAt:    startedAt,
		now:          now,
		thumbnailDir: opts.ThumbnailDir,
		subtitleDir:  opts.SubtitleDir,
		libraries:    libraries,
		allowedHosts: allowedHosts,
		// Cloned for the reason libraries is copied above.
		trustedProxies:  slices.Clone(opts.TrustedProxies),
		trustedHops:     slices.Clone(opts.TrustedHops),
		identityProxies: slices.Clone(opts.IdentityProxies),
	}
	// Built after the struct because a miss is answered by the server's own
	// notFound, so it carries the contract's error shape like every other 404.
	if opts.WebUI != nil {
		s.webui = webui.Handler(opts.WebUI, http.HandlerFunc(s.notFound))
	}
	return s, nil
}

// configured reports whether libraryID is one of the roots this boot was
// configured with, which is what every catalog read holds a title to.
//
// A title under any other root is answered exactly as one the index does not
// hold — left out of a listing, 404 on its own route with the same body — so a
// client cannot tell a dropped library from an absent one, and the rows are
// still there, with their identifiers and positions, when the root is
// configured again.
//
// Callers pass whichever root the row in hand carries: a film's or a series'
// own library_id in the listings and on the detail routes, the media file's in
// continue-watching, which is also the one streaming checks. The schema does not
// tie those together, but the scanner writes a title and its file under the one
// root it is walking, so they agree; a series has no file of its own, which is
// why the title's column is the one every route can ask.
func (s *Server) configured(libraryID string) bool {
	_, ok := s.libraries[libraryID]
	return ok
}

// Handler returns the fully wired HTTP handler: the generated routing table, a
// fallback for paths that match nothing, and the middleware chain.
//
// The chain is ordered outermost first. Request logging is outermost so that
// its deferred record covers a panicking request too; panic recovery is next,
// where the writer it sees is the recorder and it can tell whether a response
// has already begun; the write deadline follows because it only concerns
// handlers that write; the host check comes next, ahead of everything that
// could tell a caller anything about the server; and authentication is
// innermost. Both refusals are therefore still logged, still recovered and
// still bounded like every other response.
//
// The host check sits outside authentication rather than beside it because a
// request a rebinding page sent must learn nothing at all: not whether a path
// is a route (401 against 404), not whether a pairing limit is near, and not
// whether a credential would do. See checkHost.
//
// Authentication takes the mux rather than a plain http.Handler, because what a
// request needs is a property of the route it will reach and only the mux knows
// which that is. See authenticate.
//
// A path matching no route is answered by the fallback routes registers rather
// than by net/http — with a file of the embedded web client, or a 404 — so
// either goes through the whole chain, the host check included, and a 404 still
// carries the contract's error shape. One consequence worth knowing: because
// "/" matches every method, ServeMux never gets to answer 405 for a wrong
// method on a real route — the contract describes no 405, so this loses
// nothing today.
func (s *Server) Handler() http.Handler {
	return s.logRequest(s.recoverPanic(s.writeDeadline(s.checkHost(s.authenticate(s.routes())))))
}

// routes returns the routing table on its own, without the middleware chain:
// every generated route plus the fallback for paths that match none.
//
// It is separate from Handler so that the path classifiers the middleware
// relies on can be checked against the very mux they sit in front of. A test
// that built its own mux would agree with whatever it had registered rather than
// with what the server routes.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()

	// The returned handler is discarded on purpose: HandlerWithOptions
	// registers every route on the mux it was given and returns that same mux.
	// Keeping the mux is what lets the fallback below be registered afterwards.
	gen.HandlerWithOptions(s, gen.StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: s.handleBindError,
	})

	// "/" matches everything the generated patterns did not: the embedded web
	// client's files, and a 404 for the rest. Without it, net/http answers with a
	// plain-text body that no client of this API is written to parse.
	mux.HandleFunc("/", s.fallback)

	return mux
}
