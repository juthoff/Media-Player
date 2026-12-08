// Tests for two of reconcile.go's small, pure helpers: underSkippedSubtree,
// the match removeVanished consults before it deletes the index entry of a
// file this run's walk did not find, and protectSurvivors, the pass that
// spares a survivor's cached frame from the very next sweep.
//
// Package scanner, not scanner_test, and for the reason walk_internal_test.go
// gives about its own subject. Both are unexported, and from outside the
// package each is reachable only through a full scan of a root shaped to
// force it: a subtree the walk cannot open or refuses to descend into, for
// underSkippedSubtree; a row the walk could only retain, or a walk that spent
// one of its two whole-root bounds and never ran the removal pass at all, for
// protectSurvivors. status_test.go and thumbnail_test.go both drive real
// instances of those shapes end to end, because the claim that a real
// reconciliation behaves this way is worth making against the real index and
// a real cache directory. What a scan cannot state cheaply is the shape of
// the functions themselves.
//
// For underSkippedSubtree: a scan proves one prefix protects one row, and
// would pass unchanged against a bare strings.HasPrefix — which is the one
// implementation this function must not be, because "Serien" would then
// protect "Serienschau.mp4" and a film the household really did delete would
// stay on the shelf for ever. What the subject is, in one sentence, since
// every row below turns on it: a path is protected when it is one of the
// skipped prefixes or lies below one of them at a path-segment boundary —
// never when it merely begins with the same bytes. The implementation gets
// there by walking the path's own ancestor directories and looking each up in
// the set, rather than by scanning the set, which is what makes it a segment
// match without splicing a separator onto every candidate and what bounds it
// by nesting depth rather than by how many subtrees were skipped.
//
// Every path in its table is the shape relativeTo really produces: cleaned,
// slash-separated, relative to the root, and never "." or a parent segment.
// That precondition is the caller's, and rows that violated it would be
// asserting behaviour the function is not required to have.
//
// For protectSurvivors: its own doc comment names three real causes a row can
// have for reaching it — a skipped subtree, a walked.retained-only path, and
// every row past a truncated walk's cut — and states that all three leave a
// row in survivors without also leaving it in current, which is the one
// condition the function tests. The table below takes that claim at face
// value and states each cause as the exact (survivors, current) pair scanRoot
// would hand the function for it, rather than reproducing the walk mechanics
// that produce that pair in each real case — see the file's own "Out of
// scope" for why two of the three are not reproduced at that lower level
// here. A fourth cause the function's doc used to name — a row this run
// genuinely deleted — is gone from this table since #289: removeVanished now
// partitions index.files into removed and survivors itself, so a deleted row
// is never one this table can hand protectSurvivors as a survivor in the
// first place. That partition is removeVanished's own invariant, exercised
// where removeVanished itself runs, against a real index and a real DeleteMany
// (status_test.go's scenarios 10 to 15).
//
// Scenarios — underSkippedSubtree, one table, twelve rows, each named for the
// household-visible consequence of getting it wrong:
//  1. every case in the table — checks: the bool underSkippedSubtree returns
//     for each (path, skipped) pair, and that the call left the skipped set's
//     own length unchanged
//
// Scenarios — protectSurvivors:
//  2. a table of four rows, one naming each of the function's three real
//     causes and one naming the row it must leave alone — checks: produced's
//     contents after the call, against the thumbnail identifier of every row
//     the case expects to survive
//  3. protecting a survivor never clears what produced already held — checks:
//     an unrelated pre-existing entry, and the new survivor's own identifier,
//     both present after the call
//  4. an unusable key is an error rather than a frame left unprotected —
//     checks: library.ErrNoImageIDKey from protectSurvivors under a nil key,
//     and that produced gained nothing (#355)
//
// Scenarios — untouched:
//  5. a key fault blocks the sweep — checks: the error carries both
//     library.ErrNoImageIDKey and the root's own failure, and is not a
//     rootUntouchedError (#355)
//
// Scenarios — protectSurvivors and protectIndexed against a tombstone (#374):
//  6. one table, run through both functions: a tombstoned file alone, a live
//     file alone, and the two together — checks: the error each returns, and
//     produced's exact contents afterwards against the thumbnail identifier of
//     every live file and of no tombstoned one. A tombstoned file's title is
//     hidden from every listing, so neither function may spare its frame from
//     the sweep on that file's behalf; the live rows are what keep a fix that
//     protected nothing at all from passing. Plus, for protectSurvivors alone,
//     a tombstoned survivor whose path is in present — a retained file this
//     pass resurrected — checks: its frame is still protected
//
// Out of scope:
//   - Which paths ever reach underSkippedSubtree, and what the caller does
//     with the answer. That is removeVanished's, and status_test.go's
//     scenarios 10 to 15 drive it against a real index.
//   - Path separators other than "/". relativeTo runs filepath.ToSlash over
//     every path before it is stored or compared, so a backslash reaching
//     underSkippedSubtree would already be a bug one layer up.
//   - Reproducing walked.retained itself at the walk level. entry.Info()
//     failing between the ReadDir that listed a file and the Info that stats
//     it is a race, not a scenario — walk_internal_test.go's own header rules
//     it out of scope there for exactly that reason, and nothing changes that
//     here. Scenario 2's retained-only row states the (survivors, current)
//     shape applyProbes leaves behind — walked.retained marks a path present
//     without ever adding it to current — rather than the race that produces
//     it.
//   - The truncated-walk-cut row's own real, two-hundred-thousand-entry
//     scale. thumbnail_test.go's scenario 43 proves that claim at the size a
//     real truncation takes, with a real cache directory; scenario 2's row
//     here is the identical claim made cheaply, without paying for that
//     fixture twice.
package scanner

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// testImageIDKey is the key every scenario in this file computes a thumbnail
// identifier under. Fixed, because these scenarios are about which files get
// protected, not about the key itself; hashed to sha256.Size bytes because
// that is the only length library.ImageID accepts.
var testImageIDKey = func() []byte {
	key := sha256.Sum256([]byte("a fixed key these scenarios all sign with"))
	return key[:]
}()

