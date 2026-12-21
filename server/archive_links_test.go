// Guard against links to the old repository's issues and pull requests
// (issue #14). On 2026-12-11 the old repository was renamed
// juthoff/Media-Player-archive and archived, and this one took over the name
// juthoff/Media-Player with its numbering restarted at #1. A link of the form
// `github.com/juthoff/Media-Player/issues/<n>` or `.../pull/<n>` with an old
// number therefore now points at the wrong item, or at nothing; it has to name
// `Media-Player-archive` instead, keeping the number. The old repository's
// numbers ran from #1 past #1600 and this one's are still below #1000, so a
// number at or above oldRepoFirstNumber can only be an old one; a lower one
// may be either.
//
// This file declares oldRepoLinks, the pure matcher, pins its contract and
// then runs it over every tracked file.
//
// The URLs below are assembled from thisRepo and archiveRepo at run time, so
// this file never holds a literal old link and does not flag itself.
//
// Scenarios for oldRepoLinks:
//  1. an old issue link inside a Markdown link — checks: the link alone, from
//     the host to the end of the number, without the closing paren
//  2. an old pull request link before a full stop — checks: the pull link
//     alone, without the full stop
//  3. the same number under Media-Player-archive — checks: no links
//  4. a new-repo link, issues/10 — checks: no links
//  5. issues/999, one below the floor — checks: no links
//  6. issues/1000, the floor itself — checks: the issues/1000 link
//  7. the issues/NN placeholder — checks: no links
//  8. two old links and a new one on one line — checks: both old links, in
//     the order they appear, and not the new one
//  9. an old link under http:// — checks: the link, matched by its host path
//  10. an old link with no scheme — checks: the link, matched by its host path
//  11. text with no links at all — checks: no links
//
// Scenarios for the repository scan:
//  1. every tracked text file, line by line — checks: no line holds an
//     oldRepoLinks match; each one is reported as `<path>:<line>: <link>`
//
// Out of scope: an old number below oldRepoFirstNumber, which looks exactly
// like a link to this repository (see TestNoTrackedFileLinksAnOldIssue).
package server_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// thisRepo is the host path of this repository, split so the source never
// holds a literal link the repository scan would flag.
const thisRepo = "github.com/juthoff/" + "Media-Player/"

// archiveRepo is the host path the old repository lives under since its
// rename.
const archiveRepo = "github.com/juthoff/" + "Media-Player-archive/"

// oldRepoFirstNumber is the lowest issue or pull request number oldRepoLinks
// treats as the old repository's. It sits above every number this repository
// has used so far, and has to be raised before this repository's own reach it
// (see TestNoTrackedFileLinksAnOldIssue). Raised from 100 when this
// repository's own numbers passed it (#109).
const oldRepoFirstNumber = 1000

// repoLink matches a link to an issue or pull request of this repository by
// its host path, capturing the number. The slash after Media-Player keeps
// Media-Player-archive links out, and a placeholder such as issues/NN has no
// digits to match.
var repoLink = regexp.MustCompile(`github\.com/juthoff/Media-Player/(?:issues|pull)/(\d+)`)

// oldRepoLinks returns, in order, every link in text to an issue or pull
// request of this repository numbered oldRepoFirstNumber or above: each one
// from the host to the last digit of the number, scheme left off. It returns
// nil when there is none. A number too long to parse is far above the floor
// and is reported too.
func oldRepoLinks(text string) []string {
	var links []string
	for _, m := range repoLink.FindAllStringSubmatch(text, -1) {
		n, err := strconv.Atoi(m[1])
		if err == nil && n < oldRepoFirstNumber {
			continue
		}
		links = append(links, m[0])
	}
	return links
}

