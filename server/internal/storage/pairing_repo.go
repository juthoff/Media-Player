package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/juthoff/Media-Player/server/internal/addrgroup"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// pairingColumns is the column list every query in this file selects, in the
// order scanAttempt reads them.
//
// Both hash columns are absent, for the reason token_hash is absent from
// deviceColumns: each is what a credential is matched against, the matching
// happens in this package by looking a presented hash up, and nothing above has
// any use for the stored value. open_addr and admin_issued are absent for the
// same reason: each is a predicate Claim and checkOpenLimits apply inside their
// own queries, and nothing above ever needs to read either back.
const pairingColumns = `id, device_name, device_id, created_at, expires_at`

// mintedAhead reports whether an attempt created at createdAt was minted later
// than now, which only a clock that has since gone backwards produces — a Pi 4
// has no battery-backed RTC, so that is the state before NTP first synchronises
// after boot or after a backward step. Such an attempt is a miss rather than
// revived (#594). The second it was created is still live.
//
// Checking created_at rather than how far ahead expires_at lies bounds the
// horizon by each attempt's own lifetime (#674): Open and Issue write both
// columns from the one now they are given, so expires_at <= now + lifetime is
// created_at <= now, without any later read having to know the lifetime (#688).
// It also settles a lifetime configured shorter across a restart: an attempt
// keeps the lifetime it was minted with, the one its expiresAt promised the
// device. See auth's package comment for what the bound leaves open.
func mintedAhead(createdAt, now time.Time) bool {
	return createdAt.After(now)
}

// NewPairingAttempt is what opening or issuing an attempt records — the
// argument to both Open and Issue.
//
// A parameter object rather than a part-filled library.PairingAttempt, because
// the two hashes it carries are exactly the fields that domain type refuses to
// hold: they are credentials, and the type above this one is the one every other
// layer sees.
type NewPairingAttempt struct {
	// DeviceName is the label the device gave for itself, or the one the
	// operator gave it when the attempt is issued.
	DeviceName string
	// UserCodeHash is the hash of the code the device displays. For an issued
	// attempt nobody is shown a code, and this is the hash of a throwaway
	// secret that exists only to fill the unique, required column.
	UserCodeHash string
	// DeviceCodeHash is the hash of the code the device keeps.
	DeviceCodeHash string
	// Lifetime is how long after the now Open or Issue is given both codes
	// stay accepted. It must satisfy ValidPairingLifetime, a whole number of
	// seconds in (0, MaxPairingLifetime]; anything else is errInvalidLifetime
	// (#692).
	//
	// A duration rather than an expiry, so that storage computes expires_at
	// from the same now it stores as created_at (#688): mintedAhead's horizon
	// equals the attempt's lifetime only while the two share that now, and
	// taking a duration makes that true by construction rather than by every
	// caller's discipline.
	Lifetime time.Duration
	// OpenAddr is the address the opening request came from, api's pairingAddr
	// answer with the port already stripped. Claim requires an exact match
	// against this before it will hand over a token — see 0005's migration
	// comment and issue #83 for why — except on an attempt Issue wrote, where
	// it records the operator's address and binds nothing.
	//
	// Stored in clear where both codes beside it are hashed, and deliberately
	// so: it is a predicate, not a credential, and hashing it would buy
	// nothing an attacker cares about. A home LAN's address space is a few
	// thousand values at most, so a hash of one is reversible by exhaustion in
	// a way sha256(deviceCode) — 128 bits of real entropy — is not; the
	// hashing this package does elsewhere works because the input is
	// unguessable, not because hashing itself hides anything. The row is
	// purged or deleted within minutes either way.
	OpenAddr string
}

// ClaimAttempt is what claiming an approved attempt presents — the argument
// to Claim.
//
// A parameter object rather than three positional strings, because two of the
// three are credential hashes and the third is an address, and nothing about a
// string tells them apart: a transposed call would still compile and would
// surface only as every claim missing, or as a token stored under the wrong
// hash, in exactly the path #83 hardened (#358). A named field cannot be
// swapped by accident the way a positional argument can.
type ClaimAttempt struct {
	// DeviceCodeHash is the hash of the code the device kept from opening the
	// attempt, the one NewPairingAttempt.DeviceCodeHash recorded.
	DeviceCodeHash string
	// TokenHash is the hash of the device token the claim pairs the device
	// with. The token itself is handed back to the device and never stored.
	TokenHash string
	// Addr is the address the claiming request came from, api's pairingAddr
	// answer with the port already stripped. It must equal the attempt's
	// OpenAddr unless Issue wrote the attempt, and is never empty — Claim
	// refuses an empty one outright.
	Addr string
}

// ErrCodeTaken reports that a generated user code collided with one an open
// attempt already holds.
//
// It is separate from ErrConflict because the caller's response is not to
// report a conflict but to generate another code and try again — the contract
// requires generation to retry on collision, and retrying is only correct for
// this one constraint. Every other violation on this table is a fault.
var ErrCodeTaken = errors.New("storage: user code already in use")

// errEmptyOpenAddr reports that Open or Issue was asked to record an attempt
// with no opening address.
//
// Unexported: nothing above this package is meant to branch on it. A caller
// reaching this has a bug — auth.Service.Start and auth.Service.Issue both
// derive addr from a live request and never have an empty one to offer — so
// the right response is whatever internalError already does with an
// unrecognised error, not a new case threaded through two more layers for a
// condition neither should see in practice.
var errEmptyOpenAddr = errors.New("storage: pairing attempt has no opening address")

