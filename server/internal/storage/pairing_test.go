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
//     rests on — checks: the column names of device and pairing_attempt,
//     including 0005's open_addr, 0007's admin_issued and 0020's
//     approver_user_id and approver_name, and the five index names 0002
//     declares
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
//  9. the global cap refuses, and the purge is what frees it — checks: Open's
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
//  13. a claim from an address the attempt was not opened from is refused —
//     checks: Claim's error from a second address against ErrNotFound and
//     against ErrPendingApproval, the rows in pairing_attempt and the device's
//     token afterwards, and the Device a later claim from the recorded address
//     returns; that an attempt carrying the empty open_addr 0005 backfills is
//     refused both for a real address and for the empty one, and claims once it
//     carries a real address; and that Open refuses an attempt with no address
//     at all, without ErrCodeTaken or ErrTooManyAttempts and without a row
//  14. one address's share of the cap is spent without spending the household's
//     — checks: Open's error for the attempt past OpenLimits.PerAddressGroup,
//     that a second address still opens while the global bound is nowhere near
//     reached, the rows in pairing_attempt at that point, and that the first
//     address opens again once the purge has taken its own attempts
//  15. an address group is the block a caller can multiply itself over —
//     checks, per pair of addresses: whether the second Open under a
//     PerAddressGroup of one is refused with ErrTooManyAttempts, and the rows
//     left behind — over one IPv4 address twice, that address and its
//     IPv4-mapped spelling, two unrelated ones,
//     two addresses out of one IPv6 /64 and its two extremes, two /64s, two
//     IPv4-mapped addresses that share the ::/64 prefix, and the unparseable
//     fallback clientAddr leaves for a port-less RemoteAddr
//  16. an attempt the cheap pre-check let through is still refused by the count
//     that decides — checks: the live rows the reader-pool pre-check sees before
//     the call, Open's error against ErrTooManyAttempts, the zero attempt
//     returned, and the rows in the table behind the view afterwards
//  17. an open attempt whose address cannot be read stops the count rather than
//     being counted — checks: Open's error and the step its message names, that
//     it is neither ErrTooManyAttempts nor ErrCodeTaken, the zero attempt
//     returned, and the rows behind the view afterwards
//
// Issued attempts — TestAdminIssuedPairing, issue #362. An operator holding the
// admin token issues an attempt that is already approved and bound to no
// address, so a household whose shared /64 a flooding device has filled can
// still pair:
//  18. an operator issues a pairing while both caps are full — checks: Open's
//     error at the per-group and the global bound, PairingAttempt.ID's prefix,
//     DeviceName, ExpiresAt, Approved() and DeviceID; Device.ID's prefix, Name
//     and PairedAt; and the rows in pairing_attempt and device afterwards
//  19. issued attempts are charged against neither cap — checks: Open's error
//     from the issuing address and from a second one under a Global of two and
//     a PerAddressGroup of one after three issues, Open's error once the two
//     opened attempts fill Global, and the rows afterwards
//  20. an issued attempt is claimed from any address but the empty one — checks,
//     per claiming address: Claim's error and Device for the empty address and
//     the rows after it; the Device.ID and PairedAt the claim from that address
//     returns, the rows afterwards, ByToken for the claim's token, and a second
//     Claim's error
//  21. an issued attempt past its expiry is a miss, and the next write purges
//     it — checks, per purging write: Claim's error at the expiry second, that
//     write's error, and the issued row's presence afterwards
//     21a. an unclaimed device goes with its expired attempt, and no other device
//     does — checks: the device rows left after a purge for an issued and an
//     approved device whose attempts expired, one already paired, and one whose
//     issued attempt is still live
//  22. approving cannot reach an issued attempt — checks: Approve's error for
//     the issued attempt's own user code, the rows in device afterwards, and the
//     Device.ID a later claim returns
//  23. an attempt opened the ordinary way is not an issued one, before 0007 or
//     after — checks: admin_issued for a row Open wrote, for a row written
//     without the column, and for a row Issue wrote; Claim's error for the first
//     two from a second address, and the rows and Device.ID of their claims
//     from the address that opened them
//
// The pairing horizon — TestPairingHorizon, issues #594 and #674. An attempt is
// live only while created_at <= now < expires_at, so a clock stepped backwards
// to before an attempt was opened cannot revive it, however short its lifetime:
// the horizon is each attempt's own lifetime rather than one ceiling shared by
// all of them. Every case opens or issues at pairingBase with pairingLifetime,
// and most then call at "behind", one second before pairingBase:
//  24. an attempt opened after now is a miss
//     a. an approved attempt cannot be claimed, and trying consumes nothing —
//     checks: Claim's error and Device at behind, the rows in pairing_attempt
//     and ByToken for that claim's token afterwards, and the Device.ID a claim
//     at pairingBase then returns
//     b. a poll does not see it — checks: Pending's error at behind, and the ID
//     Pending returns at pairingBase
//     c. an unapproved attempt is a miss rather than one awaiting approval —
//     checks: Claim's error at behind against ErrNotFound and
//     ErrPendingApproval, and Claim's error at pairingBase
//     d. an approval cannot reach it, and mints nothing — checks: Approve's error
//     at behind, the rows in device afterwards, and that Approve at pairingBase
//     then succeeds
//     e. an issued attempt cannot be claimed — checks: Claim's error at behind,
//     the rows in pairing_attempt afterwards, and the Device.ID a claim at
//     pairingBase then returns
//     f. a backward step longer than the lifetime but far shorter than any
//     ceiling is still caught — checks: Claim's error for an approved attempt
//     and Pending's error for an open one, a minute after pairingBase stepped
//     back six
//     g. the second the attempt was opened is live — checks: the ID Pending
//     returns and the Device.ID Claim returns, both at created_at itself
//     h. an attempt keeps the lifetime it was opened with — checks, twenty
//     minutes into an attempt opened for thirty: the ID Pending returns, that
//     Approve succeeds, and the Device.ID Claim returns
//
// The lifetime an attempt is recorded with — TestPairingLifetime, issue #688.
// Open and Issue are handed a lifetime rather than an expiry, and derive
// expires_at from the same now they stamp created_at with, so the horizon
// mintedAhead enforces is the attempt's lifetime by construction rather than by
// a caller's promise:
//  25. a lifetime that is not a whole number of seconds in
//     (0, MaxPairingLifetime] is refused, for Open and for Issue — checks, per
//     call and per lifetime of zero, negative (minus one second),
//     MaxPairingLifetime plus a nanosecond, MaxPairingLifetime plus a second,
//     500ms and 1.5s (issue #692, since
//     expires_at is stored to the second): that the error is non-nil and names
//     the lifetime, that it is neither ErrCodeTaken nor ErrTooManyAttempts, the
//     zero attempt and (for Issue) the zero Device returned, and the rows in
//     pairing_attempt and device afterwards
//  26. the refusal comes before the index is touched — checks, for Open with
//     both limits set and for Issue, against an index whose pairing_attempt
//     table is gone: that the error names the lifetime and not the missing table
//  27. a lifetime of exactly one second or exactly MaxPairingLifetime is
//     accepted — checks, for Open and for Issue and per bound: the error,
//     PairingAttempt.CreatedAt against pairingBase, and PairingAttempt.ExpiresAt
//     against the lifetime past pairingBase
//  28. the expiry is now plus the lifetime, in UTC and to the second — checks,
//     for Open and for Issue, from a now with a sub-second part in a zone other
//     than UTC: the returned PairingAttempt.ExpiresAt, its Location and its
//     distance from CreatedAt, the expires_at text stored in the row, and, for
//     Open, the ExpiresAt Pending reads back
//  29. the cap is thirty minutes — checks: MaxPairingLifetime against the
//     literal, so widening it is a decision rather than an edit
//
// The lifetime rule on its own — TestValidPairingLifetime, issue #695. The rule
// Open and Issue enforce is exported as a pure predicate, so a caller can check
// a lifetime before it reaches the index:
//  30. a lifetime is valid exactly when it is a whole number of seconds in
//     [1s, MaxPairingLifetime] — checks, per lifetime: ValidPairingLifetime's
//     result, true for one second, one minute and MaxPairingLifetime, false for
//     zero, minus a minute, 500ms, 1.5s, MaxPairingLifetime plus a second and
//     MaxPairingLifetime plus 500ms
//
// Out of scope:
//   - The hashing itself, which happens in internal/auth. This layer is handed
//     a string and stores it.
//   - The grouping rule itself, which internal/addrgroup owns and tests. This
//     layer's share is asserted through Open, against the pairs that would
//     break it in either direction.
//   - The order two writers are served in. The writer pool is one connection by
//     construction, so scenario 4 asserts the outcome rather than the schedule.
//   - Ambiguous user codes. pairing_attempt_user_code_unique makes two open
//     attempts sharing one unreachable, which is scenario 3; ErrAmbiguousCode
//     exists for a future migration that relaxed the index, and cannot be
//     reached from here without dropping it. identity_failures_test.go's
//     scenario 83 is where it is reached, by dropping exactly that index —
//     staging the migration rather than waiting for it.
package storage_test