// skippedPrefixSet builds the set removeVanished is given, so that a row can be
// written as the list of prefixes it is.
func skippedPrefixSet(prefixes ...string) skippedPrefixes {
	set := make(skippedPrefixes, len(prefixes))
	for _, prefix := range prefixes {
		set[prefix] = struct{}{}
	}
	return set
}

// deepPath returns a relative path nested as deeply as this walk will ever go,
// below the given top-level segment.
//
// Built rather than written out because the claim it carries is about the
// bound: the match walks a path's ancestors from the bottom up, so a path at
// the deepest nesting maxWalkDepth allows is the most lookups one call can
// ever cost, and a prefix at the very top of it is the last ancestor the walk
// reaches before it runs out. A row using it fails loudly if the walk ever
// stops short of the top rather than quietly protecting fewer rows than it
// should.
func deepPath(top string) string {
	segments := []string{top}
	for len(segments) < maxWalkDepth {
		segments = append(segments, fmt.Sprintf("d%02d", len(segments)))
	}
	return strings.Join(segments, "/") + "/01 - Anfang.mp4"
}

// TestUnderSkippedSubtree covers the segment-boundary match a skipped subtree's
// rows are protected by. See the file header for the scenario list.
func TestUnderSkippedSubtree(t *testing.T) {
	t.Parallel()

	cases := []struct {
		// name is what getting this row wrong would do to the household's
		// library, rather than a description of the input.
		name string
		// path is one row's RelativePath, as relativeTo would have produced it.
		path string
		// skipped are the prefixes this run's walk pruned rather than walked.
		skipped skippedPrefixes
		// want is whether the row is protected from the removal pass.
		want bool
	}{
		{
			// The ordinary scan: nothing was skipped, so nothing is shielded and
			// every row the walk did not find is genuinely gone.
			name:    "a scan that skipped nothing protects nothing",
			path:    "Filme/Casablanca (1942).mp4",
			skipped: skippedPrefixSet(),
			want:    false,
		},
		{
			name:    "a row under a subtree the walk did read is not protected",
			path:    "Filme/Casablanca (1942).mp4",
			skipped: skippedPrefixSet("Serien"),
			want:    false,
		},
		{
			name:    "a file directly inside a skipped directory is protected",
			path:    "Serien/Dark.mp4",
			skipped: skippedPrefixSet("Serien"),
			want:    true,
		},
		{
			name:    "a file several levels below a skipped directory is protected",
			path:    "Serien/Dark/Staffel 01/01 - Anfang.mp4",
			skipped: skippedPrefixSet("Serien"),
			want:    true,
		},
		{
			// The row this whole function exists for. "Foo/Barn.mp4" is not
			// below "Foo/Bar" on disk, and a bare strings.HasPrefix would say
			// it was — which would leave a film the household really did delete
			// standing in the library indefinitely, because nothing else in the
			// scan ever revisits that decision.
			name:    "a sibling whose name merely starts with a skipped directory's is not protected",
			path:    "Foo/Barn.mp4",
			skipped: skippedPrefixSet("Foo/Bar"),
			want:    false,
		},
		{
			// The same mistake one level up, where the candidate is a file
			// rather than a directory and there is no separator anywhere after
			// the shared bytes.
			name:    "a top-level file whose name merely starts with a skipped directory's is not protected",
			path:    "Serienschau (2019).mp4",
			skipped: skippedPrefixSet("Serien"),
			want:    false,
		},
		{
			// A file's own relative path can never equal a skipped directory's
			// in practice — the two cannot share a path on disk — but the
			// equality lookup is what removes any need to rely on that holding,
			// and a row is cheaper than the reliance.
			name:    "a path equal to a skipped prefix is protected",
			path:    "Serien",
			skipped: skippedPrefixSet("Serien"),
			want:    true,
		},
		{
			name:    "a skipped season folder protects the episodes inside it",
			path:    "Dark/Staffel 01/01 - Anfang.mp4",
			skipped: skippedPrefixSet("Dark/Staffel 01"),
			want:    true,
		},
		{
			// The other half of the row above, and the one that keeps the
			// protection scoped: a season the walk read normally still
			// reconciles, so an episode deleted from it is still removed even
			// though its neighbour was skipped.
			name:    "a skipped season folder protects nothing in the season beside it",
			path:    "Dark/Staffel 02/01 - Neu.mp4",
			skipped: skippedPrefixSet("Dark/Staffel 01"),
			want:    false,
		},
		{
			// The path holds no separator at all, so the ancestor walk has
			// nowhere to go after the equality lookup fails.
			name:    "a film lying directly in the root is not protected",
			path:    "Casablanca (1942).mp4",
			skipped: skippedPrefixSet("Serien"),
			want:    false,
		},
		{
			// Two claims in one row. The matching prefix is neither the only
			// one in the set nor the shallowest, so a match cannot be coming
			// from "the first prefix" or "the whole path"; and it sits at the
			// very top of a path nested as deeply as this walk will ever go, so
			// the ancestor walk has to climb all maxWalkDepth levels to find it.
			name:    "one matching prefix among many protects a row at the deepest nesting the walk allows",
			path:    deepPath("Serien"),
			skipped: skippedPrefixSet("Filme", "Musik", "Serien"),
			want:    true,
		},
		{
			// A German season folder, which is what this household's shares
			// actually hold: an en dash and two umlauts, none of them ASCII.
			// The comparison is on bytes rather than on runes, so a prefix that
			// survived the walk and the store has to come back out of the map
			// byte for byte or the whole subtree loses its protection.
			name:    "a non-ASCII season folder protects the episodes inside it",
			path:    "Serien/Dark/Staffel 01 – Übersicht/01 - Lügen.mp4",
			skipped: skippedPrefixSet("Serien/Dark/Staffel 01 – Übersicht"),
			want:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool underSkippedSubtree returns, and
			// len(skipped) after the call.
			t.Parallel()

			before := len(tc.skipped)
			got := underSkippedSubtree(tc.path, tc.skipped)

			if got != tc.want {
				t.Errorf("underSkippedSubtree(%q, %v) = %t, want %t",
					tc.path, sortedPrefixes(tc.skipped), got, tc.want)
			}
			// The set is built once for a whole removal pass and consulted for
			// every row in it, so a call that consumed part of it would protect
			// the first row under a subtree and delete the rest.
			if after := len(tc.skipped); after != before {
				t.Errorf("the skipped set holds %d prefixes after the call and %d before — it is "+
					"built once and consulted for every row of the removal pass, so a call that "+
					"changed it would protect the first row under a subtree and delete its "+
					"neighbours", after, before)
			}
		})
	}
}

