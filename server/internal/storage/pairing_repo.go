package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// pairingColumns is the column list every query in this file selects, in the
// order scanAttempt reads them.
//
// Both hash columns are absent, for the reason token_hash is absent from
// deviceColumns: each is what a credential is matched against, the matching
// happens in this package by looking a presented hash up, and nothing above has
// any use for the stored value.
const pairingColumns = `id, device_name, device_id, created_at, expires_at`

// NewPairingAttempt is what opening an attempt records.
//
// A parameter object rather than a part-filled library.PairingAttempt, because
// the two hashes it carries are exactly the fields that domain type refuses to
// hold: they are credentials, and the type above this one is the one every other
// layer sees.
type NewPairingAttempt struct {
	// DeviceName is the label the device gave for itself.
	DeviceName string
	// UserCodeHash is the hash of the code the device displays.
	UserCodeHash string
	// DeviceCodeHash is the hash of the code the device keeps.
	DeviceCodeHash string
	// ExpiresAt is when both codes stop being accepted.
	ExpiresAt time.Time
}

// ErrCodeTaken reports that a generated user code collided with one an open
// attempt already holds.
//
// It is separate from ErrConflict because the caller's response is not to
// report a conflict but to generate another code and try again — the contract
// requires generation to retry on collision, and retrying is only correct for
// this one constraint. Every other violation on this table is a fault.
var ErrCodeTaken = errors.New("storage: user code already in use")

// PairingRepo reads and writes pairing attempts, and owns the two writes that
// span this table and device.
//
// Approve and Claim are here rather than on DeviceRepo because each has to
// change both tables or neither: approving mints the device an attempt points
// at, and claiming destroys the attempt and pairs that device in the same
// breath. Splitting them would put a transaction in a signature, which nothing
// outside this package is meant to hold.
type PairingRepo struct {
	// db is the open index. Repositories hold nothing else: they are cheap
	// value wrappers built on demand rather than long-lived objects.
	db *DB
}