import (
	"database/sql"
	"errors"
	"slices"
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
// caller's choice rather than the schema's — this layer is told a lifetime and
// derives the expiry from the now it is handed (#688) — so any value inside
// (0, MaxPairingLifetime] does, and five minutes is what internal/auth actually
// passes.
const pairingLifetime = 5 * time.Minute

const (
	// pairingOpenAddr is the address every attempt in this file is opened from,
	// and therefore the one Claim has to be given back. It is documentation
	// example space (RFC 5737 TEST-NET-1), which is routable nowhere and so can
	// never be a real address a scenario accidentally depends on.
	//
	// One constant for the whole file rather than a literal per call, because the
	// property under test is that Open's value and Claim's are the same string:
	// two spellings of the same address would pass for the wrong reason, and a
	// typo in one of them would look like the refusal scenario 13 is about.
	pairingOpenAddr = "192.0.2.10"
	// otherOpenAddr is a second address, used where a scenario wants the two to
	// differ. TEST-NET-2, so that it cannot be confused with the first at a
	// glance in a failure message.
	otherOpenAddr = "198.51.100.7"
)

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
// failure names the attempt it was about. It leaves both limits unbounded — the
// zero OpenLimits — so no scenario below can be refused by a bound it was not
// about; scenarios 9, 14 and 15 are the ones that set them.
//
// Every attempt is opened from pairingOpenAddr, so every Claim below has to
// present that same address. Scenario 13 is the one that opens from one and
// claims from another.
func newAttempt(t *testing.T, db *storage.DB, label string, now time.Time) library.PairingAttempt {
	t.Helper()

	attempt, err := db.PairingAttempts().Open(t.Context(),
		labelledAttempt(label, pairingOpenAddr, pairingLifetime), storage.OpenLimits{}, now)
	if err != nil {
		t.Fatalf("opening the pairing attempt for %q: %v", label, err)
	}
	return attempt
}

// labelledAttempt returns the NewPairingAttempt every label-driven scenario
// records: label as the device name, both hashes derived from it — so a failure
// names the attempt it was about — opened from addr and living for lifetime.
//
// A scenario whose fields do not all follow one label, such as the deliberate
// user-code collision, writes its literal out instead.
func labelledAttempt(label, addr string, lifetime time.Duration) storage.NewPairingAttempt {
	return storage.NewPairingAttempt{
		DeviceName:     label,
		UserCodeHash:   "user-code-hash-" + label,
		DeviceCodeHash: "device-code-hash-" + label,
		Lifetime:       lifetime,
		OpenAddr:       addr,
	}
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
	return slices.Contains(got, want)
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
				name: "device",
				// approver_user_id and approver_name are 0020's, appended by ALTER
				// TABLE after last_seen_at (#1295, ADR 0038): the Home Assistant
				// user who approved the device, NULL for every other approval.
				columns: []string{"id", "name", "token_hash", "created_at", "paired_at", "last_seen_at",
					"approver_user_id", "approver_name"},
				indexes: []string{"device_token_hash_unique", "device_created_at"},
			},
			{
				name: "pairing_attempt",
				// open_addr is 0005's, appended by ALTER TABLE and therefore after
				// the original columns; admin_issued is 0007's, appended the same
				// way after it. Both are in this list rather than a scenario of
				// their own because the column *existing* is what Claim's
				// conditional delete names: an index that never took either
				// answers every claim with a fault, and one that took it under
				// another name silently stops binding — or stops exempting.
				columns: []string{"id", "device_name", "user_code_hash", "device_code_hash",
					"device_id", "created_at", "expires_at", "open_addr", "admin_issued"},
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
		if approved.PairedAt != nil {
			t.Errorf("Device.PairedAt = %s on approval, want nil — the token has not been "+
				"collected, and dating it now would hide a mis-approval", approved.PairedAt)
		}

		claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-living-room",
			TokenHash:      "token-hash-living-room",
			Addr:           pairingOpenAddr,
		}, pairingBase.Add(time.Minute))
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
			Lifetime:       pairingLifetime,
			OpenAddr:       pairingOpenAddr,
		}, storage.OpenLimits{}, pairingBase)
		if !errors.Is(err, storage.ErrCodeTaken) {
			t.Fatalf("Open() with a taken user code = %v, want ErrCodeTaken — every other "+
				"violation on this table is a fault, and only this one is retried", err)
		}

		if _, err := db.PairingAttempts().Open(ctx,
			labelledAttempt("second", pairingOpenAddr, pairingLifetime),
			storage.OpenLimits{}, pairingBase); err != nil {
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
		//
		// Both claimants present pairingOpenAddr, the address the attempt was opened
		// from, so the address check cannot be what refuses either of them: what is
		// under test here is the exactly-once property on its own. Scenario 13 is
		// where a mismatched address is the reason.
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
			wg.Go(func() {
				device, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-raced",
					TokenHash:      "token-hash-claimant-" + string(rune('a'+i)),
					Addr:           pairingOpenAddr,
				}, pairingBase)
				results[i] = outcome{device: device, err: err}
			})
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
			if device.PairedAt != nil {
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

		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-mis-approved",
			TokenHash:      "token-hash-mis-approved",
			Addr:           pairingOpenAddr,
		}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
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
		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-oldest", TokenHash: "token-hash-oldest", Addr: pairingOpenAddr,
		}, pairingBase); err != nil {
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
		if devices[0].PairedAt != nil {
			t.Error("the approved but unclaimed device reports a PairedAt, so an operator cannot " +
				"tell it from one that really paired")
		}
		if devices[1].PairedAt == nil {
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

	t.Run("the global cap refuses, and the purge is what frees it", func(t *testing.T) {
		// Attributes checked: Open's error at the cap, that Open succeeds once the
		// clock has passed the attempts' expiry, and the rows left behind.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()

		// PerAddressGroup is left unbounded throughout, so the refusal below can
		// only be the global one. Every attempt here comes from pairingOpenAddr,
		// which is one group, so a per-address bound of two would refuse the third
		// for a different reason and this scenario would pass without ever
		// reaching the count it is about — see scenario 14 for that bound.
		open := func(label string, limits storage.OpenLimits, now time.Time) error {
			_, err := db.PairingAttempts().Open(ctx,
				labelledAttempt(label, pairingOpenAddr, pairingLifetime), limits, now)
			return err
		}
		twoGlobal := storage.OpenLimits{Global: 2, PerAddressGroup: -1}

		if err := open("first", twoGlobal, pairingBase); err != nil {
			t.Fatalf("the first Open() = %v, want the attempt", err)
		}
		if err := open("second", twoGlobal, pairingBase); err != nil {
			t.Fatalf("the second Open() = %v, want the attempt", err)
		}
		// Refused rather than answered by evicting the oldest: evicting would let a
		// flood push out the pairing a person is standing in front of.
		if err := open("third", twoGlobal, pairingBase); !errors.Is(err, storage.ErrTooManyAttempts) {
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
		if err := open("fourth", twoGlobal, later); err != nil {
			t.Fatalf("Open() after both attempts expired = %v, want the attempt — an expired "+
				"attempt that is refused rather than purged holds the cap for ever", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
			t.Errorf("pairing_attempt holds %d rows after the purge, want %d", got, want)
		}
	})

	t.Run("one address's share of the cap is spent without spending the household's", func(t *testing.T) {
		// Attributes checked: Open's error for the attempt past PerAddressGroup
		// from one address, that a second address still opens, the rows in
		// pairing_attempt at that point, and that the first address opens again
		// once the purge has taken its own attempts.
		t.Parallel()

		// Issue #84. The global bound alone is not enough on a LAN: one machine
		// can hand itself as many source addresses as it likes, so a flood could
		// hold every global slot and deny pairing to the rest of the household.
		// What this pins is that reaching one caller's share leaves the household
		// ceiling — eight here, four times what one group may hold — untouched
		// and still available to everybody else.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		limits := storage.OpenLimits{Global: 8, PerAddressGroup: 2}
		open := func(label, addr string, now time.Time) error {
			_, err := db.PairingAttempts().Open(ctx,
				labelledAttempt(label, addr, pairingLifetime), limits, now)
			return err
		}

		if err := open("flooder-first", pairingOpenAddr, pairingBase); err != nil {
			t.Fatalf("the first Open() from %s = %v, want the attempt", pairingOpenAddr, err)
		}
		if err := open("flooder-second", pairingOpenAddr, pairingBase); err != nil {
			t.Fatalf("the second Open() from %s = %v, want the attempt", pairingOpenAddr, err)
		}
		if err := open("flooder-third", pairingOpenAddr, pairingBase); !errors.Is(
			err, storage.ErrTooManyAttempts) {
			t.Fatalf("the third Open() from %s = %v, want ErrTooManyAttempts — two of eight "+
				"slots are taken, so only the per-address bound can refuse this",
				pairingOpenAddr, err)
		}

		// The property the bound exists for, and the half a global-only cap could
		// not deliver: the household is not locked out by one caller.
		if err := open("neighbour", otherOpenAddr, pairingBase); err != nil {
			t.Fatalf("Open() from %s = %v, want the attempt — one address spending its own "+
				"share must not close pairing for the rest of the house", otherOpenAddr, err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 3; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d — the refused open must leave "+
				"nothing behind, and neither of the other three may have been evicted", got, want)
		}

		// The share is held by live attempts rather than spent for good: the same
		// purge that frees the global cap frees one address's own count with it.
		later := pairingBase.Add(pairingLifetime + time.Second)
		if err := open("flooder-later", pairingOpenAddr, later); err != nil {
			t.Fatalf("Open() from %s after its attempts expired = %v, want the attempt — a "+
				"share that expired attempts still hold would bar an address for ever",
				pairingOpenAddr, err)
		}
	})

	t.Run("an address group is the block a caller can multiply itself over", func(t *testing.T) {
		// Attributes checked, per pair of addresses: whether the second Open under
		// a PerAddressGroup of one is refused with ErrTooManyAttempts or returns
		// an attempt.
		t.Parallel()

		// The grouping is the whole of #84's defence, so it is asserted against
		// the pairs that would break it in either direction. A bound keyed on the
		// literal address would bound nothing — SLAAC hands one host every
		// address in its /64 — and a bound that grouped too widely would refuse
		// pairing to unrelated households sharing nothing but an address family.
		//
		// PerAddressGroup of one and Global unbounded, so exactly one bound can
		// refuse and the second Open's answer is the grouping decision itself.
		tests := []struct {
			name string
			// first is the address that opens the attempt holding the share.
			first string
			// second is the address that then asks for one.
			second string
			// grouped is whether the two count against the same share.
			grouped bool
		}{
			{
				name:    "the same IPv4 address twice",
				first:   "192.0.2.10",
				second:  "192.0.2.10",
				grouped: true,
			},
			{
				// A dual-stack socket reports an IPv4 caller in the mapped
				// spelling, so one host can open from both; counted as two
				// groups, it would hold twice the share it is allowed.
				name:    "an IPv4 address and its IPv4-mapped spelling",
				first:   "192.0.2.10",
				second:  "::ffff:192.0.2.10",
				grouped: true,
			},
			{
				name:    "two unrelated IPv4 addresses",
				first:   "192.0.2.10",
				second:  "198.51.100.7",
				grouped: false,
			},
			{
				// The case the bound exists for. Both are real addresses a TCP
				// handshake completes on, and one host already holds every one
				// of them.
				name:    "two addresses out of one IPv6 /64",
				first:   "2001:db8::1",
				second:  "2001:db8::2",
				grouped: true,
			},
			{
				// The far end of the same /64, so the scenario is not passing on
				// a prefix comparison that only looks at the leading bytes.
				name:    "the first and last address of one IPv6 /64",
				first:   "2001:db8::",
				second:  "2001:db8::ffff:ffff:ffff:ffff",
				grouped: true,
			},
			{
				name:    "two IPv6 addresses out of different /64s",
				first:   "2001:db8::1",
				second:  "2001:db8:0:1::1",
				grouped: false,
			},
			{
				// Both would share the ::/64 prefix if they were grouped as IPv6
				// addresses, which would put every IPv4 caller on earth into one
				// share and hand any one of them the whole household's pairing.
				// Unmapping before grouping is what keeps them apart.
				name:    "two IPv4-mapped IPv6 addresses, which share the ::/64 prefix",
				first:   "::ffff:192.0.2.10",
				second:  "::ffff:198.51.100.7",
				grouped: false,
			},
			{
				// The fallback clientAddr leaves when RemoteAddr carries no port:
				// there is no block to group a socket path by, so it groups with
				// itself and with nothing else.
				name:    "the same unparseable address twice, as a Unix socket leaves it",
				first:   "@",
				second:  "@",
				grouped: true,
			},
			{
				name:    "two different unparseable addresses",
				first:   "@",
				second:  "/run/mediaserver.sock",
				grouped: false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the second Open's error against
				// ErrTooManyAttempts, and the rows in pairing_attempt afterwards.
				t.Parallel()

				db, path := openPairingIndex(t)
				ctx := t.Context()

				limits := storage.OpenLimits{PerAddressGroup: 1}
				open := func(label, addr string) error {
					_, err := db.PairingAttempts().Open(ctx,
						labelledAttempt(label, addr, pairingLifetime), limits, pairingBase)
					return err
				}

				if err := open("holder", tc.first); err != nil {
					t.Fatalf("Open() from %s = %v, want the attempt", tc.first, err)
				}

				err := open("asker", tc.second)
				if tc.grouped {
					if !errors.Is(err, storage.ErrTooManyAttempts) {
						t.Fatalf("Open() from %s while %s holds the only slot = %v, want "+
							"ErrTooManyAttempts — the two share a group, so one of them must not "+
							"be able to open past the other's share", tc.second, tc.first, err)
					}
				} else if err != nil {
					t.Fatalf("Open() from %s while %s holds a slot = %v, want the attempt — the "+
						"two are separate groups, and refusing one for the other's spending is a "+
						"caller denying pairing to somebody they have nothing to do with",
						tc.second, tc.first, err)
				}

				want := 2
				if tc.grouped {
					want = 1
				}
				if got := countRows(t, path, "pairing_attempt"); got != want {
					t.Errorf("pairing_attempt holds %d rows, want %d", got, want)
				}
			})
		}
	})

	t.Run("an attempt the cheap pre-check let through is still refused by the count that decides", func(t *testing.T) {
		// Attributes checked: the live rows the reader-pool pre-check sees before
		// the call, Open's error against ErrTooManyAttempts, the zero attempt
		// returned, and the rows in attempt_source afterwards.
		t.Parallel()

		// Open counts twice: once on the reader pool, so a flood already past a
		// limit is refused without ever taking the single writer connection, and
		// once inside the transaction, after the purge, which is the one that
		// decides. The two can disagree — a transaction committing in between
		// inserts or deletes a row the first already read — and everything rests
		// on which way that disagreement is allowed to go. The pre-check may
		// refuse an attempt the authoritative count would have allowed; it must
		// never admit one the authoritative count would refuse, because then the
		// limits would bound nothing that a caller timing its requests could not
		// step around.
		//
		// A concurrent commit landing in exactly that gap is not something a test
		// can schedule against a single-writer pool, so the gap is staged
		// instead: pairing_attempt becomes a view over attempt_source, and the
		// trigger that makes the view deletable also inserts two live attempts
		// while the purge runs. From Open's side that is indistinguishable from
		// two attempts having been opened by somebody else between its two
		// counts.
		db, path := openPairingIndex(t)

		runDirect(t, path,
			`ALTER TABLE pairing_attempt RENAME TO attempt_source`,
			`INSERT INTO attempt_source
			   (id, device_name, user_code_hash, device_code_hash, device_id,
			    created_at, expires_at, open_addr)
			 VALUES ('pair_expired','Küche','user-code-hash-expired','device-code-hash-expired',
			         NULL,'2026-03-01T20:00:00Z','2026-03-01T20:10:00Z','`+pairingOpenAddr+`'),
			        ('pair_live','Bad','user-code-hash-live','device-code-hash-live',
			         NULL,'`+storedBase+`','`+storedLater+`','`+otherOpenAddr+`')`,
			`CREATE VIEW pairing_attempt AS
			   SELECT id, device_name, user_code_hash, device_code_hash, device_id,
			          created_at, expires_at, open_addr, admin_issued
			     FROM attempt_source`,
			// The commit that lands in the gap. Dated past the purge's own cutoff
			// so the statement that fired this cannot select the rows back and
			// fire it again.
			`CREATE TRIGGER purge_admits_a_crowd INSTEAD OF DELETE ON pairing_attempt
			 BEGIN
			   DELETE FROM attempt_source WHERE id = OLD.id;
			   INSERT INTO attempt_source
			     (id, device_name, user_code_hash, device_code_hash, device_id,
			      created_at, expires_at, open_addr)
			   VALUES ('pair_race_a','Flur','user-code-hash-race-a','device-code-hash-race-a',
			           NULL,'`+storedBase+`','`+storedLater+`','`+pairingOpenAddr+`'),
			          ('pair_race_b','Diele','user-code-hash-race-b','device-code-hash-race-b',
			           NULL,'`+storedBase+`','`+storedLater+`','`+pairingOpenAddr+`');
			 END`,
			// Without this the insert Open would reach if nothing refused it would
			// fail for being an insert into a view, and the scenario would pass on
			// the wrong error. With it, an Open that skipped the authoritative
			// count would succeed — which is what makes the refusal below mean
			// something.
			`CREATE TRIGGER open_through_the_view INSTEAD OF INSERT ON pairing_attempt
			 BEGIN
			   INSERT INTO attempt_source
			     (id, device_name, user_code_hash, device_code_hash, device_id,
			      created_at, expires_at, open_addr)
			   VALUES (NEW.id, NEW.device_name, NEW.user_code_hash, NEW.device_code_hash,
			           NEW.device_id, NEW.created_at, NEW.expires_at, NEW.open_addr);
			 END`)

		// The precondition the whole scenario rests on. One live attempt against
		// a ceiling of two is a count the pre-check cannot refuse, so whatever
		// refuses the Open below ran after the purge — inside the transaction.
		var live int
		if err := openRaw(t, path).QueryRow(
			`SELECT count(*) FROM pairing_attempt WHERE expires_at > ?`, storedBase).Scan(&live); err != nil {
			t.Fatalf("counting the live attempts the pre-check will see: %v", err)
		}
		if want := 2; live >= want {
			t.Fatalf("the reader pool sees %d live attempts against a ceiling of %d, so the "+
				"pre-check refuses this Open on its own and the count inside the transaction — "+
				"the one under test — is never reached", live, want)
		}

		attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
			DeviceName:     "Wohnzimmer",
			UserCodeHash:   "user-code-hash-new",
			DeviceCodeHash: "device-code-hash-new",
			Lifetime:       pairingLifetime,
			OpenAddr:       pairingOpenAddr,
		}, storage.OpenLimits{Global: 2, PerAddressGroup: -1}, pairingBase)

		if !errors.Is(err, storage.ErrTooManyAttempts) {
			t.Fatalf("Open() against a ceiling reached only after the purge = %v, want "+
				"ErrTooManyAttempts — the count on the reader pool is a courtesy and the one "+
				"inside the transaction is the bound, so an attempt that slipped past the first "+
				"has to meet the second", err)
		}
		if attempt.ID != "" {
			t.Errorf("Open() returned %+v alongside %v, want the zero attempt — a user code the "+
				"household reads aloud against a row that was never written is worse than the "+
				"refusal itself", attempt, err)
		}
		// The refusal takes the purge back with it, exactly as a fault does.
		if got, want := countRows(t, path, "attempt_source WHERE id = 'pair_expired'"), 1; got != want {
			t.Errorf("attempt_source holds %d rows with id 'pair_expired', want %d — the purge ran "+
				"inside the transaction the refusal ended, so its delete goes back too", got, want)
		}
		if got, want := countRows(t, path, "attempt_source WHERE id LIKE 'pair_race%'"), 0; got != want {
			t.Errorf("attempt_source holds %d of the rows the purge's trigger wrote, want %d — "+
				"they are part of the same transaction and go back with it", got, want)
		}
		if got, want := countRows(t, path, "attempt_source"), 2; got != want {
			t.Errorf("attempt_source holds %d rows afterwards, want %d — the refused Open must "+
				"leave the table exactly as it found it", got, want)
		}
	})

	t.Run("an open attempt whose address cannot be read stops the count rather than being counted", func(t *testing.T) {
		// Attributes checked: Open's error and the step its message names, that it
		// is neither ErrTooManyAttempts nor ErrCodeTaken, the zero attempt
		// returned, and the rows in the table behind the view afterwards.
		t.Parallel()

		// The per-address limit is decided by reading every open attempt's
		// open_addr and grouping it. A row whose address will not read is the one
		// case where carrying on would be worse than failing: the row still
		// exists and still holds a slot, but it would be counted against the
		// global ceiling and against nobody's share, so a corrupt row would
		// quietly widen exactly the bound issue #84 added. Refusing the whole
		// count is what keeps the two limits honest about the same set of rows.
		//
		// Staged with a view whose open_addr is NULL, which no migration produces
		// — 0005 backfilled '' precisely so the column always reads — and which
		// is what a botched restore or an older writer could still leave behind.
		db, path := openPairingIndex(t)

		runDirect(t, path,
			`ALTER TABLE pairing_attempt RENAME TO attempt_source`,
			`INSERT INTO attempt_source
			   (id, device_name, user_code_hash, device_code_hash, device_id,
			    created_at, expires_at, open_addr)
			 VALUES ('pair_live','Bad','user-code-hash-live','device-code-hash-live',
			         NULL,'`+storedBase+`','`+storedLater+`','`+otherOpenAddr+`')`,
			`CREATE VIEW pairing_attempt AS
			   SELECT id, device_name, user_code_hash, device_code_hash, device_id,
			          created_at, expires_at, NULL AS open_addr
			     FROM attempt_source`)

		attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
			DeviceName:     "Wohnzimmer",
			UserCodeHash:   "user-code-hash-new",
			DeviceCodeHash: "device-code-hash-new",
			Lifetime:       pairingLifetime,
			OpenAddr:       pairingOpenAddr,
		}, storage.OpenLimits{Global: 5, PerAddressGroup: 4}, pairingBase)

		if err == nil {
			t.Fatalf("Open() with an open attempt whose address will not read = nil, want an "+
				"error; it returned %+v", attempt)
		}
		if want := "opening a pairing attempt"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to carry %q", err, want)
		}
		// Neither of the two answers this method reserves for a condition the
		// caller acts on. A household told the ceiling was reached would wait out
		// attempts that were never counted, and a caller told its code collided
		// would mint another for ever.
		if errors.Is(err, storage.ErrTooManyAttempts) || errors.Is(err, storage.ErrCodeTaken) {
			t.Errorf("Open() = %v, want neither ErrTooManyAttempts nor ErrCodeTaken: a row that "+
				"could not be read establishes neither how many attempts are open nor whose "+
				"share they belong to", err)
		}
		if attempt.ID != "" {
			t.Errorf("Open() returned %+v alongside %v, want the zero attempt", attempt, err)
		}
		if got, want := countRows(t, path, "attempt_source"), 1; got != want {
			t.Errorf("attempt_source holds %d rows afterwards, want %d — a count that failed "+
				"must not have let the insert through behind it", got, want)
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
		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-waiting",
			TokenHash:      "token-hash-waiting",
			Addr:           pairingOpenAddr,
		}, pairingBase); !errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() on an unapproved attempt = %v, want ErrPendingApproval", err)
		}

		// The address is not checked before approval: the binding is enforced
		// where the token is handed over, not on every read of the row, so a
		// claim from otherOpenAddr gets the identical answer as one from the
		// address that actually opened the attempt.
		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-waiting",
			TokenHash:      "token-hash-waiting",
			Addr:           otherOpenAddr,
		}, pairingBase); !errors.Is(err, storage.ErrPendingApproval) {
			t.Errorf("Claim() on an unapproved attempt from a different address = %v, want ErrPendingApproval", err)
		}

		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-nothing",
			TokenHash:      "token-hash-nothing",
			Addr:           pairingOpenAddr,
		}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Claim() with a code naming nothing = %v, want ErrNotFound", err)
		}

		// The purge has not run in this transaction, so the expiry is decided by the
		// clock rather than by the row's absence — and an expired attempt must not
		// be reported as one still waiting, which would tell a caller working
		// through codes that theirs was close.
		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-waiting",
			TokenHash:      "token-hash-waiting",
			Addr:           pairingOpenAddr,
		}, pairingBase.Add(pairingLifetime)); !errors.Is(err, storage.ErrNotFound) {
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
		device, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-seen", TokenHash: "token-hash-seen", Addr: pairingOpenAddr,
		}, pairingBase)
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

	t.Run("a claim from an address the attempt was not opened from is refused", func(t *testing.T) {
		t.Parallel()

		// The window issue #83 closes. deviceCode exists in the clear exactly once,
		// in startPairing's response, on the plain HTTP LAN ADR 0006 accepts;
		// whoever captures it can wait for the household to approve and then claim
		// before the real device's next poll. The real device gets a 404, follows
		// the contract's advice and re-pairs, and the theft looks like a glitch.
		// Binding the attempt to the address that opened it is what makes the
		// captured code useless from anywhere else.

		t.Run("the refusal is indistinguishable and consumes nothing", func(t *testing.T) {
			// Attributes checked: Claim's error from the second address against
			// ErrNotFound and ErrPendingApproval, the rows in pairing_attempt and the
			// device's token afterwards, and the Device a later claim from the
			// recorded address returns.
			t.Parallel()

			db, path := openPairingIndex(t)
			ctx := t.Context()

			newAttempt(t, db, "captured", pairingBase)
			approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-captured", pairingBase)
			if err != nil {
				t.Fatalf("Approve() = %v, want the device it minted", err)
			}

			stolen, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-captured", TokenHash: "token-hash-thief", Addr: otherOpenAddr,
			}, pairingBase)

			// ErrNotFound and not a distinct answer: the whole value of folding
			// unknown, expired, already-claimed and wrong-address into one sentinel is
			// that a caller working through captured codes learns nothing about which
			// of them was close.
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Claim() from %q against an attempt opened from %q = %v, want ErrNotFound",
					otherOpenAddr, pairingOpenAddr, err)
			}
			// ErrPendingApproval in particular would be a leak with teeth: it is the
			// one answer that says an attempt under this code exists and is live, which
			// is exactly what a holder of a captured code wants to know.
			if errors.Is(err, storage.ErrPendingApproval) {
				t.Errorf("Claim() from the wrong address = %v, want it not to answer "+
					"ErrPendingApproval: that says an attempt under this code is real and waiting, "+
					"which is what a captured code is being tested for", err)
			}
			if stolen.ID != "" {
				t.Errorf("Claim() returned %+v alongside %v, want the zero Device", stolen, err)
			}

			// The DELETE's WHERE did not match, so it deleted nothing. That is what
			// makes the refusal cost the real device nothing: a claim that consumed the
			// attempt on its way to refusing would hand the thief a denial of service
			// in place of the token, and the household would have to pair again anyway.
			if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
				t.Errorf("pairing_attempt holds %d rows after the refused claim, want %d — a "+
					"refusal that spent the attempt would leave the real device to re-pair, which "+
					"is most of what the theft was worth", got, want)
			}
			if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 1; got != want {
				t.Errorf("%d attempts are approved afterwards, want %d — the household's approval "+
					"has to survive a claim from the wrong address", got, want)
			}
			if _, err := db.Devices().ByToken(ctx, "token-hash-thief"); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("ByToken() with the refused claim's token = %v, want ErrNotFound — no "+
					"credential may exist for a claim that was refused", err)
			}

			// The real device, still at the address it opened from, completes the
			// pairing it started. Without this the scenario would pass just as well
			// against a Claim that refused everything.
			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-captured", TokenHash: "token-hash-real", Addr: pairingOpenAddr,
			}, pairingBase)
			if err != nil {
				t.Fatalf("Claim() from the address that opened the attempt = %v, want the paired "+
					"device", err)
			}
			if got, want := claimed.ID, approved.ID; got != want {
				t.Errorf("Claim returned device %q, want %q", got, want)
			}
			if claimed.PairedAt == nil {
				t.Error("Device.PairedAt is nil after the claim that succeeded")
			}
			if _, err := db.Devices().ByToken(ctx, "token-hash-real"); err != nil {
				t.Errorf("ByToken() = %v, want the device the surviving claim paired", err)
			}
		})

		t.Run("an attempt carrying the address 0005 backfills cannot be claimed from any address",
			func(t *testing.T) {
				// Attributes checked: Claim's error against ErrNotFound for an attempt
				// whose open_addr is the empty string, both for a real address and for
				// the empty string itself; the rows after each; and that the same row
				// becomes claimable once it carries a real address.
				t.Parallel()

				// 0005 adds open_addr with DEFAULT '', so an attempt already in flight
				// across the upgrade carries the empty string, and it has to be
				// unclaimable rather than claimable-by-anyone. Two separate mechanisms
				// meet here and both are asserted, because either alone would leave a
				// hole: the stored '' matches no real address, and Claim refuses an
				// empty addr outright before it looks, so a caller cannot supply the
				// one value that would match.
				//
				// Seeded directly rather than through Open, because Open now refuses an
				// empty address too and so has no way to produce this row: it is what
				// the migration leaves behind, not something the repository can be
				// asked for.
				db, path := openPairingIndex(t)
				ctx := t.Context()

				runDirect(t, path,
					`INSERT INTO pairing_attempt
					   (id, device_name, user_code_hash, device_code_hash, device_id,
					    created_at, expires_at)
					 VALUES ('pair_migrated','Küche','user-code-hash-migrated',
					         'device-code-hash-migrated',NULL,'`+storedBase+`','`+storedLater+`')`)
				if _, err := db.PairingAttempts().Approve(
					ctx, "user-code-hash-migrated", pairingBase); err != nil {
					t.Fatalf("Approve() = %v, want the device it minted", err)
				}

				// A real address: refused by the stored value not matching.
				if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-migrated",
					TokenHash:      "token-hash-migrated",
					Addr:           pairingOpenAddr,
				}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("Claim() of an attempt whose open_addr was backfilled to '' = %v, "+
						"want ErrNotFound — a row that recorded no address must be claimable "+
						"from nowhere rather than from anywhere", err)
				}
				// The empty address, which is the one string the stored value would
				// equal: refused before the comparison happens at all. This is the half
				// that makes the first one hold no matter what a caller passes.
				if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-migrated",
					TokenHash:      "token-hash-migrated",
					Addr:           "",
				}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("Claim() of the same attempt with the empty address = %v, want "+
						"ErrNotFound — '' is exactly the value the stored default would match, "+
						"so leaving it to the equality check would make every pre-0005 attempt "+
						"claimable by a caller that simply sent nothing", err)
				}
				if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
					t.Errorf("pairing_attempt holds %d rows after both refusals, want %d", got, want)
				}
				if got, want := countRows(t, path, "device WHERE token_hash IS NOT NULL"), 0; got != want {
					t.Errorf("%d devices hold a token afterwards, want %d — neither refused claim "+
						"may have paired anything", got, want)
				}

				// The control, and the reason the two refusals above mean what they say:
				// give the same row a real address and it claims. Without this the
				// scenario would pass just as well against a row that was unreachable
				// for some entirely different reason.
				runDirect(t, path,
					`UPDATE pairing_attempt SET open_addr = '`+pairingOpenAddr+`' WHERE id = 'pair_migrated'`)
				if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-migrated",
					TokenHash:      "token-hash-migrated",
					Addr:           pairingOpenAddr,
				}, pairingBase); err != nil {
					t.Fatalf("Claim() once the same row carries %q = %v, want the paired device: "+
						"if this is refused too, the refusals above proved only that the row was "+
						"unreachable, not that its empty address is what refused them",
						pairingOpenAddr, err)
				}
			})

		t.Run("an attempt cannot be opened without an address to bind it to", func(t *testing.T) {
			// Attributes checked: Open's error for an empty OpenAddr, that it is
			// neither ErrCodeTaken nor ErrTooManyAttempts, the zero attempt returned
			// beside it, and the rows in pairing_attempt afterwards.
			t.Parallel()

			// The other side of the same invariant. If Open stored a fresh '' it would
			// mint an attempt into exactly the unclaimable state 0005 reserves for
			// rows that predate it — a pairing that can never complete, failing at the
			// claim with the same 404 a captured code gets, which is the least
			// diagnosable outcome available. Refusing at the point the value arrives
			// is what keeps that state reachable only by migration.
			db, path := openPairingIndex(t)

			attempt, err := db.PairingAttempts().Open(t.Context(), storage.NewPairingAttempt{
				DeviceName:     "Küche",
				UserCodeHash:   "user-code-hash-addressless",
				DeviceCodeHash: "device-code-hash-addressless",
				Lifetime:       pairingLifetime,
			}, storage.OpenLimits{}, pairingBase)

			if err == nil {
				t.Fatalf("Open() with no opening address = nil, want an error; it returned %+v",
					attempt)
			}
			// Neither of the two conditions this method reserves for something the
			// caller should act on. Both say "try again", and nothing about a caller
			// that has no address to offer will be different next time.
			if errors.Is(err, storage.ErrCodeTaken) || errors.Is(err, storage.ErrTooManyAttempts) {
				t.Errorf("Open() = %v, want neither ErrCodeTaken nor ErrTooManyAttempts: the "+
					"first would have the caller mint another user code for ever and the second "+
					"would have a household wait for attempts that do not exist", err)
			}
			if attempt.ID != "" {
				t.Errorf("Open() returned %+v alongside %v, want the zero attempt", attempt, err)
			}
			if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
				t.Errorf("pairing_attempt holds %d rows afterwards, want %d — the refusal must "+
					"leave no attempt charged against the cap", got, want)
			}
		})
	})
}

