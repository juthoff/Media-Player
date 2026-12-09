package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// deviceColumns is the column list every query in this file selects, in the
// order scanDevice reads them.
//
// token_hash is deliberately absent. Nothing above this package sees a stored
// hash: it is compared here, by looking a presented one up, and a repository
// that returned it would make leaking it a matter of one careless response
// body.
const deviceColumns = `id, name, created_at, paired_at, last_seen_at, approver_user_id, approver_name`

// DeviceRepo reads and writes the devices holding a token.
//
// It never returns a token or a hash of one. Authentication happens inside this
// package precisely so that the value a request is matched against does not
// travel: ByToken takes a hash and answers with a device.
type DeviceRepo struct {
	// db is the open index. Repositories hold nothing else: they are cheap
	// value wrappers built on demand rather than long-lived objects.
	db *DB
}

// ByToken returns the device a token hash authenticates, or ErrNotFound.
//
// The hash is looked up rather than compared against candidates, which is what
// the unique index on it is for and what makes the work per request one indexed
// read regardless of how many devices are paired. A device that has been
// approved but has not claimed its token has a null hash and is therefore
// unreachable through here, which is correct: it holds no credential yet.
func (r *DeviceRepo) ByToken(ctx context.Context, tokenHash string) (library.Device, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+deviceColumns+` FROM device WHERE token_hash = ?`, tokenHash)

	device, err := scanDevice(row)
	if err != nil {
		return library.Device{}, fmt.Errorf("reading a device: %w", translate(err))
	}
	return device, nil
}

// List returns every device, newest first, including those approved and not yet
// claimed.
//
// The unclaimed ones are included because leaving them out would hide exactly
// the row an operator is looking for after a mis-approval — that is the state
// they need to undo, and it is the state that has no other way of being seen.
func (r *DeviceRepo) List(ctx context.Context) ([]library.Device, error) {
	devices, err := queryAll(ctx, r.db.reader, scanDevice,
		`SELECT `+deviceColumns+` FROM device ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("listing devices: %w", translate(err))
	}
	return devices, nil
}

// Revoke destroys a device's record, so the token it held stops being accepted
// on the next request that presents it. It returns ErrNotFound when there is no
// such device.
//
// Deleting rather than marking revoked, because the row's only purpose is to
// answer "which device is this token" and "which devices exist to be revoked",
// and a revoked device answers neither. Identifiers are 128 bits of randomness,
// so a deleted one is never minted again and a log line naming it always names
// the same device.
//
// An approved-but-unclaimed device is reached the same way, and the pairing
// attempt waiting on it goes with it: pairing_attempt.device_id is ON DELETE
// CASCADE, so an undone approval leaves nothing claimable behind.
func (r *DeviceRepo) Revoke(ctx context.Context, id string) error {
	return r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// The waiting attempt goes with it through ON DELETE CASCADE, which SQLite
		// leaves inert unless the connection set foreign_keys=on; see dsn.
		result, err := tx.ExecContext(ctx, `DELETE FROM device WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("revoking a device: %w", err)
		}
		if err := requireAffected(result, ErrNotFound); err != nil {
			return fmt.Errorf("revoking a device: %w", err)
		}
		return nil
	})
}

// Seen records that a device has just presented its token.
//
// Called rarely rather than per request — see internal/auth, which decides how
// often — because the index has a single writer connection and a scan can hold
// it. The write is conditional on the device still existing, and a device
// revoked between authenticating and this call simply updates nothing; that is
// not an error worth reporting, since the request it belongs to was authentic
// when it was checked.
func (r *DeviceRepo) Seen(ctx context.Context, id string, at time.Time) error {
	return r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE device SET last_seen_at = ? WHERE id = ?`, formatTime(at), id); err != nil {
			return fmt.Errorf("recording a device's last request: %w", err)
		}
		return nil
	})
}

// scanDevice reads one device row in the column order deviceColumns declares.
//
// The approver is read only when its id is set: mintDevice writes both approver
// columns or neither, so a row with an id and no name is not one this package
// writes, and the id then stands in for the name as it does on the way in.
func scanDevice(row rowScanner) (library.Device, error) {
	var (
		device                   library.Device
		createdAt                string
		pairedAt, lastSeenAt     sql.NullString
		approverID, approverName sql.NullString
	)
	if err := row.Scan(&device.ID, &device.Name, &createdAt, &pairedAt, &lastSeenAt,
		&approverID, &approverName); err != nil {
		return library.Device{}, err
	}
	// The text, not Valid: an empty id names no one, so it reads as NULL does.
	if approverID.String != "" {
		name := approverName.String
		if name == "" {
			name = approverID.String
		}
		device.Approver = &library.HomeAssistantUser{UserID: approverID.String, Name: name}
	}

	var err error
	if device.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.Device{}, err
	}
	if device.PairedAt, err = timePtr(pairedAt); err != nil {
		return library.Device{}, err
	}
	if device.LastSeenAt, err = timePtr(lastSeenAt); err != nil {
		return library.Device{}, err
	}
	return device, nil
}
