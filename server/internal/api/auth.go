package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// bearerPrefix is how both of the contract's security schemes spell a
// credential. They are indistinguishable on the wire — each is `type: http,
// scheme: bearer` — which is precisely why the route has to decide which one a
// request needs.
const bearerPrefix = "Bearer "

// adminPrefix is the path every administration route sits under. It is what the
// contract's adminAuth scheme is scoped to: "Only the operations under
// /api/v1/admin require it."
const adminPrefix = "/api/v1/admin"

// openPatterns are the routes reachable with no credential at all, spelled as
// the mux registers them.
//
// It is a closed set of five, and each is here for a reason the contract
// records. /healthz, so the add-on supervisor can probe a container without
// being handed a credential to hold. /stream/{token} and /images/{id}, because
// neither a video element nor an <img> tag will attach a header, so each
// authenticates itself a different way in the URL instead — an HMAC signature
// internal/streaming checks for the first, and the id's own 128 bits of a
// keyed HMAC for the second (see ADR 0010). And the two pairing
// routes, because a device with no token cannot present one to ask for one;
// they are the only route this API has from no credential to a credential,
// which is why they are also the only routes under a rate limit.
//
// A sixth entry appearing here is a change to what an unauthenticated caller
// can reach. Three checks guard that, and none of them can see this map, which
// is the point — an edit here has to survive all three. server/contract_test.go
// holds the five operations the specification marks `security: []`;
// auth_test.go holds the five routes this server leaves open and drives each
// one; and contract_auth_test.go keeps no list at all, comparing the routes the
// running server lets through with no credential against the specification's
// open operations.
var openPatterns = map[string]bool{
	"GET /healthz":               true,
	"GET /stream/{token}":        true,
	"GET /api/v1/images/{id}":    true,
	"POST /api/v1/pairing":       true,
	"POST /api/v1/pairing/claim": true,
	// GET /api/v1/subtitles/{id} is absent on purpose, though <track src> cannot send
	// a header either: clients fetch it with their credential and hand over a Blob (ADR 0025).
}

// limitedPatterns are the routes the pairing rate limit covers, spelled as the
// mux registers them. They are exactly the four operations the contract
// declares a 429 on, and no others: answering 429 anywhere else would be a
// status no client generated from the contract has a branch for.
// contract_tiers_test.go holds the two to each other: it compares the routes
// the running server throttles with the operations declaring a 429 (#1562).
//
// The first two are the unauthenticated pair, where guessing costs an attacker
// nothing but time. The third is approvePairing, and it is here for a different
// reason the contract states plainly: it is admin-authenticated, so repeated
// failures against it are guesses at the admin token rather than at a pairing
// code. A Home Assistant user may also reach it through Ingress (ADR 0038); for
// them the failures are wrong pairing codes, counted against the browser's
// address the Supervisor forwards, and the same budget bounds both. That
// address is read only while the Supervisor is also a trusted proxy: an
// identity proxy that is not one has its own address counted, so every user
// behind it shares one budget (ADR 0040).
//
// The fourth is previewPairing, which answers the same question about a code
// that approvePairing does and so shares its budget: otherwise it would be a
// free place to guess codes, or the admin token, beside the limited one.
//
// The last two are why the limit is applied here rather than inside the
// handlers. This middleware refuses a bad admin token before any handler runs,
// so a limit that lived in ApprovePairing would only ever count callers who had
// already authenticated — which is to say it would throttle the household and
// not the attacker.
//
// issuePairing is deliberately absent though it sits beside approvePairing:
// the contract gives it no 429, since no cap applies to it, and an admin-token
// guess there is no cheaper than one against listDevices or revokeDevice,
// which are not limited either.
var limitedPatterns = map[string]bool{
	"POST /api/v1/pairing":               true,
	"POST /api/v1/pairing/claim":         true,
	"POST /api/v1/admin/pairing/approve": true,
	"POST /api/v1/admin/pairing/preview": true,
}

// requirement is what a route demands of a request.
type requirement int

const (
	// requireNone is a route reachable with no credential.
	requireNone requirement = iota
	// requireDevice is a route any paired device may reach, and a Home
	// Assistant user identified through Ingress in a device's place (ADR 0038).
	requireDevice
	// requireAdmin is a route only the admin token reaches.
	requireAdmin
	// requireApprover is an administration route a Home Assistant user,
	// identified through Ingress, reaches as an alternative to the admin token:
	// those in approverPatterns (ADR 0038).
	requireApprover
)

// deviceKey is the context key the authenticated device is carried under.
//
// An unexported type with no exported values, which is the standard way of
// making a context key unforgeable: nothing outside this package can construct
// one, so nothing outside it can put a device on a context and have a handler
// believe it.
type deviceKey struct{}