// thirdOpenAddr is an address that is neither pairingOpenAddr nor
// otherOpenAddr, for the scenarios that need a caller belonging to neither of
// their groups. TEST-NET-3, so the three cannot be confused in a failure
// message.
const thirdOpenAddr = "203.0.113.5"

// issueAttempt records an attempt the operator issued, with hashes derived from
// label the way newAttempt derives them, and returns it with the device it
// minted.
func issueAttempt(
	t *testing.T,
	db *storage.DB,
	label, addr string,
	now time.Time,
) (library.PairingAttempt, library.Device) {
	t.Helper()

	attempt, device, err := db.PairingAttempts().Issue(t.Context(),
		labelledAttempt(label, addr, pairingLifetime), now)
	if err != nil {
		t.Fatalf("issuing the pairing attempt for %q: %v", label, err)
	}
	return attempt, device
}

// openLimited opens one attempt from addr under limits, with hashes derived
// from label, and returns only the error: the scenarios below that use it are
// about whether a bound refused, not about the attempt.
func openLimited(
	t *testing.T,
	db *storage.DB,
	label, addr string,
	limits storage.OpenLimits,
	now time.Time,
) error {
	t.Helper()

	_, err := db.PairingAttempts().Open(t.Context(),
		labelledAttempt(label, addr, pairingLifetime), limits, now)
	return err
}

