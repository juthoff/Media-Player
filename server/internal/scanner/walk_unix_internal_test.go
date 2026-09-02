//go:build unix

// Tests for what walkRoot does about a symbolic link, in the two places its own
// bounds decide whether the walk ever gets to say there was one: a link
// standing where the library root itself should be, and a link inside a root
// whose ordinary volume has all but spent the walk's budgets.
//
// A separate file, and build-tagged, because staging any of this needs
// os.Symlink — the same reason substitution_unix_test.go is tagged. Package
// scanner all the same, not scanner_test: walkRoot, errRootUnreadable,
// maxWalkedFiles, maxWalkedBytes and maxWalkedIrregular are all unexported, and
// see walk_internal_test.go's header for the rest of that reasoning and for the
// helpers this file borrows.
//
// Why the root's own case is worth a file rather than a row in
// walk_internal_test.go's failure table. The walk checks what an entry *is* from
// the dirent, never following a link it finds inside the root — but nothing it
// finds inside the root is the root. os.Open follows symbolic links, so the one
// directory the walk opens by name rather than by discovery was, for exactly as
// long as it took to notice, whatever the link pointed at. A library root is
// operator-configured and not attacker-chosen, but the share it points at is
// writable by every device on the mount, and replacing the root's own directory
// with a link to a private share — or to "/" — costs whoever can already write
// there nothing at all. What they would get back is a server that indexes the
// target and then range-serves it to anyone the household has paired.
//
// Why the walk's bounds are worth seven scenarios more, and why they are here
// rather than beside the two budgets they are about. A symbolic link found
// inside a root is reported rather than refused, and the ReasonNotRegularFile
// finding it earns is the only signal this package ever produces that a root
// escape was attempted at all — internal/streaming's own containment is
// untouched by any of this, but a finding nobody ever sees is a real loss to a
// household trying to notice a device on their own share doing something it
// should not. That finding's classification used to be gated behind
// maxWalkedFiles and maxWalkedBytes exactly like an ordinary file's, which cost
// it two different ways: a flood of irregular entries could exhaust either
// budget on its own, and the one entry landing exactly where either budget ran
// out lost its classification to nothing but that coincidence.
// maxWalkedIrregular fixes both, but not identically on each axis. Against
// maxWalkedBytes a link is exempt outright — its path bytes are never charged
// there at all, matching scenario 28. Against maxWalkedFiles a link is exempt
// only from being gated, not from being counted: its classification is decided
// before this walk ever consults that budget, but it still spends one of that
// budget's slots afterward, the same as any other entry — scenario 26 is built
// to that arithmetic rather than around it, because exempting a link from
// maxWalkedFiles entirely would let an unbounded flood of them run the walk
// forever instead of merely stop being reported past maxWalkedIrregular; see
// that constant's own doc for why memory and wall-clock time need different
// answers here. Scenarios 31 and 32 are where that slot is shown to be spent at
// all, which no fixture holding a single link can state: one slot either way is
// invisible against a budget of two hundred thousand, so the charge is only
// observable where it terminates a walk — a root of nothing but links, walked to
// its end at exactly the budget and stopped one link later.
// Scenarios 29 and 30 are the bound that decoupling the
// reporting decision needed of its own, since a reporting decision that spent
// neither budget would otherwise be an unbounded way to grow one root's report.
//
// What none of that fixes, and what scenario 27 pins as the accepted state
// rather than as a defect: ordinary file and path-byte volume *ahead* of an
// irregular entry can still exhaust maxWalkedFiles or maxWalkedBytes before the
// walk ever reaches it, precisely as before maxWalkedIrregular existed. This
// bound only ever helps an entry the walk gets to; it cannot make the walk get
// to one sooner, so #231 stays open past all of this. See maxWalkedIrregular's
// own "What this does not fix" paragraph and doc.go's "Known and accepted
// limits" for the fuller accounting.
//
// The shape of maxWalkedIrregular's own response is the other thing worth
// stating once here, because scenario 30 is easy to misread without it. It is
// not a third whole-root bound: it takes maxWalkDepth's asymmetry rather than
// the other two budgets', for the same reason maxWalkDepth does. A few thousand
// ln -s calls is not the genuine accumulation of volume that says a root has
// outgrown this server, so tripping it must not stop the walk — past the bound
// the walk simply stops adding a ReasonNotRegularFile finding per further
// irregular entry, writes one aggregate WARN line at its end saying how many it
// found, and otherwise continues exactly as if the bound were not there.
// walkResult.truncated stays false, no ReasonWalkTruncated finding is raised,
// and the removal pass and the empty-root refusal both still run. A test that
// asserted a truncation here would be asserting the design this one deliberately
// does not have.
//
// Scenarios 31 and 32 do end in a truncation over a root of nothing but links,
// and that is not a counter-example to the paragraph above but the other half of
// it. What stops the walk there is maxWalkedFiles, spent one slot per link after
// each one's classification was already decided, and the record it writes names
// a cause and a visited count. maxWalkedIrregular's own aggregate line never
// does — telling those two records apart is exactly what scenario 30 and
// scenario 31 do on the same fixture shape, and it is the difference between an
// operator reading "this root holds more links than I will list" and one reading
// "this root is larger than I will walk".
//
// Nothing here is parallel, for the reason nothing in walk_internal_test.go is:
// two of the fixtures are built to a whole-root bound, which is a constant, so
// no smaller tree can state the boundary at all.
//
// Scenarios:
//  15. a library root that is a symbolic link is refused rather than followed —
//     checks: the error against errRootUnreadable, every field of the returned
//     walkResult, the number of log records and the message the one of them
//     carries, and that neither the link, its target, nor the name of the file
//     behind it is rendered anywhere in the log
//  26. a link at the last entry the count budget allows is still classified —
//     checks: walkResult.truncated, the absence of any ReasonWalkTruncated
//     finding, len(walkResult.findings) with the reason and path of the one of
//     them, len(walkResult.files), and the number of log records
//  27. one directory more, and reaching the link at all stops being the walk's
//     to promise — checks: walkResult.truncated, the number of
//     ReasonWalkTruncated findings and the path the one of them carries, the
//     announcement's cause, limit, visited, pathBytes and irregular attributes,
//     and the path of every ReasonNotRegularFile finding against the one path
//     the fixture holds
//  28. a link at the last path byte the byte budget allows is still classified —
//     checks: walkResult.truncated, the absence of any ReasonWalkTruncated
//     finding, len(walkResult.findings), the reason and path of the one
//     ReasonNotRegularFile among them, len(walkResult.files), and the number of
//     log records
//  29. a root of exactly maxWalkedIrregular links reports every one of them —
//     checks: walkResult.truncated, the absence of any ReasonWalkTruncated
//     finding, len(walkResult.findings), the reason each of them carries, the
//     absence of any ReasonIrregularEntriesTruncated finding, the number of
//     distinct paths among them, len(walkResult.files) with the relPath of the
//     one of them, and the number of log records
//  30. one irregular entry more goes unreported without stopping the walk —
//     checks: walkResult.truncated (false), the absence of any
//     ReasonWalkTruncated finding, len(walkResult.findings), the reason each of
//     them carries, the one ReasonIrregularEntriesTruncated finding and that it
//     carries no path, the number of distinct paths among them,
//     len(walkResult.files), the number of log records, and the one record's
//     Level, Message, library, irregular and limit
//  31. a root of nothing but irregular entries is walked to its end at exactly
//     the entry budget — checks: walkResult.truncated (false), the absence of
//     any ReasonWalkTruncated finding, len(walkResult.findings) against the
//     findings cap rather than the entry budget, the reason each of them
//     carries, the one ReasonIrregularEntriesTruncated finding and that it
//     carries no path, the number of distinct paths among them,
//     len(walkResult.files), the number of log records, and the one record's
//     Message, irregular, limit and cause
//  32. a flood of irregular entries alone eventually truncates the walk —
//     checks: walkResult.truncated (true), the number of ReasonWalkTruncated
//     findings and the path the one of them carries, len(walkResult.findings)
//     and the number of ReasonNotRegularFile findings among them, the
//     announcement's cause, limit, visited, pathBytes and irregular attributes,
//     and the number of log records
//
// Out of scope:
//   - A device node, a socket or a named pipe. Each reaches the identical branch
//     on the identical dirent-type test a symbolic link does, so a fixture of
//     them would restate the mechanism rather than test it, and staging one
//     needs syscall.Mkfifo and a full scan — substitution_unix_test.go's, which
//     owns them end to end. A named pipe put where the walk had already read a
//     directory is not that entry at all and never reaches this branch:
//     scenario 34, in walk_root_confinement_unix_test.go, is the one that opens
//     one.
//   - A dot-named symbolic link, which the walk reports rather than drops
//     because what an entry is outranks what it is called. That is an ordering
//     claim about the classification itself and substitution_unix_test.go's to
//     make, not a bound's.
//   - A link pointing at "/" specifically. It takes the same branch as any other
//     link and reaches it before anything is opened, and a test that walked the
//     whole machine if the guard ever regressed would be a worse way to find
//     that out than the one below.
//   - Forcing scenario 27's residual to fire on every run. Which of a
//     directory's entries the walk reaches before a bound trips is the
//     filesystem's business and no fixture can settle it — see that scenario's
//     own comment for what is asserted instead.
//   - Which particular link goes unreported once maxWalkedIrregular is spent.
//     Every link of scenario 30's fixture is the same shape deliberately, so
//     the count is exact whichever one the walk met last; naming it would be
//     naming an order walkRoot's own doc disclaims.
//   - Watching the non-terminating mutant fail to terminate. A test cannot wait
//     out a walk that never ends, and a fixture large enough to make one
//     conspicuous would be one no CI run could afford either. Scenario 32
//     states the same guarantee positively instead: the walk does stop, at
//     exactly the entry the arithmetic predicts, having classified that entry
//     before it charged it — which is what the alternative could not do.
//   - What a scan then does with any of these findings. The report-level half of
//     the same issue is #222's and status_test.go's; this file stops at whether
//     the finding exists to be reported.
package scanner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// linkTargetName is the file every symbolic link in this file points at: a real,
// playable film in a directory nobody configured, and the thing that must never
// end up indexed under a path inside a library root.
const linkTargetName = "Geheim.mp4"

