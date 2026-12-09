package library

import "time"

// Device is a credential the household has issued, or has approved and is about
// to issue.
//
// It carries no token and no hash. This is the record an operator reads in
// order to recognise a device and revoke it, and it is what the API returns; the
// hash the server authenticates against never leaves internal/storage.
//
// The two states are told apart by PairedAt. A device approved a moment ago
// exists so that a mis-approval can be undone before the device it approved ever
// polls, and dating it before its token was collected would make it
// indistinguishable from one that had really paired.
type Device struct {
	// ID is the opaque identifier a revocation names.
	ID string
	// Name is what the device called itself when it started pairing. Untrusted
	// caller-supplied text: render it as text, exactly as with titles read off
	// the mount.
	Name string
	// CreatedAt is when the approval minted this record. It is what orders the
	// device list, because PairedAt is null on exactly the rows an operator is
	// most likely to be looking for.
	CreatedAt time.Time
	// PairedAt is when the token was collected, or nil for a device that has been
	// approved, has not polled yet and is still claimable. Whether it is nil is
	// the whole of "paired": there is no predicate beside it, and every reader
	// tests the pointer itself. A pointer for the reason MediaFile.ProbedAt
	// is one: nil is "has not happened", which a zero time cannot say without the
	// caller knowing that a zero time is impossible here.
	PairedAt *time.Time
	// LastSeenAt is when this device last presented its token, or nil if it has
	// made no request since pairing. For a device that paired and then went
	// quiet, that is the signal that it is the one to revoke.
	LastSeenAt *time.Time
	// Approver is the Home Assistant user who approved this device through
	// Ingress, or nil when the admin token approved it or an operator issued it
	// (ADR 0038). A pointer so that "no Home Assistant user" is not a zero value
	// a reader has to know to test for.
	Approver *HomeAssistantUser
}

// HomeAssistantUser is a Home Assistant user as the Supervisor identified them
// on a request that came through Ingress: the one that approved a device (ADR
// 0038), or any device operation the identity authorised by itself (ADR 0039).
//
// It is recorded rather than authenticated here: the server believed it only
// because the request came from an identity proxy. On a device it is kept so an
// administrator can see who let that device in.
type HomeAssistantUser struct {
	// UserID is the user's Home Assistant id, from X-Remote-User-Id.
	UserID string
	// Name is the user's login name, from X-Remote-User-Name, reduced to one
	// line of visible text, or UserID when the name was missing. Untrusted text:
	// render it as text.
	Name string
}

// PairingAttempt is one pairing in flight: opened when a device asks to pair,
// resolved when someone with the admin token approves it, and destroyed by the
// claim that carries the token away.
//
// Neither code is here. Both are credentials for as long as the attempt is
// open — one redeems it, the other gets it approved — so the index holds a hash
// of each and nothing above internal/storage ever sees either. The one moment
// the codes exist in the clear is the response that hands them out.
type PairingAttempt struct {
	// ID is the opaque identifier of the attempt.
	ID string
	// DeviceName is what the device called itself, and is the only thing an
	// approver knows about what they are letting in. Untrusted, like Device.Name.
	DeviceName string
	// DeviceID names the device this attempt will hand a token to, empty while
	// the attempt is still waiting for approval. It is the approval state rather
	// than a record of it: approving is what mints the device, so an attempt with
	// a device is approved and one without is not.
	DeviceID string
	// CreatedAt is when the attempt was opened.
	CreatedAt time.Time
	// ExpiresAt is when both codes stop being accepted, on the server's clock.
	ExpiresAt time.Time
}

// Approved reports whether someone has approved this attempt, which is the one
// thing standing between a caller with no credential and a device token.
func (a PairingAttempt) Approved() bool { return a.DeviceID != "" }