// sortedPrefixes renders a skipped set for a failure message, in an order that
// does not depend on how the map was walked.
func sortedPrefixes(skipped skippedPrefixes) []string {
	return slices.Sorted(maps.Keys(skipped))
}

// TestProtectSurvivors covers the one rule that spares a survivor's cached
// frame: a row survivors holds that current does not name. See the file
// header for why the table states each of the function's real causes as the
// (survivors, current) shape scanRoot would hand it, rather than reproducing
// the walk mechanics that produce that shape in each real case, and for the
// scenario list. Since #289, a genuinely deleted row can no longer even be
// expressed in this table: removeVanished partitions index.files into
// removed and survivors itself, so a row this run deleted is never a row
// survivors can hold in the first place — that half of the old claim is
// removeVanished's own invariant now, exercised where removeVanished itself
// is, against a real index (status_test.go's scenarios 10 to 15).
func TestProtectSurvivors(t *testing.T) {
	t.Parallel()

	const libraryID = "lib-1"
	// survivor is the row every "protected" case below turns on: present in
	// survivors, and — for a reason particular to each case — not named by
	// current.
	survivor := library.MediaFile{
		LibraryID:    libraryID,
		RelativePath: "Serien/Dark/Staffel 01/01 - Anfang.mp4",
		SizeBytes:    1024,
		ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
	}
	// reconfirmed is a row this run's walk did confirm — present in survivors
	// and named by current, the ordinary shape of an untouched file on a
	// clean scan.
	reconfirmed := library.MediaFile{
		LibraryID:    libraryID,
		RelativePath: "Serien/Dark/Staffel 01/02 - Lügen.mp4",
		SizeBytes:    2048,
		ModTime:      time.Date(2024, 3, 1, 12, 5, 0, 0, time.UTC),
	}

	cases := []struct {
		// name is the household-visible claim the case makes, not a
		// description of the input.
		name      string
		survivors []library.MediaFile
		current   map[string]library.MediaFile
		// want is every row the call must have protected.
		want []library.MediaFile
	}{
		{
			// The skipped-subtree path. removeVanished leaves such a row's
			// index entry standing without confirming anything about it, so
			// it never reaches current — but it does reach survivors, the
			// other half of removeVanished's own partition. Restated at this
			// level for completeness — thumbnail_test.go's own scenario 37
			// already makes this exact claim end to end, against a real
			// unreadable directory.
			name:      "a row under a skipped subtree is protected",
			survivors: []library.MediaFile{survivor},
			current:   map[string]library.MediaFile{},
			want:      []library.MediaFile{survivor},
		},
		{
			// The walked.retained-only path. applyProbes' loop over
			// walked.retained (reconcile.go) marks such a path present
			// without ever adding it to current — a file the walk could not
			// stat is still a file that is there, but it was never handed to
			// a probe, so nothing writes it into current the way an
			// ordinarily confirmed file is. See the file header for why the
			// race that produces this shape is not reproduced here.
			name:      "a row the walk could only retain is protected",
			survivors: []library.MediaFile{survivor},
			current:   map[string]library.MediaFile{},
			want:      []library.MediaFile{survivor},
		},
		{
			// The truncated-walk-cut path, and the one protectSurvivors's own
			// doc calls "the case that needs it most": scanRoot's switch on
			// walked.truncated skips removeVanished for the whole root and
			// passes index.files itself as survivors, and current holds only
			// what the walk confirmed before its own cut. reconfirmed stands
			// in for that pre-cut portion, so the case also proves the cut
			// row is singled out rather than every row in survivors being
			// swept in.
			name:      "every row past a truncated walk's cut is protected",
			survivors: []library.MediaFile{survivor, reconfirmed},
			current:   map[string]library.MediaFile{reconfirmed.RelativePath: reconfirmed},
			want:      []library.MediaFile{survivor},
		},
		{
			name:      "a row this run reconfirmed present is not protected",
			survivors: []library.MediaFile{reconfirmed},
			current:   map[string]library.MediaFile{reconfirmed.RelativePath: reconfirmed},
			want:      nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			produced := make(map[string]struct{})
			if err := (&rootPass{
				scanner: &Scanner{imageIDKey: testImageIDKey}, produced: produced,
				survivors: tc.survivors, current: tc.current, present: nil,
			}).protectSurvivors(); err != nil {
				t.Fatalf("protectSurvivors() = %v, want nil under a valid key", err)
			}

			want := make(map[string]struct{}, len(tc.want))
			for _, file := range tc.want {
				want[mustThumbnailID(t, file)] = struct{}{}
			}
			if !maps.Equal(produced, want) {
				t.Errorf("protectSurvivors left produced holding %v, want %v",
					slices.Sorted(maps.Keys(produced)), slices.Sorted(maps.Keys(want)))
			}
		})
	}

	t.Run("protecting a survivor never clears what produced already held", func(t *testing.T) {
		// scanRoot's own comment on the call site states this as the reason
		// the order against thumbnailAll's own produced update does not
		// matter: "both only ever add to produced." A call that replaced the
		// map, or that dropped an entry it did not itself recognise, would
		// silently strand whatever ran before it in the same scan.
		t.Parallel()

		produced := map[string]struct{}{"already-there": {}}
		err := (&rootPass{
			scanner: &Scanner{imageIDKey: testImageIDKey}, produced: produced,
			survivors: []library.MediaFile{survivor}, current: map[string]library.MediaFile{}, present: nil,
		}).protectSurvivors()
		if err != nil {
			t.Fatalf("protectSurvivors() = %v, want nil under a valid key", err)
		}

		if _, ok := produced["already-there"]; !ok {
			t.Error(`produced lost "already-there" — protectSurvivors must only ever add to the map, ` +
				"never replace or prune it")
		}
		if id := mustThumbnailID(t, survivor); !hasKey(produced, id) {
			t.Errorf("produced does not hold %q, the survivor's own identifier — the call protected "+
				"nothing", id)
		}
	})

	t.Run("an unusable key is an error rather than a frame left unprotected", func(t *testing.T) {
		// Attributes checked: the error against library.ErrNoImageIDKey, and
		// that produced gained nothing.
		t.Parallel()

		// Unreachable after New, which refuses such a key. Asserted because the
		// alternative — a survivor's frame silently left out of produced — is
		// one the very next sweep deletes.
		produced := make(map[string]struct{})
		err := (&rootPass{
			scanner: &Scanner{imageIDKey: nil}, produced: produced,
			survivors: []library.MediaFile{survivor}, current: map[string]library.MediaFile{}, present: nil,
		}).protectSurvivors()
		if !errors.Is(err, library.ErrNoImageIDKey) {
			t.Errorf("protectSurvivors(nil key) = %v, want ErrNoImageIDKey", err)
		}
		if len(produced) != 0 {
			t.Errorf("protectSurvivors(nil key) left produced holding %v, want nothing",
				slices.Sorted(maps.Keys(produced)))
		}
	})
}