// linkTarget writes that file and returns its absolute path.
//
// Outside the root deliberately. A link that led back inside would be classified
// on exactly the same evidence — the walk reads the dirent's type and never asks
// where the link goes — but then a walk that had followed it would look the same
// as one that had not, and "no file was indexed" would prove nothing.
func linkTarget(t *testing.T) string {
	t.Helper()

	target := filepath.Join(t.TempDir(), linkTargetName)
	if err := os.WriteFile(target, []byte(depthMediaBody), 0o644); err != nil {
		t.Fatalf("writing the file behind the link: %v", err)
	}
	return target
}

// mustSymlink stages one symbolic link, failing the test if the platform
// refuses it.
func mustSymlink(t *testing.T, target, link string) {
	t.Helper()

	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("staging the symbolic link %q: %v", filepath.Base(link), err)
	}
}

// notRegularFindings returns every finding naming an entry the walk classified
// as something other than an ordinary file — the one signal this package
// produces about an attempted root escape, and the thing #231 was about the walk
// failing to produce at all.
func notRegularFindings(result walkResult) []finding {
	var links []finding
	for _, item := range result.findings {
		if item.reason == ReasonNotRegularFile {
			links = append(links, item)
		}
	}
	return links
}

// TestWalkRefusesASymbolicLinkAsARoot covers the guard on the one directory the
// walk opens by name. See scenario 15 in this file's header.
//
// Not parallel, for the reason nothing in walk_internal_test.go is.
func TestWalkRefusesASymbolicLinkAsARoot(t *testing.T) {
	// Attributes checked: errors.Is(err, errRootUnreadable), every field of the
	// returned walkResult, the number of log records and their Message, Level
	// and library, and that no record renders the link, its target or the file
	// behind it.

	// A real, playable film in a directory nobody configured — the thing that
	// must never be indexed. Named so that the assertion on the log can look for
	// it by name as well as by path: a walk that followed the link would have
	// this file in walkResult.files, and a scan behind it would put "Geheim" on
	// the household's shelf and serve it to every paired device.
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, linkTargetName), []byte("0123456789ab"), 0o644); err != nil {
		t.Fatalf("writing the file behind the link: %v", err)
	}

	root := filepath.Join(t.TempDir(), "Filme")
	mustSymlink(t, target, root)

	s, lib, written := walkFixture(t, root)
	result, err := s.walkRoot(t.Context(), lib)

	// Refused the same way an unreadable directory is, and deliberately so: both
	// mean the walk cannot say what is under this root, and the caller's
	// response to either has to be to leave the root's rows exactly as they
	// were. A distinct error would be a distinct branch for scanRoot to get
	// right, for no gain the household could name.
	if !errors.Is(err, errRootUnreadable) {
		t.Fatalf("walkRoot() over a symlinked root = %v, want an error matching errRootUnreadable "+
			"— os.Open follows a link, so without a check of its own the walk would open, index "+
			"and later serve whatever the link points at", err)
	}
	checkNothingWalked(t, result, "nothing behind a link standing where the root should be is "+
		"opened, walked or indexed, so there is nothing to return")

	records := budgetLog(t, written)
	if len(records) != 1 {
		t.Fatalf("the walk wrote %d log records, want exactly 1 naming why it gave up", len(records))
	}
	if want := "a library root could not be read"; records[0].Message != want {
		t.Errorf("the walk logged %q, want %q — this is the root's own guard rather than a "+
			"directory below it failing, and the two are worth telling apart",
			records[0].Message, want)
	}
	if records[0].Level != "WARN" {
		t.Errorf("the refusal was logged at %q, want WARN — a root that cannot be trusted is not "+
			"ordinary progress", records[0].Level)
	}
	if records[0].Library != lib.Name {
		t.Errorf("the refusal names the library %q, want %q", records[0].Library, lib.Name)
	}

	// The same rule every other record in this package is held to, and it has
	// one more thing to catch here: a log that rendered the link's target would
	// disclose the very path the household was not supposed to be able to reach.
	for _, hidden := range []string{root, target, linkTargetName} {
		if strings.Contains(records[0].Raw, hidden) {
			t.Errorf("the log record %q renders %q — the configured library name is what "+
				"identifies a root, and where a link pointed is not the server's to publish",
				records[0].Raw, hidden)
		}
	}
}

