// Tests for childIdentity, which turns the configured runtime.childUid and
// runtime.childGid into the media.Identity newProber, newThumbnailer and
// newSubtitleConverter hand to internal/media as RunAs (#717).
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could not reach childIdentity. main_test.go records the same
// constraint for run.
//
// Scenarios:
//  1. an unset pair means no drop — checks: that childIdentity returns nil for
//     a zero ChildUID and ChildGID, so internal/media builds no Credential and
//     a non-root server (a developer's `make run`) keeps working
//  2. a configured pair becomes the identity — checks: the returned
//     Identity's UID and GID for the add-on's 2001/2001, for a uid and gid that
//     differ (so neither is read from the other), and for the uint32 maximum
//     config.Validate still accepts, each with UIDCount 0
//  3. runtime.childUidCount becomes the identity's range (#1155) — checks: the
//     returned Identity's UIDCount is the configured count of 4 beside the
//     add-on's 2001/2001, and stays 0 when the count is unset, so the single
//     shared uid of before is kept
//
// Out of scope:
//   - A half-set, negative or oversized pair: config.Validate refuses each
//     before run ever reaches childIdentity, and config_test.go tables them.
//   - That the three constructors are handed childIdentity's answer: internal/
//     media keeps the carried identity unexported, so it is not observable from
//     this package, and a non-root test process cannot see a child change uid.
//     internal/media's root-only integration scenario is where a drop that
//     never happened fails.
package main

import (
	"math"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestChildIdentity covers every scenario in the file header.
func TestChildIdentity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// rt is the runtime configuration handed over.
		rt config.Runtime
		// want is the expected identity, nil for none.
		want *media.Identity
	}{
		{name: "an unset pair means no drop", rt: config.Runtime{}, want: nil},
		{
			name: "the add-on's pair becomes the identity",
			rt:   config.Runtime{ChildUID: 2001, ChildGID: 2001},
			want: &media.Identity{UID: 2001, GID: 2001, UIDCount: 0},
		},
		{
			name: "a uid and gid that differ are kept apart",
			rt:   config.Runtime{ChildUID: 2001, ChildGID: 3002},
			want: &media.Identity{UID: 2001, GID: 3002, UIDCount: 0},
		},
		{
			name: "the largest id Validate accepts converts without wrapping",
			rt:   config.Runtime{ChildUID: math.MaxUint32 - 1, ChildGID: math.MaxUint32 - 1},
			want: &media.Identity{UID: math.MaxUint32 - 1, GID: math.MaxUint32 - 1, UIDCount: 0},
		},
		{
			name: "a configured uid count becomes the identity's range",
			rt:   config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 4},
			want: &media.Identity{UID: 2001, GID: 2001, UIDCount: 4},
		},
		{
			name: "an unset uid count keeps the single shared uid",
			rt:   config.Runtime{ChildUID: 2001, ChildGID: 2001, ChildUIDCount: 0},
			want: &media.Identity{UID: 2001, GID: 2001, UIDCount: 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: whether the returned *media.Identity is nil,
			// and otherwise its UID, GID and UIDCount.
			t.Parallel()

			got := childIdentity(tt.rt)

			if tt.want == nil {
				if got != nil {
					t.Errorf("childIdentity(%+v) = %+v, want nil: an unset pair must leave the "+
						"children as whoever the server is", tt.rt, *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("childIdentity(%+v) = nil, want %+v — the children would run as root", tt.rt, *tt.want)
			}
			if *got != *tt.want {
				t.Errorf("childIdentity(%+v) = %+v, want %+v", tt.rt, *got, *tt.want)
			}
		})
	}
}
