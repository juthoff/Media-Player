// Tests for ClassifyKind and KindName, which read the stik byte Info carries
// as TagMediaKind and say what sort of title the file declares itself to be.
//
// Package media_test: both are exported for the scanner, which decides from
// the answer whether a file becomes a movie, an episode or nothing, so the
// table is asserted from outside the way the scanner sees it.
//
// Scenarios:
//  1. ClassifyKind sorts every stik byte into one of four kinds — checks: the
//     Kind for Movie (9) and TV Show (10), for each kind this server does not
//     index (1, 2, 5, 6, 11, 14, 21, 23), for a missing tag, for 0 (Home Video,
//     which pre-iTunes-9 taggers also wrote for a movie) and for bytes no
//     tagger assigns (3, 7, 12, 255)
//  2. KindName names the bytes a log line reports — checks: the name for a
//     listed byte and the fallback for an unlisted one
//
// Out of scope:
//   - How stik becomes TagMediaKind, which TestProbeTags covers through Probe.
package media_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestClassifyKind pins the stik table: what each byte routes a file to.
func TestClassifyKind(t *testing.T) {
	t.Parallel()

	stik := func(value int) *int { return &value }
	cases := []struct {
		name string
		stik *int
		want media.Kind
	}{
		{"movie", stik(9), media.KindMovie},
		{"tv show", stik(10), media.KindTVShow},
		{"music", stik(1), media.KindOther},
		{"audiobook", stik(2), media.KindOther},
		{"whacked bookmark", stik(5), media.KindOther},
		{"music video", stik(6), media.KindOther},
		{"booklet", stik(11), media.KindOther},
		{"ringtone", stik(14), media.KindOther},
		{"podcast", stik(21), media.KindOther},
		{"itunes u", stik(23), media.KindOther},
		{"missing", nil, media.KindUnrecognised},
		{"home video", stik(0), media.KindUnrecognised},
		{"unassigned 3", stik(3), media.KindUnrecognised},
		{"unassigned 7", stik(7), media.KindUnrecognised},
		{"unassigned 12", stik(12), media.KindUnrecognised},
		{"largest byte", stik(255), media.KindUnrecognised},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := media.ClassifyKind(tc.stik); got != tc.want {
				t.Errorf("ClassifyKind = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestKindName pins the names a skip is logged under.
func TestKindName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		stik int
		want string
	}{
		{"music video", 6, "Music Video"},
		{"home video", 0, "Home Video"},
		{"unlisted", 7, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := media.KindName(tc.stik); got != tc.want {
				t.Errorf("KindName(%d) = %q, want %q", tc.stik, got, tc.want)
			}
		})
	}
}