// Open records a new pairing attempt and returns it as stored.
//
// It purges expired attempts first, in the same transaction. The contract says
// expired attempts are deleted rather than merely refused, and this is where
// that happens: an abandoned pairing would otherwise hold its user code against
// the uniqueness rule for ever, and the set the global cap counts would only
// grow.
//
// maxOpen bounds how many attempts may be open at once across the whole server,
// counted after the purge. Reaching it is ErrTooManyAttempts and evicts nothing:
// evicting the oldest would let a flood push out the pairing a person is
// standing in front of, which is the attack the cap exists to stop. A maxOpen of
// zero or less is unbounded.
//
// A user code that collides with an open attempt's is ErrCodeTaken, which the
// caller answers by generating another and calling again.
func (r *PairingRepo) Open(
	ctx context.Context,
	opening NewPairingAttempt,
	maxOpen int,
	now time.Time,
) (library.PairingAttempt, error) {
	attempt := library.PairingAttempt{
		ID:         library.NewID(library.PrefixPairing),
		DeviceName: opening.DeviceName,
		CreatedAt:  now.UTC().Truncate(time.Second),
		// Truncated like every other repository's returned timestamps, so the
		// expiry this reports is the one a later read of the same row produces —
		// and, on this attempt in particular, the one the caller puts in the
		// response body beside a deadline the server enforces to the second.
		ExpiresAt: opening.ExpiresAt.UTC().Truncate(time.Second),
	}

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// INVARIANT: ahead of the count and the insert. Behind either, a dead
		// attempt charges the cap or collides with a freshly minted user code.
		if err := purgeExpired(ctx, tx, now); err != nil {
			return err
		}

		if maxOpen > 0 {
			var open int
			// Approved-but-unclaimed attempts count too: the purge took the expired
			// rows and a claim deletes its own, so every row left is in flight.
			if err := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM pairing_attempt`).Scan(&open); err != nil {
				return err
			}
			if open >= maxOpen {
				return ErrTooManyAttempts
			}
		}

		_, err := tx.ExecContext(ctx,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
			 VALUES (?, ?, ?, ?, NULL, ?, ?)`,
			attempt.ID, attempt.DeviceName, opening.UserCodeHash, opening.DeviceCodeHash,
			formatTime(now), formatTime(attempt.ExpiresAt))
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

// ErrTooManyAttempts reports that the server already holds as many open pairing
// attempts as it will.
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
// approved. Expired attempts are purged first, so an expired one is a miss
// rather than a separate answer — the contract folds "unknown" and "expired"
// into one 404 for approvePairing too.
func (r *PairingRepo) Approve(ctx context.Context, userCodeHash string, now time.Time) (library.Device, error) {
	var device library.Device

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := purgeExpired(ctx, tx, now); err != nil {
			return err
		}

		attempts, err := attemptsByUserCode(ctx, tx, userCodeHash)
		if err != nil {
			return err
		}
		switch {
		case len(attempts) == 0:
			return ErrNotFound
		case len(attempts) > 1:
			// The unique index makes this unreachable, and it is checked anyway:
			// the contract requires an ambiguous code to be refused outright
			// rather than resolved by picking one, and a future migration that
			// relaxed that index would otherwise turn this into a silent choice
			// between two devices.
			return ErrAmbiguousCode
		}
		attempt := attempts[0]
		if attempt.Approved() {
			return ErrConflict
		}

		device = library.Device{
			ID:        library.NewID(library.PrefixDevice),
			Name:      attempt.DeviceName,
			CreatedAt: now.UTC().Truncate(time.Second),
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO device (id, name, token_hash, created_at, paired_at, last_seen_at)
			 VALUES (?, ?, NULL, ?, NULL, NULL)`,
			device.ID, device.Name, formatTime(now)); err != nil {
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
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return library.Device{}, fmt.Errorf("approving a pairing attempt: %w", err)
	}
	return device, nil
}

// Claim consumes the approved attempt holding deviceCodeHash and pairs the
// device it names with tokenHash, returning that device.
//
// The attempt is consumed by one conditional write. The DELETE names the hash,
// requires an approval and requires the attempt to be unexpired, and whether it
// returned a row is the whole answer: a read, a check and a later write would
// let two concurrent claims both succeed, which is exactly the outcome that
// leaves a stolen device code working while the real device also works and
// nothing looks wrong.
//
// A miss is then told apart inside the same transaction, and only there, so the
// distinction cannot be raced either. An attempt still waiting for approval is
// ErrPendingApproval, which is not a refusal — answering it as one would end the
// device's polling loop before approval could ever arrive. Everything else is
// ErrNotFound: unknown, expired, and already claimed are one answer on purpose,
// because telling them apart tells a caller working through guesses which of
// them was close.
func (r *PairingRepo) Claim(
	ctx context.Context,
	deviceCodeHash, tokenHash string,
	now time.Time,
) (library.Device, error) {
	var device library.Device

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var deviceID string
		err := tx.QueryRowContext(ctx,
			`DELETE FROM pairing_attempt
			 WHERE device_code_hash = ? AND device_id IS NOT NULL AND expires_at > ?
			 RETURNING device_id`,
			deviceCodeHash, formatTime(now)).Scan(&deviceID)

		if errors.Is(err, sql.ErrNoRows) {
			return claimMiss(ctx, tx, deviceCodeHash, now)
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
			tokenHash, formatTime(now), deviceID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrNotFound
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
func claimMiss(ctx context.Context, tx *sql.Tx, deviceCodeHash string, now time.Time) error {
	var expiresAt string
	err := tx.QueryRowContext(ctx,
		`SELECT expires_at FROM pairing_attempt WHERE device_code_hash = ? AND device_id IS NULL`,
		deviceCodeHash).Scan(&expiresAt)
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
	if !now.Before(deadline) {
		return ErrNotFound
	}
	return ErrPendingApproval
}

// Pending returns the attempt a device code names while it is still waiting for
// approval, which is what a polling device is told to wait against.
//
// Only unapproved, unexpired attempts are visible here. An approved one is not
// this caller's business — it is claimed rather than reported on — and an
// expired one is a miss.
func (r *PairingRepo) Pending(ctx context.Context, deviceCodeHash string, now time.Time) (library.PairingAttempt, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+pairingColumns+` FROM pairing_attempt
		 WHERE device_code_hash = ? AND device_id IS NULL AND expires_at > ?`,
		deviceCodeHash, formatTime(now))

	attempt, err := scanAttempt(row)
	if err != nil {
		return library.PairingAttempt{}, fmt.Errorf("reading a pairing attempt: %w", translate(err))
	}
	return attempt, nil
}

// purgeExpired deletes every attempt past its expiry.
//
// Deleting rather than filtering them out of each query is what the contract
// asks for, and it is also what makes the user-code uniqueness rule mean what it
// says: the index covers every row that exists, so it covers exactly the open
// and approved-but-unclaimed set once the expired ones are gone.
func purgeExpired(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx,
		`DELETE FROM pairing_attempt WHERE expires_at <= ?`, formatTime(now))
	return err
}

// attemptsByUserCode reads every attempt holding a user code.
//
// It returns a slice where a single row would do, because the caller has to be
// able to tell "one" from "more than one": the contract requires an ambiguous
// code to be refused rather than resolved, and a query that took the first row
// could not report the difference.
func attemptsByUserCode(ctx context.Context, tx *sql.Tx, userCodeHash string) ([]library.PairingAttempt, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+pairingColumns+` FROM pairing_attempt WHERE user_code_hash = ?`, userCodeHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var attempts []library.PairingAttempt
	for rows.Next() {
		attempt, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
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