// errEmptyApproverID reports that ApproveBy was asked to record an approver
// with no user id.
//
// Unexported for the reason errEmptyOpenAddr is: internal/api's ingressUser
// already refuses an identity without an id, so a caller reaching this has a
// bug, and the right response is whatever internalError does with an
// unrecognised error. It is refused here as well because an empty id would be
// stored and then read back as no approver at all (scanDevice), so the device
// ApproveBy returned would name an approver no later read ever does (#1563).
var errEmptyApproverID = errors.New("storage: approver has no user id")

// MaxPairingLifetime is the longest lifetime Open and Issue will record for an
// attempt. Past it, an attempt stops being the short-lived thing the pairing
// flow's safety rests on: its codes are an unauthenticated route to a token
// for as long as they last.
//
// auth.MaxLifetime is this value, and auth refuses a longer configuration at
// startup. This package enforces it again on every write as defence in depth
// (CWE-613, #688), so no future caller can store a row claimable for longer.
const MaxPairingLifetime = 30 * time.Minute

// errInvalidLifetime reports that Open or Issue was asked to record an attempt
// whose lifetime ValidPairingLifetime refuses.
//
// Unexported for the reason errEmptyOpenAddr is: auth.New already refuses
// such a configuration, so a caller reaching this has a bug, and the right
// response is whatever internalError does with an unrecognised error.
var errInvalidLifetime = errors.New("storage: pairing attempt lifetime is out of range")

// ValidPairingLifetime reports whether lifetime is one Open and Issue will
// record: a whole number of seconds in (0, MaxPairingLifetime].
//
// Whole seconds because both stored timestamps are truncated to the second
// (#692): only then is expires_at exactly created_at plus lifetime, whatever
// fraction of a second now carries. A sub-second lifetime could otherwise store
// an attempt already expired at birth, and a fractional one would be stored up
// to a second shorter or longer than asked, so mintedAhead's horizon would
// equal the lifetime only approximately.
//
// Exported so auth.New refuses a configuration by the very rule this package
// enforces on every write, rather than restating it (#695). A predicate rather
// than an error, so errInvalidLifetime stays internal and auth words its own
// operator-facing refusal.
//
// For example, ValidPairingLifetime(5*time.Minute) is true, while
// ValidPairingLifetime(1500*time.Millisecond) is false.
func ValidPairingLifetime(lifetime time.Duration) bool {
	return lifetime >= time.Second && lifetime <= MaxPairingLifetime && lifetime%time.Second == 0
}

// checkLifetime returns errInvalidLifetime, naming lifetime and the ceiling,
// unless ValidPairingLifetime accepts lifetime.
func checkLifetime(lifetime time.Duration) error {
	if !ValidPairingLifetime(lifetime) {
		return fmt.Errorf("%w: %s is not a whole number of seconds in (0, %s]",
			errInvalidLifetime, lifetime, MaxPairingLifetime)
	}
	return nil
}

// validate returns errEmptyOpenAddr if n has no opening address, otherwise
// whatever checkLifetime says about n.Lifetime. Open and Issue both call it
// ahead of every query, each wrapping the answer in its own prefix, so a bug
// path costs neither a write nor a minted device.
//
// The address is refused rather than stored as given: the empty string is the
// default 0005 left on every row from before that migration, specifically so
// such a row can never be claimed. Storing a fresh empty one would open a new
// attempt into that same unclaimable state, silently, and Claim's own empty
// guard exists to make sure that can never happen from its side either — this
// is the side where it would otherwise originate.
func (n NewPairingAttempt) validate() error {
	if n.OpenAddr == "" {
		return errEmptyOpenAddr
	}
	return checkLifetime(n.Lifetime)
}

// record returns the attempt n describes as Open and Issue store it: a fresh
// ID, n's device name, no device yet, and both timestamps derived from the one
// now (#688).
//
// Deriving both here is what makes mintedAhead's horizon equal the attempt's
// lifetime: expires_at <= now + lifetime is created_at <= now only while the
// two columns share a now. Both are truncated like every other repository's
// returned timestamps, so the expiry this reports is the one a later read of
// the same row produces — and, for Open, the one the caller puts in the
// response body beside a deadline the server enforces to the second.
func (n NewPairingAttempt) record(now time.Time) library.PairingAttempt {
	return library.PairingAttempt{
		ID:         library.NewID(library.PrefixPairing),
		DeviceName: n.DeviceName,
		CreatedAt:  storedTime(now),
		ExpiresAt:  storedTime(now.Add(n.Lifetime)),
	}
}

// PairingRepo reads and writes pairing attempts, and owns the three writes that
// span this table and device.
//
// Approve, Issue and Claim are here rather than on DeviceRepo because each has
// to change both tables or neither: approving and issuing each mint the device
// an attempt points at, and claiming destroys the attempt and pairs that device
// in the same breath. Splitting them would put a transaction in a signature, which nothing
// outside this package is meant to hold.
type PairingRepo struct {
	// db is the open index. Repositories hold nothing else: they are cheap
	// value wrappers built on demand rather than long-lived objects.
	db *DB
}