// TestAdminIssuedPairing checks the attempt an operator issues around both
// caps on open attempts. See the file header, scenarios 18 to 23.
func TestAdminIssuedPairing(t *testing.T) {
	t.Parallel()

	t.Run("an operator issues a pairing while both caps are full", func(t *testing.T) {
		// Attributes checked: Open's error at the per-group and the global bound,
		// PairingAttempt.ID, DeviceName, ExpiresAt, Approved() and DeviceID;
		// Device.ID, Name and PairedAt; and the rows in pairing_attempt and
		// device afterwards.
		t.Parallel()

		// Issue #362. On a household LAN every device shares one /64, so a
		// single flooding host fills PerAddressGroup for all of them and #84's
		// bound turns into the household's own lockout. The operator's way
		// round it must not be subject to either count, or it is no way round.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		limits := storage.OpenLimits{Global: 2, PerAddressGroup: 1}
		if err := openLimited(t, db, "flooder", pairingOpenAddr, limits, pairingBase); err != nil {
			t.Fatalf("the first Open() = %v, want the attempt", err)
		}
		if err := openLimited(t, db, "neighbour", otherOpenAddr, limits, pairingBase); err != nil {
			t.Fatalf("the second Open() = %v, want the attempt", err)
		}
		// The premise: both bounds are spent, so an ordinary attempt is refused
		// from inside the flooded group and from outside it alike.
		if err := openLimited(t, db, "same-group", pairingOpenAddr, limits, pairingBase); !errors.Is(
			err, storage.ErrTooManyAttempts) {
			t.Fatalf("Open() from %s = %v, want ErrTooManyAttempts — the scenario needs the "+
				"per-group bound spent", pairingOpenAddr, err)
		}
		if err := openLimited(t, db, "elsewhere", thirdOpenAddr, limits, pairingBase); !errors.Is(
			err, storage.ErrTooManyAttempts) {
			t.Fatalf("Open() from %s = %v, want ErrTooManyAttempts — the scenario needs the "+
				"global bound spent", thirdOpenAddr, err)
		}

		attempt, device, err := db.PairingAttempts().Issue(ctx, storage.NewPairingAttempt{
			DeviceName:     "Flurdisplay",
			UserCodeHash:   "user-code-hash-issued",
			DeviceCodeHash: "device-code-hash-issued",
			Lifetime:       pairingLifetime,
			OpenAddr:       pairingOpenAddr,
		}, pairingBase)
		if err != nil {
			t.Fatalf("Issue() with both caps full = %v, want the attempt — the operator's path "+
				"is the one neither count may close", err)
		}

		if !strings.HasPrefix(attempt.ID, library.PrefixPairing+"_") {
			t.Errorf("PairingAttempt.ID = %q, want the %q prefix", attempt.ID, library.PrefixPairing)
		}
		if got, want := attempt.DeviceName, "Flurdisplay"; got != want {
			t.Errorf("PairingAttempt.DeviceName = %q, want %q", got, want)
		}
		if got, want := attempt.ExpiresAt, storedTime(pairingBase.Add(pairingLifetime)); !got.Equal(want) {
			t.Errorf("PairingAttempt.ExpiresAt = %s, want %s", got, want)
		}
		// Already approved: the operator issuing it is the approval, and there
		// is no user code anyone could read aloud to give a second one.
		if !attempt.Approved() {
			t.Error("the issued attempt does not report Approved(); a device claiming it would " +
				"be told to wait for an approval nobody can give")
		}
		if got, want := attempt.DeviceID, device.ID; got != want {
			t.Errorf("PairingAttempt.DeviceID = %q, want %q — the device returned has to be the "+
				"one the claim pairs", got, want)
		}
		if !strings.HasPrefix(device.ID, library.PrefixDevice+"_") {
			t.Errorf("Device.ID = %q, want the %q prefix", device.ID, library.PrefixDevice)
		}
		if got, want := device.Name, "Flurdisplay"; got != want {
			t.Errorf("Device.Name = %q, want %q", got, want)
		}
		if device.PairedAt != nil {
			t.Errorf("Device.PairedAt = %s on issue, want nil until the token is collected",
				device.PairedAt)
		}

		if got, want := countRows(t, path, "pairing_attempt"), 3; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d — the two opened attempts and the "+
				"issued one, with nothing evicted to make room", got, want)
		}
		if got, want := countRows(t, path, "device WHERE token_hash IS NULL"), 1; got != want {
			t.Errorf("device holds %d rows with no token, want %d", got, want)
		}
	})

	t.Run("issued attempts are charged against neither cap", func(t *testing.T) {
		// Attributes checked: Open's error from the issuing address and from a
		// second one after three issues, Open's error once the opened attempts
		// fill Global, and the rows afterwards.
		t.Parallel()

		// The other half of #362's bargain. If issued rows counted, an operator
		// pairing three devices in an evening would spend the household's
		// ordinary allowance on their behalf.
		db, path := openPairingIndex(t)

		for _, label := range []string{"issued-one", "issued-two", "issued-three"} {
			issueAttempt(t, db, label, pairingOpenAddr, pairingBase)
		}

		limits := storage.OpenLimits{Global: 2, PerAddressGroup: 1}
		if err := openLimited(t, db, "opened-here", pairingOpenAddr, limits, pairingBase); err != nil {
			t.Fatalf("Open() from %s after three issues = %v, want the attempt — three issued "+
				"rows from this address are past both bounds if they are counted", pairingOpenAddr, err)
		}
		if err := openLimited(t, db, "opened-elsewhere", otherOpenAddr, limits, pairingBase); err != nil {
			t.Fatalf("Open() from %s = %v, want the attempt", otherOpenAddr, err)
		}
		// The control: the bounds themselves still hold for ordinary attempts.
		// Without it this scenario passes just as well against an Open that had
		// stopped counting altogether.
		if err := openLimited(t, db, "opened-past-global", thirdOpenAddr, limits, pairingBase); !errors.Is(
			err, storage.ErrTooManyAttempts) {
			t.Fatalf("Open() once two ordinary attempts fill Global = %v, want ErrTooManyAttempts", err)
		}
		if got, want := countRows(t, path, "pairing_attempt"), 5; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d", got, want)
		}
	})

	t.Run("an issued attempt is claimed from any address but the empty one", func(t *testing.T) {
		t.Parallel()

		// An issued code is a bearer capability: the operator hands it to the
		// new device by whatever means, and that device's address is nothing the
		// server could have known in advance. The empty address stays refused
		// for the reason it always was — it is no address at all.
		tests := []struct {
			name string
			// addr is the address the claim comes from.
			addr string
		}{
			{name: "the address that issued it", addr: pairingOpenAddr},
			{name: "a different IPv4 address", addr: otherOpenAddr},
			{name: "an IPv6 address in an unrelated /64", addr: "2001:db8:9::7"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Claim's error and Device for the empty
				// address and the rows after it; Device.ID and PairedAt from tc.addr,
				// the rows afterwards, ByToken, and a second Claim's error.
				t.Parallel()

				db, path := openPairingIndex(t)
				ctx := t.Context()

				_, minted := issueAttempt(t, db, "issued", pairingOpenAddr, pairingBase)

				refused, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-issued", TokenHash: "token-hash-empty", Addr: "",
				}, pairingBase)
				if !errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("Claim() of an issued attempt with the empty address = %v, want "+
						"ErrNotFound", err)
				}
				if refused.ID != "" {
					t.Errorf("Claim() returned %+v alongside %v, want the zero Device", refused, err)
				}
				if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
					t.Fatalf("pairing_attempt holds %d rows after the refused claim, want %d", got, want)
				}

				claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-issued", TokenHash: "token-hash-issued", Addr: tc.addr,
				}, pairingBase)
				if err != nil {
					t.Fatalf("Claim() of an issued attempt from %s = %v, want the paired device",
						tc.addr, err)
				}
				if got, want := claimed.ID, minted.ID; got != want {
					t.Errorf("Claim returned device %q, want %q", got, want)
				}
				if claimed.PairedAt == nil {
					t.Error("Device.PairedAt is nil after the claim that succeeded")
				}
				if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
					t.Errorf("pairing_attempt holds %d rows after the claim, want %d", got, want)
				}
				if _, err := db.Devices().ByToken(ctx, "token-hash-issued"); err != nil {
					t.Errorf("ByToken() = %v, want the device the claim paired", err)
				}

				// Unbound by address, but still single-use: whoever holds a copy of
				// the code afterwards holds nothing.
				if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-issued",
					TokenHash:      "token-hash-again",
					Addr:           otherOpenAddr,
				}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("a second Claim() of the issued attempt = %v, want ErrNotFound", err)
				}
			})
		}
	})

	t.Run("an issued attempt past its expiry is a miss, and the next write purges it", func(t *testing.T) {
		t.Parallel()

		// Issuance has no cap, so expiry is the only thing that bounds how many
		// issued rows exist. A row that outlived its deadline as a claimable code
		// would be a capability with no end; one that outlived it as a row would
		// be a table nothing ever shrinks.
		tests := []struct {
			name string
			// write is the call that should purge the expired row, made at now.
			write func(t *testing.T, db *storage.DB, now time.Time) error
		}{
			{
				name: "a later Open",
				write: func(t *testing.T, db *storage.DB, now time.Time) error {
					return openLimited(t, db, "later-opened", pairingOpenAddr, storage.OpenLimits{}, now)
				},
			},
			{
				name: "a later Issue",
				write: func(t *testing.T, db *storage.DB, now time.Time) error {
					_, _, err := db.PairingAttempts().Issue(t.Context(),
						labelledAttempt("later-issued", pairingOpenAddr, pairingLifetime), now)
					return err
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Claim's error at the expiry second, the
				// write's error, and the issued row's presence afterwards.
				t.Parallel()

				db, path := openPairingIndex(t)
				ctx := t.Context()

				issueAttempt(t, db, "expired", pairingOpenAddr, pairingBase)

				if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
					DeviceCodeHash: "device-code-hash-expired",
					TokenHash:      "token-hash-expired",
					Addr:           otherOpenAddr,
				}, pairingBase.Add(pairingLifetime)); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("Claim() of an issued attempt at its expiry second = %v, want ErrNotFound",
						err)
				}

				later := pairingBase.Add(pairingLifetime + time.Second)
				if err := tc.write(t, db, later); err != nil {
					t.Fatalf("%s past the expiry = %v, want it to succeed", tc.name, err)
				}
				if got, want := countRows(t, path,
					"pairing_attempt WHERE device_code_hash = 'device-code-hash-expired'"), 0; got != want {
					t.Errorf("pairing_attempt still holds %d expired issued rows after %s, want %d",
						got, tc.name, want)
				}
			})
		}
	})

	t.Run("an unclaimed device goes with its expired attempt, and no other device does", func(t *testing.T) {
		// Attributes checked: the device rows, by id, left after a purging write
		// past one attempt's expiry — an issued and an approved device whose
		// attempts expired unclaimed, one whose attempt is still live, and one
		// already paired.
		t.Parallel()

		// A device minted for an attempt that then expires can never collect a
		// token, so leaving it behind would put a row in listDevices that only a
		// manual revoke ever clears. Issuance has no cap and an operator giving up
		// on an issued code is the ordinary failure, so these would accumulate.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		_, expiredIssued := issueAttempt(t, db, "expired-issued", pairingOpenAddr, pairingBase)

		newAttempt(t, db, "expired-approved", pairingBase)
		expiredApproved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-expired-approved", pairingBase)
		if err != nil {
			t.Fatalf("approving the attempt that will expire: %v", err)
		}

		_, paired := issueAttempt(t, db, "paired", pairingOpenAddr, pairingBase)
		if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-paired", TokenHash: "token-hash-paired", Addr: otherOpenAddr,
		}, pairingBase); err != nil {
			t.Fatalf("claiming the device that stays paired: %v", err)
		}

		later := pairingBase.Add(pairingLifetime + time.Second)
		_, live := issueAttempt(t, db, "live", pairingOpenAddr, later)

		// The issue above ran its purge before minting "live", so it is the
		// purging write this scenario is about.
		for _, tc := range []struct {
			name   string
			id     string
			remain int
		}{
			{"the issued device whose attempt expired", expiredIssued.ID, 0},
			{"the approved device whose attempt expired", expiredApproved.ID, 0},
			{"the device already paired", paired.ID, 1},
			{"the device whose issued attempt is still live", live.ID, 1},
		} {
			if got := countRows(t, path, "device WHERE id = '"+tc.id+"'"); got != tc.remain {
				t.Errorf("%s: device holds %d rows after the purge, want %d", tc.name, got, tc.remain)
			}
		}
	})

	t.Run("approving cannot reach an issued attempt", func(t *testing.T) {
		// Attributes checked: Approve's error for the issued attempt's own user
		// code, the rows in device afterwards, and the Device.ID a later claim
		// returns.
		t.Parallel()

		// The issued attempt is approved at birth. A second approval minting a
		// second device for it would leave an operator's list with a row no
		// claim can ever pair.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		_, minted := issueAttempt(t, db, "issued", pairingOpenAddr, pairingBase)

		if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-issued", pairingBase); !errors.Is(
			err, storage.ErrConflict) {
			t.Errorf("Approve() with the issued attempt's own user code = %v, want ErrConflict — "+
				"it is already approved", err)
		}
		if got, want := countRows(t, path, "device"), 1; got != want {
			t.Errorf("device holds %d rows after the refused approval, want %d", got, want)
		}

		claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
			DeviceCodeHash: "device-code-hash-issued", TokenHash: "token-hash-issued", Addr: otherOpenAddr,
		}, pairingBase)
		if err != nil {
			t.Fatalf("Claim() after the refused approval = %v, want the paired device", err)
		}
		if got, want := claimed.ID, minted.ID; got != want {
			t.Errorf("Claim returned device %q, want %q — the refused approval must not have "+
				"changed which device the attempt names", got, want)
		}
	})

	t.Run("an attempt opened the ordinary way is not an issued one, before 0007 or after", func(t *testing.T) {
		// Attributes checked: admin_issued for a row Open wrote, for a row written
		// without the column, and for a row Issue wrote; Claim's error for the
		// first two from a second address; and the rows and Device.ID of their
		// claims from the address that opened them.
		t.Parallel()

		// 0007 adds admin_issued with a default of 0, so an attempt in flight
		// across the upgrade stays bound to its address exactly as #83 bound
		// it. The exemption is for rows Issue writes and for nothing else.
		db, path := openPairingIndex(t)
		ctx := t.Context()

		newAttempt(t, db, "opened", pairingBase)
		// Written with the column list 0005 left, which is what an INSERT from a
		// build before 0007 looks like.
		runDirect(t, path,
			`INSERT INTO pairing_attempt
			   (id, device_name, user_code_hash, device_code_hash, device_id,
			    created_at, expires_at, open_addr)
			 VALUES ('pair_before_0007','Küche','user-code-hash-before-0007',
			         'device-code-hash-before-0007',NULL,'`+storedBase+`','`+storedLater+`',
			         '`+pairingOpenAddr+`')`)
		issueAttempt(t, db, "issued", pairingOpenAddr, pairingBase)

		if got, want := countRows(t, path, "pairing_attempt WHERE admin_issued = 0"), 2; got != want {
			t.Fatalf("pairing_attempt holds %d rows with admin_issued = 0, want %d — the opened "+
				"row and the one written before 0007", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE admin_issued = 1"), 1; got != want {
			t.Fatalf("pairing_attempt holds %d rows with admin_issued = 1, want %d — the issued "+
				"row and nothing else", got, want)
		}

		for _, label := range []string{"opened", "before-0007"} {
			approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-"+label, pairingBase)
			if err != nil {
				t.Fatalf("Approve() for %q = %v, want the device it minted", label, err)
			}

			if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-" + label,
				TokenHash:      "token-hash-thief-" + label,
				Addr:           otherOpenAddr,
			}, pairingBase); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Claim() of %q from %s = %v, want ErrNotFound — an attempt nobody issued "+
					"is bound to the address that opened it (#83)", label, otherOpenAddr, err)
			}

			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-" + label,
				TokenHash:      "token-hash-" + label,
				Addr:           pairingOpenAddr,
			}, pairingBase)
			if err != nil {
				t.Fatalf("Claim() of %q from %s = %v, want the paired device", label, pairingOpenAddr, err)
			}
			if got, want := claimed.ID, approved.ID; got != want {
				t.Errorf("Claim of %q returned device %q, want %q", label, got, want)
			}
		}
		if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
			t.Errorf("pairing_attempt holds %d rows, want %d — only the issued one is left", got, want)
		}
	})
}

