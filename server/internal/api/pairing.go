package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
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

// withinBounds reports whether a caller-supplied string is between min and max
// characters long.
//
// Characters rather than bytes, matching JSON Schema's minLength and maxLength —
// the same distinction deviceNameMaxLength documents, and the same reason.
func withinBounds(value string, min, max int) bool {
	n := utf8.RuneCountInString(value)
	return n >= min && n <= max
}

// StartPairing begins a pairing attempt for a device that has no token.
//
// Unauthenticated, and unavoidably so: a device with no token cannot present one
// to ask for one. That makes this and ClaimPairing the widest surface in the
// API, which is why they are the two routes the pairing rate limit covers and
// why internal/auth caps how many attempts may be open at once.
//
// The response is the only time either code exists outside a hash, and nothing
// logs it.
func (s *Server) StartPairing(w http.ResponseWriter, r *http.Request) {
	var request gen.PairingRequest
	if !s.decodeBody(w, r, &request, "the request body could not be read as a pairing request") {
		return
	}
	// The contract's minLength and maxLength, checked in the order that gives the
	// more useful answer: an empty name is the likely client bug, an overlong one
	// the likely paste. Neither message quotes what was sent.
	if strings.TrimSpace(request.DeviceName) == "" {
		s.invalid(w, r, "a device name is required", "deviceName")
		return
	}
	if utf8.RuneCountInString(request.DeviceName) > deviceNameMaxLength {
		s.invalid(w, r, "the device name is too long", "deviceName")
		return
	}

	session, err := s.auth.Start(r.Context(), request.DeviceName)
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		// The global cap rather than the per-address one, and answered with the
		// same sentence the limiter uses. An unauthenticated caller who could tell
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

// ClaimPairing collects the device token once a pairing attempt has been
// approved.
//
// Polled by the device that started the attempt, so it answers 202 while nobody
// has approved it and 200 exactly once when someone has. The attempt is consumed
// by the response that carries the token, so a second call with the same code is
// refused like any other unknown one.
//
// 404 covers a code that never existed, one that expired and one already
// claimed, indistinguishably. Telling them apart tells someone working through
// guesses which of them was close, and the whole value of the long code is that
// a wrong guess yields nothing.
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

	token, device, err := s.auth.Claim(r.Context(), claim.DeviceCode)
	switch {
	case err == nil:
		// The one response in this API that carries a device token. The server
		// keeps only a hash, so this body is the sole copy that will ever exist.
		s.writeJSON(w, r, http.StatusOK, gen.DeviceToken{
			Token:  token,
			Device: deviceResponse(device),
		})

	case errors.Is(err, auth.ErrPendingApproval):
		// Not a refusal: the device is meant to keep polling, and a 404 here
		// would end its loop before approval could ever arrive.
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

// ApprovePairing approves a waiting pairing attempt by the code the device is
// displaying.
//
// Behind adminAuth: it is the only thing standing between an unauthenticated
// caller and a device token, which is why it is the one step in the flow that
// cannot be driven by the device itself.
//
// It is rate-limited despite being authenticated, because repeated failures
// against it are guesses at the admin token rather than at a pairing code — the
// contract says so, and puts a 429 on this operation for that reason. The limit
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

	device, err := s.auth.Approve(r.Context(), approval.UserCode)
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

	items := make([]gen.Device, 0, len(devices))
	for _, device := range devices {
		items = append(items, deviceResponse(device))
	}
	s.writeJSON(w, r, http.StatusOK, gen.DeviceList{Items: items, Total: len(items)})
}

// RevokeDevice ends one device's token.
//
// Behind adminAuth, since a device able to reach it could lock the household out
// of its own player. It reaches an approved attempt that has not been claimed as
// well as a device that holds a token: approvePairing hands back an identifier
// precisely so a mis-approval can be undone before the device it approved ever
// polls, and an undo that left the attempt claimable would undo nothing.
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