// The shape of the entry-budget fixture: a root holding two directories, one of
// them a flood of empty subdirectories large enough to spend the whole entry
// budget, the other a single symbolic link.
//
// Two children rather than one flat listing, and that is the whole of what makes
// scenario 27 reachable. A directory costs one maxWalkedFiles slot to open and
// its subtree costs whatever it holds, so a flood laid out beside the link as
// siblings would leave exactly one entry of two hundred thousand unopened when
// the bound tripped — and the odds of that one being the link's own directory
// are one in two hundred thousand. Put the flood behind a directory of its own
// and the whole budget is spent inside that subtree, so whichever of the root's
// two children the filesystem hands back first decides whether the walk ever
// returns to the other. That is still not a promise — see scenario 27 — but it
// is a fixture where the residual is genuinely reachable rather than a
// formality.
const (
	// entryFloodDir holds the empty subdirectories that spend the budget.
	entryFloodDir = "Archiv"
	// entryGateDir is the root's other child, and the directory the link sits
	// behind. Everything scenario 27 is about turns on this one being opened or
	// not.
	entryGateDir = "Ausfahrt"
	// entryLinkName is the link itself. It carries an extension this server
	// indexes, which is not decoration: the walk classifies what an entry is
	// before it ever asks what its name ends in, so a link named this way is
	// reported as a link rather than probed as a film.
	entryLinkName = "Woanders.mp4"
	// entryFloodDirs is how many empty subdirectories lie inside entryFloodDir:
	// the remainder of the budget once the root itself, the flood directory and
	// the gate have each taken the one slot a directory costs, and the link
	// itself has taken its own — a link is classified ahead of maxWalkedFiles,
	// never gated by it, but it still spends one of this budget's slots once
	// that classification is decided, the same as any other entry does.
	entryFloodDirs = maxWalkedFiles - 4
)

// entryLinkPath is the link's relative path below the root, which is what its
// finding has to carry: a base name alone would name nothing the household could
// find, and the report is served with these paths in it.
const entryLinkPath = entryGateDir + "/" + entryLinkName

// buildEntryBudgetFlood writes a root holding exactly maxWalkedFiles counted
// entries — itself, the two directories above, entryFloodDirs empty ones
// inside the first, and the one symbolic link, which spends a slot of this
// same budget too, just never gated by it: the walk decides whether to
// classify the link before maxWalkedFiles ever sees this entry, and only
// charges the budget once that decision is already made.
//
// The gate and its link are created before the flood so that a filesystem
// handing entries back in creation order does the least convenient thing for
// scenario 27 rather than the most: it is the arrangement under which the link
// is found before the budget runs out, so a scenario that still passes has not
// passed by accident of ordering.
func buildEntryBudgetFlood(t *testing.T, root string) {
	t.Helper()

	if entryFloodDirs < 0 {
		t.Fatalf("the fixture's fixed parts already spend more than the %d-entry budget — "+
			"maxWalkedFiles has been retuned below what this tree can express", maxWalkedFiles)
	}

	gate := filepath.Join(root, entryGateDir)
	mustMkdirAll(t, gate)
	mustSymlink(t, linkTarget(t), filepath.Join(gate, entryLinkName))

	flood := filepath.Join(root, entryFloodDir)
	mustMkdirAll(t, flood)
	for i := range entryFloodDirs {
		if err := os.Mkdir(filepath.Join(flood, entryFloodName(i)), 0o755); err != nil {
			t.Fatalf("creating subdirectory %d of %d of the entry-budget flood: %v",
				i, entryFloodDirs, err)
		}
	}
}

// entryFloodName is the nth directory of that flood. Zero-padded so every one of
// them is the same length, which keeps the fixture's own path bytes a fixed cost
// the scenarios can reason about rather than one that drifts with the count.
func entryFloodName(n int) string {
	return fmt.Sprintf("d-%07d", n)
}