// TestUntouchedKeyFault checks what untouched returns when protectIndexed
// cannot derive an identifier. See the file header's scenario 5.
func TestUntouchedKeyFault(t *testing.T) {
	t.Parallel()

	// Attributes checked: the error against both library.ErrNoImageIDKey and
	// the root's own failure, and that it is not a rootUntouchedError.
	//
	// A rootUntouchedError is a promise that this root's cached frames are in
	// produced, which is what lets the sweep still run. A key fault means
	// none of them are, so the failure has to come back as a blocking one.
	cause := errors.New("walking the root failed")
	files := []library.MediaFile{{LibraryID: "lib-1", RelativePath: "Casablanca.mp4", SizeBytes: 1}}

	err := untouched(nil, make(map[string]struct{}), files, cause)

	if !errors.Is(err, library.ErrNoImageIDKey) {
		t.Errorf("untouched(nil key) = %v, want it to carry ErrNoImageIDKey", err)
	}
	if !errors.Is(err, cause) {
		t.Errorf("untouched(nil key) = %v, want it to still carry the root's own failure", err)
	}
	var notBlocking *rootUntouchedError
	if errors.As(err, &notBlocking) {
		t.Errorf("untouched(nil key) = %v, a rootUntouchedError — the sweep would run with "+
			"this root's frames unprotected", err)
	}
}