// OpenLimits bounds how many pairing attempts Open will allow at once.
//
// Two counts rather than one, because bounding Global alone — issue #84's
// original design — leaves a single LAN host able to reach it unassisted: a
// SLAAC /64 hands out an effectively unlimited number of source addresses to
// whoever already has the block, no spoofing required, so a flood from one
// machine could hold every Global slot indefinitely and deny pairing to the
// rest of the household. PerAddressGroup bounds how many open attempts one
// caller — one address, or one IPv6 /64, see addrGroup — may hold regardless
// of how far Global is from being reached, which raises the cost of that
// flood fourfold for a literal address (IPv4, or an IPv6 caller that never
// varies it) and, on a LAN with more than one independently-delegated /64,
// requires several such blocks rather than one to reach Global at all.
//
// What it does not close is the case named above: on the ordinary home LAN,
// where the whole household shares one delegated /64, the flooding host and
// every honest device group together. PerAddressGroup then bounds the
// household's own collective ceiling rather than isolating the attacker from
// it, so a flood still denies pairing — cheaper to sustain than reaching
// Global alone would have been, since fewer attempts need refreshing, not
// more expensive. What the grouping does buy is real wherever a flooding host
// is not on the household's own segment — a compromised device already
// isolated onto its own VLAN or guest network, which is a materially
// different attacker than the one sharing the pairing LAN. See #84's closing
// discussion for why this is shipped as a partial mitigation rather than held
// for a design that tells the two apart, which needs a signal address
// grouping alone cannot supply.
//
// #362 routes around that residual rather than tuning it: Issue opens an
// attempt on the operator's behalf, behind the admin token, which neither
// limit applies to and neither counts. A flood can still deny the household
// self-service pairing; it can no longer deny the operator.
//
// A named struct rather than two bare ints on Open's signature is deliberate:
// two same-typed limits are exactly the shape a future transposition would
// compile and silently swap — the same reason Claim takes a ClaimAttempt
// rather than three strings (#358). A named field cannot be swapped by
// accident the way a positional int can. Both fields non-positive disables
// the count entirely and skips the query.
type OpenLimits struct {
	// Global bounds how many attempts may be open across the whole server.
	// Zero or negative is unbounded.
	Global int
	// PerAddressGroup bounds how many of those may share one caller's address
	// group. Zero or negative is unbounded, which is for tests exercising
	// Global in isolation.
	PerAddressGroup int
}

