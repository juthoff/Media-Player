// Tests for attachDescriptor (media.go), the helper Prober.run and
// Thumbnailer.run both use to append a file to the slice they assign to
// cmd.ExtraFiles and, in the same call, derive the /dev/fd/N operand that names
// it in the child's own descriptor table (issue #325).
//
// What is being pinned here is the arithmetic and nothing else: entry i of
// ExtraFiles lands at file descriptor 3+i in the child, because 0, 1 and 2 are
// always standard input, output and error. That is a claim no other test in
// this package can currently falsify. descriptor_test.go's scenarios 25 and 26
// and selfcheck_test.go's own scenarios run real child processes end to end and
// prove the operand resolves to the right open file — but every one of them
// does so with exactly one ExtraFiles entry, where the derived answer and the
// probeDescriptorPath constant it replaced agree. So the drift #325 exists to
// harden against — a second ExtraFiles entry added ahead of this one, leaving
// the argv naming an index the file no longer occupies — would pass all of them
// today. The scenarios below are the ones that would not.
//
// Package media, not media_test: attachDescriptor is unexported, and the whole
// point of it is that callers inside this package cannot get the slice and the
// operand out of step. The exported consequence — a probe and an extraction
// reading the file this package verified rather than whatever else — is
// asserted from outside in descriptor_test.go.
//
// Throwaway *os.File values from t.TempDir(), holding nothing: attachDescriptor
// never reads, writes, closes or fstats what it is handed, so any distinct open
// file serves, and distinctness is all the order assertions need. Closed
// through t.Cleanup rather than defer, since the helper returns before the test
// does.
//
// Scenarios (numbered within this file, as selfcheck_test.go's are):
//  1. the first descriptor attached to an empty slice — checks: the operand
//     returned ("/dev/fd/3"), len(*extraFiles), and that the single entry is
//     the very *os.File handed in
//  2. a second descriptor attached to a slice that already holds one — checks:
//     the operand returned ("/dev/fd/4"), len(*extraFiles) == 2, and both
//     entries in the order they were appended. The falsifying scenario: a
//     helper that ignored what the slice already held would answer "/dev/fd/3"
//     twice
//  3. successive attachments number consecutively from three — checks: the
//     operand returned for a slice already holding 0, 1, 2 and 9 entries,
//     against 3+i in each case
//  4. the one-entry operand is still probeDescriptorPath's own value — checks:
//     attachDescriptor's answer for an empty slice against the constant. Every
//     other test in this package, and both self-checks in selfcheck.go, still
//     name that constant directly; this is what keeps the two definitions of
//     the same fd from parting company unnoticed
//
// Out of scope:
//   - Whether the child can open the operand at all, and whether what it opens
//     is the file this package verified. That is a claim about /dev/fd and
//     cmd.ExtraFiles rather than about this arithmetic, and it needs a real
//     exec: descriptor_test.go's scenarios 25 and 26 and selfcheck_test.go's
//     scenario 1 make it.
//   - That Prober.run and Thumbnailer.run assign the slice they built to
//     cmd.ExtraFiles unchanged. Nothing here can observe a cmd's fields, and
//     the two run methods are already covered end to end by the real-process
//     scenarios above.
//   - Side effects beyond *extraFiles: none. attachDescriptor performs no
//     syscall, touches no filesystem and does not read the file it appends.
package media

import (
	"fmt"
	"os"
	"testing"
)

