// Tests for protectRenamedDirs, the pass that tells an indexed directory a
// household renamed to a dot-prefixed name from one it deleted.
//
// Package scanner, not scanner_test, and for the reason
// reconcile_internal_test.go gives about its own subjects: the function is
// unexported, and from outside the package it is reachable only through a
// full scan of a root shaped to force each of its branches. rescan_test.go,
// tombstone_test.go and status_test.go drive real instances end to end,
// against a real mount and a real index, because the claim that a real
// reconciliation spares a renamed folder is worth making there. What a scan
// cannot state cheaply is the shape of the decision itself: which of an
// indexed row's ancestors is protected, which of the three exits ends the
// climb, and what the call leaves in the set it is handed.
//
// The function reads nothing from the mount or the database, so every input
// here is written out as the value scanRoot would hand it: a walkResult
// holding only the fields the function reads, the indexed rows in the path
// order loadRoot returns them in, and the skipped set scanRoot builds from
// walkResult.skipped before the call. Every path is the shape relativeTo
// produces — cleaned, slash-separated and relative to the root.
//
// Scenarios — one table; every row checks the same four things: the findings
// returned, as the exact set of protected directories each under
// ReasonDirectoryRenamed, and nil when there are none; the skipped set's exact
// contents after the call; the warnings logged, as exactly none or exactly
// one at WARN naming the library and the number of directories protected; and
// that walked.hiddenDirs came back as it went in.
//  1. a walk that met no hidden directory protects nothing — the gate on an
//     empty walked.hiddenDirs
//  2. a hidden directory nobody indexed under protects nothing, and a folder
//     that is simply gone is not protected — the climb running out at the top
//     of the chain with no match
//  3. a truncated walk protects nothing, with the renamed sibling in hand
//  4. a walk that spent its pruned-byte budget protects nothing, likewise
//  5. a renamed top-level folder is protected once for every row under it
//  6. a renamed season inside a series that is still live is protected on its
//     own — the deepest ancestor is checked before the active one above it
//  7. a folder renamed several levels above its rows is the one protected —
//     the climb past ancestors that are absent without a sibling
//  8. the deepest renamed ancestor ends the climb — the break on a match
//  9. a folder with a file still under it ends the climb with nothing
//     protected — the break on an active ancestor, by way of walked.files
//  10. the same folder kept active by a finding alone — walked.findings
//  11. the same folder kept active by a retained path alone —
//     walked.retained
//  12. the same folder kept active by a skipped subtree alone, whose own
//     prefix does not cover it — walked.skipped
//  13. a renamed folder below a subtree the walk skipped is left to that
//     subtree — the break on a skipped prefix above the path
//  14. a folder that is itself a skipped prefix is left to it — the same
//     break, on the path's own exact entry
//  15. a second row under a folder an earlier row already protected adds
//     nothing — the same break, on a prefix this call added itself
//  16. a film lying directly in the root has no folder to protect — a path
//     with no parent directory
//  17. a folder whose name merely starts with a renamed one's is not protected
//  18. a folder whose name is merely the start of a renamed one's is not
//     protected
//  19. a skipped folder does not claim the renamed folder whose name merely
//     starts with its own
//  20. a live folder does not vouch for the renamed folder whose name merely
//     starts with its own
//  21. a dot-prefixed folder of the same name in another place is not a rename
//  22. a root with nothing walked and nothing indexed protects nothing, and
//     the nil skipped set it is handed is never written to
//  23. hidden directories over an empty index protect nothing
//  24. two renamed folders are each reported once, beside a prefix the walk
//     had already skipped, which stays in the set
//  25. a tombstoned row's renamed folder is protected like a live row's
//
// Out of scope:
//   - What scanRoot does with the set and the findings afterwards — the
//     empty-root refusal, the removal pass, the series plan and the report.
//     rescan_test.go, tombstone_test.go and status_test.go drive those against
//     a real index.
//   - How walked.hiddenDirs comes to hold what it holds, and the budget that
//     can leave it partial. walk_internal_test.go owns the walk.
//   - dotSibling and underSkippedSubtree on their own. The second has its
//     table in reconcile_internal_test.go; rows 17 to 21 here state what the
//     two mean for this function's answer, not their own edge cases.
//   - The order of the findings. They come back in map order, and scanRoot's
//     dedupeFindings and the report's own sort are what settle it.
package scanner

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// renameWarningPrefix is the start of the one line protectRenamedDirs logs.
//
// A prefix rather than the whole message, on cancelOnLine's reasoning: the
// sentence is worth rewording, and a row that broke every time it was would
// be testing the prose.
const renameWarningPrefix = "one or more directories were protected as dot-renamed"

