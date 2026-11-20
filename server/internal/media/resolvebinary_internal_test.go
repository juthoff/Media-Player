// Tests for resolveBinary and timeoutOr, the two helpers New, NewThumbnailer
// and NewSubtitleConverter share for the preamble every one of them opens with:
// refuse a nil logger, locate the binary on PATH (falling back to its default
// name), copy the child identity, and default a non-positive timeout
// (issue #877).
//
// What these exist to pin is that the extraction changes nothing a caller can
// see: the exact nil-logger error, the "locating %q: <sentinel>: <cause>" shape
// of a lookup failure with both causes still unwrappable, and an identity
// copy that a later change to the caller's own Identity cannot reach.
//
// Package media, not media_test: resolveBinary, timeoutOr and discardLogger
// (selfcheck_test.go's copy) are all unexported.
//
// Scenarios:
//  1. a nil logger is refused before any lookup — checks: err.Error() equals
//     "media: a logger is required", errors.Is(err, ErrProbeUnavailable) and
//     errors.Is(err, ErrExtractUnavailable) are both false, the returned path
//     is "" and the returned identity is nil
//  2. an empty name resolves the fallback — checks: err is nil and the
//     returned path equals exec.LookPath("sh")
//  3. a name not on PATH fails with the sentinel passed in, for each of
//     ErrProbeUnavailable and ErrExtractUnavailable — checks: errors.Is(err,
//     the sentinel passed) is true, errors.Is(err, the other sentinel) is
//     false, errors.Is(err, exec.ErrNotFound) is true, err.Error() starts with
//     `locating "<name>": <sentinel text>`, the returned path is "" and the
//     returned identity is nil
//  4. an absolute path to a non-executable file fails with the sentinel and
//     the permission error — checks: errors.Is(err, the sentinel) is true,
//     errors.Is(err, fs.ErrPermission) is true, the returned path is "" and
//     the returned identity is nil
//  5. a nil runAs comes back nil — checks: the returned identity is nil
//  6. a non-nil runAs comes back as a copy — checks: the returned identity
//     equals the one passed by value, is a different pointer, and keeps its
//     UID and GID after the original is changed
//  7. timeoutOr keeps a positive duration and replaces zero and negative ones
//     with the fallback — checks: the returned time.Duration
//
// Out of scope:
//   - That New, NewThumbnailer and NewSubtitleConverter call these helpers —
//     their own tests already pin the nil-logger, lookup-failure and timeout
//     behaviour through the constructors.
//   - Each constructor's own default binary name — the fallback is a
//     parameter here, so "sh" stands in for ffprobe and ffmpeg, which may be
//     absent on a test host.
package media

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// missingBinaryName is a command name no test host carries on its PATH, so
// exec.LookPath fails on it with exec.ErrNotFound.
const missingBinaryName = "mediaplayer-test-no-such-binary-877"

// TestResolveBinaryRefusesANilLogger covers scenario 1 in the file comment.
func TestResolveBinaryRefusesANilLogger(t *testing.T) {
	// Attributes checked: err.Error(), errors.Is against both unavailable
	// sentinels, the returned path and the returned identity.
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// unavailable is the sentinel passed to resolveBinary.
		unavailable error
	}{
		{name: "a nil logger is refused with ErrProbeUnavailable passed", unavailable: ErrProbeUnavailable},
		{name: "a nil logger is refused with ErrExtractUnavailable passed", unavailable: ErrExtractUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path, id, err := resolveBinary(nil, "sh", "sh", tc.unavailable, &Identity{UID: 1, GID: 2})

			if err == nil {
				t.Fatal("resolveBinary() error = nil, want the nil-logger error")
			}
			if got, want := err.Error(), "media: a logger is required"; got != want {
				t.Errorf("resolveBinary() error = %q, want %q", got, want)
			}
			if errors.Is(err, ErrProbeUnavailable) {
				t.Errorf("resolveBinary() error = %v, want it not to unwrap to ErrProbeUnavailable", err)
			}
			if errors.Is(err, ErrExtractUnavailable) {
				t.Errorf("resolveBinary() error = %v, want it not to unwrap to ErrExtractUnavailable", err)
			}
			if path != "" {
				t.Errorf("resolveBinary() path = %q, want empty", path)
			}
			if id != nil {
				t.Errorf("resolveBinary() identity = %+v, want nil", id)
			}
		})
	}
}

// TestResolveBinaryUsesTheFallbackForAnEmptyName covers scenario 2 in the
// file comment.
func TestResolveBinaryUsesTheFallbackForAnEmptyName(t *testing.T) {
	// Attributes checked: err and the returned path against exec.LookPath of
	// the fallback.
	t.Parallel()

	want, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("sh is not on PATH: %v", err)
	}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// unavailable is the sentinel passed to resolveBinary.
		unavailable error
	}{
		{name: "an empty name resolves the fallback with ErrProbeUnavailable passed", unavailable: ErrProbeUnavailable},
		{name: "an empty name resolves the fallback with ErrExtractUnavailable passed", unavailable: ErrExtractUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path, _, err := resolveBinary(discardLogger(), "", "sh", tc.unavailable, nil)

			if err != nil {
				t.Fatalf("resolveBinary() error = %v, want nil", err)
			}
			if path != want {
				t.Errorf("resolveBinary() path = %q, want exec.LookPath(%q) = %q", path, "sh", want)
			}
		})
	}
}