// TestOldRepoLinks pins which links oldRepoLinks reports as pointing at the
// old repository. See the oldRepoLinks scenarios in the file header.
func TestOldRepoLinks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// text is the text handed to oldRepoLinks.
		text string
		// want is the expected links, in order; only its elements and length
		// are compared, so nil and empty are not distinguished.
		want []string
	}{
		{
			name: "old issue link inside a Markdown link",
			text: "See [#1555](https://" + thisRepo + "issues/" + "1555) for the history.",
			want: []string{thisRepo + "issues/" + "1555"},
		},
		{
			name: "old pull request link",
			text: "Landed in https://" + thisRepo + "pull/" + "1610.",
			want: []string{thisRepo + "pull/" + "1610"},
		},
		{
			name: "archive link is not reported",
			text: "See https://" + archiveRepo + "issues/" + "1555 instead.",
			want: nil,
		},
		{
			name: "new-repo issue link is not reported",
			text: "Tracked in https://" + thisRepo + "issues/" + "10.",
			want: nil,
		},
		{
			name: "number one below the floor is not reported",
			text: "https://" + thisRepo + "issues/" + "999",
			want: nil,
		},
		{
			name: "number at the floor is reported",
			text: "https://" + thisRepo + "issues/" + "1000",
			want: []string{thisRepo + "issues/" + "1000"},
		},
		{
			name: "NN placeholder is not reported",
			text: "Link it as https://" + thisRepo + "issues/NN.",
			want: nil,
		},
		{
			name: "two old links and a new one on one line",
			text: "https://" + thisRepo + "issues/" + "1555 then https://" + thisRepo + "issues/" + "10 then https://" + thisRepo + "pull/" + "1610",
			want: []string{thisRepo + "issues/" + "1555", thisRepo + "pull/" + "1610"},
		},
		{
			name: "old link under http scheme",
			text: "<http://" + thisRepo + "issues/" + "1555>",
			want: []string{thisRepo + "issues/" + "1555"},
		},
		{
			name: "old link with no scheme",
			text: "see " + thisRepo + "pull/" + "1610 for details",
			want: []string{thisRepo + "pull/" + "1610"},
		},
		{
			name: "text with no links",
			text: "Nothing to see here, not even issue #1555.",
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := oldRepoLinks(tc.text)
			// Attributes checked: the links' text, their order and their count
			if !slices.Equal(got, tc.want) {
				t.Errorf("oldRepoLinks(%q) = %q (len %d), want %q (len %d)", tc.text, got, len(got), tc.want, len(tc.want))
			}
		})
	}
}

// TestNoTrackedFileLinksAnOldIssue fails for every line of a tracked text file
// holding an oldRepoLinks match, reported as `<path>:<line>: <link>`. Binary
// files, recognised by a NUL byte, are skipped; a tracked file that cannot be
// read fails the test. The test skips when the module has no surrounding
// repository (see makefileRoot) or git cannot list it.
//
// INVARIANT: an old number below oldRepoFirstNumber, such as old #8, cannot be
// told apart from a link to this repository's own #8, so it passes unnoticed.
// The old repository had such links too (#8 to #99, about thirty of them when
// #14 repointed them); each was checked by hand against this repository's own
// numbers, and a new link below the floor still needs that check. When the
// floor was raised from 100 to 1000 (#109) no tracked file held a link from
// 100 to 999, since the scan at 100 had passed.
// The floor holds only while this repository's own numbers stay below it, and
// must be raised before its issues and pull requests reach #1000.
func TestNoTrackedFileLinksAnOldIssue(t *testing.T) {
	t.Parallel()

	root := makefileRoot(t)
	out, err := exec.CommandContext(t.Context(), "git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("skipping: git ls-files in %s: %v", root, err)
	}

	found := 0
	for rel := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("read %s: %v", rel, err)
			continue
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, link := range oldRepoLinks(line) {
				// Attributes checked: path, line number and link of each match
				t.Errorf("%s:%d: %s", rel, i+1, link)
				found++
			}
		}
	}
	if found > 0 {
		t.Errorf("%d link(s) above point at old issue or pull request numbers (#%d and up) under %s, "+
			"which only the archived repository has used; link %s… instead, keeping the number",
			found, oldRepoFirstNumber, thisRepo, archiveRepo)
	}
}
