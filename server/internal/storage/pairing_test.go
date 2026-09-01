// Tests for the two repositories device pairing is built on — DeviceRepo and
// PairingRepo — and for the schema constraints in 0002_device_pairing.sql that
// carry the flow's safety properties.
//
// Package storage_test, like the rest of the external files here: Open, the two
// repository accessors and the sentinels are the whole surface internal/auth
// uses, and asserting from outside proves that is enough. Every scenario runs
// against a real, migrated SQLite index in a t.TempDir(), because what is under
// test largely *is* the database — a unique index that tolerates NULLs, an ON
// DELETE CASCADE, and a conditional write that has to consume an attempt exactly
// once. A fake would confirm the fake.
//
// The hashes below are ordinary strings rather than real digests. This layer
// stores and matches whatever it is handed and never computes one, so a readable
// value makes a failure say which credential it was about; internal/auth is
// where hashing is asserted.
//
// One scenario claims one attempt from two goroutines at once. It is the reason
// this package is worth running under `make test-race`: the property it pins is
// that exactly one caller can ever come away with a device, and a data race in
// the test itself would make that reading unreliable. That target rather than a
// bare `go test -race` — the detector needs cgo, and the raw command takes
// whatever CGO_ENABLED the calling shell happens to carry rather than the
// Makefile's own.
//
// Scenarios:
//  1. the migration adds both tables with the columns and indexes the flow
//     rests on — checks: the column names of device and pairing_attempt, and
//     the five index names 0002 declares
//  2. an attempt is opened, approved and claimed exactly once — checks:
//     PairingAttempt.ID's prefix, DeviceName, CreatedAt, ExpiresAt and
//     Approved(); Device.ID's prefix, Name, CreatedAt and PairedAt after the
//     approval and after the claim
//  3. a user code already in use is reported as a collision to retry — checks:
//     that the second Open returns ErrCodeTaken, that a different code is
//     accepted, and the rows afterwards
//  4. two claims of one approved attempt cannot both succeed — checks: how many
//     of two concurrent Claims returned a device, the error the other got, and
//     the rows in pairing_attempt afterwards
//  5. any number of approved but unclaimed devices coexist — checks: the count
//     and PairedAt of the devices List returns after three approvals
//  6. revoking an approved device takes the attempt waiting on it — checks: the
//     rows in pairing_attempt after the revocation, and the error a claim of
//     that attempt gets
//  7. devices are listed newest first, including the unclaimed — checks: the
//     order of Device.ID, and the PairedAt of the unclaimed row
//  8. an attempt already approved is refused a second approval — checks:
//     Approve's error, and that no second device was minted
//  9. the open cap refuses, and the purge is what frees it — checks: Open's
//     error at the cap, that Open succeeds once the clock has passed the
//     attempts' expiry, and the rows left behind
//  10. a pending attempt is visible until it is approved or expires — checks:
//     Pending's returned ID and ExpiresAt, and its error after approval and
//     past expiry
//  11. a claim tells a waiting attempt from a missing one — checks: Claim's
//     error for an unapproved attempt, for an unknown code, and for an
//     unapproved attempt past its expiry
//  12. a device's last request is recorded, and an unknown one cannot be
//     revoked — checks: Device.LastSeenAt after Seen, Revoke's error for an
//     identifier the index does not hold, and that Seen against a device that
//     has been revoked is not an error
//
// Out of scope:
//   - The hashing itself, which happens in internal/auth. This layer is handed
//     a string and stores it.
//   - The order two writers are served in. The writer pool is one connection by
//     construction, so scenario 4 asserts the outcome rather than the schedule.
//   - Ambiguous user codes. pairing_attempt_user_code_unique makes two open
//     attempts sharing one unreachable, which is scenario 3; ErrAmbiguousCode
//     exists for a future migration that relaxed the index, and cannot be
//     reached from here without dropping it.
package storage_test

