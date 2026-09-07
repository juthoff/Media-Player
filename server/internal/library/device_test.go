// Tests for the two state predicates internal/library declares in device.go:
// Device.Paired (has this device collected its token?) and
// PairingAttempt.Approved (has someone let this attempt through?).
//
// They are tested together because they are the same behaviour twice: each
// derives the one bit of pairing state that is not stored as a bit, from a field
// that carries something else. Neither record has an explicit status column, by
// design — a device is paired when it has a PairedAt, an attempt is approved
// when it has a DeviceID — so these two methods are the whole of the state
// machine as anything above internal/storage sees it.
//
// What earns a test is not the boolean, which is one comparison, but the choice
// of field it compares. An approved device that has not polled yet exists so a
// mis-approval can be undone, and it is told from a really-paired one only by a
// nil pointer; an attempt with no device is the one thing between a caller
// holding no credential and a device token. Both predicates are therefore
// checked against the neighbouring field that could plausibly be read instead —
// LastSeenAt for one, DeviceName for the other — and against the pointer-to-zero
// -time case, which is what makes the nil check a nil check rather than an
// emptiness check on the value behind it.
//
// Package library_test rather than package library: both methods are exported
// and are the whole subject, as with id_test.go and valid_test.go.
//
// Scenarios:
//  1. a device that has collected its token is paired — checks: Device.Paired
//     for a non-nil PairedAt
//  2. a device approved but not yet polled is not paired — checks:
//     Device.Paired for a nil PairedAt alongside a set CreatedAt
//  3. a pairing dated at the zero time is still a pairing — checks:
//     Device.Paired for a pointer to time.Time{}, i.e. that the predicate reads
//     the pointer and not the instant behind it
//  4. LastSeenAt does not stand in for PairedAt — checks: Device.Paired with
//     each of the two nullable timestamps set on its own
//  5. the zero Device is not paired — checks: Device.Paired for an
//     entirely unset struct
//  6. an attempt carrying a device identifier is approved — checks:
//     PairingAttempt.Approved for a non-empty DeviceID
//  7. an attempt still waiting for approval is not — checks:
//     PairingAttempt.Approved for an empty DeviceID alongside set name and
//     timestamps
//  8. DeviceName does not stand in for DeviceID — checks:
//     PairingAttempt.Approved with the name set and the identifier empty
//  9. the zero PairingAttempt is not approved — checks:
//     PairingAttempt.Approved for an entirely unset struct
//  10. a blank but non-empty identifier still counts as approved — checks:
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

// at returns a pointer to the given instant, which is what the nullable
// timestamps on Device are. A helper rather than a local variable per row so
// that a table case stays one line and the nil cases read as nil.
func at(t time.Time) *time.Time { return &t }

// pairedInstant is a plausible moment a device collected its token: a real
// instant in this decade, distinct from the zero time so that scenario 3 is
// testing something scenario 1 does not.
var pairedInstant = time.Date(2026, time.March, 14, 21, 5, 0, 0, time.UTC)

// TestDevicePaired checks the predicate that separates a device holding a token
// from one that has only been approved. See the file header for the scenarios.
func TestDevicePaired(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		device library.Device
		want   bool
	}{
		{
			name: "a device that collected its token",
			device: library.Device{
				ID:        "dv_2m4kqz7bxr6h",
				Name:      "Wohnzimmer iPad",
				CreatedAt: pairedInstant.Add(-time.Minute),
				PairedAt:  at(pairedInstant),
			},
			want: true,
		},
		{
			// The state that exists so a mis-approval can be undone before the
			// device it approved ever polls. Dating it would make it
			// indistinguishable from a real pairing, so it is a nil instead.
			name: "a device approved a moment ago that has not polled yet",
			device: library.Device{
				ID:        "dv_9wq3ttf5nc2j",
				Name:      "Küche Fire TV",
				CreatedAt: pairedInstant,
			},
			want: false,
		},
		{
			// A nil pointer is "has not happened"; a pointer to the zero time is
			// a pairing whose instant is unhelpful, which is a different thing.
			// Only the pointer decides.
			name: "a pairing recorded at the zero time",
			device: library.Device{
				ID:       "dv_lk8v0dyu3ea1",
				Name:     "Gerät ohne Uhr",
				PairedAt: at(time.Time{}),
			},
			want: true,
		},
		{
			name: "a device seen recently but with no pairing recorded",
			device: library.Device{
				ID:         "dv_ph6r2sbn4wxq",
				Name:       "Schlafzimmer TV",
				CreatedAt:  pairedInstant,
				LastSeenAt: at(pairedInstant.Add(time.Hour)),
			},
			want: false,
		},
		{
			name: "a paired device that has made no request since",
			device: library.Device{
				ID:        "dv_c1jz5m9xova7",
				Name:      "Arbeitszimmer Laptop",
				CreatedAt: pairedInstant.Add(-time.Hour),
				PairedAt:  at(pairedInstant),
			},
			want: true,
		},
		{
			name:   "the zero device, which no store returns but the type allows",
			device: library.Device{},
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Device.Paired's result.
			t.Parallel()

			if got := tc.device.Paired(); got != tc.want {
				t.Errorf("Device{PairedAt: %v, LastSeenAt: %v}.Paired() = %t, want %t",
					tc.device.PairedAt, tc.device.LastSeenAt, got, tc.want)
			}
		})
	}
}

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