// TestResolveBinaryWrapsTheSentinelOnALookupFailure covers scenarios 3 and 4
// in the file comment.
func TestResolveBinaryWrapsTheSentinelOnALookupFailure(t *testing.T) {
	// Attributes checked: errors.Is against the sentinel passed, the other
	// sentinel and the lookup's own cause; the error text's prefix; the
	// returned path and the returned identity.
	t.Parallel()

	notExecutable := filepath.Join(t.TempDir(), "not-executable")
	if err := os.WriteFile(notExecutable, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatalf("writing the non-executable fixture: %v", err)
	}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// binary is the name passed to resolveBinary.
		binary string
		// unavailable is the sentinel passed to resolveBinary.
		unavailable error
		// other is the sentinel the error must not unwrap to.
		other error
		// cause is the lookup error the returned error must also unwrap to.
		cause error
	}{
		{
			name:        "a name not on PATH wraps ErrProbeUnavailable and exec.ErrNotFound",
			binary:      missingBinaryName,
			unavailable: ErrProbeUnavailable,
			other:       ErrExtractUnavailable,
			cause:       exec.ErrNotFound,
		},
		{
			name:        "a name not on PATH wraps ErrExtractUnavailable and exec.ErrNotFound",
			binary:      missingBinaryName,
			unavailable: ErrExtractUnavailable,
			other:       ErrProbeUnavailable,
			cause:       exec.ErrNotFound,
		},
		{
			name:        "a non-executable file wraps ErrProbeUnavailable and fs.ErrPermission",
			binary:      notExecutable,
			unavailable: ErrProbeUnavailable,
			other:       ErrExtractUnavailable,
			cause:       fs.ErrPermission,
		},
		{
			name:        "a non-executable file wraps ErrExtractUnavailable and fs.ErrPermission",
			binary:      notExecutable,
			unavailable: ErrExtractUnavailable,
			other:       ErrProbeUnavailable,
			cause:       fs.ErrPermission,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path, id, err := resolveBinary(discardLogger(), tc.binary, "sh", tc.unavailable, &Identity{UID: 1, GID: 2})

			if err == nil {
				t.Fatalf("resolveBinary() error = nil, want a lookup failure for %q", tc.binary)
			}
			if !errors.Is(err, tc.unavailable) {
				t.Errorf("resolveBinary() error = %v, want it to unwrap to %v", err, tc.unavailable)
			}
			if errors.Is(err, tc.other) {
				t.Errorf("resolveBinary() error = %v, want it not to unwrap to %v", err, tc.other)
			}
			if !errors.Is(err, tc.cause) {
				t.Errorf("resolveBinary() error = %v, want it to unwrap to %v", err, tc.cause)
			}
			wantPrefix := `locating "` + tc.binary + `": ` + tc.unavailable.Error() + ": "
			if !strings.HasPrefix(err.Error(), wantPrefix) {
				t.Errorf("resolveBinary() error = %q, want prefix %q", err.Error(), wantPrefix)
			}
			if path != "" {
				t.Errorf("resolveBinary() path = %q, want empty", path)
			}
			if id != nil {
				t.Errorf("resolveBinary() identity = %+v, want nil", id)
			}
		})
	}
}

// TestResolveBinaryCopiesTheIdentity covers scenarios 5 and 6 in the file
// comment.
func TestResolveBinaryCopiesTheIdentity(t *testing.T) {
	// Attributes checked: the returned identity's nilness, value and pointer,
	// and its UID and GID after the caller's Identity is changed.
	t.Parallel()

	if _, err := exec.LookPath("sh"); err != nil {
		t.Skipf("sh is not on PATH: %v", err)
	}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// runAs is the identity passed to resolveBinary.
		runAs *Identity
	}{
		{name: "a nil runAs comes back nil", runAs: nil},
		{name: "a non-nil runAs comes back as an independent copy", runAs: &Identity{UID: 1000, GID: 1001}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, id, err := resolveBinary(discardLogger(), "", "sh", ErrProbeUnavailable, tc.runAs)
			if err != nil {
				t.Fatalf("resolveBinary() error = %v, want nil", err)
			}

			if tc.runAs == nil {
				if id != nil {
					t.Errorf("resolveBinary() identity = %+v, want nil", id)
				}
				return
			}
			if id == nil {
				t.Fatalf("resolveBinary() identity = nil, want a copy of %+v", *tc.runAs)
			}
			if id == tc.runAs {
				t.Errorf("resolveBinary() identity is the pointer passed in, want a copy")
			}
			want := *tc.runAs
			if *id != want {
				t.Errorf("resolveBinary() identity = %+v, want %+v", *id, want)
			}
			tc.runAs.UID, tc.runAs.GID = 0, 0
			if *id != want {
				t.Errorf("after changing the caller's Identity, resolveBinary() identity = %+v, want it unchanged at %+v",
					*id, want)
			}
		})
	}
}

// TestTimeoutOr covers scenario 7 in the file comment.
func TestTimeoutOr(t *testing.T) {
	// Attributes checked: the returned time.Duration.
	t.Parallel()

	const fallback = 30 * time.Second

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// d is the configured duration passed to timeoutOr.
		d time.Duration
		// want is the duration timeoutOr must return.
		want time.Duration
	}{
		{name: "zero falls back", d: 0, want: fallback},
		{name: "a negative duration falls back", d: -time.Second, want: fallback},
		{name: "the smallest positive duration is kept", d: time.Nanosecond, want: time.Nanosecond},
		{name: "a positive duration is kept", d: 5 * time.Second, want: 5 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := timeoutOr(tc.d, fallback); got != tc.want {
				t.Errorf("timeoutOr(%v, %v) = %v, want %v", tc.d, fallback, got, tc.want)
			}
		})
	}
}