import (
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// pairingBase is when every scenario in this file starts. A whole second in UTC,
// because the index stores timestamps to the second and an expectation carrying
// more precision would not compare equal to itself.
var pairingBase = time.Date(2026, 3, 1, 20, 15, 0, 0, time.UTC)

// pairingLifetime is how long the attempts below stay claimable. It is the
// caller's choice rather than the schema's — this layer is told an expiry — so
// any value does, and five minutes is what internal/auth actually passes.
const pairingLifetime = 5 * time.Minute

// openPairingIndex opens a migrated, empty index and returns it with the path it
// lives at.
//
// It is openIndex plus the path, which two scenarios need: "the row is gone" and
// "the row is refused" are different facts, and the repositories deliberately
// offer no way to ask for a count.
func openPairingIndex(t *testing.T) (*storage.DB, string) {
	t.Helper()

	path := indexPath(t)
	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db, path
}

// newAttempt opens one pairing attempt with hashes derived from label, so that a
// failure names the attempt it was about. It leaves the cap unbounded; scenario
// 9 is the one that cares about it.
func newAttempt(t *testing.T, db *storage.DB, label string, now time.Time) library.PairingAttempt {
	t.Helper()

	attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
		DeviceName:     label,
		UserCodeHash:   "user-code-hash-" + label,
		DeviceCodeHash: "device-code-hash-" + label,
		ExpiresAt:      now.Add(pairingLifetime),
	}, 0, now)
	if err != nil {
		t.Fatalf("opening the pairing attempt for %q: %v", label, err)
	}
	return attempt
}

// countRows returns how many rows a table holds, read through a connection of
// this test's own.
func countRows(t *testing.T, path, table string) int {
	t.Helper()

	var count int
	if err := openRaw(t, path).QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("counting %s: %v", table, err)
	}
	return count
}

