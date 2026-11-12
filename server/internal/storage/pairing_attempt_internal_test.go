// Tests for NewPairingAttempt's two in-package helpers, validate and record:
// the refusal Open and Issue both run ahead of any query, and the attempt both
// build before writing it (#693).
//
// Placement note: this file is `package storage` rather than `package
// storage_test`, for affected_internal_test.go's reason. Both subjects are
// unexported, and what they pin is the shape Open and Issue share — which
// sentinel is returned bare and which wins when both apply, and that the
// returned timestamps are UTC, whole-second and exactly one lifetime apart
// whatever zone and fraction now carries. Through Open and Issue each of those
// arrives wrapped, behind a real SQLite write, and only for the one now a test
// happens to pass; called directly, every case is a line of a table.
//
// Scenarios:
//  1. an empty opening address is refused first — checks: the returned error by
//     identity against errEmptyOpenAddr (bare, not wrapped), and that errors.Is
//     against errInvalidLifetime does not hold, for a valid lifetime and for
//     each kind of invalid one
//  2. a lifetime outside whole seconds in (0, MaxPairingLifetime] is refused —
//     checks: errors.Is against errInvalidLifetime, and that errors.Is against
//     errEmptyOpenAddr does not hold, for zero, negative, sub-second, fractional,
//     one second and one nanosecond past the ceiling
//  3. a whole-second lifetime in range is accepted — checks: the returned error
//     against nil, for one second, five minutes and exactly MaxPairingLifetime
//  4. record builds the attempt from one now — checks: ID's prefix,
//     DeviceName, DeviceID empty, CreatedAt and ExpiresAt against the expected
//     instants, both Locations against time.UTC, both Nanoseconds against
//     zero, and ExpiresAt against CreatedAt.Add(Lifetime) exactly, for a now
//     with a sub-second fraction in a non-UTC fixed zone
//  5. record mints a fresh ID on every call — checks: two IDs from the same
//     NewPairingAttempt and now differ
//
// Out of scope:
//   - Open and Issue routing through these helpers. Their refusals and their
//     returned attempts are what pairing_test.go already pins through the
//     exported surface; a call site that stopped using the helpers would have
//     to re-derive each of those answers to stay green.
//   - checkLifetime's message text. Nothing branches on it; callers match the
//     sentinel with errors.Is, which is what scenario 2 checks.
//   - The ID's random body. library.NewID owns its shape and id_test.go pins it.
package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// validAddr is an opening address validate accepts, for the cases whose
// subject is the lifetime.
const validAddr = "192.0.2.10"

// TestNewPairingAttemptValidate covers validate's two refusals, the order it
// takes them in, and what it accepts. See the file header for the scenario list
// and for why this test is in-package.
func TestNewPairingAttemptValidate(t *testing.T) {
	t.Parallel()

	t.Run("an empty opening address is refused first", func(t *testing.T) {
		// Attributes checked: the returned error by identity against
		// errEmptyOpenAddr, and errors.Is against errInvalidLifetime.
		t.Parallel()

		cases := []struct {
			name string
			// lifetime is staged beside the empty address; whatever it is, the
			// address is the answer.
			lifetime time.Duration
		}{
			{name: "with a valid lifetime", lifetime: 5 * time.Minute},
			{name: "with a zero lifetime", lifetime: 0},
			{name: "with a lifetime past the ceiling", lifetime: MaxPairingLifetime + time.Second},
			{name: "with a fractional lifetime", lifetime: 1500 * time.Millisecond},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error by identity against
				// errEmptyOpenAddr, and errors.Is against errInvalidLifetime.
				t.Parallel()

				got := NewPairingAttempt{DeviceName: "Living room", Lifetime: tc.lifetime}.validate()

				// Identity rather than errors.Is: Open and Issue each add their own
				// prefix, and a sentinel already wrapped here would be wrapped twice.
				if got != errEmptyOpenAddr {
					t.Errorf("validate() with no address and lifetime %s = %v, want "+
						"errEmptyOpenAddr itself", tc.lifetime, got)
				}
				if errors.Is(got, errInvalidLifetime) {
					t.Errorf("validate() with no address and lifetime %s = %v, want the "+
						"address checked ahead of the lifetime", tc.lifetime, got)
				}
			})
		}
	})

	t.Run("a lifetime outside whole seconds in range is refused", func(t *testing.T) {
		// Attributes checked: errors.Is against errInvalidLifetime and against
		// errEmptyOpenAddr.
		t.Parallel()

		cases := []struct {
			name string
			// lifetime is the out-of-range value staged with a valid address.
			lifetime time.Duration
		}{
			{name: "zero", lifetime: 0},
			{name: "negative", lifetime: -time.Second},
			{name: "under one second", lifetime: 999 * time.Millisecond},
			{name: "not a whole number of seconds", lifetime: 1500 * time.Millisecond},
			{name: "one second past the ceiling", lifetime: MaxPairingLifetime + time.Second},
			{name: "one nanosecond past the ceiling", lifetime: MaxPairingLifetime + time.Nanosecond},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: errors.Is against errInvalidLifetime and
				// against errEmptyOpenAddr.
				t.Parallel()

				got := NewPairingAttempt{OpenAddr: validAddr, Lifetime: tc.lifetime}.validate()

				if !errors.Is(got, errInvalidLifetime) {
					t.Errorf("validate() with lifetime %s = %v, want errInvalidLifetime",
						tc.lifetime, got)
				}
				if errors.Is(got, errEmptyOpenAddr) {
					t.Errorf("validate() with lifetime %s = %v, want it not to blame the "+
						"address, which is set", tc.lifetime, got)
				}
			})
		}
	})

	t.Run("a whole-second lifetime in range is accepted", func(t *testing.T) {
		// Attributes checked: the returned error against nil.
		t.Parallel()

		cases := []struct {
			name string
			// lifetime is the in-range value staged with a valid address.
			lifetime time.Duration
		}{
			{name: "one second, the floor", lifetime: time.Second},
			{name: "five minutes", lifetime: 5 * time.Minute},
			{name: "exactly MaxPairingLifetime, the ceiling", lifetime: MaxPairingLifetime},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error against nil.
				t.Parallel()

				if got := (NewPairingAttempt{OpenAddr: validAddr, Lifetime: tc.lifetime}).validate(); got != nil {
					t.Errorf("validate() with lifetime %s = %v, want nil", tc.lifetime, got)
				}
			})
		}
	})
}