// Open records a new pairing attempt and returns it as stored.
//
// It purges expired attempts first, in the same transaction. The contract says
// expired attempts are deleted rather than merely refused, and this is where
// that happens: an abandoned pairing would otherwise hold its user code against
// the uniqueness rule for ever, and the set both limits count would only grow.
//
// Reaching either limit is ErrTooManyAttempts, the same sentinel and the same
// answer either way — a caller is never told which bound it hit, for the same
// reason a claim never says which of several refusals applies. Neither count
// evicts anything: evicting the oldest would let a flood push out the pairing
// a person is standing in front of, which is the attack these limits exist to
// stop.
//
// A user code that collides with an open attempt's is ErrCodeTaken, which the
// caller answers by generating another and calling again.
func (r *PairingRepo) Open(
	ctx context.Context,
	opening NewPairingAttempt,
	limits OpenLimits,
	now time.Time,
) (library.PairingAttempt, error) {
	// Ahead of purgeExpired too, so this bug path costs one call's worth of an
	// unpurged expired row rather than a transaction; the next successful Open
	// purges it same as any other.
	if err := opening.validate(); err != nil {
		return library.PairingAttempt{}, fmt.Errorf("opening a pairing attempt: %w", err)
	}

	// A cheap refusal on the reader pool, ahead of the writer. Nothing here is
	// authoritative — this call and the one inside writeTx take the same now
	// and the same expires_at filter, so expiry is not what can make them
	// disagree; a transaction committing between the two can, by inserting or
	// deleting a row this one already read. Either way a flood already past
	// either limit is refused without ever taking the single writer connection
	// or opening a transaction for it. The check inside writeTx is the one
	// that decides; this one only decides early when it can decide the same
	// way for free.
	//
	// A sustained flood therefore also suspends purgeExpired: every Open it
	// causes refuses here and writeTx never runs. This is drift against the
	// contract's "expired attempts are deleted rather than merely refused"
	// rather than a hole — an unpurged expired row still fails Claim's own
	// expires_at check and Approve's own purge, and this check's own filter
	// already excludes it from every count, so nothing it does or does not
	// delete changes an answer.
	if err := checkOpenLimits(ctx, r.db.reader, opening.OpenAddr, limits, now); err != nil {
		// ErrTooManyAttempts is returned bare, matching the shape the switch
		// below gives it when the same sentinel comes back from writeTx — a
		// caller matching on it with errors.Is sees one answer regardless of
		// which of the two checks caught it. Anything else here is a reader
		// failure with no context of its own yet, so it gets the same prefix
		// every other exit of this function does.
		if errors.Is(err, ErrTooManyAttempts) {
			return library.PairingAttempt{}, err
		}
		return library.PairingAttempt{}, fmt.Errorf("opening a pairing attempt: %w", err)
	}

	attempt := opening.record(now)

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// INVARIANT: ahead of the count and the insert. Behind either, a dead
		// attempt charges either limit or collides with a freshly minted user
		// code.
		if err := purgeExpired(ctx, tx, now); err != nil {
			return err
		}

		// Approved-but-unclaimed attempts count too: the purge above took the
		// expired rows and a claim deletes its own, so every row left that Issue
		// did not write is in flight, against either limit. Issued rows never
		// count (#362). This is the authoritative check — the
		// one above ran on the reader pool before the purge and could have
		// missed an attempt that has since expired out of its own count.
		if err := checkOpenLimits(ctx, tx, opening.OpenAddr, limits, now); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at, open_addr)
			 VALUES (?, ?, ?, ?, NULL, ?, ?, ?)`,
			attempt.ID, attempt.DeviceName, opening.UserCodeHash, opening.DeviceCodeHash,
			formatTime(attempt.CreatedAt), formatTime(attempt.ExpiresAt), opening.OpenAddr)
		return err
	})
	switch {
	case errors.Is(err, ErrTooManyAttempts):
		return library.PairingAttempt{}, err
	case errors.Is(err, ErrConflict):
		// The only unique constraint a fresh attempt can violate in practice.
		// device_code_hash is 128 bits from a cryptographic source, so a
		// collision there is not a case worth distinguishing; user_code is
		// forty, generated at a rate a household controls, and the contract
		// requires a retry.
		return library.PairingAttempt{}, fmt.Errorf("opening a pairing attempt: %w", ErrCodeTaken)
	case err != nil:
		return library.PairingAttempt{}, fmt.Errorf("opening a pairing attempt: %w", err)
	}
	return attempt, nil
}

// ErrTooManyAttempts reports that opening this attempt would put OpenLimits.Global
// or OpenLimits.PerAddressGroup over its bound — the server as a whole already
// holds as many open attempts as it will, or this caller's address group
// already holds as many as its own smaller share allows. One sentinel for
// both, so a caller cannot tell which was hit.
//
// A sentinel rather than a count, because the number is a policy the caller
// chose and repeating it back says nothing the caller does not know.
var ErrTooManyAttempts = errors.New("storage: too many open pairing attempts")

// Approve marks the attempt holding userCodeHash as approved, minting the device
// its token will be issued to, and returns that device.
//
// Everything happens in one transaction because the two writes are one fact:
// pairing_attempt.device_id is the approval state rather than a record of one,
// so an attempt approved without a device, or a device minted without its
// attempt pointing at it, is a state nothing else in this package expects.
//
// It answers, in the order the contract distinguishes them: ErrNotFound for a
// code that names no unexpired attempt, ErrAmbiguousCode when it somehow names
// more than one, and ErrConflict when the attempt it names has already been
// approved. An expired attempt is left out of the lookup, so it is a miss
// rather than a separate answer — the contract folds "unknown" and "expired"
// into one 404 for approvePairing too. Expired attempts are also purged first,
// as cleanup.
func (r *PairingRepo) Approve(ctx context.Context, userCodeHash string, now time.Time) (library.Device, error) {
	return r.approve(ctx, userCodeHash, nil, now)
}

// ApproveBy approves the attempt holding userCodeHash exactly as Approve does,
// and records approver on the device it mints (ADR 0038).
//
// A separate entry point rather than a nil-able parameter on Approve, so the
// admin-token path and every caller written before Home Assistant approvers
// existed say nothing about one.
//
// An approver whose UserID is empty is refused with errEmptyApproverID, ahead
// of the transaction, so the bug path costs neither a write nor a purge and
// the attempt stays approvable.
func (r *PairingRepo) ApproveBy(
	ctx context.Context,
	userCodeHash string,
	approver library.HomeAssistantUser,
	now time.Time,
) (library.Device, error) {
	if approver.UserID == "" {
		return library.Device{}, fmt.Errorf("approving a pairing attempt: %w", errEmptyApproverID)
	}
	return r.approve(ctx, userCodeHash, &approver, now)
}

// PreviewByUserCode returns the attempt Approve would approve for userCodeHash,
// without approving it, so an approver can check the device's name first
// (previewPairing, ADR 0038).
//
// It answers exactly what Approve would at the same moment — ErrNotFound,
// ErrAmbiguousCode or ErrConflict — because both go through attemptsByUserCode
// and approvableAttempt. It reads the reader pool and promises nothing: an
// approval after it can still be refused, through expiry or a concurrent
// approval. Being a read, it does not purge as Approve does.
func (r *PairingRepo) PreviewByUserCode(
	ctx context.Context,
	userCodeHash string,
	now time.Time,
) (library.PairingAttempt, error) {
	// Translated here rather than inside attemptsByUserCode: in Approve its errors
	// reach writeTx, which translates them, and translate is not idempotent.
	attempts, err := attemptsByUserCode(ctx, r.db.reader, userCodeHash, now)
	if err != nil {
		return library.PairingAttempt{}, fmt.Errorf("previewing a pairing attempt: %w", translate(err))
	}
	attempt, err := approvableAttempt(attempts, now)
	if err != nil {
		return library.PairingAttempt{}, fmt.Errorf("previewing a pairing attempt: %w", err)
	}
	return attempt, nil
}

// approvableAttempt is the one attempt among those a user code names that an
// approval may act on, or the sentinel the contract answers instead: ErrNotFound
// for none, ErrAmbiguousCode for more than one, ErrNotFound for one minted later
// than now, and ErrConflict for one already approved. attempts must already
// exclude expired ones. Approve and PreviewByUserCode share it so the two
// cannot answer the same code differently.
func approvableAttempt(attempts []library.PairingAttempt, now time.Time) (library.PairingAttempt, error) {
	switch {
	case len(attempts) == 0:
		return library.PairingAttempt{}, ErrNotFound
	case len(attempts) > 1:
		// The unique index makes this unreachable, and it is checked anyway:
		// the contract requires an ambiguous code to be refused outright rather
		// than resolved by picking one, and a future migration that relaxed
		// that index would otherwise turn this into a silent choice between two
		// devices.
		return library.PairingAttempt{}, ErrAmbiguousCode
	}
	attempt := attempts[0]
	// Excluding expired attempts does not exclude one minted under a clock that
	// read later than now; it is refused here, before anything is minted for it
	// (#594).
	if mintedAhead(attempt.CreatedAt, now) {
		return library.PairingAttempt{}, ErrNotFound
	}
	if attempt.Approved() {
		return library.PairingAttempt{}, ErrConflict
	}
	return attempt, nil
}

// approve is Approve and ApproveBy: approver is nil for the admin token's
// approval and names the Home Assistant user for the other.
func (r *PairingRepo) approve(
	ctx context.Context,
	userCodeHash string,
	approver *library.HomeAssistantUser,
	now time.Time,
) (library.Device, error) {
	var device library.Device

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// Cleanup rather than correctness: attemptsByUserCode bounds expiry
		// itself, so no answer below depends on this purge. It reclaims expired
		// rows and the unclaimed devices they minted.
		if err := purgeExpired(ctx, tx, now); err != nil {
			return err
		}

		attempts, err := attemptsByUserCode(ctx, tx, userCodeHash, now)
		if err != nil {
			return err
		}
		attempt, err := approvableAttempt(attempts, now)
		if err != nil {
			return err
		}

		device, err = mintDevice(ctx, tx, attempt.DeviceName, approver, now)
		if err != nil {
			return err
		}

		// Conditional on the attempt still being unapproved, so two approvals
		// racing for the same code cannot both mint a device: the second affects
		// no row, and the transaction it is in rolls its own device insert back.
		result, err := tx.ExecContext(ctx,
			`UPDATE pairing_attempt SET device_id = ? WHERE id = ? AND device_id IS NULL`,
			device.ID, attempt.ID)
		if err != nil {
			return err
		}
		return requireAffected(result, ErrConflict)
	})
	if err != nil {
		return library.Device{}, fmt.Errorf("approving a pairing attempt: %w", err)
	}
	return device, nil
}

// Issue records a pairing attempt that is already approved, on the operator's
// behalf, and returns it with the device it will pair.
//
// It is the way around the residual OpenLimits documents (#362): on a home LAN
// whose devices all share one /64, a flood can hold every slot Open will hand
// out, and nothing at the address layer tells that flood apart from the
// household. An issued attempt is minted by someone holding the admin token,
// so neither limit applies to it and neither counts it — see checkOpenLimits —
// and Claim accepts its device code from any address, since the operator who
// asked for it is not the device that will redeem it.
//
// issuing.OpenAddr records the operator's address and binds nothing. It is
// still required — an empty one is errEmptyOpenAddr, as on Open — so no fresh
// row ever carries the ” 0005 reserves for rows that predate it, whichever
// way the row was written. issuing.UserCodeHash is still stored,
// because the column is unique and required; the caller is expected to hash
// a throwaway secret nobody is shown, so no approval can ever name the row.
//
// Expired attempts are purged first, as Open does. The device and the attempt
// are written in one transaction, so any failure leaves neither behind. Every
// unique violation is a fault rather than ErrCodeTaken: both hashes come from
// 128-bit secrets, so a collision is a broken entropy source, not something to
// retry.
func (r *PairingRepo) Issue(
	ctx context.Context,
	issuing NewPairingAttempt,
	now time.Time,
) (library.PairingAttempt, library.Device, error) {
	// Ahead of the transaction for the same reason Open checks first: a bug
	// path should not cost a write, and must not leave a minted device behind.
	if err := issuing.validate(); err != nil {
		return library.PairingAttempt{}, library.Device{}, fmt.Errorf("issuing a pairing attempt: %w", err)
	}

	attempt := issuing.record(now)
	var device library.Device

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := purgeExpired(ctx, tx, now); err != nil {
			return err
		}

		var err error
		device, err = mintDevice(ctx, tx, issuing.DeviceName, nil, now)
		if err != nil {
			return err
		}
		attempt.DeviceID = device.ID

		_, err = tx.ExecContext(ctx,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at, open_addr, admin_issued)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)`,
			attempt.ID, attempt.DeviceName, issuing.UserCodeHash, issuing.DeviceCodeHash,
			device.ID, formatTime(attempt.CreatedAt), formatTime(attempt.ExpiresAt), issuing.OpenAddr)
		return err
	})
	if err != nil {
		return library.PairingAttempt{}, library.Device{}, fmt.Errorf("issuing a pairing attempt: %w", err)
	}
	return attempt, device, nil
}

