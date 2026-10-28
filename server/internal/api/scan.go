package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// maxScanLibraries is the contract's maxItems on ScanRequest.libraryIds.
//
// It is checked here because the generated server validates no request body, and
// the list is what decides how much work one request can ask for.
const maxScanLibraries = 64

// scanRequest is the request body of startScan.
//
// It exists for the reason progressUpdate does — the non-strict generated server
// validates nothing — with the addition that the whole body is optional here, so
// its zero value is a meaningful request rather than a missing one.
type scanRequest struct {
	// LibraryIDs restricts the scan to these roots. Absent scans everything.
	LibraryIDs []string `json:"libraryIds"`
	// Full re-probes files whose size and modification time are unchanged.
	Full bool `json:"full"`
	// AllowEmptyRoot permits a root that walked to nothing to be reconciled.
	// See StartScan for what that tombstones and, in time, loses.
	AllowEmptyRoot bool `json:"allowEmptyRoot"`
}

// StartScan admits a scan and answers without waiting for it.
//
// The response is the state of the run that was just accepted, not of the run
// once it finishes: a scan of a household library takes minutes, and the
// contract has getScanStatus for the rest.
//
// Behind adminAuth, and a device token is deliberately not enough: a scan is the
// most expensive thing this server can be asked to do, and its report discloses
// the library's filesystem layout. The requirement comes off the route pattern in
// authenticate rather than from anything stated here, so this handler runs only
// once the admin token has been accepted.
//
// What the credential narrows and does not close is what a request may ask for,
// which is why the one irreversible thing it can ask for has a field of its own.
// scanRequest.AllowEmptyRoot is what lets the scanner reconcile a root that
// walked to nothing. Every title under it is tombstoned, and if its file has not
// come back once the retention window passes, the row is reaped, or sooner when
// a later scan needs it gone (docs/decisions/0011, 0013 and 0014); identifiers
// are minted rather than derived from a path, so a file returning after that is
// a new title and every progress row the old one had is orphaned for good — the
// one thing in the index a rescan cannot rebuild. It was a meaning of Full until
// #65, where an operator re-probing after a parser change got it by accident;
// splitting them is what makes asking for it deliberate. The admin token still
// bounds who may ask.
func (s *Server) StartScan(w http.ResponseWriter, r *http.Request) {
	req, ok := s.decodeScanRequest(w, r)
	if !ok {
		return
	}

	// The request context bounds the admission checks only. The run itself
	// continues on the scanner's own context after this handler returns, which
	// is what a 202 promises.
	status, err := s.scan.Start(r.Context(), req)
	switch {
	case err == nil:
		s.writeJSON(w, r, http.StatusAccepted, scanStatus(status))
	case errors.Is(err, scanner.ErrScanInProgress):
		s.writeError(w, r, http.StatusConflict, codeScanInProgress,
			"a scan is already running", "")
	case errors.Is(err, scanner.ErrNoSuchLibrary):
		s.missing(w, r, "no library with that identifier")
	case errors.Is(err, scanner.ErrUnscopedEmptyRoot):
		// decodeScanRequest refuses this before the scanner is ever asked, so
		// this arm answers a request no client can currently make. It is here
		// because the scanner guards the same rule independently, and a refusal
		// the transport does not recognise would surface as a 500 — an operator
		// told the server broke, when what happened is that it declined to empty
		// their library.
		s.invalid(w, r, "an empty root may only be confirmed for libraries the request names", "libraryIds")
	default:
		// ErrClosed lands here too. It means Shutdown has already run, so the
		// process is on its way out and there is no state a client could act
		// on differently; the contract declares no 503 on this operation.
		s.internalError(w, r, err, "startScan")
	}
}

// GetScanStatus reports the run in flight, or the most recent one.
//
// Behind adminAuth like StartScan, and for the second of that operation's two
// reasons rather than the first: reading a status costs nothing, but the report
// it carries lists unmatched files by path, which is the library's filesystem
// layout the contract keeps out of every other response.
//
// Scan state is held in the scanner rather than in the index, so a restart
// answers idle — which is what the contract defines idle to mean.
func (s *Server) GetScanStatus(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, scanStatus(s.scan.Status()))
}

// decodeScanRequest reads and validates the optional body of startScan, writing
// the error response itself when it refuses one.
//
// An absent body is the ordinary request — an incremental scan of everything —
// so an empty stream decodes to the zero value rather than to an error. Anything
// that is present and unreadable is still refused: a body somebody meant to send
// and got wrong should not silently become a scan of the whole library.
//
// Past decoding it holds libraryIds to the two bounds the contract puts on it
// and nothing else enforces: maxItems, kept here as maxScanLibraries, and
// uniqueItems. Both answer 400, because the scanner itself would accept either.
//
// The third refusal is the cross-field one, and it is the only rule here that is
// about damage rather than about shape: allowEmptyRoot without libraryIds is
// refused, so that the flag names the roots it empties.
func (s *Server) decodeScanRequest(w http.ResponseWriter, r *http.Request) (scanner.Request, bool) {
	var body scanRequest

	// An empty body — or one that is only whitespace — reads as io.EOF, which is
	// the ordinary request: scan everything, incrementally. A truncated one is
	// io.ErrUnexpectedEOF and is refused, so "somebody meant to send a body and
	// got it wrong" cannot become a scan of the whole library.
	if err := s.readBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
		s.rejectBody(w, r, err, "the request body could not be read as a scan request")
		return scanner.Request{}, false
	}

	if len(body.LibraryIDs) > maxScanLibraries {
		s.invalid(w, r, "too many libraries were named", "libraryIds")
		return scanner.Request{}, false
	}
	// The scanner would deduplicate these itself. Refusing them is the
	// contract's uniqueItems on libraryIds, which nothing else enforces.
	seen := make(map[string]struct{}, len(body.LibraryIDs))
	for _, id := range body.LibraryIDs {
		if _, duplicate := seen[id]; duplicate {
			s.invalid(w, r, "a library was named more than once", "libraryIds")
			return scanner.Request{}, false
		}
		seen[id] = struct{}{}
	}

	// The destructive flag has to name what it applies to. An absent libraryIds
	// means every configured root, and during the outage this guard exists for —
	// a NAS that did not come back — every root walks to nothing at once, so the
	// unscoped form is the one request that can empty the whole index. Naming the
	// roots is what makes it a statement about libraries the operator went and
	// looked at rather than about whatever happens to be unreachable.
	if body.AllowEmptyRoot && len(body.LibraryIDs) == 0 {
		s.invalid(w, r, "an empty root may only be confirmed for libraries the request names", "libraryIds")
		return scanner.Request{}, false
	}

	return scanner.Request{
		LibraryIDs:     body.LibraryIDs,
		Full:           body.Full,
		AllowEmptyRoot: body.AllowEmptyRoot,
	}, true
}
