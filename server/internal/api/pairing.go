package api

import (
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// deviceNameMaxLength is the longest device label this server accepts, matching
// the contract's maxLength on PairingRequest.deviceName.
//
// Checked here because the generated server is the non-strict one and validates
// no body: without this, a schema bound the contract states would be a comment.
//
// Counted in characters rather than bytes, because that is what JSON Schema's
// maxLength counts. A byte count would refuse a forty-character name in German
// or Japanese that every generated client was told is valid — and would do it
// only for households that do not name their devices in ASCII.
const deviceNameMaxLength = 64

// crowdedRetryAfter is how long a device is told to wait when the server is
// already holding as many open pairing attempts as it will.
//
// Thirty seconds is a guess at when a slot frees, and deliberately a plain one:
// what frees a slot is a person finishing or giving up on a pairing elsewhere in
// the house, and nothing here can time that. It is short enough that a household
// hitting the cap by accident recovers without anyone investigating.
const crowdedRetryAfter = 30 * time.Second

// The contract's length bounds on the two pairing codes, from the patterns on
// PairingClaim.deviceCode and PairingApproval.userCode.
//
// Restated here for the reason deviceNameMaxLength is: the generated server is
// the non-strict one and validates no body, so a bound the contract states is a
// comment until something checks it. Lengths only — the character classes those
// patterns also carry are not worth a second implementation, because a code
// containing anything outside them cannot match a stored hash anyway.
const (
	// deviceCodeMinLength and deviceCodeMaxLength bound the code a device keeps.
	deviceCodeMinLength = 22
	deviceCodeMaxLength = 256
	// userCodeMinLength and userCodeMaxLength bound the code a person retypes,
	// before normalisation removes its spaces and hyphens.
	userCodeMinLength = 8
	userCodeMaxLength = 32
)

// withinBounds reports whether a caller-supplied string is between minLen and
// maxLen characters long.
//
// Characters rather than bytes, matching JSON Schema's minLength and maxLength —
// the same distinction deviceNameMaxLength documents, and the same reason.
func withinBounds(value string, minLen, maxLen int) bool {
	n := utf8.RuneCountInString(value)
	return n >= minLen && n <= maxLen
}

// StartPairing begins a pairing attempt for a device that has no token.
//
// Unauthenticated, and unavoidably so: a device with no token cannot present one
// to ask for one. That makes this and ClaimPairing the widest surface in the
// API, which is why they are the two routes the pairing rate limit covers and
// why internal/auth caps how many attempts may be open at once. Those caps
// cannot tell a flood from the household on a LAN sharing one /64;
// IssuePairing is the operator's way around them (#362).
//
// The name that is stored is not always the name that was sent: it goes through
// textsafe.StripControlAndBidi first, because it is the only thing an approver
// judges a device by and a name free to reorder its own display can claim to be
// a device it is not. StripControlAndBidi's own doc assumes what comes after it
// is a strings.Fields collapse — every caller inside internal/naming supplies
// one — so this is that collapse, applied here, as textsafe.SingleLine, for the
// same reason: a
// character it deliberately keeps because it is also whitespace (an interior
// tab, a forced line break) must not survive as one, or the approval screen
// still lies about how the name lays out. Both of the contract's bounds are
// then measured on what survives, so a name is never refused for length it
// loses on the way in, and one that scrubs away to nothing is refused as
// missing rather than stored blank (#79) — "nothing" being what renders as
// nothing, asked as textsafe.VisiblyEmpty, since the strip keeps a few runes
// that draw no glyph and a name of nothing but those is as blank to an
// approver as an empty one (#369). Which characters go, which stay and which
// of the kept ones draw nothing is internal/textsafe's own subject.
//
// The attempt is bound to pairingAddr(r) — once approved, ClaimPairing accepts
// it only from that same address, so a device that changes address between
// the two calls has to start over rather than complete pairing. See issue
// #83.
//
// The response is the only time either code exists outside a hash, and nothing
// logs it.
func (s *Server) StartPairing(w http.ResponseWriter, r *http.Request) {
	deviceName, ok := s.pairingDeviceName(w, r)
	if !ok {
		return
	}

	session, err := s.auth.Start(r.Context(), auth.StartRequest{DeviceName: deviceName, Addr: s.pairingAddr(r)})
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		// An open-attempt cap rather than the per-address rate limit, and answered
		// with the same sentence the limiter uses. An unauthenticated caller who could tell
		// them apart could ask this endpoint whether the household is mid-pairing,
		// which is the one thing worth knowing before trying to have an attempt
		// approved in place of theirs.
		//
		// The Retry-After does differ, and that is deliberate rather than an
		// oversight in the same breath: it is a hint the honest client acts on, and
		// a caller can learn as much by waiting. What frees a slot here is somebody
		// finishing or abandoning a pairing elsewhere in the house, which no number
		// knows the timing of, so this one is a plausible interval rather than a
		// computed one that would look like a promise.
		s.tooManyRequests(w, r, crowdedRetryAfter, tooManyPairings)
		return
	case err != nil:
		s.internalError(w, r, err, "startPairing")
		return
	}

	s.writeJSON(w, r, http.StatusCreated, gen.PairingSession{
		UserCode:            session.UserCode,
		DeviceCode:          session.DeviceCode,
		ExpiresAt:           session.ExpiresAt,
		PollIntervalSeconds: int(session.PollInterval.Seconds()),
	})
}

