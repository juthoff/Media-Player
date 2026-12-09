// Tests for PairingRepo.PreviewByUserCode: the attempt a user code would
// approve, read without approving it — issue #1295, ADR 0038.
//
// Package storage_test, against a real migrated index, for the reasons
// pairing_test.go gives. A preview answers exactly what Approve would answer
// about the same code at the same instant, short of minting anything: the
// attempt for an open code, and Approve's own sentinel for every refusal.
//
// Scenarios:
//  1. a preview returns the open attempt the code names — checks:
//     PairingAttempt.ID, .DeviceName, .ExpiresAt and .Approved() for the second
//     of two open attempts, and that a preview one second before the expiry
//     still finds it
//  2. a preview is read-only — checks: the rows in device and the approved
//     attempts after two previews, and the Device.Name Approve then mints
//  3. a code a preview cannot name answers Approve's sentinel — checks, per
//     case (a code no attempt holds, an attempt at its expiry second, one past
//     it, one minted after now, an approved attempt, a code two open attempts
//     share): the error against the sentinel and the zero PairingAttempt
//     returned beside it
//  4. a preview the index cannot look up is a fault, not a miss — checks, per
//     damage (the pairing_attempt table hidden, its user_code_hash column
//     hidden): the error naming the previewing step and what it could not
//     reach, that it is none of Approve's three sentinels, and the zero
//     PairingAttempt returned beside it
//
// Out of scope:
//   - Whether a preview purges expired rows. A purge changes no answer — an
//     expired row is a miss either way — so either is acceptable here.
//   - The hashing and the code's normalisation, which happen in internal/auth.
package storage_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// TestPairingPreview checks PreviewByUserCode. See the file header for the
// scenario list.
func TestPairingPreview(t *testing.T) {
	t.Parallel()

	t.Run("a preview returns the open attempt the code names", func(t *testing.T) {
		// Attributes checked: PairingAttempt.ID, .DeviceName, .ExpiresAt and
		// .Approved(), at pairingBase and one second before the expiry.
		t.Parallel()

		db, _ := openPairingIndex(t)
		// Two attempts, so a preview returning whichever row it met first rather
		// than the one the code names would show.
		newAttempt(t, db, "hallway", pairingBase)
		opened := newAttempt(t, db, "living-room", pairingBase)

		for _, at := range []time.Time{pairingBase, pairingBase.Add(pairingLifetime - time.Second)} {
			attempt, err := db.PairingAttempts().PreviewByUserCode(t.Context(), "user-code-hash-living-room", at)
			if err != nil {
				t.Fatalf("PreviewByUserCode() at %s = %v, want the open attempt", at, err)
			}
			if got, want := attempt.ID, opened.ID; got != want {
				t.Errorf("PreviewByUserCode() at %s: ID = %q, want %q", at, got, want)
			}
			if got, want := attempt.DeviceName, "living-room"; got != want {
				t.Errorf("PreviewByUserCode() at %s: DeviceName = %q, want %q", at, got, want)
			}
			if got, want := attempt.ExpiresAt, pairingBase.Add(pairingLifetime); !got.Equal(want) {
				t.Errorf("PreviewByUserCode() at %s: ExpiresAt = %s, want %s", at, got, want)
			}
			if attempt.Approved() {
				t.Errorf("PreviewByUserCode() at %s returned an approved attempt (DeviceID %q)",
					at, attempt.DeviceID)
			}
		}
	})

	t.Run("a preview is read-only", func(t *testing.T) {
		// Attributes checked: the rows in device and the approved attempts after
		// two previews, and the Device.Name Approve then returns.
		t.Parallel()

		db, path := openPairingIndex(t)
		ctx := t.Context()
		newAttempt(t, db, "living-room", pairingBase)

		// Twice: a preview that approved would make the second a conflict.
		for i := range 2 {
			if _, err := db.PairingAttempts().PreviewByUserCode(ctx, "user-code-hash-living-room",
				pairingBase); err != nil {
				t.Fatalf("preview %d = %v, want the open attempt", i+1, err)
			}
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows after the previews, want %d", got, want)
		}
		if got, want := countRows(t, path, "pairing_attempt WHERE device_id IS NOT NULL"), 0; got != want {
			t.Errorf("%d attempts are approved after the previews, want %d", got, want)
		}

		device, err := db.PairingAttempts().Approve(ctx, "user-code-hash-living-room", pairingBase)
		if err != nil {
			t.Fatalf("Approve() after the previews = %v, want the device it minted", err)
		}
		if got, want := device.Name, "living-room"; got != want {
			t.Errorf("Approve().Name = %q, want %q", got, want)
		}
	})

	t.Run("a code a preview cannot name answers Approve's sentinel", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// setup opens whatever the case needs in the index at path.
			setup func(t *testing.T, db *storage.DB, path string)
			// userCodeHash is the hash previewed.
			userCodeHash string
			// at is the now the preview is given.
			at time.Time
			// want is the sentinel the preview answers with.
			want error
		}{
			{
				name:         "a code no attempt holds",
				setup:        func(t *testing.T, db *storage.DB, _ string) { newAttempt(t, db, "living-room", pairingBase) },
				userCodeHash: "user-code-hash-nobody",
				at:           pairingBase,
				want:         storage.ErrNotFound,
			},
			{
				// expires_at <= now is expired, as every other read in the file
				// treats it.
				name:         "an attempt at its expiry second",
				setup:        func(t *testing.T, db *storage.DB, _ string) { newAttempt(t, db, "living-room", pairingBase) },
				userCodeHash: "user-code-hash-living-room",
				at:           pairingBase.Add(pairingLifetime),
				want:         storage.ErrNotFound,
			},
			{
				name:         "an attempt past its expiry",
				setup:        func(t *testing.T, db *storage.DB, _ string) { newAttempt(t, db, "living-room", pairingBase) },
				userCodeHash: "user-code-hash-living-room",
				at:           pairingBase.Add(pairingLifetime + time.Hour),
				want:         storage.ErrNotFound,
			},
			{
				// The clock moved backwards past the opening second (#594, #674):
				// Approve refuses such an attempt, so a preview must not name it.
				name:         "an attempt minted after now",
				setup:        func(t *testing.T, db *storage.DB, _ string) { newAttempt(t, db, "living-room", pairingBase) },
				userCodeHash: "user-code-hash-living-room",
				at:           pairingBase.Add(-time.Second),
				want:         storage.ErrNotFound,
			},
			{
				name: "an approved attempt",
				setup: func(t *testing.T, db *storage.DB, _ string) {
					newAttempt(t, db, "living-room", pairingBase)
					if _, err := db.PairingAttempts().Approve(t.Context(), "user-code-hash-living-room",
						pairingBase); err != nil {
						t.Fatalf("Approve() = %v, want the device it minted", err)
					}
				},
				userCodeHash: "user-code-hash-living-room",
				at:           pairingBase,
				want:         storage.ErrConflict,
			},
			{
				// Staged as identity_failures_test.go stages it for Approve: the
				// unique index dropped, two open attempts written under one hash.
				name: "a code two open attempts share",
				setup: func(t *testing.T, _ *storage.DB, path string) {
					runDirect(t, path,
						`DROP INDEX pairing_attempt_user_code_unique`,
						`INSERT INTO pairing_attempt
						   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
						 VALUES ('pair_one','Wohnzimmer','shared-user-code-hash','device-code-hash-one',NULL,
						         '`+storedBase+`','`+storedLater+`'),
						        ('pair_two','Küche','shared-user-code-hash','device-code-hash-two',NULL,
						         '`+storedBase+`','`+storedLater+`')`)
				},
				userCodeHash: "shared-user-code-hash",
				at:           pairingBase,
				want:         storage.ErrAmbiguousCode,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error against the sentinel and the
				// PairingAttempt beside it.
				t.Parallel()

				db, path := openPairingIndex(t)
				tc.setup(t, db, path)

				attempt, err := db.PairingAttempts().PreviewByUserCode(t.Context(), tc.userCodeHash, tc.at)
				if !errors.Is(err, tc.want) {
					t.Errorf("PreviewByUserCode() at %s = %v, want %v", tc.at, err, tc.want)
				}
				if attempt != (library.PairingAttempt{}) {
					t.Errorf("PreviewByUserCode() returned %+v alongside %v, want the zero PairingAttempt",
						attempt, err)
				}
			})
		}
	})

	t.Run("a preview the index cannot look up is a fault, not a miss", func(t *testing.T) {
		t.Parallel()

		// Hidden by renaming, as identity_failures_test.go stages its faults:
		// the lookup is the only statement a preview runs, so either damage
		// reaches it.
		tests := []struct {
			name string
			// damage is the statement that hides what the lookup reads.
			damage string
			// wantNamed is what the error must name as unreachable.
			wantNamed string
		}{
			{
				name:      "the pairing_attempt table hidden",
				damage:    `ALTER TABLE pairing_attempt RENAME TO pairing_attempt_hidden`,
				wantNamed: "pairing_attempt",
			},
			{
				name:      "its user_code_hash column hidden",
				damage:    `ALTER TABLE pairing_attempt RENAME COLUMN user_code_hash TO user_code_hash_hidden`,
				wantNamed: "user_code_hash",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error's message, the error against each
				// of ErrNotFound, ErrAmbiguousCode and ErrConflict, and the
				// PairingAttempt beside it.
				t.Parallel()

				db, path := openPairingIndex(t)
				newAttempt(t, db, "living-room", pairingBase)
				runDirect(t, path, tc.damage)

				attempt, err := db.PairingAttempts().PreviewByUserCode(t.Context(),
					"user-code-hash-living-room", pairingBase)

				if err == nil {
					t.Fatalf("PreviewByUserCode() against a damaged index = nil, want an error; "+
						"it returned %+v", attempt)
				}
				for _, want := range []string{"previewing a pairing attempt", tc.wantNamed} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("PreviewByUserCode() = %v, want the message to carry %q", err, want)
					}
				}
				// Each sentinel is an answer about the code — unknown, shared,
				// already approved — and a lookup that could not run has
				// established none of them.
				for _, sentinel := range []error{storage.ErrNotFound, storage.ErrAmbiguousCode, storage.ErrConflict} {
					if errors.Is(err, sentinel) {
						t.Errorf("PreviewByUserCode() = %v, want it not to answer %v", err, sentinel)
					}
				}
				if attempt != (library.PairingAttempt{}) {
					t.Errorf("PreviewByUserCode() returned %+v alongside %v, want the zero PairingAttempt",
						attempt, err)
				}
			})
		}
	})
}
