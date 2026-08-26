// Tests for underSkippedSubtree, the match removeVanished consults before it
// deletes the index entry of a file this run's walk did not find.
//
// Package scanner, not scanner_test, and for the reason walk_internal_test.go
// gives about its own subject. underSkippedSubtree is unexported, and from
// outside the package it is reachable only through a full scan of a root
// holding a subtree the walk cannot open or refuses to descend into.
// status_test.go drives exactly that, end to end, because the claim that a
// skipped subtree's rows survive a real reconciliation is worth making against
// the real index. What a scan cannot state cheaply is the shape of the match
// itself: a scan proves one prefix protects one row, and would pass unchanged
// against a bare strings.HasPrefix — which is the one implementation this
// function must not be, because "Serien" would then protect "Serienschau.mp4"
// and a film the household really did delete would stay on the shelf for ever.
//
// What the subject is, in one sentence, since every row below turns on it: a
// path is protected when it is one of the skipped prefixes or lies below one of
// them at a path-segment boundary — never when it merely begins with the same
// bytes. The implementation gets there by walking the path's own ancestor
// directories and looking each up in the set, rather than by scanning the set,
// which is what makes it a segment match without splicing a separator onto
// every candidate and what bounds it by nesting depth rather than by how many
// subtrees were skipped.
//
// Every path in the table is the shape relativeTo really produces: cleaned,
// slash-separated, relative to the root, and never "." or a parent segment.
// That precondition is the caller's, and rows that violated it would be
// asserting behaviour the function is not required to have.
//
// Scenarios — one table, twelve rows, each named for the household-visible
// consequence of getting it wrong:
//  1. every case in the table — checks: the bool underSkippedSubtree returns
//     for each (path, skipped) pair, and that the call left the skipped set's
//     own length unchanged
//
// Out of scope:
//   - Which paths ever reach this function, and what the caller does with the
//     answer. That is removeVanished's, and status_test.go's scenarios 10 to 15
//     drive it against a real index.
//   - Path separators other than "/". relativeTo runs filepath.ToSlash over
//     every path before it is stored or compared, so a backslash reaching here
//     would already be a bug one layer up.
package scanner

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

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