// pairingDeviceName decodes a PairingRequest and returns the device name as it
// will be stored, or answers 400 and reports false.
//
// "Missing" is judged by what the stripped and collapsed name renders, through
// textsafe.VisiblyEmpty, so a name of nothing but kept runes that draw nothing
// is refused with the same sentence as an empty one (#369).
//
// Shared by StartPairing and IssuePairing, so the name an operator gives is
// held to exactly the rules a device's own is: the approval screen and the
// device list show both, and either could be the one that misrepresents a
// device.
func (s *Server) pairingDeviceName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var request gen.PairingRequest
	if !s.decodeBody(w, r, &request, "the request body could not be read as a pairing request") {
		return "", false
	}
	// Stripped and collapsed before either bound is checked, not after: a name of
	// nothing but control, bidi-formatting or whitespace characters must answer
	// the same "required" the contract promises for one that arrived empty, and
	// the length this server enforces has to be the length of what is stored,
	// not of what was sent — a kept joiner between two letters still counts,
	// so this is the stored length rather than a count of glyphs, erring
	// towards refusing a padded name. textsafe.SingleLine is the strip and then
	// strings.Fields, which does the collapsing and the trimming in one pass,
	// so what the caller is handed is also what was validated — nothing here
	// computes a check on one string and stores another.
	deviceName := textsafe.SingleLine(request.DeviceName)
	// The contract's minLength and maxLength, checked in the order that gives the
	// more useful answer: an empty name is the likely client bug, an overlong one
	// the likely paste. Neither message quotes what was sent.
	//
	// "Required" is asked as VisiblyEmpty rather than as a test for "". The
	// strip keeps a few runes that draw nothing — the two zero-width joiners,
	// because they are content between the letters of a Persian or Indic word,
	// and the default-ignorables and blank glyphs it never classified at all, a
	// Hangul filler or a braille pattern blank — and strings.Fields keeps them
	// too, since none is whitespace. A name of nothing but those is a non-empty
	// Go string and a blank line on the approval screen, the one place the name
	// has to say something (#369). VisiblyEmpty is true for "" as well, so this
	// is the same check widened rather than a second one beside it; which runes
	// it discounts is internal/textsafe's subject, as the strip's are.
	if textsafe.VisiblyEmpty(deviceName) {
		s.invalid(w, r, "a device name is required", "deviceName")
		return "", false
	}
	if utf8.RuneCountInString(deviceName) > deviceNameMaxLength {
		s.invalid(w, r, "the device name is too long", "deviceName")
		return "", false
	}
	return deviceName, true
}

// IssuePairing opens an already-approved pairing attempt on a device's behalf
// and returns the device code that redeems it.
//
// Behind adminAuth. It is the operator's way to pair a device while a flood
// holds every slot StartPairing's caps allow — on a home LAN sharing one /64,
// nothing at the address layer separates that flood from the household
// (#362). The attempt is neither subject to nor counted by those caps, and
// ClaimPairing accepts its code from any address, since the operator calling
// this is not the device that will claim it.
//
// Not rate-limited, unlike ApprovePairing: no cap applies here, and a guess
// at the admin token against this route is worth no more than one against
// any other administration route that is not limited either. See
// limitedPatterns.
//
// The response is the only time the device code exists outside a hash, and
// nothing logs it.
func (s *Server) IssuePairing(w http.ResponseWriter, r *http.Request) {
	deviceName, ok := s.pairingDeviceName(w, r)
	if !ok {
		return
	}

	issued, err := s.auth.Issue(r.Context(), auth.IssueRequest{DeviceName: deviceName, Addr: s.pairingAddr(r)})
	if err != nil {
		s.internalError(w, r, err, "issuePairing")
		return
	}

	s.writeJSON(w, r, http.StatusCreated, gen.IssuedPairing{
		DeviceCode: issued.DeviceCode,
		ExpiresAt:  issued.ExpiresAt,
		Device:     deviceResponse(issued.Device),
	})
}