// mintDevice inserts a device that has no token yet and returns it.
//
// Shared by Approve and Issue, the two writes that create the device an
// attempt points at; it runs inside the caller's transaction so the device and
// the attempt naming it land together or not at all.
//
// approver is the Home Assistant user who approved it, or nil; both approver
// columns are written from it together, so a row never holds one without the
// other (migration 0020). A non-nil approver always has a user id: ApproveBy,
// the only caller that passes one, refuses an empty id before it gets here.
func mintDevice(
	ctx context.Context,
	tx *sql.Tx,
	name string,
	approver *library.HomeAssistantUser,
	now time.Time,
) (library.Device, error) {
	device := library.Device{
		ID:        library.NewID(library.PrefixDevice),
		Name:      name,
		CreatedAt: storedTime(now),
	}
	var approverID, approverName sql.NullString
	if approver != nil {
		recorded := *approver
		device.Approver = &recorded
		approverID = sql.NullString{String: recorded.UserID, Valid: true}
		approverName = sql.NullString{String: recorded.Name, Valid: true}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO device (id, name, token_hash, created_at, paired_at, last_seen_at, approver_user_id, approver_name)
		 VALUES (?, ?, NULL, ?, NULL, NULL, ?, ?)`,
		device.ID, device.Name, formatTime(now), approverID, approverName); err != nil {
		return library.Device{}, err
	}
	return device, nil
}

// Claim consumes the approved attempt holding claiming.DeviceCodeHash and pairs
// the device it names with claiming.TokenHash, returning that device.
//
// The attempt is consumed by one conditional write. The DELETE names the hash,
// requires an approval, requires the attempt to be unexpired and not minted
// later than now (a clock gone backwards; #594, #674), requires
// claiming.Addr to match the one Open recorded (an attempt Issue wrote is
// exempt; see below), and whether it returned a row is the whole answer: a
// read, a check and a later write would let two concurrent claims both
// succeed, which is exactly the outcome that leaves a stolen device code
// working while the real device also works and nothing looks wrong.
//
// The address check is folded into that same conditional rather than tested
// separately, for the same race-freedom reason and for what it does to a miss:
// the address is a predicate on the delete only, and claimMiss never reads it.
// Because claimMiss only ever matches an unapproved attempt (device_id IS
// NULL), a wrong address presented against an approved one matches neither
// query and falls straight through to ErrNotFound, with no branch of its own
// that a caller — or a timing difference in the response — could tell apart
// from an unknown or expired code.
//
// That indistinguishability starts at approval, not before: an unapproved
// attempt polled from any non-empty address still answers ErrPendingApproval,
// since the binding is enforced where the token is handed over rather than on
// every read of the row. (An empty address never reaches that far — see the
// guard below.) A captured code can still be polled to confirm it is live;
// what this closes is claiming it once it is live.
//
// A miss is then told apart inside the same transaction, and only there, so the
// distinction cannot be raced either. An attempt still waiting for approval is
// ErrPendingApproval, which is not a refusal — answering it as one would end the
// device's polling loop before approval could ever arrive. Everything else is
// ErrNotFound: unknown, expired, an approved attempt claimed from the wrong
// address, and already claimed are one answer on purpose, because telling them
// apart tells a caller working through guesses which of them was close.
//
// An attempt Issue wrote is the exception to the address match: its open_addr
// is the operator's, never the claiming device's, so it is claimed from any
// non-empty address (#362). It is approved from birth, so it never reaches
// claimMiss's pending branch and its misses are ErrNotFound like any other.
func (r *PairingRepo) Claim(
	ctx context.Context,
	claiming ClaimAttempt,
	now time.Time,
) (library.Device, error) {
	var device library.Device

	// An empty claiming.Addr can never be an attempt's own: Open and Issue both
	// refuse one for the same reason. Rejected here rather than left to the
	// equality check below so that a pre-0005 row's '' default can never be a
	// live match, whatever a future caller passes. It is also the only thing
	// holding an issued attempt, which skips that check, to a non-empty address.
	if claiming.Addr == "" {
		return library.Device{}, fmt.Errorf("claiming a pairing attempt: %w", ErrNotFound)
	}

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var deviceID string
		// INVARIANT: never widen this to also match a stored '' — that is
		// 0005's default for an attempt opened before the migration, kept
		// deliberately unclaimable, and the claiming.Addr == "" guard above only
		// closes the other half of the same invariant (issue #83). The one
		// exemption from the address match is admin_issued, an attempt Issue
		// wrote on the operator's behalf, whose open_addr is the operator's and
		// so can never be the claiming device's (issue #362).
		//
		// INVARIANT: the created_at bound agrees with mintedAhead only because
		// stored timestamps are whole seconds and formatTime truncates; storing
		// sub-second ones would split the two (#594, #674).
		err := tx.QueryRowContext(ctx,
			`DELETE FROM pairing_attempt
			 WHERE device_code_hash = ? AND device_id IS NOT NULL
			   AND expires_at > ? AND created_at <= ?
			   AND (open_addr = ? OR admin_issued = 1)
			 RETURNING device_id`,
			claiming.DeviceCodeHash, formatTime(now), formatTime(now),
			claiming.Addr).Scan(&deviceID)

		if errors.Is(err, sql.ErrNoRows) {
			return claimMiss(ctx, tx, claiming.DeviceCodeHash, now)
		}
		if err != nil {
			return err
		}

		// Conditional on the device still being unpaired. The attempt has already
		// been consumed by the DELETE above, so this can only fail if the device
		// was revoked or paired by something else between the two statements —
		// inside one transaction on a single-writer pool, neither is reachable,
		// and the condition is what keeps it that way if either ever becomes so.
		result, err := tx.ExecContext(ctx,
			`UPDATE device SET token_hash = ?, paired_at = ?
			 WHERE id = ? AND token_hash IS NULL`,
			claiming.TokenHash, formatTime(now), deviceID)
		if err != nil {
			return err
		}
		if err := requireAffected(result, ErrNotFound); err != nil {
			return err
		}

		// Read back rather than assembled here, so the device this response
		// carries is the row as stored — including the paired_at the UPDATE above
		// just wrote, which the same transaction can already see.
		row := tx.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM device WHERE id = ?`, deviceID)
		device, err = scanDevice(row)
		return err
	})
	if err != nil {
		return library.Device{}, fmt.Errorf("claiming a pairing attempt: %w", err)
	}
	return device, nil
}