// deviceFromContext returns the device that authenticated the request, and
// whether there was one.
//
// There is not, on the five open routes, nor on a requireDevice route a Home
// Assistant user reached through Ingress: that request carries
// ingressUserFromContext's user and no device (ADR 0039). A handler that needs
// to name who is asking therefore reads both, and the boolean is what makes it
// say what it does with neither.
func deviceFromContext(ctx context.Context) (library.Device, bool) {
	device, ok := ctx.Value(deviceKey{}).(library.Device)
	return device, ok
}

// authenticate refuses a request that does not carry what its route requires,
// and hands the device or the Home Assistant user, never both, to the rest.
//
// The route is not guessed from the path. It is asked of the mux this
// middleware wraps — the same mux that is about to route the request — so the
// classifier and the router run one matcher over one request and cannot
// disagree. That matters more here than anywhere else in this file:
// middleware.go's isStreamPath exists because two callers had to agree on a
// hand-written path test, and it documents at length what that costs — a clean
// on the escaped path, doubled separators, percent-encoded traversal, a
// percent-encoded route literal, and a spelling that routes one way and reads
// another. A control that decided authentication by the same means would have
// every one of those failure modes, and each of them would be a way past it
// rather than a mislabelled log line.
//
// It also makes the default deny. An operation added to the contract is
// protected the moment `make generate` registers its route: it matches no entry
// in openPatterns, so it needs a credential without anyone remembering to say
// so.
//
// Non-canonical paths are worth naming, because the reason they are safe is not
// the obvious one. //healthz and /api/v1/./admin/devices are answered by a
// redirect, and ServeMux reports the pattern of the node that matched *after*
// cleaning — so they classify exactly as their cleaned form does rather than
// falling through to a credential check. The soundness does not rest on that
// either way: Handler and ServeHTTP run the same matcher over the same
// unmutated request, so whatever one decides the other decides too, and in the
// redirect case the handler that runs is the redirect. Classification cannot
// disagree with routing, which is the whole property, and it is what a sixth
// entry in openPatterns would have to preserve.
func (s *Server) authenticate(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// INVARIANT: the handler Handler returns is discarded and the request is
		// sent through the mux again. Only ServeHTTP populates a request's
		// pattern and its path values; calling the returned handler directly
		// would reach the same function with r.PathValue("id") empty, so every
		// operation with a path parameter would silently receive nothing.
		_, pattern := mux.Handler(r)

		// Ahead of the credential check, not behind it. Behind it, a caller
		// working through admin tokens would be refused by the check and never
		// counted, and the one bound the contract puts on guessing that credential
		// would bound nothing.
		if limitedPatterns[pattern] {
			// A body the handler would refuse for its type is refused before it is
			// counted. A cross-origin page can post text/plain from a household
			// browser's own address without a preflight, and counted, those posts
			// would hold that address at 429 on every pairing route while never
			// opening an attempt (#359). Not counting them costs the bound nothing:
			// a request refused here never reaches a code or a token to guess at.
			// Only the header is read, so the limit still runs before the body is.
			//
			// No body at all is refused first, and for the same reason: every
			// route here requires one, and a cross-origin page can post nothing,
			// under no declared type, without a preflight just as it can post
			// text/plain (#1565). io.EOF is what readBody reports for that body, so
			// the log line is the one the handler's own refusal would have left.
			//
			// A chunked body announces no length, so one that turns out empty under
			// a JSON type is still counted and refused by the handler: telling would
			// mean reading the body ahead of the limit, and a page cannot send that
			// type cross-origin without the preflight the server never answers.
			if r.ContentLength == 0 {
				s.rejectBody(w, r, io.EOF, emptyBodyMessage)
				return
			}
			if !isJSONMediaType(r.Header.Get("Content-Type")) {
				s.rejectBody(w, r, errNotJSON, notJSONMessage)
				return
			}
			if !s.limitPairing(w, r) {
				return
			}
		}

		// No default case: another requirement added without one here would
		// answer 200 with an empty body rather than refusing.
		switch requirementFor(pattern) {
		case requireNone:
			mux.ServeHTTP(w, r)

		case requireAdmin:
			s.serveAdmin(w, r, mux)

		case requireApprover:
			// The identity first: a request the Supervisor delivered is the Home
			// Assistant user's, whatever token the page beside it also sent, and
			// is recorded as theirs. Without one, the route is an ordinary admin
			// route, refused exactly as one would be.
			//
			// Every approver route is also in limitedPatterns, so the JSON-only
			// check and the pairing limit above have already run by now: an
			// Ingress user's wrong codes spend the per-address budget an
			// admin-token guess does.
			if approver, ok := s.ingressUser(r); ok {
				mux.ServeHTTP(w, withIngressUser(r, approver))
				return
			}
			s.serveAdmin(w, r, mux)

		case requireDevice:
			// The identity first here too, and alone: a request the Supervisor
			// delivered is authorised as the Home Assistant user (ADR 0038,
			// #1560), with no device on its context, since none stands behind it
			// (ADR 0039). A bearer token sent beside it is not examined, so a
			// page that still holds a stale one is not refused for it, and no
			// device is marked as seen by a request that did not need it.
			//
			// INVARIANT: the identity rides Home Assistant's ambient Ingress
			// cookie, so every device route that changes state must refuse a body
			// that is not JSON (body.go) — the CSRF defence approverPatterns
			// records for its own routes. upsertProgress is the one such route
			// today, and it reads its body through decodeBody.
			// A POST must require that body too (decodeBody; readBody passes an
			// empty one); ingress_device_test.go scenario 12 walks each POST.
			if user, ok := s.ingressUser(r); ok {
				mux.ServeHTTP(w, withIngressUser(r, user))
				return
			}
			device, err := s.auth.Device(r.Context(), bearerToken(r))
			switch {
			case errors.Is(err, auth.ErrUnauthenticated):
				s.unauthorized(w, r)
			case err != nil:
				s.internalError(w, r, err, "authenticate")
			default:
				mux.ServeHTTP(w, r.WithContext(
					context.WithValue(r.Context(), deviceKey{}, device)))
			}
		}
	})
}