// TestWalkClassifiesAnIrregularEntryAheadOfTheEntryBudget covers the half of
// #231 that maxWalkedFiles used to own: that a symbolic link's own
// classification is decided before maxWalkedFiles ever gates it, so it cannot
// be lost to nothing but the coincidence of landing on the budget's own cut.
// It still spends one of that budget's slots afterward — see scenario 32 below,
// which is where that charge is proved to happen at all, and maxWalkedIrregular's
// own doc for why it has to. What this test's own fixture cannot say is exactly
// that: one link's slot is invisible against a two-hundred-thousand-entry
// budget, so the charge only becomes observable at the point it ends a walk over
// a root made of nothing else. See scenarios 26 and 27 in this file's header.
//
// Not parallel, and neither are the scenarios: they share one two-hundred
// thousand directory tree and the fixture is mutated between the first and the
// second, the arrangement every fixture of this scale in walk_internal_test.go
// uses. A tree built to a constant cannot be made smaller, and running two of
// them at once would double the peak inode count for nothing.
func TestWalkClassifiesAnIrregularEntryAheadOfTheEntryBudget(t *testing.T) {
	root := t.TempDir()
	buildEntryBudgetFlood(t, root)

	t.Run("a link at the last entry the count budget allows is still classified", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.findings) with the reason
		// and path of the one of them, len(walkResult.files), and the number of
		// log records.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The falsifier, and the whole of #231 in one assertion. This tree holds
		// exactly maxWalkedFiles entries the walk counts, the link included: what
		// the fix buys is not exemption from that count but exemption from being
		// gated by it — the link's own classification is decided before
		// maxWalkedFiles ever sees this entry, so a walk that instead gated the
		// decision on surviving that check first would be the one to fail here,
		// on the very last entry the budget allows.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree of exactly %d counted entries, the "+
				"link included — the link's own classification is decided before maxWalkedFiles "+
				"ever sees this entry, so a walk that instead gated that decision on surviving "+
				"the check first, rather than merely charging the entry afterward, is the one "+
				"that would fail here", maxWalkedFiles)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}

		// Exact, because this tree holds nothing else that could be reported:
		// every other entry in it is a directory, and a directory the walk
		// descends into earns no finding at all.
		if len(result.findings) != 1 {
			t.Fatalf("the walk recorded %d findings, want exactly 1 — every entry of this tree "+
				"except the one link is a directory the walk walks into and reports nothing about",
				len(result.findings))
		}
		if result.findings[0].reason != ReasonNotRegularFile {
			t.Errorf("the finding reads %q, want %q — a symbolic link is the one entry a root "+
				"escape has to be, and this reason is the only account of one this package gives",
				result.findings[0].reason, ReasonNotRegularFile)
		}
		if result.findings[0].path != entryLinkPath {
			t.Errorf("the finding's path = %q, want %q — the whole relative path below the root, "+
				"slash-separated: the household is served this string and a base name would name "+
				"nothing they could go and look at", result.findings[0].path, entryLinkPath)
		}

		// Nothing behind the link was followed, which is the other half of what
		// the classification buys: the film on the other end lives in a directory
		// nobody configured, and a walk that had followed the link would have it
		// here under an in-root path.
		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — the only playable file this "+
				"fixture owns lies outside the root, behind a link the walk classifies rather "+
				"than follows", len(result.files))
		}
		if records := budgetLog(t, written); len(records) != 0 {
			t.Errorf("the walk wrote %d log records over a root that fits, want none — the "+
				"warning is what announces a cut, and nothing was cut", len(records))
		}
	})

	// One directory more, and the tree is past the entry bound. Added between the
	// scenarios rather than built as a second tree, for the reason every paired
	// fixture in walk_internal_test.go is: the pair is the assertion.
	mustMkdirAll(t, filepath.Join(root, entryFloodDir, entryFloodName(entryFloodDirs)))

	t.Run("one directory more, and reaching the link stops being the walk's to promise", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings and the path the one of them carries, the
		// announcement's cause, limit, visited, pathBytes and irregular
		// attributes, and the path of every ReasonNotRegularFile finding.
		//
		// This is the part maxWalkedIrregular deliberately does not fix, pinned
		// down here so that a future reader does not mistake it for a bug and a
		// future change does not quietly turn it into one. The bound helps an
		// irregular entry the walk reaches; it cannot make the walk reach one
		// sooner, so ordinary volume ahead of a link can still spend
		// maxWalkedFiles or maxWalkedBytes before the walk gets there — exactly
		// as it could before the bound existed, which is why #231 stays open
		// past it. maxWalkedIrregular's own "What this does not fix" paragraph
		// and doc.go's "Known and accepted limits" both say so.
		//
		// This fixture is that gap in its cheapest form: a directory costs one
		// maxWalkedFiles slot to open, because nothing inside it can be seen
		// without opening it, so a flood of directories alone can exhaust the
		// entry budget with a link still sitting unvisited behind one of them.
		// Exempting directory opens too would let an unbounded tree of
		// subdirectories run the walk forever, which is the exact risk
		// maxWalkedFiles exists to close, for a benefit that only helps against
		// an attack — hundreds of thousands of directories — already
		// conspicuous in the warning below.
		//
		// What cannot be asserted, and why the finding is checked as a set rather
		// than as an absence: the walk visits a directory's entries in whatever
		// order the filesystem returns them, so whether it descends into the
		// flood or into the gate first is not this test's to decide. Descend into
		// the flood first and the budget is gone before the gate is ever opened,
		// which is the residual firing; descend into the gate first and the link
		// is classified and the flood truncates afterwards. Both are correct, and
		// forcing either would mean asserting an ordering walkRoot's own doc
		// disclaims. So what is stated is everything that holds whichever way it
		// went — that the walk stopped, that directory opens alone are what
		// stopped it, and that not one entry of this root spent a path byte or an
		// entry slot it should not have.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a tree of %d counted entries against a "+
				"bound of %d — a directory has to keep costing a slot to open, or an unbounded "+
				"tree of subdirectories never trips the bound at all", maxWalkedFiles+1, maxWalkedFiles)
		}

		truncations := truncationFindings(result)
		if len(truncations) != 1 {
			t.Fatalf("the walk recorded %d truncation findings, want exactly 1 — two of them carry "+
				"the same empty path and would collide inside ReplaceForLibrary's transaction",
				len(truncations))
		}
		if truncations[0].path != "" {
			t.Errorf("the truncation finding's path = %q, want empty — no single entry is "+
				"responsible for a root that was simply too large", truncations[0].path)
		}

		record := announcement(t, written, lib.Path)
		if record.Cause != "entries" {
			t.Errorf("the truncation reports cause %q, want %q — this root holds no file at all "+
				"and spells no path bytes, so the only thing it can have run out of is the count "+
				"of entries it opened", record.Cause, "entries")
		}
		if record.Limit != maxWalkedFiles {
			t.Errorf("the truncation reports a limit of %d, want %d", record.Limit, maxWalkedFiles)
		}
		// The two numbers that say the byte exemption is real rather than merely
		// untested. This root's directories, its link and its one entry over the
		// bound add up to exactly maxWalkedFiles+1 counted entries regardless of
		// which order the walk visits them in — the link now costs a slot the
		// same as any of them, so the total is fixed whether or not it was ever
		// reached — which is why Visited lands on that number either way, while
		// PathBytes stays at zero: a directory the walk descends into has no
		// relative path computed for it, and a symbolic link's path is never
		// charged here at all, whichever of the two scenarios below the walk's
		// own order happened to produce.
		if record.Visited != maxWalkedFiles+1 {
			t.Errorf("the truncation reports %d entries visited, want %d — every entry of this "+
				"root, the link included, costs exactly one slot, and this root holds exactly that "+
				"many", record.Visited, maxWalkedFiles+1)
		}
		if record.PathBytes != 0 {
			t.Errorf("the truncation reports %d path bytes spent, want 0 — a directory the walk "+
				"descends into has no relative path computed for it and a symbolic link's is "+
				"never charged against this budget at all, so nothing in this root can have billed "+
				"the byte budget", record.PathBytes)
		}

		// The residual itself, stated as the two shapes the filesystem's own
		// ordering allows and no more. Whichever it was, nothing but this
		// fixture's one link can ever be reported as an irregular entry, and the
		// counter on the record has to agree with what the report holds.
		links := notRegularFindings(result)
		switch len(links) {
		case 0:
			// The flood was descended into first, so the entry budget was gone
			// before the gate directory was ever opened. This is the accepted
			// residual: the link is real, the walk never reached it, and the
			// truncation warning above is the only thing the household gets.
		case 1:
			// The gate was descended into first, so the link was classified —
			// its own reporting decision never gated by either budget, though
			// it still spent its own maxWalkedFiles slot afterward — and the
			// flood truncated the walk once that budget ran out regardless.
			if links[0].path != entryLinkPath {
				t.Errorf("the walk reported %q as a non-regular entry, want %q — this root holds "+
					"exactly one link and nothing else that could earn the reason",
					links[0].path, entryLinkPath)
			}
		default:
			t.Errorf("the walk recorded %d non-regular findings, want 0 or 1 — this fixture holds "+
				"exactly one symbolic link, so a second is an entry reported twice", len(links))
		}
		if record.Irregular != len(links) {
			t.Errorf("the truncation reports %d irregular entries classified while the report "+
				"holds %d — the counter is what an operator reads instead of counting the "+
				"report, so the two cannot disagree", record.Irregular, len(links))
		}
	})
}