// TestPairingHorizon checks that an attempt whose created_at lies after now is
// a miss to every read and write, and that the second it was opened is not.
// See the file header, scenario 24.
func TestPairingHorizon(t *testing.T) {
	t.Parallel()

	t.Run("an attempt opened after now is a miss", func(t *testing.T) {
		t.Parallel()

		// Issues #594 and #674. Liveness used to be expires_at > now alone, so
		// a clock stepped backwards — an NTP correction, an RTC that lost its
		// battery on a Pi — turned every expired-but-unpurged attempt live
		// again, an approved one included. #594 bounded that by one shared
		// ceiling on how far ahead an expiry may lie, which let a five-minute
		// attempt survive a step of up to twenty-five minutes; #674 bounds it by
		// the attempt's own opening second instead. An attempt that was opened
		// after now is evidence the clock moved, not a deadline to honour.
		//
		// Every attempt below is opened or issued at pairingBase, so it was
		// created at pairingBase and expires at pairingBase+pairingLifetime.
		// behind is one second before it was created — well inside the old
		// shared ceiling, so these cases separate the two rules.
		behind := pairingBase.Add(-time.Second)

		t.Run("an approved attempt cannot be claimed, and trying consumes nothing", func(t *testing.T) {
			// Attributes checked: Claim's error and Device at behind, the rows in
			// pairing_attempt and ByToken for that claim's token afterwards, and the
			// Device.ID a claim at pairingBase then returns.
			t.Parallel()

			db, path := openPairingIndex(t)
			ctx := t.Context()

			newAttempt(t, db, "rewound", pairingBase)
			approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-rewound", pairingBase)
			if err != nil {
				t.Fatalf("Approve() = %v, want the device it minted", err)
			}

			revived, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-rewound", TokenHash: "token-hash-behind", Addr: pairingOpenAddr,
			}, behind)
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Claim() at %s of an attempt created at %s = %v, want ErrNotFound — an "+
					"attempt opened after now means the clock went backwards, and an approved "+
					"attempt revived by that hands out a token", behind, pairingBase, err)
			}
			if revived.ID != "" {
				t.Errorf("Claim() returned %+v alongside %v, want the zero Device", revived, err)
			}
			if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
				t.Errorf("pairing_attempt holds %d rows after the refused claim, want %d — a "+
					"refusal for a clock reading must not spend the attempt", got, want)
			}
			if _, err := db.Devices().ByToken(ctx, "token-hash-behind"); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("ByToken() with the refused claim's token = %v, want ErrNotFound", err)
			}

			// The control: back at the clock the attempt was opened at, it claims.
			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-rewound", TokenHash: "token-hash-rewound", Addr: pairingOpenAddr,
			}, pairingBase)
			if err != nil {
				t.Fatalf("Claim() at %s = %v, want the paired device", pairingBase, err)
			}
			if got, want := claimed.ID, approved.ID; got != want {
				t.Errorf("Claim returned device %q, want %q", got, want)
			}
		})

		t.Run("a poll does not see it", func(t *testing.T) {
			// Attributes checked: Pending's error at behind, and the ID Pending
			// returns at pairingBase.
			t.Parallel()

			db, _ := openPairingIndex(t)
			ctx := t.Context()

			opened := newAttempt(t, db, "polled", pairingBase)

			if _, err := db.PairingAttempts().Pending(ctx, "device-code-hash-polled", behind); !errors.Is(
				err, storage.ErrNotFound) {
				t.Errorf("Pending() at %s of an attempt created at %s = %v, want ErrNotFound",
					behind, pairingBase, err)
			}

			pending, err := db.PairingAttempts().Pending(ctx, "device-code-hash-polled", pairingBase)
			if err != nil {
				t.Fatalf("Pending() at %s = %v, want the attempt", pairingBase, err)
			}
			if got, want := pending.ID, opened.ID; got != want {
				t.Errorf("Pending().ID = %q, want %q", got, want)
			}
		})

		t.Run("an unapproved attempt is a miss rather than one awaiting approval", func(t *testing.T) {
			// Attributes checked: Claim's error at behind against ErrNotFound and
			// ErrPendingApproval, and Claim's error at pairingBase.
			t.Parallel()

			db, _ := openPairingIndex(t)
			ctx := t.Context()

			newAttempt(t, db, "waiting", pairingBase)

			_, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-waiting", TokenHash: "token-hash-waiting", Addr: pairingOpenAddr,
			}, behind)
			if !errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrPendingApproval) {
				t.Errorf("Claim() at %s of an unapproved attempt created at %s = %v, want "+
					"ErrNotFound and not ErrPendingApproval — telling the device to keep polling "+
					"an attempt only a rewound clock keeps alive", behind, pairingBase, err)
			}

			// The control: at its own opening second the same attempt is still waiting.
			if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-waiting", TokenHash: "token-hash-waiting", Addr: pairingOpenAddr,
			}, pairingBase); !errors.Is(err, storage.ErrPendingApproval) {
				t.Errorf("Claim() at %s = %v, want ErrPendingApproval", pairingBase, err)
			}
		})

		t.Run("an approval cannot reach it, and mints nothing", func(t *testing.T) {
			// Attributes checked: Approve's error at behind, the rows in device
			// afterwards, and that Approve at pairingBase then succeeds.
			t.Parallel()

			db, path := openPairingIndex(t)
			ctx := t.Context()

			newAttempt(t, db, "unapproved", pairingBase)

			if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-unapproved", behind); !errors.Is(
				err, storage.ErrNotFound) {
				t.Fatalf("Approve() at %s of an attempt created at %s = %v, want ErrNotFound — the "+
					"contract folds expired into unknown for approvePairing, and an attempt opened "+
					"after now is one read through a rewound clock", behind, pairingBase, err)
			}
			if got, want := countRows(t, path, "device"), 0; got != want {
				t.Errorf("device holds %d rows after the refused approval, want %d", got, want)
			}

			// The control: at its own opening second the same attempt still approves.
			if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-unapproved", pairingBase); err != nil {
				t.Fatalf("Approve() at %s = %v, want the device it minted", pairingBase, err)
			}
		})

		t.Run("an issued attempt cannot be claimed", func(t *testing.T) {
			// Attributes checked: Claim's error at behind, the rows in
			// pairing_attempt afterwards, and the Device.ID a claim at pairingBase
			// then returns.
			t.Parallel()

			// Issued attempts are exempt from the address binding, so the expiry
			// is the only thing bounding one; a rewound clock must not lift it.
			// Claimed from otherOpenAddr both times, so the control below shows
			// the address is not what refuses the first.
			db, path := openPairingIndex(t)
			ctx := t.Context()

			_, minted := issueAttempt(t, db, "issued", pairingOpenAddr, pairingBase)

			if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-issued", TokenHash: "token-hash-behind", Addr: otherOpenAddr,
			}, behind); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Claim() at %s of an issued attempt created at %s = %v, want ErrNotFound",
					behind, pairingBase, err)
			}
			if got, want := countRows(t, path, "pairing_attempt"), 1; got != want {
				t.Errorf("pairing_attempt holds %d rows after the refused claim, want %d", got, want)
			}

			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-issued", TokenHash: "token-hash-issued", Addr: otherOpenAddr,
			}, pairingBase)
			if err != nil {
				t.Fatalf("Claim() at %s = %v, want the paired device", pairingBase, err)
			}
			if got, want := claimed.ID, minted.ID; got != want {
				t.Errorf("Claim returned device %q, want %q", got, want)
			}
		})

		t.Run("a backward step longer than the lifetime is still caught", func(t *testing.T) {
			// Attributes checked: Claim's error for the approved attempt and
			// Pending's error for the open one, at pairingBase plus one minute
			// stepped back six.
			t.Parallel()

			// The step #674 is about: a minute into a five-minute attempt the
			// clock is corrected six minutes back, to before the attempt existed.
			// Its expiry is then ten minutes ahead — well within any shared
			// ceiling of thirty — yet the attempt was never opened at that time.
			db, _ := openPairingIndex(t)
			ctx := t.Context()

			newAttempt(t, db, "stepped-approved", pairingBase)
			if _, err := db.PairingAttempts().Approve(ctx, "user-code-hash-stepped-approved", pairingBase); err != nil {
				t.Fatalf("Approve() = %v, want the device it minted", err)
			}
			newAttempt(t, db, "stepped-pending", pairingBase)

			stepped := pairingBase.Add(time.Minute).Add(-6 * time.Minute)

			if _, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-stepped-approved", TokenHash: "token-hash-stepped", Addr: pairingOpenAddr,
			}, stepped); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Claim() at %s of an approved attempt created at %s = %v, want ErrNotFound — "+
					"a six-minute backward step outlasts a five-minute lifetime", stepped, pairingBase, err)
			}
			if _, err := db.PairingAttempts().Pending(ctx, "device-code-hash-stepped-pending", stepped); !errors.Is(
				err, storage.ErrNotFound) {
				t.Errorf("Pending() at %s of an attempt created at %s = %v, want ErrNotFound",
					stepped, pairingBase, err)
			}
		})

		t.Run("the second the attempt was opened is live", func(t *testing.T) {
			// Attributes checked: the ID Pending returns and the Device.ID Claim
			// returns, both at created_at itself.
			t.Parallel()

			// The bound is inclusive: created_at == now is live. Every control
			// above already calls at pairingBase, but as a second step after a
			// refusal; this pins the boundary on its own, so a rule that refused
			// the opening second too would fail here by name.
			db, _ := openPairingIndex(t)
			ctx := t.Context()

			opened := newAttempt(t, db, "edge-pending", pairingBase)
			newAttempt(t, db, "edge-approved", pairingBase)
			approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-edge-approved", pairingBase)
			if err != nil {
				t.Fatalf("Approve() = %v, want the device it minted", err)
			}

			pending, err := db.PairingAttempts().Pending(ctx, "device-code-hash-edge-pending", pairingBase)
			if err != nil {
				t.Fatalf("Pending() at %s of an attempt created at that second = %v, want the attempt",
					pairingBase, err)
			}
			if got, want := pending.ID, opened.ID; got != want {
				t.Errorf("Pending().ID = %q, want %q", got, want)
			}

			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-edge-approved", TokenHash: "token-hash-edge", Addr: pairingOpenAddr,
			}, pairingBase)
			if err != nil {
				t.Fatalf("Claim() at %s of an attempt created at that second = %v, want the paired device",
					pairingBase, err)
			}
			if got, want := claimed.ID, approved.ID; got != want {
				t.Errorf("Claim returned device %q, want %q", got, want)
			}
		})

		t.Run("an attempt keeps the lifetime it was opened with", func(t *testing.T) {
			// Attributes checked: the ID Pending returns, that Approve succeeds,
			// and the Device.ID Claim returns, all twenty minutes into an attempt
			// opened for thirty.
			t.Parallel()

			// The horizon is the attempt's own, not a ceiling the caller may
			// later lower: an attempt opened for thirty minutes by a server
			// configured that way is still live at twenty after a restart that
			// configured five. Written directly rather than through newAttempt,
			// whose expiry is always pairingLifetime.
			db, _ := openPairingIndex(t)
			ctx := t.Context()

			// longLifetime is the lifetime the attempt was opened with, six times
			// pairingLifetime.
			const longLifetime = 30 * time.Minute
			opened, err := db.PairingAttempts().Open(ctx,
				labelledAttempt("long", pairingOpenAddr, longLifetime), storage.OpenLimits{}, pairingBase)
			if err != nil {
				t.Fatalf("opening the thirty-minute attempt: %v", err)
			}

			later := pairingBase.Add(20 * time.Minute)

			pending, err := db.PairingAttempts().Pending(ctx, "device-code-hash-long", later)
			if err != nil {
				t.Fatalf("Pending() at %s of an attempt created at %s and expiring at %s = %v, want the attempt",
					later, pairingBase, pairingBase.Add(longLifetime), err)
			}
			if got, want := pending.ID, opened.ID; got != want {
				t.Errorf("Pending().ID = %q, want %q", got, want)
			}

			approved, err := db.PairingAttempts().Approve(ctx, "user-code-hash-long", later)
			if err != nil {
				t.Fatalf("Approve() at %s = %v, want the device it minted", later, err)
			}

			claimed, err := db.PairingAttempts().Claim(ctx, storage.ClaimAttempt{
				DeviceCodeHash: "device-code-hash-long", TokenHash: "token-hash-long", Addr: pairingOpenAddr,
			}, later)
			if err != nil {
				t.Fatalf("Claim() at %s = %v, want the paired device", later, err)
			}
			if got, want := claimed.ID, approved.ID; got != want {
				t.Errorf("Claim returned device %q, want %q", got, want)
			}
		})
	})
}