// serveAdmin hands an administration request to mux if it carries the admin
// token, and refuses it otherwise: the requireAdmin tier, and requireApprover's
// when no Home Assistant identity stands in for the token.
func (s *Server) serveAdmin(w http.ResponseWriter, r *http.Request, mux *http.ServeMux) {
	err := s.auth.Admin(bearerToken(r))
	if errors.Is(err, auth.ErrNoAdminToken) {
		// Logged, because the cause is the deployment rather than the caller and
		// an operator has no other way to connect a refused approval to an unset
		// variable. The caller is told the same thing a wrong token is told.
		s.logger.WarnContext(r.Context(),
			"refused an administration request: no admin token is configured")
		s.unauthorized(w, r)
		return
	}
	if err != nil {
		s.refuseAdmin(w, r)
		return
	}
	mux.ServeHTTP(w, r)
}

// refuseAdmin answers an administration request whose token is not the admin
// one, distinguishing a credential that is no good at all from one that is real
// and does not reach this far.
//
// The contract draws that line and describes both answers: 401 for a token
// "missing, malformed, unknown or revoked", 403 for one that "is valid but does
// not carry the rights this operation needs — a device token used on an
// administration route". Collapsing them would leave a client unable to tell a
// device that needs re-pairing from a person who needs the other credential,
// which on the operation that approves pairings is the difference between two
// quite different things to go and do.
//
// It costs one indexed read on a request that has already been refused, and it
// discloses nothing a device does not already know: the caller learns that the
// token it sent is its own, which it sent.
//
// It does disclose one thing a *credential-less* prober cannot otherwise
// learn: this 403 exists only on an administration route (requireAdmin, or
// requireApprover without a Home Assistant identity), so a caller already
// holding a valid device token can use it to tell an admin route from a
// device one — the split requirementFor's own doc says an unauthenticated
// probe cannot make (#88).
func (s *Server) refuseAdmin(w http.ResponseWriter, r *http.Request) {
	_, err := s.auth.Device(r.Context(), bearerToken(r))
	switch {
	case err == nil:
		s.writeError(w, r, http.StatusForbidden, codeForbidden,
			"this operation needs the admin token, not a device token", "")
	case errors.Is(err, auth.ErrUnauthenticated):
		s.unauthorized(w, r)
	default:
		// The index could not answer. The caller is still told 401, because the
		// credential they sent was not the admin one and that much is already
		// settled — but an index that cannot be read is an operator's problem and
		// would otherwise be indistinguishable here from a wrong token.
		s.logger.ErrorContext(r.Context(), "could not tell a device token from an unknown one",
			"path", redactPath(r), "error", err)
		s.unauthorized(w, r)
	}
}