// ErrPendingApproval reports that a pairing attempt exists and is still waiting
// for someone to approve it. It is a state rather than a refusal: the device
// that asked is meant to keep polling.
var ErrPendingApproval = errors.New("storage: pairing attempt is awaiting approval")

// ErrAmbiguousCode reports that a user code named more than one open attempt.
var ErrAmbiguousCode = errors.New("storage: user code matches more than one attempt")

// claimMiss decides why a claim's conditional delete matched nothing.
//
// It runs inside the claim's own transaction, which is what makes the answer
// trustworthy: on the single-writer pool nothing can change the row between the
// delete and this read, so "still pending" cannot be reported for an attempt
// that has just been claimed by someone else.
//
// It does not consider the opening address: that check lives only on the
// delete above, and this query's own device_id IS NULL filter is what keeps
// the two in step — an approved attempt never appears here, so a delete that
// missed because the address was wrong for an approved attempt still ends up
// at ErrNotFound below rather than at a pending answer this function was never
// asked whether the address agreed with.
func claimMiss(ctx context.Context, tx *sql.Tx, deviceCodeHash string, now time.Time) error {
	var createdAt, expiresAt string
	// INVARIANT: device_id IS NULL is why this needs no open_addr predicate of
	// its own — it keeps an approved attempt out of this query's result
	// entirely, which is what makes a wrong-address claim on one fall through
	// to ErrNotFound below rather than being told apart here (issue #83).
	err := tx.QueryRowContext(ctx,
		`SELECT created_at, expires_at FROM pairing_attempt WHERE device_code_hash = ? AND device_id IS NULL`,
		deviceCodeHash).Scan(&createdAt, &expiresAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	}

	// The purge has not run in this transaction, so an unapproved attempt found
	// here may still be past its expiry. Expiry is decided against the server's
	// clock and never against anything the caller restated.
	deadline, err := parseTime(expiresAt)
	if err != nil {
		return err
	}
	minted, err := parseTime(createdAt)
	if err != nil {
		return err
	}
	if !now.Before(deadline) || mintedAhead(minted, now) {
		return ErrNotFound
	}
	// Reached from any address: only the token-issuing delete above is bound to
	// open_addr, so a poll for an attempt still awaiting approval is told to
	// keep waiting whoever asks (issue #83).
	return ErrPendingApproval
}