// recordAttempt records one pairing attempt labelled label, with hashes
// derived from it the way newAttempt derives them, that lives for lifetime
// from now, and returns whatever the method it drives returned. limits binds
// Open only; Issue is charged against neither cap and ignores it. Open mints no
// device, so its recordAttempt always returns the zero Device.
type recordAttempt func(
	t *testing.T,
	db *storage.DB,
	label string,
	lifetime time.Duration,
	limits storage.OpenLimits,
	now time.Time,
) (library.PairingAttempt, library.Device, error)

// pairingRecorders is the two ways an attempt is recorded, Open and Issue, as
// one table, because issue #688 gives both the same lifetime field and the
// same refusal and every scenario in TestPairingLifetime holds of both.
var pairingRecorders = []struct {
	// name is the method the entry drives, and the prefix of every subtest
	// name built from it.
	name string
	// record calls that method.
	record recordAttempt
}{
	{
		name: "Open",
		record: func(
			t *testing.T,
			db *storage.DB,
			label string,
			lifetime time.Duration,
			limits storage.OpenLimits,
			now time.Time,
		) (library.PairingAttempt, library.Device, error) {
			attempt, err := db.PairingAttempts().Open(t.Context(),
				labelledAttempt(label, pairingOpenAddr, lifetime), limits, now)
			return attempt, library.Device{}, err
		},
	},
	{
		name: "Issue",
		record: func(
			t *testing.T,
			db *storage.DB,
			label string,
			lifetime time.Duration,
			_ storage.OpenLimits,
			now time.Time,
		) (library.PairingAttempt, library.Device, error) {
			return db.PairingAttempts().Issue(t.Context(),
				labelledAttempt(label, pairingOpenAddr, lifetime), now)
		},
	},
}