// ClaimPairing collects the device token once a pairing attempt has been
// approved.
//
// Polled by the device that started the attempt, so it answers 202 while nobody
// has approved it and 200 exactly once when someone has. The attempt is consumed
// by the response that carries the token, so a second call with the same code is
// refused like any other unknown one.
//
// It also redeems a code IssuePairing handed an operator. That attempt is
// approved from the start, so its first claim is the 200, and it is accepted
// from any address (#362).
//
// 404 covers a code that never existed, one that expired, one approved but
// presented from an address other than the one that opened it, and one
// already claimed — indistinguishably. Telling them apart tells someone
// working through guesses which of them was close, and the whole value of the
// long code is that a wrong guess yields nothing.
func (s *Server) ClaimPairing(w http.ResponseWriter, r *http.Request) {
	var claim gen.PairingClaim
	if !s.decodeBody(w, r, &claim, "the request body could not be read as a pairing claim") {
		return
	}
	// The contract's bound on deviceCode, checked for the reason it gives: a value
	// that could not be a device code is refused at the edge rather than reaching a
	// lookup. The length that matters is the entropy floor, which no document can
	// express; this only keeps a megabyte of nonsense from being hashed.
	if !withinBounds(claim.DeviceCode, deviceCodeMinLength, deviceCodeMaxLength) {
		s.invalid(w, r, "that is not a device code", "deviceCode")
		return
	}

	// Must be the same derivation Start recorded, or every claim on a
	// StartPairing attempt 404s (#83) — an issued one is not address-bound.
	// pairingAddr is shared with the pairing rate limit, so a change to it for
	// the limiter's sake breaks pairing too.
	token, device, err := s.auth.Claim(r.Context(), auth.ClaimRequest{
		DeviceCode: claim.DeviceCode,
		Addr:       s.pairingAddr(r),
	})
	switch {
	case err == nil:
		// The one response in this API that carries a device token. The server
		// keeps only a hash, so this body is the sole copy that will ever exist.
		//
		// Without the approver: this caller is unauthenticated, and a device a
		// household member was talked into approving would otherwise learn their
		// Home Assistant id and login name, half of a Home Assistant credential.
		// Who approved a device is for the administration routes to show.
		claimed := deviceResponse(device)
		claimed.ApprovedBy = nil
		s.writeJSON(w, r, http.StatusOK, gen.DeviceToken{
			Token:  token,
			Device: claimed,
		})

	case errors.Is(err, auth.ErrPendingApproval):
		// Not a refusal: the device is meant to keep polling, and a 404 here
		// would end its loop before approval could ever arrive.
		//
		// Not address-bound either: a poll from another address is still told
		// the attempt is pending, since only the token-issuing claim above
		// checks the opening address (#83).
		pending, err := s.auth.Pending(r.Context(), claim.DeviceCode)
		if errors.Is(err, auth.ErrUnknownAttempt) {
			// It expired between the claim and this read. The 404 is what the
			// next poll would have got in any case.
			s.missing(w, r, "no pairing attempt is waiting under that code")
			return
		}
		if err != nil {
			s.internalError(w, r, err, "claimPairing")
			return
		}
		s.writeJSON(w, r, http.StatusAccepted, gen.PairingPending{
			ExpiresAt:           pending.ExpiresAt,
			PollIntervalSeconds: int(pending.PollInterval.Seconds()),
		})

	case errors.Is(err, auth.ErrUnknownAttempt):
		s.missing(w, r, "no pairing attempt is waiting under that code")

	default:
		s.internalError(w, r, err, "claimPairing")
	}
}

// PreviewPairing names the device a user code would approve, without approving
// it, so an approver can check the name against the screen in front of them
// first (ADR 0038).
//
// It reaches exactly what ApprovePairing reaches — the same two approvers, the
// same body, the same bound on userCode — and shares its rate limit, which
// authenticate applies, so a code can be guessed here no faster than it can be
// approved. Its 404 and 409 are the ones an approval of the same code would get
// at the same moment.
func (s *Server) PreviewPairing(w http.ResponseWriter, r *http.Request) {
	var approval gen.PairingApproval
	if !s.decodeBody(w, r, &approval, "the request body could not be read as a pairing approval") {
		return
	}
	// The contract's bound, checked on what was sent, as ApprovePairing does.
	if !withinBounds(approval.UserCode, userCodeMinLength, userCodeMaxLength) {
		s.invalid(w, r, "that is not a pairing code", "userCode")
		return
	}

	attempt, err := s.auth.Preview(r.Context(), approval.UserCode)
	// INVARIANT: mirrors ApprovePairing's refusals. A sentinel auth's
	// userCodeError gains needs a case in both, or one route answers it as a 500.
	switch {
	case err == nil:
		s.writeJSON(w, r, http.StatusOK, gen.PairingPreview{
			DeviceName: attempt.DeviceName,
			ExpiresAt:  attempt.ExpiresAt,
		})
	case errors.Is(err, auth.ErrUnknownAttempt):
		s.missing(w, r, "no pairing attempt is waiting under that code")
	case errors.Is(err, auth.ErrAlreadyResolved):
		s.conflict(w, r, "that pairing attempt has already been approved")
	case errors.Is(err, auth.ErrAmbiguousCode):
		s.conflict(w, r, "that code matches more than one open pairing attempt")
	default:
		s.internalError(w, r, err, "previewPairing")
	}
}

