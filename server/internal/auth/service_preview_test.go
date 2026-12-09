// Tests for auth.Service.Preview: the attempt a user code names, read without
// approving it — issue #1295, ADR 0038.
//
// Package auth_test, over a real index, for the reasons service_test.go gives.
// Preview answers the question Approve would act on, so it is held to Approve's
// reading of the code and to Approve's refusals: a preview that named a device
// Approve then refused would mislead the approver it exists for.
//
// Scenarios:
//  1. Preview names the waiting attempt — checks: PairingAttempt.DeviceName and
//     .ExpiresAt against what Start was given and returned, and that the
//     attempt it returns is not approved, beside a second open attempt
//  2. Preview approves nothing — checks: Claim's error after the preview
//     (ErrPendingApproval), the rows in device, and that Approve then succeeds
//     and names the same device
//  3. the code is normalised as Approve normalises it — checks, per spelling
//     (lower case, spaces for hyphens, no separator, padded and lower case):
//     Preview's error and PairingAttempt.DeviceName
//  4. Preview refuses what Approve refuses — checks, per case (a code nobody
//     issued, the empty code, an attempt at its expiry second, an approved
//     attempt, a code two open attempts share): Preview's error against the
//     sentinel and the zero PairingAttempt returned beside it
//
// Out of scope:
//   - Which callers may preview and what the response looks like. That is the
//     api package's, in pairing_preview_test.go.
//   - The SQL behind it and whether a preview purges. storage's
//     pairing_preview_test.go owns the repository.
package auth_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestServicePreview checks Preview. See the file header for the scenario list.
func TestServicePreview(t *testing.T) {
	t.Parallel()

	t.Run("Preview names the waiting attempt", func(t *testing.T) {
		// Attributes checked: PairingAttempt.DeviceName, .ExpiresAt and
		// .Approved().
		t.Parallel()

		service, _, _ := newService(t, auth.Options{})
		ctx := t.Context()

		// Two attempts open, so a preview that returned the first row it found
		// rather than the one the code names would show.
		if _, err := service.Start(ctx, auth.StartRequest{DeviceName: "Hallway display", Addr: testDeviceAddr}); err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}

		attempt, err := service.Preview(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Preview() = %v, want the waiting attempt", err)
		}
		if got, want := attempt.DeviceName, testDeviceName; got != want {
			t.Errorf("Preview().DeviceName = %q, want %q", got, want)
		}
		if got, want := attempt.ExpiresAt, session.ExpiresAt; !got.Equal(want) {
			t.Errorf("Preview().ExpiresAt = %s, want %s, the deadline Start handed out", got, want)
		}
		if attempt.Approved() {
			t.Errorf("Preview() returned an approved attempt (DeviceID %q), want one still waiting",
				attempt.DeviceID)
		}
	})

	t.Run("Preview approves nothing", func(t *testing.T) {
		// Attributes checked: Claim's error after the preview, the rows in device,
		// and the Device.Name Approve then returns.
		t.Parallel()

		service, _, path := newService(t, auth.Options{})
		ctx := t.Context()

		session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
		if err != nil {
			t.Fatalf("Start() = %v, want a session", err)
		}
		if _, err := service.Preview(ctx, session.UserCode); err != nil {
			t.Fatalf("Preview() = %v, want the waiting attempt", err)
		}

		if _, _, err := service.Claim(ctx, auth.ClaimRequest{
			DeviceCode: session.DeviceCode, Addr: testDeviceAddr,
		}); !errors.Is(err, auth.ErrPendingApproval) {
			t.Errorf("Claim() after the preview = %v, want ErrPendingApproval — a preview that "+
				"approved hands the device its token before anyone decided", err)
		}
		if got, want := countRows(t, path, "device"), 0; got != want {
			t.Errorf("device holds %d rows after the preview, want %d — approving is what mints one",
				got, want)
		}

		device, err := service.Approve(ctx, session.UserCode)
		if err != nil {
			t.Fatalf("Approve() after the preview = %v, want the device it approved", err)
		}
		if got, want := device.Name, testDeviceName; got != want {
			t.Errorf("Approve().Name = %q, want %q", got, want)
		}
	})

	t.Run("the code is normalised as Approve normalises it", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// retype turns the displayed code into what the approver typed.
			retype func(code string) string
		}{
			{name: "in lower case", retype: strings.ToLower},
			{
				name:   "with spaces for hyphens",
				retype: func(code string) string { return strings.ReplaceAll(code, "-", " ") },
			},
			{
				name:   "with no separator",
				retype: func(code string) string { return strings.ReplaceAll(code, "-", "") },
			},
			{
				name: "padded with spaces and hyphens, in lower case",
				retype: func(code string) string {
					return "  " + strings.ToLower(strings.ReplaceAll(code, "-", " - ")) + "  "
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Preview's error and PairingAttempt.DeviceName.
				t.Parallel()

				service, _, _ := newService(t, auth.Options{})
				ctx := t.Context()

				session, err := service.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
				if err != nil {
					t.Fatalf("Start() = %v, want a session", err)
				}
				typed := tc.retype(session.UserCode)
				if typed == session.UserCode {
					t.Fatalf("the displayed code %q is unchanged by this spelling, so the scenario "+
						"asserts nothing", session.UserCode)
				}

				attempt, err := service.Preview(ctx, typed)
				if err != nil {
					t.Fatalf("Preview(%q) = %v, want the waiting attempt", typed, err)
				}
				if got, want := attempt.DeviceName, testDeviceName; got != want {
					t.Errorf("Preview(%q).DeviceName = %q, want %q", typed, got, want)
				}
			})
		}
	})

	t.Run("Preview refuses what Approve refuses", func(t *testing.T) {
		t.Parallel()

		// lifetime is the attempts' own, set so the expiry second is known.
		const lifetime = 5 * time.Minute

		tests := []struct {
			name string
			// setup opens whatever the case needs and returns the code to preview.
			setup func(t *testing.T, service *auth.Service, clock *testClock, path string) string
			// want is the sentinel Preview answers with.
			want error
		}{
			{
				name:  "a code nobody issued",
				setup: func(*testing.T, *auth.Service, *testClock, string) string { return "ZZZZ-ZZZZ" },
				want:  auth.ErrUnknownAttempt,
			},
			{
				// Whatever hashing the empty string yields must match no attempt.
				name:  "the empty code",
				setup: func(*testing.T, *auth.Service, *testClock, string) string { return "" },
				want:  auth.ErrUnknownAttempt,
			},
			{
				// Approve folds expired into unknown, so the expiry second is
				// already too late here as it is there.
				name: "an attempt at its expiry second",
				setup: func(t *testing.T, service *auth.Service, clock *testClock, _ string) string {
					session, err := service.Start(t.Context(),
						auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
					if err != nil {
						t.Fatalf("Start() = %v, want a session", err)
					}
					clock.advance(lifetime)
					return session.UserCode
				},
				want: auth.ErrUnknownAttempt,
			},
			{
				name: "an attempt somebody already approved",
				setup: func(t *testing.T, service *auth.Service, _ *testClock, _ string) string {
					session, err := service.Start(t.Context(),
						auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
					if err != nil {
						t.Fatalf("Start() = %v, want a session", err)
					}
					if _, err := service.Approve(t.Context(), session.UserCode); err != nil {
						t.Fatalf("Approve() = %v, want the device it approved", err)
					}
					return session.UserCode
				},
				want: auth.ErrAlreadyResolved,
			},
			{
				// Staged as service_failures_test.go stages it for Approve: the
				// unique index dropped, the one attempt copied under its own hash.
				name: "a code two open attempts share",
				setup: func(t *testing.T, service *auth.Service, _ *testClock, path string) string {
					session, err := service.Start(t.Context(),
						auth.StartRequest{DeviceName: testDeviceName, Addr: testDeviceAddr})
					if err != nil {
						t.Fatalf("Start() = %v, want a session", err)
					}
					runDirect(t, path,
						`DROP INDEX pairing_attempt_user_code_unique`,
						`INSERT INTO pairing_attempt
						   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
						 SELECT 'pair_duplicate', 'Küche', user_code_hash, 'device-code-hash-duplicate',
						        NULL, created_at, expires_at
						   FROM pairing_attempt`)
					return session.UserCode
				},
				want: auth.ErrAmbiguousCode,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Preview's error and the PairingAttempt beside it.
				t.Parallel()

				service, clock, path := newService(t, auth.Options{Lifetime: lifetime})
				code := tc.setup(t, service, clock, path)

				attempt, err := service.Preview(t.Context(), code)
				if !errors.Is(err, tc.want) {
					t.Errorf("Preview() = %v, want %v", err, tc.want)
				}
				if attempt != (library.PairingAttempt{}) {
					t.Errorf("Preview() returned %+v alongside %v, want the zero PairingAttempt", attempt, err)
				}
			})
		}
	})
}