// TestNewPairingAttemptRecord covers the attempt record builds from one now:
// its identity, its copied fields, and the two timestamps' zone, precision and
// distance apart. See the file header for the scenario list.
func TestNewPairingAttemptRecord(t *testing.T) {
	t.Parallel()

	// now carries a sub-second fraction in a zone that is not UTC, so a record
	// that skipped either the conversion or the truncation shows it.
	now := time.Date(2026, time.March, 14, 15, 9, 26, 535897932,
		time.FixedZone("UTC+05:30", 5*60*60+30*60))
	// wantCreated is now in UTC, truncated to the second.
	wantCreated := time.Date(2026, time.March, 14, 9, 39, 26, 0, time.UTC)

	t.Run("builds the attempt from one now", func(t *testing.T) {
		// Attributes checked: ID prefix, DeviceName, DeviceID, CreatedAt,
		// ExpiresAt, their Locations and Nanoseconds, and ExpiresAt against
		// CreatedAt.Add(Lifetime).
		t.Parallel()

		cases := []struct {
			name string
			// deviceName is the label staged on the NewPairingAttempt.
			deviceName string
			// lifetime is the whole-second lifetime staged on it.
			lifetime time.Duration
		}{
			{name: "one second", deviceName: "Living room", lifetime: time.Second},
			{name: "five minutes", deviceName: "Küche – Tablet", lifetime: 5 * time.Minute},
			{name: "exactly MaxPairingLifetime", deviceName: "", lifetime: MaxPairingLifetime},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ID prefix, DeviceName, DeviceID, CreatedAt,
				// ExpiresAt, their Locations and Nanoseconds, and ExpiresAt against
				// CreatedAt.Add(Lifetime).
				t.Parallel()

				n := NewPairingAttempt{
					DeviceName:     tc.deviceName,
					UserCodeHash:   "user-code-hash",
					DeviceCodeHash: "device-code-hash",
					Lifetime:       tc.lifetime,
					OpenAddr:       validAddr,
				}
				got := n.record(now)

				if prefix := library.PrefixPairing + "_"; !strings.HasPrefix(got.ID, prefix) ||
					len(got.ID) == len(prefix) {
					t.Errorf("record().ID = %q, want %q followed by a random body", got.ID, prefix)
				}
				if got.DeviceName != tc.deviceName {
					t.Errorf("record().DeviceName = %q, want %q", got.DeviceName, tc.deviceName)
				}
				if got.DeviceID != "" {
					t.Errorf("record().DeviceID = %q, want empty: Issue sets it once the "+
						"device is minted, Open never does", got.DeviceID)
				}

				wantExpires := wantCreated.Add(tc.lifetime)
				if !got.CreatedAt.Equal(wantCreated) {
					t.Errorf("record().CreatedAt = %v, want %v", got.CreatedAt, wantCreated)
				}
				if !got.ExpiresAt.Equal(wantExpires) {
					t.Errorf("record().ExpiresAt = %v, want %v", got.ExpiresAt, wantExpires)
				}
				for _, ts := range []struct {
					// field names the timestamp in a failure message.
					field string
					// value is the timestamp record returned.
					value time.Time
				}{
					{field: "CreatedAt", value: got.CreatedAt},
					{field: "ExpiresAt", value: got.ExpiresAt},
				} {
					if ts.value.Location() != time.UTC {
						t.Errorf("record().%s.Location() = %v, want UTC", ts.field, ts.value.Location())
					}
					if ns := ts.value.Nanosecond(); ns != 0 {
						t.Errorf("record().%s.Nanosecond() = %d, want 0: stored timestamps are "+
							"whole seconds", ts.field, ns)
					}
				}
				if want := got.CreatedAt.Add(tc.lifetime); !got.ExpiresAt.Equal(want) {
					t.Errorf("record().ExpiresAt = %v, want exactly CreatedAt + %s = %v: "+
						"mintedAhead's horizon is the lifetime only while the two agree",
						got.ExpiresAt, tc.lifetime, want)
				}
			})
		}
	})

	t.Run("mints a fresh ID on every call", func(t *testing.T) {
		// Attributes checked: the IDs of two records built from the same
		// NewPairingAttempt and now.
		t.Parallel()

		n := NewPairingAttempt{DeviceName: "Living room", Lifetime: 5 * time.Minute, OpenAddr: validAddr}
		first, second := n.record(now), n.record(now)

		if first.ID == second.ID {
			t.Errorf("record() twice = the same ID %q both times, want a fresh one per call: "+
				"the column is the primary key", first.ID)
		}
	})
}