// TestWalkClassifiesAnIrregularEntryAheadOfThePathByteBudget covers the other
// half of #231: that a symbolic link's own relative path is charged against
// maxWalkedIrregular rather than maxWalkedBytes, so a root already at the byte
// bound can still afford to say there was a link in it. See scenario 28 in this
// file's header.
//
// Not parallel, for the reason TestWalkBudgetBoundsPathBytes is not: it builds a
// fixture of tens of thousands of long-named entries, and the package already
// carries three larger ones.
//
// The fixture is TestWalkBudgetBoundsPathBytes' own, built the same way from the
// same helpers and stopped one file short of its overflow, with a link standing
// in that last file's place. That reuse is the point rather than a convenience:
// the link's path is exactly the charge that used to tip the bound, so this
// scenario states the exemption at the boundary the other test states the bound
// at, and the two cannot drift apart while they share the arithmetic.
func TestWalkClassifiesAnIrregularEntryAheadOfThePathByteBudget(t *testing.T) {
	// Attributes checked: walkResult.truncated, the number of ReasonWalkTruncated
	// findings, len(walkResult.findings), the reason and path of the one
	// ReasonNotRegularFile among them, len(walkResult.files), and the number of
	// log records.
	root := t.TempDir()
	prefix := buildDeepTree(t, root)

	// What one path of this fixture costs against the byte budget, taken from a
	// path it will really write rather than from arithmetic that could drift from
	// it. Every entry costs exactly this, the link included, which is what makes
	// the counts below independent of the order the walk meets them in.
	perPath := len(deepFilePath(t, prefix, 0))
	// The entry that trips the bound is the one whose charge takes the total past
	// it, so this many is the smallest number that truncates and one fewer is the
	// largest that does not.
	overflowAt := maxWalkedBytes/perPath + 1

	// The claim that makes this a scenario about the byte budget at all. The
	// bounds are constants chosen independently, against different costs, and a
	// retuning that let the entry count trip first would leave every assertion
	// below passing for the wrong reason.
	if entries := overflowAt + budgetDeepDepth + 1; entries >= maxWalkedFiles {
		t.Fatalf("crossing the %d-byte budget at %d bytes a path takes %d entries, which is past "+
			"the %d-entry budget — the entry count would stop this walk first and the byte bound "+
			"would never be reached", maxWalkedBytes, perPath, entries, maxWalkedFiles)
	}

	for i := range overflowAt - 1 {
		writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(deepFilePath(t, prefix, i))))
	}
	// Standing exactly where the file that used to overflow the budget stood, and
	// named by the same helper so that it is exactly as long. Under the old
	// charging this link's path is the one that tipped the total past the bound,
	// so the walk stopped on it — and stopping on it meant never recording it.
	link := deepFilePath(t, prefix, overflowAt-1)
	mustSymlink(t, linkTarget(t), filepath.Join(root, filepath.FromSlash(link)))

	// Stated rather than assumed, because the whole scenario rests on it: this
	// tree sits one path short of the bound, and the link's own path is more than
	// the remainder. A fixture that had drifted under the bound would pass every
	// assertion below while proving nothing at all.
	if spent := (overflowAt - 1) * perPath; spent+len(link) <= maxWalkedBytes {
		t.Fatalf("this fixture spends %d path bytes and the link's own path would add %d, which "+
			"is still inside the %d-byte budget — the link is supposed to stand exactly where "+
			"charging it would have cut the walk short", spent, len(link), maxWalkedBytes)
	}

	s, lib, written := walkFixture(t, root)
	result := walk(t, s, lib)

	// The falsifier. A walk that charged the link's path the way it charges a
	// file's is a walk over maxWalkedBytes+1 bytes, and it stops here — on the
	// entry carrying the one finding this branch exists to guarantee, on a root
	// that otherwise fits.
	if result.truncated {
		t.Fatalf("walkResult.truncated = true over a tree spending %d path bytes against a budget "+
			"of %d, plus one symbolic link — a link's path is charged against maxWalkedIrregular "+
			"and not here, precisely so that a root full of long names cannot be the reason a "+
			"root escape goes unreported", (overflowAt-1)*perPath, maxWalkedBytes)
	}
	if got := truncationFindings(result); len(got) != 0 {
		t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
			"root the household must not be told was cut short", len(got))
	}

	// One per file, plus the link. Exact whichever order the entries came back
	// in, because a walk that did not truncate has processed all of them.
	if len(result.findings) != overflowAt {
		t.Errorf("the walk recorded %d findings, want %d — one per unindexed file, plus the one "+
			"naming the link", len(result.findings), overflowAt)
	}

	links := notRegularFindings(result)
	if len(links) != 1 {
		t.Fatalf("the walk recorded %d non-regular findings, want exactly 1 — this fixture holds "+
			"one symbolic link among %d ordinary files", len(links), overflowAt-1)
	}
	if links[0].path != link {
		t.Errorf("the non-regular finding names %q, want %q — the link's own relative path, which "+
			"is what the household is served", links[0].path, link)
	}

	if len(result.files) != 0 {
		t.Errorf("the walk found %d files to index, want none — nothing in this fixture carries "+
			"an extension this server plays, and the link is classified rather than followed",
			len(result.files))
	}
	if records := budgetLog(t, written); len(records) != 0 {
		t.Errorf("the walk wrote %d log records over a root that fits, want none", len(records))
	}
}

// irregularMessage is the one line a walk writes when it found more irregular
// entries than it will report individually. Deliberately not the truncation
// message: nothing was cut short, and an operator reading the two has to be
// able to tell "this root holds more links than I will list" from "this root is
// larger than I will walk".
const irregularMessage = "more irregular entries were found under one library root than this scan will report individually"

// irregularWalkableName is the one ordinary, indexable file in that fixture.
//
// It is what makes "the walk carried on regardless" observable. Past
// maxWalkedIrregular the walk stops reporting further irregular entries and
// nothing else changes, so a file sitting in the same directory as four
// thousand links has to come back indexed exactly as it would from an empty
// root — and a walk that had truncated instead could not promise that.
const irregularWalkableName = "Casablanca (1942).mp4"

// irregularFloodName is the nth link of the maxWalkedIrregular fixture,
// zero-padded so that every one of them is the same length and carries the same
// path — which is what lets the scenarios below state exact counts without
// knowing which link the walk met last.
//
// The extension is one this server indexes, for the reason entryLinkName's is:
// classification asks what an entry is before it asks what its name ends in, so
// a link named this way is reported rather than probed.
func irregularFloodName(n int) string {
	return fmt.Sprintf("%07d.mp4", n)
}

// buildIrregularFlood stages the links numbered [from, to) at the top of a root,
// all of them pointing at the same file outside it.
//
// One target for all of them rather than one each, because nothing about this
// fixture is on the other end of the links: the walk reads the dirent's type and
// never asks where a link goes, so what matters is only that each entry is one.
func buildIrregularFlood(t *testing.T, root, target string, from, to int) {
	t.Helper()

	for i := from; i < to; i++ {
		mustSymlink(t, target, filepath.Join(root, irregularFloodName(i)))
	}
}

