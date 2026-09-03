// Tests for placeholders and mediaFileArgs — the helpers upsertMediaFileOne's
// INSERT builds its VALUES list and bound arguments from.
//
// Placement note: like dsn_test.go, this is written as `package storage`
// rather than `package storage_test`, because both functions under test are
// unexported and the point of TestMediaFileArgsMatchesColumnCount is to catch
// a future column added to mediaFileColumns without a matching field added to
// mediaFileArgs — a mismatch only an internal test can see, since an external
// caller has no way to read mediaFileColumns' own count.
//
// Scenarios:
//  1. placeholders — checks: the "?,?,...,?" list for 0, 1 and several
//     parameters, including that 0 returns the empty string rather than a
//     leading or trailing comma.
//  2. mediaFileArgs' length matches mediaFileColumns' column count — checks:
//     that the two lists this package can no longer drift apart on
//     placeholder count still agree on how many columns there are, which
//     nothing but this test enforces.
package storage

import (
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

func TestPlaceholders(t *testing.T) {
	cases := []struct {
		name string
		n    int
		want string
	}{
		{"zero", 0, ""},
		{"one", 1, "?"},
		{"several", 5, "?,?,?,?,?"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := placeholders(tc.n); got != tc.want {
				t.Errorf("placeholders(%d) = %q, want %q", tc.n, got, tc.want)
			}
		})
	}
}

func TestMediaFileArgsMatchesColumnCount(t *testing.T) {
	wantCount := len(strings.Split(mediaFileColumns, ","))

	args := mediaFileArgs(library.MediaFile{ModTime: time.Now()})

	if len(args) != wantCount {
		t.Fatalf("mediaFileArgs returned %d arguments, but mediaFileColumns names %d columns — "+
			"a column was added to one without the other", len(args), wantCount)
	}
}