// columnNames lists a table's columns, in declaration order.
func columnNames(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()

	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		t.Fatalf("reading the columns of %s: %v", table, err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("reading the columns of %s: %v", table, err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading the columns of %s: %v", table, err)
	}
	return names
}

// indexNames lists the named indexes on a table. The ones SQLite creates for a
// unique constraint of its own are excluded by the name filter, since every
// index this schema declares is named.
func indexNames(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()

	rows, err := db.Query(
		`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = ? ORDER BY name`, table)
	if err != nil {
		t.Fatalf("reading the indexes on %s: %v", table, err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("reading the indexes on %s: %v", table, err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading the indexes on %s: %v", table, err)
	}
	return names
}

// contains reports whether want is among got. Used for schema assertions, where
// the question is whether something the flow depends on is present rather than
// whether the list is exactly some literal.
func contains(got []string, want string) bool {
	for _, one := range got {
		if one == want {
			return true
		}
	}
	return false
}

// TestDevicePairing checks the two pairing repositories and the schema behind
// them. See the file header for the scenario list.
func TestDevicePairing(t *testing.T) {
	t.Parallel()

	t.Run("the migration adds both tables with the columns and indexes the flow rests on", func(t *testing.T) {
		// Attributes checked: the columns of device and pairing_attempt, and the
		// five index names 0002 declares.
		t.Parallel()

		// The SQL file has no Go declarations, so trying the reads and writes it is
		// supposed to support is the only way it is covered at all. This scenario
		// covers the part that has no behavioural witness: an index that went
		// missing would leave every query correct and every authentication a scan.
		_, path := openPairingIndex(t)
		raw := openRaw(t, path)

		tables := []struct {
			name    string
			columns []string
			indexes []string
		}{
			{
				name:    "device",
				columns: []string{"id", "name", "token_hash", "created_at", "paired_at", "last_seen_at"},
				indexes: []string{"device_token_hash_unique", "device_created_at"},
			},
			{
				name: "pairing_attempt",
				columns: []string{"id", "device_name", "user_code_hash", "device_code_hash",
					"device_id", "created_at", "expires_at"},
				indexes: []string{"pairing_attempt_user_code_unique",
					"pairing_attempt_device_code_unique", "pairing_attempt_expires_at"},
			},
		}

		for _, tc := range tables {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the table's column names and its index names.
				t.Parallel()

				got := columnNames(t, raw, tc.name)
				if len(got) == 0 {
					t.Fatalf("the index has no table called %s; the second migration did not apply",
						tc.name)
				}
				if strings.Join(got, ",") != strings.Join(tc.columns, ",") {
					t.Errorf("%s has columns %v, want %v — the repositories select by name and in "+
						"order, so a column added or moved is a scan that reads the wrong field",
						tc.name, got, tc.columns)
				}

				indexes := indexNames(t, raw, tc.name)
				for _, want := range tc.indexes {
					if !contains(indexes, want) {
						t.Errorf("%s has indexes %v, want one called %s — the flow's uniqueness "+
							"rules are enforced by those indexes and by nothing else",
							tc.name, indexes, want)
					}
				}
			})
		}
	})

	t.Run("an attempt is opened, approved and claimed exactly once", func(t *testing.T) {
		// Attributes checked: PairingAttempt.ID, DeviceName, CreatedAt, ExpiresAt
		// and Approved(); Device.ID, Name, CreatedAt and PairedAt after the approval
		// and after the claim.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()

		attempt := newAttempt(t, db, "living-room", pairingBase)
		if !strings.HasPrefix(attempt.ID, library.PrefixPairing+"_") {
			t.Errorf("PairingAttempt.ID = %q, want the %q prefix", attempt.ID, library.PrefixPairing)
		}
		if got, want := attempt.DeviceName, "living-room"; got != want {
			t.Errorf("PairingAttempt.DeviceName = %q, want %q", got, want)
		}
		if got, want := attempt.CreatedAt, storedTime(pairingBase); !got.Equal(want) {
			t.Errorf("PairingAttempt.CreatedAt = %s, want %s", got, want)
		}
		if got, want := attempt.ExpiresAt, storedTime(pairingBase.Add(pairingLifetime)); !got.Equal(want) {
			t.Errorf("PairingAttempt.ExpiresAt = %s, want %s — the caller puts this in the "+
				"response beside a deadline the server enforces to the second", got, want)
		}
		// device_id is the approval state rather than a record of one, so a fresh
		// attempt must read as unapproved without a status column to consult.
		if attempt.Approved() {
			t.Error("a freshly opened attempt reports Approved(); nothing has approved it")
		}

		approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-living-room", pairingBase)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}
		if !strings.HasPrefix(approved.ID, library.PrefixDevice+"_") {
			t.Errorf("Device.ID = %q, want the %q prefix", approved.ID, library.PrefixDevice)
		}
		if got, want := approved.Name, "living-room"; got != want {
			t.Errorf("Device.Name = %q, want %q — the device is named by the attempt it came from",
				got, want)
		}
		if got, want := approved.CreatedAt, storedTime(pairingBase); !got.Equal(want) {
			t.Errorf("Device.CreatedAt = %s, want %s", got, want)
		}
		if approved.Paired() {
			t.Errorf("Device.PairedAt = %s on approval, want nil — the token has not been "+
				"collected, and dating it now would hide a mis-approval", approved.PairedAt)
		}

		claimed, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-living-room", "token-hash-living-room", pairingBase.Add(time.Minute))
		if err != nil {
			t.Fatalf("Claim() = %v, want the paired device", err)
		}
		if got, want := claimed.ID, approved.ID; got != want {
			t.Errorf("Claim returned device %q, want %q — the approval is what mints the device "+
				"the token is issued to", got, want)
		}
		if claimed.PairedAt == nil {
			t.Fatal("Device.PairedAt is nil after the claim, so a paired device reads as one " +
				"still waiting to collect its token")
		}
		if got, want := *claimed.PairedAt, storedTime(pairingBase.Add(time.Minute)); !got.Equal(want) {
			t.Errorf("Device.PairedAt = %s, want %s", got, want)
		}

		// The attempt is consumed by the claim, which is what makes a second one
		// find nothing.
		if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
			t.Errorf("pairing_attempt holds %d rows after the claim, want %d", got, want)
		}
		if _, err := db.Devices().ByToken(ctx, "token-hash-living-room"); err != nil {
			t.Errorf("ByToken() = %v, want the device the claim paired", err)
		}
	})

	t.Run("a user code already in use is reported as a collision to retry", func(t *testing.T) {
		// Attributes checked: the second Open's error, that a different user code is
		// accepted, and the rows in pairing_attempt afterwards.
		t.Parallel()

		// Generation retries on the constraint violation rather than checking first,
		// which is what makes two concurrent startPairing calls safe. The caller can
		// only do that if the collision arrives as its own sentinel.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "first", pairingBase)

		_, err := db.PairingAttempts().Open(ctx, storage.NewPairingAttempt{
			DeviceName:     "second",
			UserCodeHash:   "user-code-hash-first",
			DeviceCodeHash: "device-code-hash-second",
			ExpiresAt:      pairingBase.Add(pairingLifetime),
		}, 0, pairingBase)
		if !errors.Is(err, storage.ErrCodeTaken) {
			t.Fatalf("Open() with a taken user code = %v, want ErrCodeTaken — every other "+
				"violation on this table is a fault, and only this one is retried", err)
		}

		if _, err := db.PairingAttempts().Open(ctx, storage.NewPairingAttempt{
			DeviceName:     "second",
			UserCodeHash:   "user-code-hash-second",
			DeviceCodeHash: "device-code-hash-second",
			ExpiresAt:      pairingBase.Add(pairingLifetime),
		}, 0, pairingBase); err != nil {
			t.Fatalf("Open() with a fresh user code = %v, want the attempt", err)
		}

		if got, want := countRows(t, path, "pairing_attempt"), 2; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d — the refused insert must leave "+
				"nothing behind", got, want)
		}
	})

	t.Run("two claims of one approved attempt cannot both succeed", func(t *testing.T) {
		// Attributes checked: how many of two concurrent Claims returned a device,
		// the error the other got, and the rows in pairing_attempt afterwards.
		t.Parallel()

		// The attempt is consumed by one conditional write, and whether that write
		// touched a row is the whole answer. A read, a check and a later write would
		// let two claims of a stolen device code both succeed — which is exactly the
		// outcome that leaves the thief working while the real device also works and
		// nothing looks wrong.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "raced", pairingBase)
		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-raced", pairingBase); err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}

		type outcome struct {
			// device is what the claim returned, zero when it failed.
			device library.Device
			// err is why it failed, nil when it did not.
			err error
		}
		results := make([]outcome, 2)

		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()

				device, err := db.PairingAttempts().Claim(ctx,
					"device-code-hash-raced", "token-hash-claimant-"+string(rune('a'+i)), pairingBase)
				results[i] = outcome{device: device, err: err}
			}()
		}
		wg.Wait()

		var won, lost int
		for i, result := range results {
			switch {
			case result.err == nil:
				won++
				if result.device.ID == "" {
					t.Errorf("claim %d succeeded and returned no device", i)
				}
			case errors.Is(result.err, storage.ErrNotFound):
				lost++
			default:
				t.Errorf("claim %d = %v, want either a device or ErrNotFound", i, result.err)
			}
		}
		if won != 1 || lost != 1 {
			t.Errorf("%d of two concurrent claims succeeded and %d were refused, want exactly one "+
				"of each — a token minted twice from one attempt is one nobody approved", won, lost)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
			t.Errorf("pairing_attempt holds %d rows after the race, want %d", got, want)
		}
		if got, want := countRows(t, path, "device"), 1; got != want {
			t.Errorf("device holds %d rows after the race, want %d", got, want)
		}
	})

	t.Run("any number of approved but unclaimed devices coexist", func(t *testing.T) {
		// Attributes checked: the number of devices List returns after three
		// approvals, and the PairedAt on each.
		t.Parallel()

		// device_token_hash_unique covers a column that is NULL until a token is
		// collected. SQLite treats NULLs as distinct in a unique index, and the
		// whole approve-then-claim shape depends on it: a stricter database would
		// refuse the second approval outright.
		db, _ := openPairingIndex(t)
		ctx := t.Context()

		for _, label := range []string{"one", "two", "three"} {
			newAttempt(t, db, label, pairingBase)
			if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-"+label, pairingBase); err != nil {
				t.Fatalf("Approve() for %q = %v, want the device it minted; several devices with "+
					"no token yet have to be able to exist at once", label, err)
			}
		}

		devices, err := db.Devices().List(ctx)
		if err != nil {
			t.Fatalf("List() = %v, want three devices", err)
		}
		if got, want := len(devices), 3; got != want {
			t.Fatalf("List() returned %d devices, want %d", got, want)
		}
		for _, device := range devices {
			if device.Paired() {
				t.Errorf("device %q reports PairedAt = %s, want nil until its token is collected",
					device.ID, device.PairedAt)
			}
		}
	})

	t.Run("revoking an approved device takes the attempt waiting on it", func(t *testing.T) {
		// Attributes checked: the rows in pairing_attempt after the revocation, and
		// the error a claim of that attempt gets.
		t.Parallel()

		// ON DELETE CASCADE is only enforced when foreign keys are on, which the
		// writer's DSN turns on and nothing else would. Asserting the row count
		// rather than the refusal is the difference between "the cascade ran" and
		// "the claim happened to miss for another reason".
		db, path := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "mis-approved", pairingBase)
		device, err := db.PairingAttempts().Approve(ctx, "user-code-hash-mis-approved", pairingBase)
		if err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}

		if err := db.Devices().Revoke(ctx, device.ID); err != nil {
			t.Fatalf("Revoke() = %v, want nil", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
			t.Errorf("pairing_attempt holds %d rows after the device was revoked, want %d — "+
				"without the cascade the undo leaves an attempt that is still claimable", got, want)
		}

		if _, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-mis-approved", "token-hash-mis-approved", pairingBase); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Claim() after the revocation = %v, want ErrNotFound", err)
		}
	})

	t.Run("devices are listed newest first, including the unclaimed", func(t *testing.T) {
		// Attributes checked: the order of Device.ID, and the PairedAt of the
		// unclaimed row.
		t.Parallel()

		// The ordering key is created_at rather than paired_at, because paired_at is
		// null on exactly the rows an operator is most likely to be looking for.
		db, _ := openPairingIndex(t)
		ctx := t.Context()

		// A second apart: the index stores timestamps to the second, so two devices
		// minted in the same one have no order to assert.
		newAttempt(t, db, "oldest", pairingBase)
		oldest, err := db.PairingAttempts().Approve(ctx, "user-code-hash-oldest", pairingBase)
		if err != nil {
			t.Fatalf("approving the oldest device: %v", err)
		}
		if _, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-oldest", "token-hash-oldest", pairingBase); err != nil {
			t.Fatalf("claiming the oldest device: %v", err)
		}

		later := pairingBase.Add(time.Second)
		newAttempt(t, db, "newest", later)
		newest, err := db.PairingAttempts().Approve(ctx, "user-code-hash-newest", later)
		if err != nil {
			t.Fatalf("approving the newest device: %v", err)
		}

		devices, err := db.Devices().List(ctx)
		if err != nil {
			t.Fatalf("List() = %v, want two devices", err)
		}
		if len(devices) != 2 {
			t.Fatalf("List() returned %d devices, want 2", len(devices))
		}
		if got, want := devices[0].ID, newest.ID; got != want {
			t.Errorf("List()[0] = %q, want %q — newest first", got, want)
		}
		if got, want := devices[1].ID, oldest.ID; got != want {
			t.Errorf("List()[1] = %q, want %q", got, want)
		}
		if devices[0].Paired() {
			t.Error("the approved but unclaimed device reports a PairedAt, so an operator cannot " +
				"tell it from one that really paired")
		}
		if !devices[1].Paired() {
			t.Error("the claimed device reports no PairedAt")
		}
	})

	t.Run("an attempt already approved is refused a second approval", func(t *testing.T) {
		// Attributes checked: the second Approve's error, and the number of device
		// rows afterwards.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "twice", pairingBase)
		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-twice", pairingBase); err != nil {
			t.Fatalf("the first Approve() = %v, want the device it minted", err)
		}

		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-twice", pairingBase); !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("the second Approve() = %v, want ErrConflict", err)
		}
		// The refused approval inserts a device before it finds out, so the whole
		// transaction has to roll back; a second device minted here would be a
		// credential nobody asked for, sitting in the operator's list.
		if got, want := countRows(t, path, "device"), 1; got != want {
			t.Errorf("device holds %d rows after the refused approval, want %d", got, want)
		}
	})

	t.Run("the open cap refuses, and the purge is what frees it", func(t *testing.T) {
		// Attributes checked: Open's error at the cap, that Open succeeds once the
		// clock has passed the attempts' expiry, and the rows left behind.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()

		open := func(label string, maxOpen int, now time.Time) error {
			_, err := db.PairingAttempts().Open(ctx, storage.NewPairingAttempt{
				DeviceName:     label,
				UserCodeHash:   "user-code-hash-" + label,
				DeviceCodeHash: "device-code-hash-" + label,
				ExpiresAt:      now.Add(pairingLifetime),
			}, maxOpen, now)
			return err
		}

		if err := open("first", 2, pairingBase); err != nil {
			t.Fatalf("the first Open() = %v, want the attempt", err)
		}
		if err := open("second", 2, pairingBase); err != nil {
			t.Fatalf("the second Open() = %v, want the attempt", err)
		}
		// Refused rather than answered by evicting the oldest: evicting would let a
		// flood push out the pairing a person is standing in front of.
		if err := open("third", 2, pairingBase); !errors.Is(err, storage.ErrTooManyAttempts) {
			t.Fatalf("the third Open() = %v, want ErrTooManyAttempts", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 2; got != want {
			t.Errorf("pairing_attempt holds %d rows at the cap, want %d — nothing was evicted "+
				"and nothing was written", got, want)
		}

		// Past both expiries. The purge runs inside the same transaction as the
		// insert, so the slot is freed by the attempt that needs it rather than by a
		// sweeper nobody runs.
		later := pairingBase.Add(pairingLifetime + time.Second)
		if err := open("fourth", 2, later); err != nil {
			t.Fatalf("Open() after both attempts expired = %v, want the attempt — an expired "+
				"attempt that is refused rather than purged holds the cap for ever", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
			t.Errorf("pairing_attempt holds %d rows after the purge, want %d", got, want)
		}
	})

	t.Run("a pending attempt is visible until it is approved or expires", func(t *testing.T) {
		// Attributes checked: the ID and ExpiresAt Pending returns, and its error
		// after approval and past expiry.
		t.Parallel()

		db, _ := openPairingIndex(t)
		ctx := t.Context()

		opened := newAttempt(t, db, "polling", pairingBase)

		pending, err := db.PairingAttempts().Pending(ctx, "device-code-hash-polling", pairingBase)
		if err != nil {
			t.Fatalf("Pending() = %v, want the attempt", err)
		}
		if got, want := pending.ID, opened.ID; got != want {
			t.Errorf("Pending().ID = %q, want %q", got, want)
		}
		if got, want := pending.ExpiresAt, opened.ExpiresAt; !got.Equal(want) {
			t.Errorf("Pending().ExpiresAt = %s, want %s — polling does not move the deadline",
				got, want)
		}

		// Expiry is decided against the clock this call is given and never against
		// anything a caller restated.
		if _, err := db.PairingAttempts().Pending(ctx,
			"device-code-hash-polling", pairingBase.Add(pairingLifetime)); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Pending() at the expiry second = %v, want ErrNotFound", err)
		}

		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-polling", pairingBase); err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}
		// An approved attempt is claimed rather than reported on, so it leaves this
		// listing the moment somebody approves it.
		if _, err := db.PairingAttempts().Pending(ctx, "device-code-hash-polling", pairingBase); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Pending() after approval = %v, want ErrNotFound", err)
		}
	})

	t.Run("a claim tells a waiting attempt from a missing one", func(t *testing.T) {
		// Attributes checked: Claim's error for an unapproved attempt, for a code
		// naming nothing, and for an unapproved attempt past its expiry.
		t.Parallel()

		db, _ := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "waiting", pairingBase)

		// Not a refusal: the device is meant to keep polling, and answering this as
		// one would end its loop before approval could ever arrive.
		if _, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-waiting", "token-hash-waiting", pairingBase); !errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() on an unapproved attempt = %v, want ErrPendingApproval", err)
		}

		if _, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-nothing", "token-hash-nothing", pairingBase); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Claim() with a code naming nothing = %v, want ErrNotFound", err)
		}

		// The purge has not run in this transaction, so the expiry is decided by the
		// clock rather than by the row's absence — and an expired attempt must not
		// be reported as one still waiting, which would tell a caller working
		// through codes that theirs was close.
		if _, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-waiting", "token-hash-waiting", pairingBase.Add(pairingLifetime)); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Claim() on an unapproved attempt past its expiry = %v, want ErrNotFound", err)
		}
	})

	t.Run("a device's last request is recorded, and an unknown one cannot be revoked", func(t *testing.T) {
		// Attributes checked: Device.LastSeenAt after Seen, Revoke's error for an
		// identifier the index does not hold, and Seen's error against a device that
		// has been revoked.
		t.Parallel()

		db, _ := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "seen", pairingBase)
		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-seen", pairingBase); err != nil {
			t.Fatalf("Approve() = %v, want the device it minted", err)
		}
		device, err := db.PairingAttempts().Claim(ctx,
			"device-code-hash-seen", "token-hash-seen", pairingBase)
		if err != nil {
			t.Fatalf("Claim() = %v, want the paired device", err)
		}
		if device.LastSeenAt != nil {
			t.Errorf("Device.LastSeenAt = %s on a device that has made no request, want nil",
				device.LastSeenAt)
		}

		at := pairingBase.Add(time.Hour)
		if err := db.Devices().Seen(ctx, device.ID, at); err != nil {
			t.Fatalf("Seen() = %v, want nil", err)
		}
		// Read back through the same method authentication uses, rather than by
		// identifier: what a request will see is what matters, and it is the only
		// read this repository offers a caller holding a credential.
		stored, err := db.Devices().ByToken(ctx, "token-hash-seen")
		if err != nil {
			t.Fatalf("ByToken() = %v, want the device", err)
		}
		if stored.LastSeenAt == nil || !stored.LastSeenAt.Equal(storedTime(at)) {
			t.Errorf("Device.LastSeenAt = %s, want %s — it is what tells an operator which "+
				"device has gone quiet", stored.LastSeenAt, storedTime(at))
		}

		if err := db.Devices().Revoke(ctx, "dv_nosuchdevice"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Revoke() with an unknown identifier = %v, want ErrNotFound", err)
		}

		if err := db.Devices().Revoke(ctx, device.ID); err != nil {
			t.Fatalf("Revoke() = %v, want nil", err)
		}
		if _, err := db.Devices().ByToken(ctx, "token-hash-seen"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("ByToken() after the revocation = %v, want ErrNotFound", err)
		}
		// A device revoked between authenticating and this call updates nothing, and
		// that is not an error worth reporting: the request it belongs to was
		// authentic when it was checked.
		if err := db.Devices().Seen(ctx, device.ID, at); err != nil {
			t.Errorf("Seen() on a revoked device = %v, want nil", err)
		}
	})
}
