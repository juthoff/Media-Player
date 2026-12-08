// Tests for the state predicate internal/library declares in device.go:
// PairingAttempt.Approved (has someone let this attempt through?).
//
// It derives the one bit of pairing state that is not stored as a bit, from a
// field that carries something else. The record has no explicit status column,
// by design — an attempt is approved when it has a DeviceID — so this method is
// that half of the state machine as anything above internal/storage sees it.
// The other half, whether a device has collected its token, has no method: it
// is Device.PairedAt being non-nil, read directly wherever it is asked, and
// Device.Paired was removed as a predicate nothing the server ships called
// (#1475).
//
// What earns a test is not the boolean, which is one comparison, but the choice
// of field it compares. An attempt with no device is the one thing between a
// caller holding no credential and a device token. The predicate is therefore
// checked against the neighbouring field that could plausibly be read instead,
// DeviceName.
//
// Package library_test rather than package library: the method is exported and
// is the whole subject, as with id_test.go and valid_test.go.
//
// Scenarios:
//  1. an attempt carrying a device identifier is approved — checks:
//     PairingAttempt.Approved for a non-empty DeviceID
//  2. an attempt still waiting for approval is not — checks:
//     PairingAttempt.Approved for an empty DeviceID alongside set name and
//     timestamps
//  3. DeviceName does not stand in for DeviceID — checks:
//     PairingAttempt.Approved with the name set and the identifier empty
//  4. the zero PairingAttempt is not approved — checks:
//     PairingAttempt.Approved for an entirely unset struct
//  5. a blank but non-empty identifier still counts as approved — checks:
//     PairingAttempt.Approved for a whitespace DeviceID, i.e. that the test is
//     emptiness rather than blankness and that nothing trims on the way in
//
// Out of scope:
//   - Whether anything ever writes PairedAt or DeviceID, and when. Both are set
//     by the pairing lifecycle in internal/storage and asserted there; this
//     package performs no I/O and only reads what it was handed.
//   - The codes and the token hash. Neither type carries one — see the package
//     doc comment — so there is nothing here that could disclose one.
package library_test

import (
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// pairedInstant is a plausible moment a pairing attempt was opened: a real
// instant in this decade, so the timestamps beside the field under test are
// ones a store could have written.
var pairedInstant = time.Date(2026, time.March, 14, 21, 5, 0, 0, time.UTC)

// TestPairingAttemptApproved checks the predicate standing between a caller with
// no credential and a device token. See the file header for the scenarios.
func TestPairingAttemptApproved(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		attempt library.PairingAttempt
		want    bool
	}{
		{
			// Approving is what mints the device, so an attempt that names one
			// has been approved: the identifier is the state, not a record of it.
			name: "an attempt that names the device it will hand a token to",
			attempt: library.PairingAttempt{
				ID:         "pa_r7t0nzq2wek5",
				DeviceName: "Wohnzimmer iPad",
				DeviceID:   "dv_2m4kqz7bxr6h",
				CreatedAt:  pairedInstant,
				ExpiresAt:  pairedInstant.Add(10 * time.Minute),
			},
			want: true,
		},
		{
			name: "an attempt still waiting for someone to approve it",
			attempt: library.PairingAttempt{
				ID:         "pa_x4b8yjm1vd6s",
				DeviceName: "Küche Fire TV",
				CreatedAt:  pairedInstant,
				ExpiresAt:  pairedInstant.Add(10 * time.Minute),
			},
			want: false,
		},
		{
			// The name is all an approver knows about what they are letting in,
			// and it is present from the moment the attempt opens. Reading it
			// here would approve every attempt the instant it was created.
			name: "an attempt whose device has a name but no identifier yet",
			attempt: library.PairingAttempt{
				ID:         "pa_g3d9klp6uzn2",
				DeviceName: "Ein Gerät, das noch wartet",
				CreatedAt:  pairedInstant,
			},
			want: false,
		},
		{
			name:    "the zero attempt, which must not read as approved",
			attempt: library.PairingAttempt{},
			want:    false,
		},
		{
			// Nothing trims on the way in and nothing should: the field holds a
			// minted dv_ identifier or nothing at all, so the test is emptiness
			// rather than blankness, and this pins that it stays that way.
			name: "an attempt whose identifier is blank but not empty",
			attempt: library.PairingAttempt{
				ID:         "pa_qv5w7hs0ftc3",
				DeviceName: "Schlafzimmer TV",
				DeviceID:   " ",
				CreatedAt:  pairedInstant,
			},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: PairingAttempt.Approved's result.
			t.Parallel()

			if got := tc.attempt.Approved(); got != tc.want {
				t.Errorf("PairingAttempt{DeviceID: %q, DeviceName: %q}.Approved() = %t, want %t",
					tc.attempt.DeviceID, tc.attempt.DeviceName, got, tc.want)
			}
		})
	}
}