// Pending returns the attempt a device code names while it is still waiting for
// approval, which is what a polling device is told to wait against.
//
// Only unapproved, unexpired attempts are visible here. An approved one is not
// this caller's business — it is claimed rather than reported on — and an
// expired one is a miss, as is one minted later than now, which only a clock
// gone backwards produces (#594, #674).
func (r *PairingRepo) Pending(ctx context.Context, deviceCodeHash string, now time.Time) (library.PairingAttempt, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+pairingColumns+` FROM pairing_attempt
		 WHERE device_code_hash = ? AND device_id IS NULL AND expires_at > ?`,
		deviceCodeHash, formatTime(now))

	attempt, err := scanAttempt(row)
	if err != nil {
		return library.PairingAttempt{}, fmt.Errorf("reading a pairing attempt: %w", translate(err))
	}
	// Checked on the parsed value rather than as a second SQL bound, so a row
	// whose created_at cannot be read still reaches scanAttempt and is reported
	// as the fault it is rather than folded into a miss (#594).
	if mintedAhead(attempt.CreatedAt, now) {
		return library.PairingAttempt{}, fmt.Errorf("reading a pairing attempt: %w", ErrNotFound)
	}
	return attempt, nil
}

// purgeExpired deletes every attempt past its expiry, along with the device an
// approved or issued one minted if that device never collected its token.
//
// Deleting rather than filtering them out of each query is what the contract
// asks for, and it is also what makes the user-code uniqueness rule mean what it
// says: the index covers every row that exists, so it covers exactly the open
// and approved-but-unclaimed set once the expired ones are gone.
//
// The device goes too because nothing can ever pair it once its attempt is
// gone, and leaving it would keep an unpairable row in listDevices until an
// operator revoked it by hand — the ordinary outcome of an issued code nobody
// redeemed, and Issue has no cap to bound how many of those pile up (#362).
// A device that already holds a token is untouched: its attempt was consumed
// by the claim, so no expired attempt points at it.
func purgeExpired(ctx context.Context, tx *sql.Tx, now time.Time) error {
	cutoff := formatTime(now)
	// Devices first: deleting one cascades to the attempt naming it, and the
	// attempt is the only record of which devices are this purge's to take.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM device
		 WHERE token_hash IS NULL
		   AND id IN (SELECT device_id FROM pairing_attempt
		              WHERE expires_at <= ? AND device_id IS NOT NULL)`, cutoff); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`DELETE FROM pairing_attempt WHERE expires_at <= ?`, cutoff)
	return err
}

// queryer is the part of *sql.DB and *sql.Tx checkOpenLimits needs, so the
// same function can run the identical query against the reader pool before a
// transaction opens and against the transaction that will actually decide. It
// is also what queryAll runs a listing against, for the same reason: one loop
// serves a read on the reader pool and one inside a transaction.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// addrGroup returns the key OpenLimits.PerAddressGroup counts an address by:
// addrgroup.Key for anything that parses as an IP — its /64 for IPv6, the
// address itself for IPv4, with an IPv4-mapped address unmapped so it shares
// a group with its dotted spelling.
//
// The rule is internal/addrgroup's, shared with the listener's connection cap
// in internal/api; this wrapper only decides what a string that is not an IP
// becomes. Anything that fails to parse — the raw RemoteAddr a Unix socket or
// a malformed request leaves clientAddr with — is returned as given. There is
// no block to group a string by, and grouping it with itself is the same as
// not grouping it, which is the correct answer for a value this function
// cannot interpret as an address.
//
// The key is never stored: checkOpenLimits recomputes it from each row's
// open_addr on every check, so changing the rule needs no migration.
func addrGroup(addr string) string {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	return addrgroup.Key(ip)
}

// checkOpenLimits reports ErrTooManyAttempts once as many attempts already
// exist as either of limits allows — so at most limits.Global coexist, and at
// most limits.PerAddressGroup share addr's group — counted against every
// unexpired row q can currently see as of now, except those Issue wrote. An
// issued attempt is not what either limit rations, and counting it would let
// the operator's own pairings crowd out a device's.
//
// Called twice, against two different queriers, and only one of them is
// trusted. Both take the caller's one now and the same expires_at filter, so
// expiry is never what makes them disagree — purgeExpired deletes exactly the
// rows this predicate already excludes, and the reader-pool call excludes
// them itself since it has no purge of its own to run. What can make them
// disagree is a transaction committing between the two: another Open
// inserting a row, or a Claim deleting one, after the first call has already
// read. Called first against the reader pool, ahead of Open's transaction,
// that gap can only produce a false refusal, never a false acceptance — the
// reader pool sees a snapshot that is at most one commit stale, so a count it
// reports is never lower than what the transaction below will find, only
// possibly higher. That costs availability rather than the invariant the
// limits exist for. Called again inside that transaction, on the
// single-writer connection, where nothing else can be committing at the same
// time, the same query is exact and is what actually decides.
func checkOpenLimits(ctx context.Context, q queryer, addr string, limits OpenLimits, now time.Time) error {
	if limits.Global <= 0 && limits.PerAddressGroup <= 0 {
		return nil
	}

	rows, err := q.QueryContext(ctx,
		`SELECT open_addr FROM pairing_attempt WHERE expires_at > ? AND admin_issued = 0`, formatTime(now))
	if err != nil {
		return err
	}
	defer rows.Close()

	group := addrGroup(addr)
	var total, inGroup int
	for rows.Next() {
		var openAddr string
		if err := rows.Scan(&openAddr); err != nil {
			return err
		}
		total++
		if addrGroup(openAddr) == group {
			inGroup++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if limits.Global > 0 && total >= limits.Global {
		return ErrTooManyAttempts
	}
	if limits.PerAddressGroup > 0 && inGroup >= limits.PerAddressGroup {
		return ErrTooManyAttempts
	}
	return nil
}

// attemptsByUserCode reads every unexpired attempt holding a user code, through
// q: Approve's write transaction or PreviewByUserCode's reader.
//
// It returns a slice where a single row would do, because the caller has to be
// able to tell "one" from "more than one": the contract requires an ambiguous
// code to be refused rather than resolved, and a query that took the first row
// could not report the difference.
//
// The expiry bound is what lets a read answer as Approve does without purging;
// inside Approve, which purges first, it excludes nothing.
func attemptsByUserCode(
	ctx context.Context,
	q queryer,
	userCodeHash string,
	now time.Time,
) ([]library.PairingAttempt, error) {
	return queryAll(ctx, q, scanAttempt,
		`SELECT `+pairingColumns+` FROM pairing_attempt WHERE user_code_hash = ? AND expires_at > ?`,
		userCodeHash, formatTime(now))
}

// scanAttempt reads one pairing_attempt row in the column order pairingColumns
// declares.
func scanAttempt(row rowScanner) (library.PairingAttempt, error) {
	var (
		attempt              library.PairingAttempt
		deviceID             sql.NullString
		createdAt, expiresAt string
	)
	if err := row.Scan(&attempt.ID, &attempt.DeviceName,
		&deviceID, &createdAt, &expiresAt); err != nil {
		return library.PairingAttempt{}, err
	}
	attempt.DeviceID = deviceID.String

	var err error
	if attempt.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.PairingAttempt{}, err
	}
	if attempt.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return library.PairingAttempt{}, err
	}
	return attempt, nil
}