// ApprovePairing approves a waiting pairing attempt by the code the device is
// displaying.
//
// Behind adminAuth, or a Home Assistant user identified through Ingress
// (ingressAuth, ADR 0038): it is the only thing standing between an
// unauthenticated caller and a device token, which is why it is the one step in
// the flow that cannot be driven by the device itself. A Home Assistant user is
// recorded on the device as its approver; the admin token's approval records no
// one.
//
// It is rate-limited despite being authenticated, because repeated failures
// against it are guesses at the admin token, or, from a Home Assistant user, at
// a pairing code — the contract says so, and puts a 429 on this operation for
// that reason. The limit
// is applied in authenticate rather than here, because a wrong admin token never
// reaches this function and a limit that counted only the callers who got past
// it would throttle the household instead of the attacker.
//
// Approving issues nothing on its own: the token is minted for whoever presents
// the matching device code, so approving a code read off the wrong screen pairs
// the wrong device. The response names the device that will be created, so a
// mis-approval can be revoked without waiting for it to appear in listDevices.
func (s *Server) ApprovePairing(w http.ResponseWriter, r *http.Request) {
	var approval gen.PairingApproval
	if !s.decodeBody(w, r, &approval, "the request body could not be read as a pairing approval") {
		return
	}
	// The contract's bound on userCode. Checked before normalisation, on what was
	// sent, because the bound describes what a person may type rather than what
	// the comparison ends up seeing.
	if !withinBounds(approval.UserCode, userCodeMinLength, userCodeMaxLength) {
		s.invalid(w, r, "that is not a pairing code", "userCode")
		return
	}

	// A Home Assistant user identified through Ingress is recorded on the device;
	// the admin token's approval records no one (ADR 0038).
	var (
		device library.Device
		err    error
	)
	if approver, ok := ingressUserFromContext(r.Context()); ok {
		device, err = s.auth.ApproveAs(r.Context(), approval.UserCode, approver)
	} else {
		device, err = s.auth.Approve(r.Context(), approval.UserCode)
	}
	switch {
	case err == nil:
		s.writeJSON(w, r, http.StatusOK, deviceResponse(device))
	case errors.Is(err, auth.ErrUnknownAttempt):
		s.missing(w, r, "no pairing attempt is waiting under that code")
	case errors.Is(err, auth.ErrAlreadyResolved):
		// Distinguished from the 404 above, unlike on a claim, because this
		// caller is authenticated and is being told about their own action rather
		// than probing.
		s.conflict(w, r, "that pairing attempt has already been approved or claimed")
	case errors.Is(err, auth.ErrAmbiguousCode):
		s.conflict(w, r, "that code matches more than one open pairing attempt")
	default:
		s.internalError(w, r, err, "approvePairing")
	}
}

// ListDevices lists the devices holding a token, newest first.
//
// Behind adminAuth. It includes a device approved a moment ago whose token has
// not been collected yet, which carries a null pairedAt: leaving that state out
// would hide exactly the row an operator is looking for after a mis-approval.
//
// This is also how a lost device is found in order to be revoked, since the
// identifier revokeDevice needs is minted during pairing and is written down
// nowhere the household would think to look. No token, hashed or otherwise,
// appears here.
func (s *Server) ListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.auth.List(r.Context())
	if err != nil {
		s.internalError(w, r, err, "listDevices")
		return
	}

	// Streamed like every other list, though a household's devices are few; one
	// list writer is simpler than two.
	writeList(s, w, r, devices, nil, deviceResponse)
}

// RevokeDevice ends one device's token.
//
// Behind adminAuth, since a device able to reach it could lock the household out
// of its own player. It reaches an approved attempt that has not been claimed as
// well as a device that holds a token: approvePairing hands back an identifier
// precisely so a mis-approval can be undone before the device it approved ever
// polls, and an undo that left the attempt claimable would undo nothing.
// issuePairing returns one for the same reason: revoking it withdraws an
// issued code that has not been claimed yet.
//
// Idempotent only in effect, not in status. Revoking a device that is not there
// answers 404, because the likeliest cause is the wrong identifier rather than a
// repeat, and reporting success would tell an operator that a device they still
// want gone has been dealt with.
func (s *Server) RevokeDevice(w http.ResponseWriter, r *http.Request, id gen.DeviceId) {
	err := s.auth.Revoke(r.Context(), id)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrUnknownDevice):
		s.missing(w, r, "no device with that identifier")
	default:
		s.internalError(w, r, err, "revokeDevice")
	}
}