// TestWalkBoundsIrregularEntries covers maxWalkedIrregular: the bound the
// decoupling above needed of its own, and the scoped, non-terminating response
// it deliberately gets. See scenarios 29 and 30 in this file's header.
//
// Deciding an irregular entry's classification ahead of the other two budgets
// — exempt from one outright, ordering-exempt from the other — is what stops
// one landing on either bound's own edge from losing its classification to
// that coincidence — and, left there, the decoupling would be an unbounded
// way to grow one root's report instead, since whoever can write to the share
// can write as
// many long-named links to it as they like. This is the bound that closes that.
//
// The pair below is what makes it falsifiable in both directions, and the second
// half is the one worth reading carefully: at the bound every link is reported,
// and one link later the walk reports no more of them individually *and carries
// on anyway* — replacing them with exactly one aggregate
// ReasonIrregularEntriesTruncated finding rather than falling silent (#270).
// That second claim is four claims at once — that per-entry findings stop
// growing on this axis, that the one aggregate finding appears and carries no
// path, that walkResult.truncated stays false, and that the ordinary file in the
// same directory is still indexed — because the tempting implementation is the
// one the other two budgets use, and a walk that truncated here would take the
// removal pass and the empty-root refusal down with it over a few thousand ln -s
// calls that said nothing about the rest of the root.
//
// Not parallel, and neither are the scenarios: they share one fixture and it is
// mutated between them, the arrangement every paired fixture in this package
// uses. The tree itself is small — four thousand links and one film — so unlike
// the two tests above it costs neither inodes nor time worth mentioning.
func TestWalkBoundsIrregularEntries(t *testing.T) {
	root := t.TempDir()
	target := linkTarget(t)
	writeWalkableFile(t, filepath.Join(root, irregularWalkableName))
	buildIrregularFlood(t, root, target, 0, maxWalkedIrregular)

	// checkFloodReported states everything both scenarios share: the walk was
	// not cut short, it reported exactly the links it had budget for and nothing
	// else but, past the bound, the one aggregate finding standing in for
	// whatever it could no longer name individually — and the one real film
	// beside them came back indexed either way.
	//
	// Shared rather than written twice because the pair's whole point is that
	// only one thing differs between them — whether the last link is reported,
	// and so whether the aggregate finding exists at all — and a reader
	// comparing two near-identical blocks would have to find that difference by
	// eye. wantAggregate is that difference: false at the boundary, where
	// nothing was left out; true one link past it (#270).
	checkFloodReported := func(t *testing.T, result walkResult, wantLinks int, wantAggregate bool) {
		t.Helper()

		if result.truncated {
			t.Fatal("walkResult.truncated = true over a root of symbolic links — " +
				"maxWalkedIrregular takes maxWalkDepth's scoped response rather than the two " +
				"whole-root budgets': a few thousand ln -s calls say nothing about the rest of " +
				"the root, and truncating would suspend the removal pass and the empty-root " +
				"refusal for every title under it")
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d ReasonWalkTruncated findings, want none — this bound "+
				"never raises that reason at all", len(got))
		}

		wantFindings := wantLinks
		if wantAggregate {
			wantFindings++
		}
		if len(result.findings) != wantFindings {
			t.Fatalf("the walk recorded %d findings, want %d — one per link it had budget to "+
				"report, plus the one aggregate finding once the bound is exceeded, and this root "+
				"holds nothing else that earns a finding",
				len(result.findings), wantFindings)
		}

		var aggregate []finding
		for _, item := range result.findings {
			switch item.reason {
			case ReasonNotRegularFile:
			case ReasonIrregularEntriesTruncated:
				aggregate = append(aggregate, item)
			default:
				t.Fatalf("the finding for %q reads %q, want %q or %q — every entry of this root "+
					"except the one film is a symbolic link, and the only other finding this bound "+
					"ever raises is its own aggregate one",
					item.path, item.reason, ReasonNotRegularFile, ReasonIrregularEntriesTruncated)
			}
		}
		wantAggregateCount := 0
		if wantAggregate {
			wantAggregateCount = 1
		}
		if len(aggregate) != wantAggregateCount {
			t.Fatalf("the walk recorded %d %s findings, want %d — added exactly once, at the "+
				"point the bound is confirmed exceeded, never once per entry past it",
				len(aggregate), ReasonIrregularEntriesTruncated, wantAggregateCount)
		}
		if wantAggregate && aggregate[0].path != "" {
			t.Errorf("the aggregate finding carries path %q, want none — no single entry among "+
				"however many landed past the cap is more responsible for tripping it than any "+
				"other", aggregate[0].path)
		}

		// The length alone would still look right if one link were reported twice
		// and another dropped; together with it, this says each reported link was
		// reported exactly once. notRegularFindings excludes the aggregate
		// finding, whose own empty path would otherwise collide with every other
		// pathless entry and undercount this by one.
		links := notRegularFindings(result)
		if len(links) != wantLinks {
			t.Fatalf("the walk recorded %d %s findings, want %d", len(links), ReasonNotRegularFile, wantLinks)
		}
		if got := distinctPaths(links); got != len(links) {
			t.Errorf("the walk recorded %d findings naming only %d different paths — a link "+
				"reported twice means an entry was classified twice", len(links), got)
		}

		// The film, and what it proves in each scenario: below the bound, that
		// classifying links did not disturb the ordinary walk; past it, that
		// running out of budget for them did not either. A walk that followed the
		// links would have four thousand more files here, every one of them the
		// same file outside the root under an in-root path.
		if len(result.files) != 1 {
			t.Fatalf("the walk found %d files to index, want 1 — the one film beside the links, "+
				"which is indexed whether or not the walk still had budget to report them",
				len(result.files))
		}
		if result.files[0].relPath != irregularWalkableName {
			t.Errorf("the walked file is %q, want %q", result.files[0].relPath, irregularWalkableName)
		}
	}

	t.Run("a root of exactly the irregular budget reports every one of them", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.findings), the reason each
		// of them carries, the absence of any ReasonIrregularEntriesTruncated
		// finding, the number of distinct paths among them, len(walkResult.files)
		// with the relPath of the one of them, and the number of log records.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		checkFloodReported(t, result, maxWalkedIrregular, false)

		// The other half of the boundary, and the one that keeps the bound from
		// being over-eager: at exactly maxWalkedIrregular the walk has spent its
		// budget but not exceeded it, so there is nothing to announce. A line
		// here would tell a household with a lot of links that something was
		// dropped when nothing was.
		if records := budgetLog(t, written); len(records) != 0 {
			t.Errorf("the walk wrote %d log records over a root holding exactly the %d links the "+
				"bound allows, want none — every one of them was reported, so there is nothing "+
				"left for a line to say", len(records), maxWalkedIrregular)
		}
	})

	// One link more, and the root is past the irregular bound while spending
	// nothing whatsoever against the other two. Added between the scenarios
	// rather than built as a second tree: the pair is the assertion.
	buildIrregularFlood(t, root, target, maxWalkedIrregular, maxWalkedIrregular+1)

	t.Run("one irregular entry more goes unreported without stopping the walk", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false), the number of
		// ReasonWalkTruncated findings, len(walkResult.findings), the reason each
		// of them carries, the one ReasonIrregularEntriesTruncated finding and
		// that it carries no path, the number of distinct paths among them,
		// len(walkResult.files), the number of log records, and the one record's
		// Level, Message, library, irregular and limit.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The claim this fixture exists for, and it is a claim about the count
		// alone. Neither of the other two bounds can see this root: it holds two
		// counted entries, its own and the film's, and a handful of path bytes.
		// Without a bound of its own, classifying entries that spend neither of
		// them is a way to grow result.findings without limit, and reaching that
		// state costs whoever can already write to the share one symlink call per
		// entry.
		//
		// Exact, and it stays exact under any visiting order: every link of this
		// fixture is the same shape, so the walk stops reporting on the
		// (maxWalkedIrregular + 1)th whichever one that turns out to be. Which
		// one went unreported is not asserted anywhere, and cannot be — but that
		// it went unreported at all is: wantAggregate=true is what pins the one
		// ReasonIrregularEntriesTruncated finding this scenario adds over
		// scenario 29's, the report-level signal #270 gives a household reading
		// this root that something was left out on this axis.
		checkFloodReported(t, result, maxWalkedIrregular, true)

		// The line that replaces the per-entry findings the walk stopped
		// producing, and the only account the household gets of them. Exactly
		// one, for the reason the aggregate skip line is exactly one: a record
		// per unreported entry is the flood the bound exists to stop, arriving in
		// the supervisor's log instead of in the report.
		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records over a root of %d links against a bound of "+
				"%d, want exactly 1 — past the bound the report stops growing, so this line is "+
				"the only thing that says anything was left out",
				len(records), maxWalkedIrregular+1, maxWalkedIrregular)
		}
		record := records[0]
		if strings.Contains(record.Raw, lib.Path) {
			t.Errorf("the log record %q renders the library root's own path — the configured name "+
				"is what identifies a root, and a root is a mount point", record.Raw)
		}
		// Deliberately not the truncation message. An operator reading "this root
		// holds more links than I will list" does something different about it
		// from one reading "this root is larger than I will walk", and the two
		// runs are otherwise indistinguishable from the log.
		if record.Message != irregularMessage {
			t.Errorf("the walk logged %q, want %q — nothing was cut short here, and a line that "+
				"said so would send an operator looking for a library that had outgrown the "+
				"server", record.Message, irregularMessage)
		}
		if record.Level != "WARN" {
			t.Errorf("the line was logged at %q, want WARN — a root holding more links than the "+
				"report will name is not ordinary progress", record.Level)
		}
		if record.Library != lib.Name {
			t.Errorf("the line names the library %q, want %q", record.Library, lib.Name)
		}
		// The count is the whole of what this line adds over the report, which
		// already holds maxWalkedIrregular entries and cannot say how many more
		// there were. It counts every irregular entry the walk classified, not
		// only the ones it had budget to report, which is exactly why it is worth
		// logging at all.
		if record.Irregular != maxWalkedIrregular+1 {
			t.Errorf("the line reports %d irregular entries, want %d — the counter keeps running "+
				"past the bound, and a counter that stopped with the findings would tell the "+
				"household the root held precisely as many as it listed",
				record.Irregular, maxWalkedIrregular+1)
		}
		if record.Limit != maxWalkedIrregular {
			t.Errorf("the line reports a limit of %d, want %d — the number of them the report "+
				"actually holds, which is what makes the count above readable",
				record.Limit, maxWalkedIrregular)
		}
		// Never set on this line, because this is not a truncation: an operator
		// who saw a cause here would read the walk as having stopped.
		if record.Cause != "" {
			t.Errorf("the line reports cause %q, want none — a cause belongs to a record about a "+
				"walk that stopped, and this walk finished the root", record.Cause)
		}
	})
}