// TestPairingLifetime checks the lifetime Open and Issue are handed and the
// expiry each derives from it. See the file header, scenarios 25 to 30.
//
// Issue #688: an expiry the caller computed could come from a different now
// than the created_at this package stamps, and the horizon mintedAhead enforces
// equals the attempt's lifetime only while both share one. Handing over the
// lifetime instead makes them one value by construction, and lets this layer
// refuse a lifetime nothing above it should ever pass.
func TestPairingLifetime(t *testing.T) {
	t.Parallel()

	t.Run("a lifetime that is not a whole number of seconds in (0, cap] is refused", func(t *testing.T) {
		t.Parallel()

		lifetimes := []struct {
			// name says which side of the bounds the lifetime falls on, or which
			// part of a second it carries.
			name string
			// lifetime is the value Open or Issue is handed.
			lifetime time.Duration
		}{
			{name: "zero", lifetime: 0},
			{name: "negative", lifetime: -time.Second},
			{name: "a nanosecond past the cap", lifetime: storage.MaxPairingLifetime + time.Nanosecond},
			// A whole number of seconds, so that only the cap refuses it: a
			// nanosecond past the cap is also fractional, and would still be
			// refused by the whole-seconds check were the cap check gone.
			{name: "a second past the cap", lifetime: storage.MaxPairingLifetime + time.Second},
			// Issue #692: expires_at is stored to the second, so a lifetime under
			// one could store an expiry equal to created_at — an attempt dead on
			// arrival — and a fractional one is truncated short of what was asked.
			{name: "under a second", lifetime: 500 * time.Millisecond},
			{name: "a fractional number of seconds", lifetime: 1500 * time.Millisecond},
		}

		for _, rec := range pairingRecorders {
			for _, lc := range lifetimes {
				t.Run(rec.name+", "+lc.name, func(t *testing.T) {
					// Attributes checked: that the error is non-nil and names the
					// lifetime, that it is neither ErrCodeTaken nor
					// ErrTooManyAttempts, the attempt and Device returned beside it,
					// and the rows in pairing_attempt and device afterwards.
					t.Parallel()

					db, path := openPairingIndex(t)

					attempt, device, err := rec.record(t, db, "refused", lc.lifetime, storage.OpenLimits{}, pairingBase)

					if err == nil {
						t.Fatalf("%s() with a lifetime of %s = nil, want an error; it returned %+v and %+v",
							rec.name, lc.lifetime, attempt, device)
					}
					if want := "lifetime"; !strings.Contains(err.Error(), want) {
						t.Errorf("%s() = %v, want the message to carry %q, the value it refused",
							rec.name, err, want)
					}
					// Both say "try again", and the same lifetime will be refused the
					// same way however often the caller does.
					if errors.Is(err, storage.ErrCodeTaken) || errors.Is(err, storage.ErrTooManyAttempts) {
						t.Errorf("%s() = %v, want neither ErrCodeTaken nor ErrTooManyAttempts", rec.name, err)
					}
					if attempt.ID != "" {
						t.Errorf("%s() returned %+v alongside %v, want the zero attempt", rec.name, attempt, err)
					}
					if device.ID != "" {
						t.Errorf("%s() returned %+v alongside %v, want the zero Device", rec.name, device, err)
					}
					if got, want := countRows(t, path, "pairing_attempt"), 0; got != want {
						t.Errorf("pairing_attempt holds %d rows afterwards, want %d", got, want)
					}
					if got, want := countRows(t, path, "device"), 0; got != want {
						t.Errorf("device holds %d rows afterwards, want %d — the refusal must not mint "+
							"the device Issue would have issued to", got, want)
					}
				})
			}
		}
	})

	t.Run("the refusal comes before the index is touched", func(t *testing.T) {
		t.Parallel()

		for _, rec := range pairingRecorders {
			t.Run(rec.name, func(t *testing.T) {
				// Attributes checked: that the error names the lifetime, and that it
				// does not name the missing table.
				t.Parallel()

				// The table is taken away so that any statement this call issued
				// would fail on it and say so. Both limits are set, so Open's
				// reader-pool pre-check — its first statement once either is —
				// would be the one to meet it; Issue's first is the purge. A
				// refusal that names the lifetime and not the table was decided
				// before either ran, which is what makes a bug path cost nothing.
				db, path := openPairingIndex(t)
				runDirect(t, path, `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`)

				_, _, err := rec.record(t, db, "untouched", 0,
					storage.OpenLimits{Global: 5, PerAddressGroup: 4}, pairingBase)

				if err == nil {
					t.Fatalf("%s() with a zero lifetime against an index with no pairing_attempt = nil, "+
						"want an error", rec.name)
				}
				if want := "lifetime"; !strings.Contains(err.Error(), want) {
					t.Errorf("%s() = %v, want the message to carry %q", rec.name, err, want)
				}
				if unwanted := "no such table"; strings.Contains(err.Error(), unwanted) {
					t.Errorf("%s() = %v, want no %q — a statement ran before the lifetime was "+
						"checked", rec.name, err, unwanted)
				}
			})
		}
	})

	t.Run("a lifetime of exactly one second or exactly the cap is accepted", func(t *testing.T) {
		t.Parallel()

		bounds := []struct {
			// name says which bound the lifetime sits on.
			name string
			// label tells the attempts' codes apart.
			label string
			// lifetime is the value Open or Issue is handed.
			lifetime time.Duration
		}{
			// One second is the smallest whole lifetime (issue #692).
			{name: "one second", label: "one-second", lifetime: time.Second},
			// The cap is inclusive.
			{name: "the cap", label: "at-the-cap", lifetime: storage.MaxPairingLifetime},
		}

		for _, rec := range pairingRecorders {
			for _, bc := range bounds {
				t.Run(rec.name+", "+bc.name, func(t *testing.T) {
					// Attributes checked: the error, PairingAttempt.CreatedAt against
					// pairingBase, and PairingAttempt.ExpiresAt against the lifetime
					// past pairingBase.
					t.Parallel()

					db, _ := openPairingIndex(t)

					attempt, _, err := rec.record(t, db, bc.label, bc.lifetime, storage.OpenLimits{}, pairingBase)
					if err != nil {
						t.Fatalf("%s() with a lifetime of exactly %s = %v, want the attempt",
							rec.name, bc.lifetime, err)
					}
					if got, want := attempt.CreatedAt, storedTime(pairingBase); !got.Equal(want) {
						t.Errorf("PairingAttempt.CreatedAt = %s, want %s", got, want)
					}
					if got, want := attempt.ExpiresAt, storedTime(pairingBase.Add(bc.lifetime)); !got.Equal(want) {
						t.Errorf("PairingAttempt.ExpiresAt = %s, want %s", got, want)
					}
				})
			}
		}
	})

	t.Run("the expiry is now plus the lifetime, in UTC and to the second", func(t *testing.T) {
		t.Parallel()

		// A now that is neither a whole second nor UTC, so that an expiry which
		// skipped either normalisation would differ from the one stored — and
		// from the created_at beside it, which is the pairing the horizon rests
		// on.
		now := pairingBase.Add(750 * time.Millisecond).In(time.FixedZone("CET", 60*60))

		for _, rec := range pairingRecorders {
			t.Run(rec.name, func(t *testing.T) {
				// Attributes checked: the returned PairingAttempt.ExpiresAt, its
				// Location and its distance from CreatedAt; the expires_at text
				// stored in the row; and, for Open, the ExpiresAt Pending reads
				// back.
				t.Parallel()

				db, path := openPairingIndex(t)
				label := "derived-" + rec.name

				attempt, _, err := rec.record(t, db, label, pairingLifetime, storage.OpenLimits{}, now)
				if err != nil {
					t.Fatalf("%s() at %s = %v, want the attempt", rec.name, now, err)
				}

				want := now.Add(pairingLifetime).UTC().Truncate(time.Second)
				if !attempt.ExpiresAt.Equal(want) {
					t.Errorf("PairingAttempt.ExpiresAt = %s, want %s — now plus the lifetime, to the second",
						attempt.ExpiresAt, want)
				}
				if got := attempt.ExpiresAt.Location(); got != time.UTC {
					t.Errorf("PairingAttempt.ExpiresAt is in %s, want UTC", got)
				}
				if got := attempt.ExpiresAt.Sub(attempt.CreatedAt); got != pairingLifetime {
					t.Errorf("ExpiresAt - CreatedAt = %s, want %s — both are derived from the one now "+
						"handed in, so they lie exactly the lifetime apart", got, pairingLifetime)
				}

				// The stored text must be pairingBase plus pairingLifetime as
				// formatTime writes it (storedLater); the 750ms truncate away.
				var stored string
				if err := openRaw(t, path).QueryRow(
					`SELECT expires_at FROM pairing_attempt WHERE device_code_hash = ?`,
					"device-code-hash-"+label).Scan(&stored); err != nil {
					t.Fatalf("reading the stored expires_at back: %v", err)
				}
				if stored != storedLater {
					t.Errorf("stored expires_at = %q, want %q", stored, storedLater)
				}

				// Pending only sees an unapproved attempt, and an issued one is
				// approved from birth; the stored text above already covers it.
				if rec.name != "Open" {
					return
				}
				pending, err := db.PairingAttempts().Pending(t.Context(), "device-code-hash-"+label, now)
				if err != nil {
					t.Fatalf("Pending() at %s = %v, want the attempt", now, err)
				}
				if !pending.ExpiresAt.Equal(attempt.ExpiresAt) {
					t.Errorf("Pending().ExpiresAt = %s, want %s — the expiry Open returned is the one "+
						"a later read of the row produces", pending.ExpiresAt, attempt.ExpiresAt)
				}
			})
		}
	})

	t.Run("the cap is thirty minutes", func(t *testing.T) {
		// Attributes checked: MaxPairingLifetime against the literal.
		t.Parallel()

		// The refusal and acceptance scenarios above are written against the
		// constant, so they would follow it anywhere; this is what makes moving
		// it a decision rather than an edit. auth.MaxLifetime is pinned to it
		// from auth's own tests.
		if got, want := storage.MaxPairingLifetime, 30*time.Minute; got != want {
			t.Errorf("storage.MaxPairingLifetime = %s, want %s", got, want)
		}
	})
}