// TestProtectSkipsTombstonedFiles checks that neither protectSurvivors nor
// protectIndexed spares the frame of a file whose row is tombstoned (#374). See
// the file header's scenario 6.
//
// A tombstoned row reaches both functions in an ordinary scan. removeVanished
// files an already-tombstoned, still-absent row under survivors — so it is not
// counted removed again — and current never names it, because the walk did not
// find it; and loadRoot's read, which untouched's protectIndexed is handed,
// includes tombstones by design. Before #374 both then pinned the frame of a
// title nobody can see for the whole retention window.
func TestProtectSkipsTombstonedFiles(t *testing.T) {
	t.Parallel()

	deletedAt := time.Date(2024, 3, 2, 8, 0, 0, 0, time.UTC)
	// gone is a file an earlier scan tombstoned.
	gone := library.MediaFile{
		LibraryID:    "lib-1",
		RelativePath: "Casablanca (1942).mp4",
		SizeBytes:    1024,
		ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
		DeletedAt:    &deletedAt,
	}
	// live is a file whose row is not tombstoned.
	live := library.MediaFile{
		LibraryID:    "lib-1",
		RelativePath: "Metropolis (1927).mp4",
		SizeBytes:    2048,
		ModTime:      time.Date(2024, 3, 1, 12, 5, 0, 0, time.UTC),
	}

	// protectors are the two functions under test, each adapted to take only
	// the files. protectSurvivors is handed an empty current, the shape every
	// tombstoned survivor has: the walk did not find it, so nothing confirmed it.
	protectors := []struct {
		// name is the function's own name, for the subtest title.
		name string
		// protect runs the function over files into produced.
		protect func(produced map[string]struct{}, files []library.MediaFile) error
	}{
		{
			name: "protectSurvivors",
			protect: func(produced map[string]struct{}, files []library.MediaFile) error {
				return (&rootPass{
					scanner: &Scanner{imageIDKey: testImageIDKey}, produced: produced,
					survivors: files, current: map[string]library.MediaFile{}, present: nil,
				}).protectSurvivors()
			},
		},
		{
			name: "protectIndexed",
			protect: func(produced map[string]struct{}, files []library.MediaFile) error {
				return protectIndexed(testImageIDKey, produced, files)
			},
		},
	}

	cases := []struct {
		// name is the claim the row makes about the frame.
		name string
		// files are the rows handed to the function.
		files []library.MediaFile
		// want are the rows whose frame must be protected; any other row's
		// must not be.
		want []library.MediaFile
	}{
		{
			name:  "a tombstoned file's frame is not protected",
			files: []library.MediaFile{gone},
			want:  nil,
		},
		{
			name:  "a live file's frame is protected",
			files: []library.MediaFile{live},
			want:  []library.MediaFile{live},
		},
		{
			name:  "beside a tombstoned file, only the live file's frame is protected",
			files: []library.MediaFile{gone, live},
			want:  []library.MediaFile{live},
		},
	}

	for _, protector := range protectors {
		for _, tc := range cases {
			t.Run(protector.name+": "+tc.name, func(t *testing.T) {
				// Attributes checked: the error the function returns, and
				// produced's exact contents afterwards.
				t.Parallel()

				produced := make(map[string]struct{})
				if err := protector.protect(produced, tc.files); err != nil {
					t.Fatalf("%s() = %v, want nil under a valid key", protector.name, err)
				}

				want := make(map[string]struct{}, len(tc.want))
				for _, file := range tc.want {
					want[mustThumbnailID(t, file)] = struct{}{}
				}
				handedGone := slices.ContainsFunc(tc.files, func(file library.MediaFile) bool {
					return file.DeletedAt != nil
				})
				if id := mustThumbnailID(t, gone); handedGone && hasKey(produced, id) {
					t.Errorf("%s left produced holding %q, the frame of the tombstoned %q — its title "+
						"is hidden from every listing, so sparing the frame keeps a picture nobody "+
						"can see for the whole retention window (#374)",
						protector.name, id, gone.RelativePath)
				}
				if !maps.Equal(produced, want) {
					t.Errorf("%s left produced holding %v, want %v", protector.name,
						slices.Sorted(maps.Keys(produced)), slices.Sorted(maps.Keys(want)))
				}
			})
		}
	}

	t.Run("protectSurvivors: a tombstoned file this pass found again keeps its frame", func(t *testing.T) {
		// Attributes checked: that produced holds the frame of a survivor whose
		// DeletedAt is stale but whose path is in present.
		//
		// applyProbes resurrects a walked.retained path through ClearTombstones
		// without ever putting it in current, so the survivor protectSurvivors
		// sees still carries index.files' old DeletedAt. Its file is present all
		// the same; skipping it on DeletedAt alone would sweep a frame for a file
		// that is right there, and pay ffmpeg to grab it again next scan.
		t.Parallel()

		produced := make(map[string]struct{})
		present := presentPaths{gone.RelativePath: {}}
		err := (&rootPass{
			scanner: &Scanner{imageIDKey: testImageIDKey}, produced: produced,
			survivors: []library.MediaFile{gone}, current: map[string]library.MediaFile{}, present: present,
		}).protectSurvivors()
		if err != nil {
			t.Fatalf("protectSurvivors() = %v, want nil under a valid key", err)
		}
		if id := mustThumbnailID(t, gone); !hasKey(produced, id) {
			t.Errorf("produced = %v, want it to hold %q: the walk found %q again this pass, so its "+
				"stale tombstone must not cost it its frame", slices.Sorted(maps.Keys(produced)), id, gone.RelativePath)
		}
	})
}

// mustThumbnailID is thumbnailID under testImageIDKey, failing t on an
// error — testImageIDKey is a valid key, so one is a fault in the test.
func mustThumbnailID(t *testing.T, file library.MediaFile) string {
	t.Helper()
	id, err := thumbnailID(testImageIDKey, file)
	if err != nil {
		t.Fatalf("thumbnailID(%q) = %v, want an identifier", file.RelativePath, err)
	}
	return id
}

// hasKey reports whether set holds key.
func hasKey(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}
