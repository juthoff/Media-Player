package auth

import "errors"

// The refusals this package reports. Each maps to exactly one status in the
// contract, which is why they are distinct values rather than one error with a
// reason: internal/api decides the status by matching on these, and a caller
// that had to read a message to tell a 404 from a 409 would be parsing prose.
//
// None of them names a code, a token or an identifier. They reach an HTTP
// response through internal/api, and the contract forbids an error body from
// carrying any of the three.
var (
	// ErrUnknownAttempt reports that a pairing code names nothing this server is
	// holding — never opened, expired before anyone approved it, or already
	// claimed.
	//
	// The three are one error on purpose, and the contract is explicit about why:
	// telling them apart tells someone working through guesses which of them was
	// close, and the whole value of the long code is that a wrong guess yields
	// nothing.
	ErrUnknownAttempt = errors.New("auth: no such pairing attempt")

	// ErrPendingApproval reports that an attempt exists and nobody has approved
	// it yet.
	//
	// Not a refusal. The device that asked is meant to keep polling, and
	// answering this as a refusal would end its loop before approval could ever
	// arrive.
	ErrPendingApproval = errors.New("auth: pairing attempt is awaiting approval")

	// ErrAlreadyResolved reports that an approver named an attempt that has
	// already been approved or already claimed.
	//
	// Distinguished here, unlike on a claim, because the caller is authenticated
	// and is being told about their own action rather than probing. Approving
	// twice is refused rather than treated as idempotent: the second approval is
	// likelier to be a second device showing a colliding code than the same
	// person clicking twice.
	ErrAlreadyResolved = errors.New("auth: pairing attempt has already been resolved")

	// ErrAmbiguousCode reports that a user code matched more than one open
	// attempt, which is refused outright rather than resolved by picking one.
	//
	// The unique index makes it unreachable today. It exists because the contract
	// requires the answer, and because a future migration that relaxed that index
	// would otherwise turn this into a silent choice between two devices.
	ErrAmbiguousCode = errors.New("auth: user code matches more than one attempt")

	// ErrTooManyAttempts reports that opening this attempt would exceed one of
	// two caps: the server's own ceiling on attempts open at once, or the
	// smaller ceiling on how many of those may share this caller's address
	// group — see storage.OpenLimits. The two are one answer on purpose,
	// which is what "the server" here stands for rather than always meaning
	// the whole server is full.
	//
	// Reaching either cap is refused rather than answered by evicting an
	// older attempt, so that flooding cannot push out the pairing a person is
	// standing in front of.
	ErrTooManyAttempts = errors.New("auth: too many open pairing attempts")

	// ErrUnknownDevice reports that no device holds the identifier a revocation
	// named.
	//
	// Revoking a device that is not there is refused rather than reported as
	// success, because the likeliest cause is the wrong identifier rather than a
	// repeat — and telling an operator that a device they still want gone has
	// been dealt with is the one wrong answer here.
	ErrUnknownDevice = errors.New("auth: no such device")

	// ErrUnauthenticated reports a credential that is missing, malformed,
	// unknown or revoked.
	//
	// One value for all four, for the reason ErrUnknownAttempt is one for three:
	// the caller's next step is the same either way, and distinguishing "no such
	// token" from "wrong shape" tells a forger whether the structure they guessed
	// was right.
	ErrUnauthenticated = errors.New("auth: credential not accepted")

	// ErrNoAdminToken reports that no admin token is configured, so nothing can
	// satisfy an administration route.
	//
	// Separate from ErrUnauthenticated because the cause is the deployment rather
	// than the caller, and an operator seeing this in a log needs to be told to
	// set a variable rather than to check their token. The caller is told
	// nothing: both answer 401.
	ErrNoAdminToken = errors.New("auth: no admin token is configured")
)