// throwawayDescriptor returns an open, empty file for use as an ExtraFiles
// entry. Its content is irrelevant — attachDescriptor never looks at it — and
// its only required property is being distinct from every other one, so that
// the order assertions below can tell the entries apart by pointer.
func throwawayDescriptor(t *testing.T, name string) *os.File {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), name)
	if err != nil {
		t.Fatalf("creating the throwaway file %q: %v", name, err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// TestAttachDescriptorAppendsInOrder covers scenarios 1 and 2 in the file
// header: the slice attachDescriptor builds, and the operand it derives for
// each entry in it.
func TestAttachDescriptorAppendsInOrder(t *testing.T) {
	t.Parallel()

	t.Run("the first descriptor attached to an empty slice", func(t *testing.T) {
		// Attributes checked: the returned operand, len(*extraFiles), and the
		// identity of extraFiles[0]. This is the shape every caller has today,
		// so it is also the case that must keep answering exactly as the
		// probeDescriptorPath constant it replaced did.
		t.Parallel()

		first := throwawayDescriptor(t, "first")

		var extraFiles []*os.File
		operand := attachDescriptor(&extraFiles, first)

		if want := "/dev/fd/3"; operand != want {
			t.Errorf("attachDescriptor() = %q, want %q: descriptors 0-2 are always stdin, "+
				"stdout and stderr, so the first ExtraFiles entry is fd 3 in the child", operand, want)
		}
		if len(extraFiles) != 1 {
			t.Fatalf("len(extraFiles) = %d, want 1: the file is appended to the slice the caller "+
				"assigns to cmd.ExtraFiles, so an entry that never landed there means the operand "+
				"names nothing", len(extraFiles))
		}
		if extraFiles[0] != first {
			t.Errorf("extraFiles[0] = %p, want the file handed in (%p) — the operand describes "+
				"whatever sits at that index, so the wrong file there is a child reading the "+
				"wrong bytes", extraFiles[0], first)
		}
	})

	t.Run("a second descriptor attached to a slice that already holds one", func(t *testing.T) {
		// Attributes checked: the returned operand, len(*extraFiles), and both
		// entries by identity and position.
		//
		// The prior entry is appended directly rather than through
		// attachDescriptor, because the hazard #325 hardens against is exactly
		// an entry some future caller puts in the slice ahead of this one — the
		// helper must derive its index from what the slice holds, not from a
		// count of its own calls.
		t.Parallel()

		existing := throwawayDescriptor(t, "existing")
		second := throwawayDescriptor(t, "second")

		extraFiles := []*os.File{existing}
		operand := attachDescriptor(&extraFiles, second)

		if want := "/dev/fd/4"; operand != want {
			t.Errorf("attachDescriptor() = %q, want %q: the slice already held one entry, so the "+
				"file just appended is the child's fd 4 — an answer of \"/dev/fd/3\" here is the "+
				"drift issue #325 exists to make impossible, and would point the argv at the "+
				"wrong open file", operand, want)
		}
		if len(extraFiles) != 2 {
			t.Fatalf("len(extraFiles) = %d, want 2: attachDescriptor appends to the slice rather "+
				"than replacing it, so the entry that was already there must survive", len(extraFiles))
		}
		if extraFiles[0] != existing {
			t.Errorf("extraFiles[0] = %p, want the entry that was already there (%p)", extraFiles[0], existing)
		}
		if extraFiles[1] != second {
			t.Errorf("extraFiles[1] = %p, want the file just attached (%p) — order is the whole "+
				"basis of the fd numbering, so an append that reordered the slice would leave "+
				"every operand naming someone else's file", extraFiles[1], second)
		}
	})
}

// TestAttachDescriptorNumbersFromFdThree covers scenario 3 in the file header:
// the arithmetic on its own, across slices that already hold more entries than
// any caller builds today.
func TestAttachDescriptorNumbersFromFdThree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prior is how many entries the slice already holds when
		// attachDescriptor is called.
		prior int
		// want is the operand the appended file should be named by.
		want string
	}{
		{
			name:  "an empty slice, which is where every caller sits today",
			prior: 0,
			want:  "/dev/fd/3",
		},
		{
			name:  "a slice holding one entry",
			prior: 1,
			want:  "/dev/fd/4",
		},
		{
			name:  "a slice holding two",
			prior: 2,
			want:  "/dev/fd/5",
		},
		{
			// Well past anything this package builds, and deliberately so: a
			// formula that happened to be right for the first two and wrong
			// afterwards — an off-by-one that only shows up once the count
			// grows — would pass the rows above and fail here.
			name:  "a slice holding nine",
			prior: 9,
			want:  "/dev/fd/12",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the operand returned, and len(*extraFiles)
			// afterwards.
			t.Parallel()

			extraFiles := make([]*os.File, 0, tc.prior)
			for i := range tc.prior {
				extraFiles = append(extraFiles, throwawayDescriptor(t, fmt.Sprintf("prior-%d", i)))
			}
			attached := throwawayDescriptor(t, "attached")

			operand := attachDescriptor(&extraFiles, attached)

			if operand != tc.want {
				t.Errorf("attachDescriptor() with %d prior entries = %q, want %q: entry i of "+
					"ExtraFiles is fd 3+i in the child, since 0, 1 and 2 are always stdin, "+
					"stdout and stderr", tc.prior, operand, tc.want)
			}
			if len(extraFiles) != tc.prior+1 {
				t.Errorf("len(extraFiles) = %d, want %d", len(extraFiles), tc.prior+1)
			}
			if extraFiles[len(extraFiles)-1] != attached {
				t.Errorf("the last entry = %p, want the file just attached (%p) — the operand "+
					"names the last index, so anything else there is a mismatch",
					extraFiles[len(extraFiles)-1], attached)
			}
		})
	}
}

// TestAttachDescriptorMatchesProbeDescriptorPath covers scenario 4 in the file
// header.
func TestAttachDescriptorMatchesProbeDescriptorPath(t *testing.T) {
	// Attributes checked: attachDescriptor's answer for an empty slice against
	// the probeDescriptorPath constant.
	//
	// The two are separate statements of the same fd. selfcheck.go's own
	// verifyProbeDescriptor and verifyExtractDescriptor still build their argv
	// from the constant while wiring cmd.ExtraFiles themselves, and several
	// tests in this package assert against it directly — so a change to either
	// definition that left the other behind would make the self-checks answer
	// for an operand no real probe uses. This is the assertion that goes red
	// first if that happens.
	t.Parallel()

	only := throwawayDescriptor(t, "only")

	var extraFiles []*os.File
	operand := attachDescriptor(&extraFiles, only)

	if operand != probeDescriptorPath {
		t.Errorf("attachDescriptor() = %q, want probeDescriptorPath (%q): with exactly one "+
			"ExtraFiles entry — which is what every caller builds today — the derived operand and "+
			"the constant must be the same string, or selfcheck.go's checks and the tests written "+
			"against the constant are describing a different descriptor than Prober.run and "+
			"Thumbnailer.run actually name", operand, probeDescriptorPath)
	}
}