// TestValidPairingLifetime checks the exported predicate behind the lifetime
// Open and Issue refuse. See the file header, scenario 30.
//
// Issue #695: a caller that holds a lifetime from configuration or a request
// should be able to ask whether this layer would take it without opening an
// attempt to find out. The predicate is pure, so no index is opened here.
func TestValidPairingLifetime(t *testing.T) {
	t.Parallel()

	cases := []struct {
		// name says which side of the bounds the lifetime falls on, or which
		// part of a second it carries.
		name string
		// lifetime is the value ValidPairingLifetime is handed.
		lifetime time.Duration
		// want is whether that lifetime is valid.
		want bool
	}{
		{name: "one second, the lower bound", lifetime: time.Second, want: true},
		{name: "one minute", lifetime: time.Minute, want: true},
		{name: "exactly the cap", lifetime: storage.MaxPairingLifetime, want: true},
		{name: "zero", lifetime: 0, want: false},
		{name: "negative", lifetime: -time.Minute, want: false},
		{name: "under a second", lifetime: 500 * time.Millisecond, want: false},
		{name: "a fractional number of seconds", lifetime: 1500 * time.Millisecond, want: false},
		// A whole number of seconds, so that only the cap refuses it.
		{name: "a second past the cap", lifetime: storage.MaxPairingLifetime + time.Second, want: false},
		{name: "half a second past the cap", lifetime: storage.MaxPairingLifetime + 500*time.Millisecond, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ValidPairingLifetime's result.
			t.Parallel()

			if got := storage.ValidPairingLifetime(tc.lifetime); got != tc.want {
				t.Errorf("storage.ValidPairingLifetime(%s) = %t, want %t", tc.lifetime, got, tc.want)
			}
		})
	}
}