// renameTestLibrary is the root every row in this file runs under. Only its
// Name is read, for the warning.
var renameTestLibrary = library.Library{ID: "lib-1", Name: "Filme und Serien", Type: library.TypeSeries}

// renameWarning is the part of a logged record these rows assert on.
type renameWarning struct {
	// Level is the record's level, as slog's JSON handler spells it.
	Level string `json:"level"`
	// Message is the record's message.
	Message string `json:"msg"`
	// Library is the root's name, from the "library" attribute.
	Library string `json:"library"`
	// Protected is how many directories the call protected, from the
	// "protected" attribute.
	Protected int `json:"protected"`
}

// renameWarnings decodes every record a call wrote, in the order it wrote
// them.
func renameWarnings(t *testing.T, written *bytes.Buffer) []renameWarning {
	t.Helper()

	var records []renameWarning
	for line := range strings.SplitSeq(written.String(), "\n") {
		if line == "" {
			continue
		}
		var record renameWarning
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding the log line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

// walkedAt builds the walk's file list from relative paths. Size and
// modification time are left zero: protectRenamedDirs reads only the path.
func walkedAt(paths ...string) []walkedFile {
	files := make([]walkedFile, 0, len(paths))
	for _, path := range paths {
		files = append(files, walkedFile{relPath: path})
	}
	return files
}

// hiddenAt builds walked.hiddenDirs from the relative paths of the
// dot-prefixed directories a walk pruned, dot included.
func hiddenAt(paths ...string) map[string]struct{} {
	hidden := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		hidden[path] = struct{}{}
	}
	return hidden
}

// indexedAt builds the index's rows from relative paths, in the order given,
// which is the path order loadRoot reads them in.
func indexedAt(paths ...string) []library.MediaFile {
	rows := make([]library.MediaFile, 0, len(paths))
	for _, path := range paths {
		rows = append(rows, library.MediaFile{LibraryID: renameTestLibrary.ID, RelativePath: path})
	}
	return rows
}

// TestProtectRenamedDirs covers which indexed directories protectRenamedDirs
// protects as dot-renamed and what it leaves alone. See the file header for
// the scenario list.
func TestProtectRenamedDirs(t *testing.T) {
	t.Parallel()

	deletedAt := time.Date(2024, 3, 2, 8, 0, 0, 0, time.UTC)

	cases := []struct {
		// name is the claim the row makes about the household's library.
		name string
		// walked is the walk's result, holding only the fields the function
		// reads.
		walked walkResult
		// rows are the index's media files for the root, in path order.
		rows []library.MediaFile
		// skipped is the set as scanRoot hands it over: one entry per path in
		// walked.skipped. Each row owns its own map, because the call writes
		// to it.
		skipped skippedPrefixes
		// want are the directories the call must protect, sorted. Empty means
		// a nil result and no warning.
		want []string
		// wantSkipped is everything the set must hold after the call, sorted.
		wantSkipped []string
	}{
		{
			// The ordinary rescan. hiddenDirs is nil on a walk that met no
			// hidden directory at all, so there is no evidence to weigh and a
			// folder the walk did not find is simply gone.
			name:        "a walk that met no hidden directory protects nothing",
			walked:      walkResult{files: walkedAt("Filme/Casablanca (1942).mp4")},
			rows:        indexedAt("Filme/Casablanca (1942).mp4", "Kino/Metropolis (1927).mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// A share a macOS client touched: the gate opens on .Trashes, and
			// the deleted folder's row climbs "Kino/Stumm" and then "Kino"
			// with no sibling at either, so the range runs out. Protecting on
			// absence alone would keep a deleted film on the shelf for ever.
			name: "a folder that is simply gone is not protected by an unrelated hidden directory",
			walked: walkResult{
				files:      walkedAt("Filme/Casablanca (1942).mp4"),
				hiddenDirs: hiddenAt(".Trashes"),
			},
			rows:        indexedAt("Filme/Casablanca (1942).mp4", "Kino/Stumm/Metropolis (1927).mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// The sibling is right there, and the walk still cannot be
			// trusted: a cut leaves the live evidence as partial as the hidden
			// set, and the removal pass does not run on such a root anyway.
			name:        "a truncated walk protects nothing, even with the renamed sibling in hand",
			walked:      walkResult{hiddenDirs: hiddenAt(".Kino"), truncated: true},
			rows:        indexedAt("Kino/Metropolis (1927).mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			name:        "a walk that spent its pruned-byte budget protects nothing, even with the renamed sibling in hand",
			walked:      walkResult{hiddenDirs: hiddenAt(".Kino"), prunedIncomplete: true},
			rows:        indexedAt("Kino/Metropolis (1927).mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// The case the function exists for. Two rows under the one folder
			// are one directory in the result and in the warning's count.
			name: "a renamed top-level folder is protected once for every film under it",
			walked: walkResult{
				files:      walkedAt("Filme/Casablanca (1942).mp4"),
				hiddenDirs: hiddenAt(".Kino"),
			},
			rows: indexedAt(
				"Filme/Casablanca (1942).mp4",
				"Kino/Metropolis (1927).mp4",
				"Kino/Nosferatu (1922).mp4",
			),
			skipped:     skippedPrefixSet(),
			want:        []string{"Kino"},
			wantSkipped: []string{"Kino"},
		},
		{
			// "Dark" is plainly still there — season one has a file — and that
			// says nothing about season two. The deepest ancestor is weighed
			// first, so the active folder above it is never reached.
			name: "a renamed season inside a series that is still live is protected on its own",
			walked: walkResult{
				files:      walkedAt("Dark/Staffel 01/01 - Geheimnisse.mp4"),
				hiddenDirs: hiddenAt("Dark/.Staffel 02"),
			},
			rows: indexedAt(
				"Dark/Staffel 01/01 - Geheimnisse.mp4",
				"Dark/Staffel 02/01 - Anfänge und Enden.mp4",
			),
			skipped:     skippedPrefixSet(),
			want:        []string{"Dark/Staffel 02"},
			wantSkipped: []string{"Dark/Staffel 02"},
		},
		{
			// Renaming "Serien" hides everything below it, so neither
			// "Serien/Dark/Staffel 01" nor "Serien/Dark" has a sibling the
			// walk could have seen. The climb passes both and protects the
			// folder that was actually renamed, not the row's own parent.
			name:   "a folder renamed several levels above its rows is the one protected",
			walked: walkResult{hiddenDirs: hiddenAt(".Serien")},
			rows: indexedAt(
				"Serien/Dark/Staffel 01/01 - Geheimnisse.mp4",
				"Serien/Dark/Staffel 01/02 - Lügen.mp4",
			),
			skipped:     skippedPrefixSet(),
			want:        []string{"Serien"},
			wantSkipped: []string{"Serien"},
		},
		{
			// Two siblings on one chain. The first match settles the row:
			// everything below it is covered by prefix, so "Serien" is not
			// reported on the strength of a row "Serien/Dark" already keeps.
			name:        "the deepest renamed ancestor ends the climb",
			walked:      walkResult{hiddenDirs: hiddenAt("Serien/.Dark", ".Serien")},
			rows:        indexedAt("Serien/Dark/Staffel 01/01 - Geheimnisse.mp4"),
			skipped:     skippedPrefixSet(),
			want:        []string{"Serien/Dark"},
			wantSkipped: []string{"Serien/Dark"},
		},
		{
			// Season two is gone with no sibling of its own, so the climb
			// reaches "Dark" — which has a file under it. A folder with
			// content under its own name is not a rename, whatever
			// dot-prefixed twin sits beside it, and nothing above it is either.
			name: "a folder with a file still under it is not renamed, whatever sits beside it",
			walked: walkResult{
				files:      walkedAt("Dark/Staffel 01/01 - Geheimnisse.mp4"),
				hiddenDirs: hiddenAt(".Dark"),
			},
			rows:        indexedAt("Dark/Staffel 02/01 - Anfänge und Enden.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// The same folder, kept active by a path the walk could only
			// report: a finding is live evidence too.
			name: "a folder with only a finding under it is not renamed",
			walked: walkResult{
				findings:   []finding{{"Dark/Staffel 01/Notizen", ReasonNotRegularFile}},
				hiddenDirs: hiddenAt(".Dark"),
			},
			rows:        indexedAt("Dark/Staffel 02/01 - Anfänge und Enden.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// And by a file the walk saw and could not stat.
			name: "a folder with only a retained path under it is not renamed",
			walked: walkResult{
				retained:   []string{"Dark/Staffel 01/01 - Geheimnisse.mp4"},
				hiddenDirs: hiddenAt(".Dark"),
			},
			rows:        indexedAt("Dark/Staffel 02/01 - Anfänge und Enden.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// And by a subtree the walk found and could not finish. The
			// skipped prefix itself is "Dark/Staffel 03", which does not cover
			// "Dark", so only the activity it lends its parent stops the climb.
			name: "a folder with only a skipped subtree under it is not renamed",
			walked: walkResult{
				skipped:    []string{"Dark/Staffel 03"},
				hiddenDirs: hiddenAt(".Dark"),
			},
			rows:        indexedAt("Dark/Staffel 02/01 - Anfänge und Enden.mp4"),
			skipped:     skippedPrefixSet("Dark/Staffel 03"),
			want:        nil,
			wantSkipped: []string{"Dark/Staffel 03"},
		},
		{
			// walkResult.skipped's partial-batch case: some of "Serien" was
			// enumerated before its handle failed, so a hidden entry sits
			// below a skipped prefix. The rows are already protected by that
			// prefix and stay attributed to it, not counted as a rename.
			name: "a renamed folder below a subtree the walk skipped is left to that subtree",
			walked: walkResult{
				skipped:    []string{"Serien"},
				hiddenDirs: hiddenAt("Serien/.Dark"),
			},
			rows:        indexedAt("Serien/Dark/01 - Geheimnisse.mp4"),
			skipped:     skippedPrefixSet("Serien"),
			want:        nil,
			wantSkipped: []string{"Serien"},
		},
		{
			// The same exit on the path's own entry rather than on one above
			// it: the row's parent is the skipped prefix, exactly.
			name: "a folder that is itself a skipped subtree is left to it",
			walked: walkResult{
				skipped:    []string{"Serien/Dark"},
				hiddenDirs: hiddenAt("Serien/.Dark"),
			},
			rows:        indexedAt("Serien/Dark/01 - Geheimnisse.mp4"),
			skipped:     skippedPrefixSet("Serien/Dark"),
			want:        nil,
			wantSkipped: []string{"Serien/Dark"},
		},
		{
			// The set grows inside the loop, and the second row has to see
			// it. A household renamed "Kino" away and made a new, still empty
			// "Kino" holding one hidden folder: the first row protects "Kino",
			// and the second stops there instead of also reporting "Kino/B",
			// which that prefix already covers.
			name:   "a second row under a folder already protected adds nothing",
			walked: walkResult{hiddenDirs: hiddenAt(".Kino", "Kino/.B")},
			rows: indexedAt(
				"Kino/A/Metropolis (1927).mp4",
				"Kino/B/Nosferatu (1922).mp4",
			),
			skipped:     skippedPrefixSet(),
			want:        []string{"Kino"},
			wantSkipped: []string{"Kino"},
		},
		{
			// A path with no separator has no ancestor to weigh. The hidden
			// entry carries the file's own name dot-prefixed, so a climb that
			// began at the path itself would protect it.
			name:        "a film lying directly in the root has no folder to protect",
			walked:      walkResult{hiddenDirs: hiddenAt(".Casablanca (1942).mp4")},
			rows:        indexedAt("Casablanca (1942).mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			name:        "a folder whose name merely starts with a renamed one's is not protected",
			walked:      walkResult{hiddenDirs: hiddenAt("Serien/.Dark")},
			rows:        indexedAt("Serien/Darker/01 - Anfang.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			name:        "a folder whose name is merely the start of a renamed one's is not protected",
			walked:      walkResult{hiddenDirs: hiddenAt("Serien/.Darker")},
			rows:        indexedAt("Serien/Dark/01 - Geheimnisse.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// "Serien/Dark" was skipped; "Serien/Darker" was renamed. A bare
			// string prefix would hand the second to the first and report
			// nothing.
			name: "a skipped folder does not claim the renamed folder whose name merely starts with its own",
			walked: walkResult{
				skipped:    []string{"Serien/Dark"},
				hiddenDirs: hiddenAt("Serien/.Darker"),
			},
			rows:        indexedAt("Serien/Darker/01 - Anfang.mp4"),
			skipped:     skippedPrefixSet("Serien/Dark"),
			want:        []string{"Serien/Darker"},
			wantSkipped: []string{"Serien/Dark", "Serien/Darker"},
		},
		{
			name: "a live folder does not vouch for the renamed folder whose name merely starts with its own",
			walked: walkResult{
				files:      walkedAt("Serien/Dark/01 - Geheimnisse.mp4"),
				hiddenDirs: hiddenAt("Serien/.Darker"),
			},
			rows: indexedAt(
				"Serien/Dark/01 - Geheimnisse.mp4",
				"Serien/Darker/01 - Anfang.mp4",
			),
			skipped:     skippedPrefixSet(),
			want:        []string{"Serien/Darker"},
			wantSkipped: []string{"Serien/Darker"},
		},
		{
			// The sibling has to be in the same place, not merely carry the
			// same name: ".Dark" in the root and under "Filme" say nothing
			// about "Serien/Dark".
			name:        "a dot-prefixed folder of the same name in another place is not a rename",
			walked:      walkResult{hiddenDirs: hiddenAt(".Dark", "Filme/.Dark")},
			rows:        indexedAt("Serien/Dark/01 - Geheimnisse.mp4"),
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// Every input at its zero value, the nil set included: the call
			// has nothing to write, so it must not need a map to write to. A
			// write to the nil set would panic rather than fail an assertion.
			name:        "a root with nothing walked and nothing indexed protects nothing",
			walked:      walkResult{},
			rows:        nil,
			skipped:     nil,
			want:        nil,
			wantSkipped: nil,
		},
		{
			name:        "hidden directories over an empty index protect nothing",
			walked:      walkResult{hiddenDirs: hiddenAt(".Kino", ".Trashes")},
			rows:        nil,
			skipped:     skippedPrefixSet(),
			want:        nil,
			wantSkipped: nil,
		},
		{
			// Two renames in one root, one of them a level above its row's
			// parent, beside a subtree the walk skipped for a reason of its
			// own. The warning counts the two; the set keeps all three.
			name: "two renamed folders are each reported once, beside a subtree already skipped",
			walked: walkResult{
				files:      walkedAt("Filme/Casablanca (1942).mp4"),
				skipped:    []string{"Filme/Kaputt"},
				hiddenDirs: hiddenAt(".Kino", ".Musik", ".Trashes"),
			},
			rows: indexedAt(
				"Filme/Casablanca (1942).mp4",
				"Filme/Kaputt/M (1931).mp4",
				"Kino/Metropolis (1927).mp4",
				"Kino/Nosferatu (1922).mp4",
				"Musik/Konzert/Berlin (1987).mp4",
			),
			skipped:     skippedPrefixSet("Filme/Kaputt"),
			want:        []string{"Kino", "Musik"},
			wantSkipped: []string{"Filme/Kaputt", "Kino", "Musik"},
		},
		{
			// The function reads a row's path and nothing else about it, so a
			// row an earlier scan tombstoned names its folder like any other.
			name:   "a tombstoned row's renamed folder is protected like a live row's",
			walked: walkResult{hiddenDirs: hiddenAt(".Kino")},
			rows: []library.MediaFile{
				{LibraryID: renameTestLibrary.ID, RelativePath: "Kino/Metropolis (1927).mp4", DeletedAt: &deletedAt},
			},
			skipped:     skippedPrefixSet(),
			want:        []string{"Kino"},
			wantSkipped: []string{"Kino"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the findings returned, the skipped set's
			// contents after the call, the warnings logged, and
			// walked.hiddenDirs against its contents before the call.
			t.Parallel()

			var written bytes.Buffer
			s := &Scanner{logger: slog.New(slog.NewJSONHandler(&written, nil))}
			hiddenBefore := maps.Clone(tc.walked.hiddenDirs)

			got := (&rootPass{
				scanner: s, lib: renameTestLibrary, walked: tc.walked,
				index: rootIndex{files: tc.rows}, skippedSet: tc.skipped,
			}).protectRenamedDirs(t.Context())

			var want []finding
			for _, dir := range tc.want {
				want = append(want, finding{dir, ReasonDirectoryRenamed})
			}
			sorted := slices.SortedFunc(slices.Values(got), func(a, b finding) int {
				return strings.Compare(a.path, b.path)
			})
			if !slices.Equal(sorted, want) {
				t.Errorf("protectRenamedDirs() returned %v, want %v — a directory missing here is "+
					"reaped as deleted, and one too many is never reaped at all", sorted, want)
			}
			// scanRoot concatenates the result into the report, and a root that
			// protected nothing hands it nil rather than a slice it allocated.
			if len(tc.want) == 0 && got != nil {
				t.Errorf("protectRenamedDirs() returned the empty, non-nil %#v, want nil when "+
					"nothing was protected", got)
			}

			// The set is what removeVanished, planSeries and the empty-root
			// check read afterwards, so its contents are the protection itself.
			if after := sortedPrefixes(tc.skipped); !slices.Equal(after, tc.wantSkipped) {
				t.Errorf("the skipped set holds %v after the call, want %v — the call may only add "+
					"the directories it protected", after, tc.wantSkipped)
			}

			var wantWarnings []renameWarning
			if len(tc.want) > 0 {
				wantWarnings = []renameWarning{{
					Level:     "WARN",
					Library:   renameTestLibrary.Name,
					Protected: len(tc.want),
				}}
			}
			warnings := renameWarnings(t, &written)
			for i := range warnings {
				if !strings.HasPrefix(warnings[i].Message, renameWarningPrefix) {
					t.Errorf("logged %q, want only the line starting %q", warnings[i].Message, renameWarningPrefix)
				}
				// Checked by prefix above; cleared so the comparison below is
				// on everything else the record carries.
				warnings[i].Message = ""
			}
			if !slices.Equal(warnings, wantWarnings) {
				t.Errorf("logged %+v, want %+v — one line per root that protected anything, naming "+
					"the root and how many directories, and none otherwise", warnings, wantWarnings)
			}

			if !maps.Equal(tc.walked.hiddenDirs, hiddenBefore) {
				t.Errorf("walked.hiddenDirs holds %v after the call and %v before — it is the "+
					"walk's evidence, read here and never written",
					slices.Sorted(maps.Keys(tc.walked.hiddenDirs)), slices.Sorted(maps.Keys(hiddenBefore)))
			}
		})
	}
}