// requirementFor maps a matched route pattern to what it demands.
//
// The empty pattern is what ServeMux reports when nothing matched, and "/" is
// this server's own fallback. Both answer 404, and neither asks for a
// credential: refusing an unknown path for want of a token would tell an
// unauthenticated caller nothing useful and would make every mistyped URL look
// like an authentication problem.
//
// That choice has a cost knowingly accepted rather than overlooked (#88): with
// no credential at all, requireAdmin and requireDevice both answer the same
// 401 refuseAdmin and unauthorized already share, so probing cannot tell an
// admin route from a device one. What it does recover is the route table
// itself — a registered path answers 401 or 200 and an unregistered one
// answers 404 — a coarser version of the version/uptime fingerprint #30
// already moved behind the admin token, out of getHealth's unauthenticated
// response.
//
// The recovered route table is closer to a contract version than a
// capability set: every route the contract declares is registered
// unconditionally by HandlerWithOptions whether or not the operation is
// actually implemented, so probing today learns little beyond what
// contracts/openapi.yaml already discloses at rest. What it buys is a
// future oracle, once two shipped builds first diverge in the route set.
//
// A cheaper close than answering 404 to every credential-less admin request
// exists and was not taken: answer 404 only when no Authorization header was
// sent at all, keeping 401/403 the moment any bearer token is presented, so
// a mistyped path stays distinguishable from a right one with a stale token.
// bearerToken already gives that discriminator for free. Left unadopted
// because it is a second classification axis — status depends on whether a
// header was sent, not only on which route matched — that the contract does
// not describe and contract_test.go's route table cannot express, for a
// residual (above) that is mostly a contract restatement rather than new
// information.
//
// Closing the residual by answering 404 to any credential-less admin request
// was weighed and rejected on the same conflation in the other direction
// from the empty-pattern case above: a caller with a right path and no token
// would look identical to one with a wrong path entirely. Rejected in part
// on a reachability boundary of a direct TCP connection to this port, which
// today is the LAN (ADR 0006, as corrected for #31). A browser a household
// member has open on any internet page could once cross that boundary by DNS
// rebinding and recover this same fingerprint from outside it; checkHost now
// refuses such a request by the name it carries before it reaches this
// function (ADR 0017, #372), so the probe needs a host already on the LAN.
// Both halves of the decision as it stands are pinned by auth_test.go: an
// unmatched path answering 404 rather than 401 ("a path that matches no
// route"), and every registered route answering 401 with no credential
// regardless of tier ("every generated route requires a credential"). Which
// tier a route is in is a separate disclosure refuseAdmin's own 403 makes to
// a caller already holding a valid device token; see its doc.
//
// The "/" pattern is also where the embedded web client is served from, and it
// stays open for that reason too: a device loads the client before it can pair.
// That is why the client's files have no entry in openPatterns — they are not
// operations, the fallback reaches them only when no operation matched, and it
// refuses the API's own namespaces before looking (fallback, ADR 0031).
func requirementFor(pattern string) requirement {
	switch {
	case pattern == "" || pattern == "/":
		return requireNone
	case openPatterns[pattern]:
		return requireNone
	// Ahead of isAdminPath: every approver route sits under adminPrefix and would
	// otherwise classify as admin-token only.
	case approverPatterns[pattern]:
		return requireApprover
	case isAdminPath(routePath(pattern)):
		return requireAdmin
	default:
		return requireDevice
	}
}

// routePath strips the method from a matched route pattern.
//
// A ServeMux pattern is "METHOD /path", except on the cleaning path, where the
// mux reports a bare path. Both spellings have to reduce to the same thing, or
// a rule written against one of them silently does not apply to the other.
func routePath(pattern string) string {
	if _, path, found := strings.Cut(pattern, " "); found {
		return path
	}
	return pattern
}

// isAdminPath reports whether a route path is one of the administration ones.
//
// The prefix has to be tested as a path rather than as a substring, and the bare
// prefix has to be included alongside it. A substring test would be satisfied by
// any route that merely contained the text; a prefix test alone would let a
// route registered at exactly /api/v1/admin fall through to requireDevice, which
// is the one spelling that would put an administration route behind a device
// token rather than in front of it. No such route exists today — every one has a
// further segment — and this is what keeps the middleware's default-deny claim
// true if one is ever added.
func isAdminPath(path string) bool {
	return path == adminPrefix || strings.HasPrefix(path, adminPrefix+"/")
}

// bearerToken extracts the credential from an Authorization header, or returns
// empty for a header that is missing or is not a bearer one.
//
// The scheme is matched case-insensitively, which RFC 9110 requires and some
// clients rely on; the token itself is taken exactly as sent, because it is
// compared against a stored value byte for byte and trimming or folding it would
// make two different strings authenticate the same device.
func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if len(header) < len(bearerPrefix) ||
		!strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}
	return header[len(bearerPrefix):]
}