// irregularBudgetLinks is how many symbolic links the termination fixture below
// holds: the whole entry budget less the one slot the root itself spends, so
// that the root and its links come to exactly maxWalkedFiles counted entries.
//
// Derived from the bound rather than fixed, the same way every fixture in this
// package that states a boundary is derived from the constant it is stating: the
// bound can be retuned and this tree still sits exactly on it rather than near
// where it used to be.
const irregularBudgetLinks = maxWalkedFiles - 1

// TestWalkChargesIrregularEntriesAgainstTheEntryBudget covers the half of the
// arithmetic TestWalkClassifiesAnIrregularEntryAheadOfTheEntryBudget cannot
// state: that an irregular entry, classified ahead of maxWalkedFiles, still
// spends one of that budget's slots once its classification is decided — and
// that this is the whole of what keeps the walk terminating over a root made of
// nothing else. See scenarios 31 and 32 in this file's header.
//
// Why it takes a root of two hundred thousand links to say. A fixture holding
// one link proves that entry was classified; it cannot prove the slot was
// charged, because one slot either way is invisible against a budget of two
// hundred thousand. The charge only becomes observable at the point it ends a
// walk, so the claim has to be made where the links themselves are the entire
// budget: at exactly maxWalkedFiles counted entries the walk runs to its end,
// and one link later it stops and names the entry count as the cause.
//
// What the pair falsifies, in two directions at once, and neither is
// hypothetical — both are shapes #231's fix could plausibly have taken:
//
//   - Exempt an irregular entry from maxWalkedFiles altogether, the tempting
//     reading of "classified ahead of the budget" and the exact thing that
//     constant's own doc rules out. visited then never moves off 1 for the whole
//     of scenario 32's walk, so it finishes and writes the aggregate irregular
//     line instead — and a real flood, unlike this finite fixture, would have
//     nothing bounding how long it ran, wedging Scanner's single-flight
//     admission for every root behind it. Scenario 32's walkResult.truncated
//     assertion is what catches that.
//   - Gate the classification behind the budget check instead — the state #231
//     was filed about. Scenario 32 still truncates, and on the same entry, but
//     one classification short: the link that trips the bound is charged before
//     it is classified, so the record reports maxWalkedFiles-1 irregular entries
//     where the walk actually met maxWalkedFiles. Nothing else on that record
//     moves — visited, pathBytes, the cause, the limit and both findings counts
//     are identical — so the irregular counter is the only assertion below that
//     can tell this mutant from a correct walk, and scenario 31 cannot see it at
//     all, since that root never reaches the check.
//
// The cost, stated the way the other three fixtures of this scale state theirs.
// This is a fourth ~200,000-entry tree in the package and the only flat one: two
// hundred thousand symbolic links in a single directory, one symlink call each
// and not one subdirectory. The flatness is what makes it the cheapest tree that
// can express this bound — a link costs a slot wherever it sits, so nesting them
// would buy nothing — and it holds no ordinary file at all, which is what lets
// both scenarios state len(walkResult.files) exactly.
//
// Not parallel, and neither are the scenarios: they share the one tree and it is
// mutated between them, the arrangement every paired fixture of this scale in
// this package uses.
func TestWalkChargesIrregularEntriesAgainstTheEntryBudget(t *testing.T) {
	// Stated rather than assumed, because both scenarios below count findings
	// against the reporting cap while counting entries against the budget, and
	// a retuning that brought the two together would collapse that distinction
	// silently — scenario 31 would then be asserting one number twice.
	if irregularBudgetLinks <= maxWalkedIrregular {
		t.Fatalf("this fixture holds %d links against a reporting cap of %d — it is built to run "+
			"far past that cap while sitting exactly on the %d-entry budget, and with the two this "+
			"close together it can no longer tell the findings cap from the entry budget at all",
			irregularBudgetLinks, maxWalkedIrregular, maxWalkedFiles)
	}

	root := t.TempDir()
	target := linkTarget(t)
	buildIrregularFlood(t, root, target, 0, irregularBudgetLinks)

	t.Run("a root of nothing but irregular entries is walked to its end at exactly the entry budget", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.findings), the reason each
		// of them carries, the one ReasonIrregularEntriesTruncated finding and
		// that it carries no path, the number of distinct paths among the
		// ReasonNotRegularFile findings, len(walkResult.files), the number of log
		// records, and the one record's Message, Irregular, Limit and Cause.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The boundary half of the pair. Every link here is charged a slot, so
		// the root and its links come to exactly maxWalkedFiles — the last entry
		// the budget allows, and one the walk therefore has to finish. A walk
		// that charged an irregular entry twice, or that charged it before
		// deciding whether to classify it and then again after, would stop here
		// on a root that fits.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a root of %d symbolic links, which with the "+
				"root itself is exactly the %d entries the budget allows — a link costs one slot "+
				"like any other entry, not two, and the last entry the bound allows must still be "+
				"walked", irregularBudgetLinks, maxWalkedFiles)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}

		// The two caps are different numbers and this is where they are told
		// apart. The walk classified every link of this root and charged a slot
		// for each, but it only ever reports maxWalkedIrregular of them
		// individually, plus the one aggregate finding standing in for the rest
		// (#270): a count that tracked the entry budget instead would put two
		// hundred thousand findings in a report sized for four thousand.
		if len(result.findings) != maxWalkedIrregular+1 {
			t.Fatalf("the walk recorded %d findings over %d links, want %d — what bounds the "+
				"report on this axis is maxWalkedIrregular and not the entry budget the same links "+
				"spend a slot of each, plus the one aggregate finding once that bound is exceeded",
				len(result.findings), irregularBudgetLinks, maxWalkedIrregular+1)
		}

		var aggregate []finding
		for _, item := range result.findings {
			switch item.reason {
			case ReasonNotRegularFile:
			case ReasonIrregularEntriesTruncated:
				aggregate = append(aggregate, item)
			default:
				t.Fatalf("the finding for %q reads %q, want %q or %q — every entry of this root is "+
					"a symbolic link, and the only other finding this bound ever raises is its own "+
					"aggregate one", item.path, item.reason, ReasonNotRegularFile, ReasonIrregularEntriesTruncated)
			}
		}
		if len(aggregate) != 1 {
			t.Fatalf("the walk recorded %d %s findings, want exactly 1 — added once the bound is "+
				"confirmed exceeded, never once per entry past it",
				len(aggregate), ReasonIrregularEntriesTruncated)
		}
		if aggregate[0].path != "" {
			t.Errorf("the aggregate finding carries path %q, want none — no single link among "+
				"however many landed past the cap is more responsible for tripping it than any "+
				"other", aggregate[0].path)
		}

		// The length alone would still look right if one link were reported
		// twice and another dropped; together with it, this says each reported
		// link was reported exactly once. notRegularFindings excludes the
		// aggregate finding, whose own empty path would otherwise collide with
		// every other pathless entry and undercount this by one.
		links := notRegularFindings(result)
		if len(links) != maxWalkedIrregular {
			t.Fatalf("the walk recorded %d %s findings, want %d", len(links), ReasonNotRegularFile, maxWalkedIrregular)
		}
		if got := distinctPaths(links); got != len(links) {
			t.Errorf("the walk recorded %d findings naming only %d different paths — a link "+
				"reported twice means an entry was classified twice", len(links), got)
		}

		// Nothing on the other end of any of them was followed. One file lies
		// behind all two hundred thousand links, in a directory nobody
		// configured, and a walk that followed them would have it here two
		// hundred thousand times over under in-root paths.
		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — the only playable file this "+
				"fixture owns lies outside the root, behind links the walk classifies rather than "+
				"follows", len(result.files))
		}

		// One line, and it is the aggregate rather than a truncation. Level and
		// library are scenario 30's claim about this same record and are not
		// restated here; what this scenario adds is that the record is still
		// this one at the very edge of the entry budget, where the walk has
		// spent every slot it has and cut nothing.
		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records over a root of %d links that fits the entry "+
				"budget exactly, want exactly 1 — the report stopped growing at %d, so this line is "+
				"the only thing that says anything was left out",
				len(records), irregularBudgetLinks, maxWalkedIrregular)
		}
		record := records[0]
		if record.Message != irregularMessage {
			t.Errorf("the walk logged %q, want %q — this root fits, so a line reading as a "+
				"truncation would send an operator looking for a library that had outgrown the "+
				"server when what they have is one holding a lot of links",
				record.Message, irregularMessage)
		}
		// The counter keeps running past the reporting cap, which is the whole
		// of what this line adds over the report — and here it is also the
		// evidence that every one of these entries was classified rather than
		// merely counted, on a root sitting at the entry budget's own edge.
		if record.Irregular != irregularBudgetLinks {
			t.Errorf("the line reports %d irregular entries, want %d — every link of this root is "+
				"classified whatever the entry budget already held, so the count has to be the "+
				"whole root and not the %d the report kept",
				record.Irregular, irregularBudgetLinks, maxWalkedIrregular)
		}
		if record.Limit != maxWalkedIrregular {
			t.Errorf("the line reports a limit of %d, want %d — the number of them the report "+
				"actually holds, which is what makes the count above readable",
				record.Limit, maxWalkedIrregular)
		}
		// The one field that distinguishes this record from the one the next
		// scenario reads off the very same fixture, one link later.
		if record.Cause != "" {
			t.Errorf("the line reports cause %q, want none — a cause belongs to a record about a "+
				"walk that stopped, and this walk finished a root of exactly %d entries",
				record.Cause, maxWalkedFiles)
		}
	})

	// One link more, and the root is past the entry bound on irregular entries
	// alone. Added between the scenarios rather than built as a second tree, for
	// the reason every paired fixture in this package is: the pair is the
	// assertion, and at this scale a second tree would double the peak inode
	// count to say less.
	buildIrregularFlood(t, root, target, irregularBudgetLinks, irregularBudgetLinks+1)

	t.Run("a flood of irregular entries alone eventually truncates the walk", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings and the path the one of them carries,
		// len(walkResult.findings) and the number of ReasonNotRegularFile
		// findings among them, the announcement's Cause, Limit, Visited,
		// PathBytes and Irregular attributes, and the number of log records.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The termination guarantee, and the reason an irregular entry is
		// charged a slot at all. Memory is already bounded without this — nothing
		// past maxWalkedIrregular is ever appended to the report — but wall-clock
		// time is not, and a scan that never finishes wedges Scanner's
		// single-flight admission for every other root behind it. A walk that
		// exempted these entries from maxWalkedFiles outright would run this
		// fixture to its end and report a root that fits.
		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a root of %d symbolic links against a bound "+
				"of %d entries — an irregular entry is exempt from being gated by this budget, not "+
				"from spending it, or a flood of them is an unbounded walk with no bound left to "+
				"stop it", maxWalkedFiles, maxWalkedFiles)
		}

		truncations := truncationFindings(result)
		if len(truncations) != 1 {
			t.Fatalf("the walk recorded %d truncation findings, want exactly 1 — two of them carry "+
				"the same empty path and would collide inside ReplaceForLibrary's transaction",
				len(truncations))
		}
		if truncations[0].path != "" {
			t.Errorf("the truncation finding's path = %q, want empty — no single entry is "+
				"responsible for a root that was simply too large", truncations[0].path)
		}

		// The report is the same size it was one link ago, plus the entry that
		// names the cut: the reporting cap was spent tens of thousands of links
		// before the entry budget was.
		if got := notRegularFindings(result); len(got) != maxWalkedIrregular {
			t.Errorf("the walk recorded %d non-regular findings, want %d — the reporting cap is "+
				"unchanged by the walk having been cut short on a different bound entirely",
				len(got), maxWalkedIrregular)
		}
		if len(result.findings) != maxWalkedIrregular+1 {
			t.Errorf("the walk recorded %d findings, want %d — the %d links it had budget to "+
				"report, plus the one that names the truncation",
				len(result.findings), maxWalkedIrregular+1, maxWalkedIrregular)
		}

		// Exactly one record, which is two claims at once: the truncation is
		// announced, and the aggregate irregular line at the end of the walk is
		// not also written. A truncating return leaves walkRoot through another
		// door, before that line — see truncate's own comment about carrying
		// irregular for exactly this reason — so this record is the only place a
		// run that spent both bounds gets to say how many links it met.
		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records, want exactly 1 — the truncation, and not the "+
				"aggregate irregular line as well: two records for one root would have an operator "+
				"reading a walk that stopped and a walk that finished off the same run",
				len(records))
		}

		record := announcement(t, written, lib.Path)
		if record.Cause != "entries" {
			t.Errorf("the truncation reports cause %q, want %q — this root holds no ordinary file "+
				"at all and spells no path bytes, so the count of entries it visited is the only "+
				"thing it can have run out of", record.Cause, "entries")
		}
		if record.Limit != maxWalkedFiles {
			t.Errorf("the truncation reports a limit of %d, want %d — the number an operator would "+
				"have to get under, in the unit the cause names", record.Limit, maxWalkedFiles)
		}
		if record.Visited != maxWalkedFiles+1 {
			t.Errorf("the truncation reports %d entries visited, want %d — the walk stops on the "+
				"entry that takes it past the bound, and every entry of this root, the root itself "+
				"included, costs exactly one slot", record.Visited, maxWalkedFiles+1)
		}
		// Zero is a claim rather than an absence on a root of nothing but links:
		// a link's path is never charged against maxWalkedBytes at all, which is
		// scenario 28's boundary claim restated at the scale that would make a
		// regression of it unmissable — two hundred thousand paths billed to a
		// budget that must never see one.
		if record.PathBytes != 0 {
			t.Errorf("the truncation reports %d path bytes spent, want 0 — a symbolic link's path "+
				"is charged against maxWalkedIrregular's own sizing and never against this budget, "+
				"so a root holding nothing else cannot have billed it a single byte",
				record.PathBytes)
		}

		// The regression falsifier, and the one number a walk that gated
		// classification behind the budget check would get wrong. That walk
		// truncates here too, on the same entry, with the same visited, the same
		// pathBytes, the same cause and the same two findings counts — but it
		// charges the last link's slot before deciding whether to classify it,
		// so it never classifies it, and reports one fewer irregular entry than
		// the root holds. Every other assertion in this scenario passes under
		// that mutant; this is the one that does not.
		if record.Irregular != maxWalkedFiles {
			t.Errorf("the truncation reports %d irregular entries classified, want %d — the entry "+
				"that trips this bound is classified before it is charged, so the link the walk "+
				"stopped on is counted here; a walk reporting %d instead has gone back to deciding "+
				"an entry's classification on whether the budget happened to have a slot left, "+
				"which is #231 itself", record.Irregular, maxWalkedFiles, maxWalkedFiles-1)
		}
	})
}
