//go:build unix

// Tests for what the walk does with a directory it may list but may not search,
// and for the protection the reconcile pass then owes the rows below it.
//
// Package scanner, not scanner_test, because both protections are negative.
// walkResult.retained and walkResult.skipped exist so the removal pass does not
// read an absence as a deletion, which from outside the package looks exactly
// like a file nothing happened to — a scenario asserting on the index alone
// could not tell "protected" from "never at risk".
//
// unix, and skipped for a process running as root, because the mechanism is a
// permission: a directory mode 0444 grants read and withholds search. Root
// ignores both bits, so there the fixture would assert the opposite of what it
// says.
//
// Where the refusal lands is a property of the platform, not of this package,
// and the scenarios below ask rather than assume. The walk opens an interior
// directory through *os.Root and then reads it in batches; on some systems that
// read resolves each entry itself and is refused outright, and on others it
// succeeds and the refusal arrives one step later, at the lstat behind
// os.DirEntry.Info. The walk has a protection for each — the whole subtree is
// skipped in the first case, the one file is retained in the second — and the
// guarantee that matters is the same either way: nothing below that directory is
// indexed, nothing below it is deleted, and the household is told. Each scenario
// probes the fixture with the same primitives the walk uses and then asserts the
// arm that is actually reachable here, so neither platform is left asserting
// something vacuous.
//
// The mode is put back in a Cleanup rather than left to the temporary
// directory's own removal, which cannot descend into a directory it may not
// search either.
//
// Scenarios:
//  1. a directory that cannot be searched costs the file below it nothing —
//     checks: that walkRoot did not fail, walkResult.files, and either
//     walkResult.retained together with a ReasonUnreadableFile finding for the
//     file, or walkResult.skipped together with a ReasonSubtreeUnreadable
//     finding for the directory, whichever arm the platform reaches
//  2. such a directory is not read as one that has been renamed away — checks:
//     the reasons in the unmatched entries scanRoot returns, that none of them
//     is ReasonDirectoryRenamed, and that the stored row below the directory
//     survived the scan
//  3. the same fault on the library root itself fails the whole root rather
//     than emptying it — checks: the error walkRoot returns against
//     errRootUnreadable where any of the three steps that establish a root is
//     refused, and, where none of them is, that every file below the root was
//     retained rather than indexed
//  4. a tombstoned row whose path comes back only as retained is resurrected —
//     checks: MediaFile.DeletedAt after scanRoot, against index.byPath's
//     fallback in applyProbes' toResurrect pass (#98's retained/present
//     asymmetry). Skipped outright when this platform does not reach the
//     retained arm at all — see listable — since there is nothing here for it
//     to observe otherwise
//
// Out of scope:
//   - walkRoot's root-frame arm, the first batched read of the root's own
//     directory failing. It is the third of the three steps that establish a
//     root, and a platform that refuses the fixture refuses it at the second —
//     the directory open — so the walk never reaches the read. Measured on
//     darwin, where that is what happens, the openDirInRoot(root, ".") arm is
//     the one scenario 3 covers and the len(stack) == 1 read-failure arm is the
//     one it does not.
//   - Whichever of walkRoot's two responses to an unsearchable interior
//     directory the platform under test does not reach: the skipSubtree call
//     on that directory's failed batched read, and the entry.Info failure that
//     retains a file inside it. They are alternative responses to one fault,
//     chosen by the filesystem rather than by anything in this package, and no
//     fixture can make one system take the other's branch. Measured on darwin,
//     where the batched read is refused, the entry.Info arm is the uncovered
//     one; on a filesystem whose directory read reports entry types it is the
//     other way round, and scanRoot's walked.retained loop in the rename check
//     — the retained half of that check's evidence — goes with it.
//   - walkRoot's three ReasonPathNotRelative fallbacks: in skipSubtree, in the
//     irregular-entry check, and for an ordinary file. Every path they guard
//     is built by joining onto the root the walk itself opened, which walk.go
//     documents as unreachable in practice; relativeto_internal_test.go
//     asserts the refusal itself directly instead.
package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// The one fixture both scenarios walk: a directory that lists but does not
// search, holding one media file, with an optional dot-prefixed sibling.
const (
	unsearchableDir  = "Sperrbezirk"
	unsearchableFile = unsearchableDir + "/Film.mp4"
)

// unsearchableTree stages that root and returns it.
//
// The hidden sibling is what scenario 2 needs and scenario 1 ignores: it is
// pruned in silence either way, and only the reconcile pass ever asks whether
// one exists.
func unsearchableTree(t *testing.T, hiddenSibling bool) string {
	t.Helper()

	root := t.TempDir()
	dir := filepath.Join(root, unsearchableDir)
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatalf("staging the directory the walk cannot search: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Film.mp4"), smallMP4(), 0o644); err != nil {
		t.Fatalf("staging the file below it: %v", err)
	}
	if hiddenSibling {
		if err := os.Mkdir(filepath.Join(root, "."+unsearchableDir), 0o750); err != nil {
			t.Fatalf("staging the dot-prefixed sibling: %v", err)
		}
	}

	// Read without search: narrowed last, once the fixture is written, and
	// widened again so the temporary directory can be removed.
	if err := os.Chmod(dir, 0o444); err != nil {
		t.Fatalf("narrowing the directory to read-without-search: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Errorf("restoring the directory's mode so it can be removed: %v", err)
		}
	})
	return root
}

// listable reports whether this platform can read name's own listing below root
// through the same two calls the walk makes.
//
// Asked rather than assumed, and asked with openDirInRoot and (*os.File).ReadDir
// rather than with os.ReadDir, because the answer differs between the two: what
// decides which protection the walk reaches is precisely whether that batched
// read comes back or is refused.
func listable(t *testing.T, root, name string) bool {
	t.Helper()

	opened, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("opening the fixture root: %v", err)
	}
	defer opened.Close()

	dir, err := openDirInRoot(opened, name)
	if err != nil {
		t.Fatalf("opening %q below the fixture root: %v — the fixture is meant to grant read "+
			"and withhold search, and this platform refused the open outright", name, err)
	}
	defer dir.Close()

	_, readErr := dir.ReadDir(readDirBatchSize)
	return readErr == nil
}

// skipIfRoot stops a scenario whose whole mechanism is a permission bit the
// superuser ignores.
func skipIfRoot(t *testing.T) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("the fixture is a directory this process may read but not search, which root " +
			"ignores; there is nothing here to observe when the test runs as root")
	}
}

func TestWalkRootFailsWhenTheRootItselfCannotBeSearched(t *testing.T) {
	// Attributes checked: the error walkRoot returns against errRootUnreadable
	// where the batched read is refused, and walkResult.retained and
	// walkResult.files where it is not.
	//
	// The same fault as scenario 1, one frame up. It is a whole-root failure
	// rather than a skipped subtree because there is no rest of the library to
	// carry on with: what could not be read is everything, and reading that as
	// an empty mount would delete every row the root has.
	t.Parallel()
	skipIfRoot(t)

	// A directory of the test's own rather than t.TempDir() itself, so the
	// mode can be narrowed and put back without fighting the harness's own
	// removal.
	root := filepath.Join(t.TempDir(), "Filme")
	if err := os.Mkdir(root, 0o750); err != nil {
		t.Fatalf("staging the library root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "Casablanca (1942).mp4"), smallMP4(), 0o644); err != nil {
		t.Fatalf("staging the film: %v", err)
	}
	if err := os.Chmod(root, 0o444); err != nil {
		t.Fatalf("narrowing the root to read-without-search: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(root, 0o750); err != nil {
			t.Errorf("restoring the root's mode so it can be removed: %v", err)
		}
	})

	s := &Scanner{
		extensions: map[string]struct{}{".mp4": {}},
		logger:     storagetest.DiscardLogger(),
		imageIDKey: testImageIDKey,
	}
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie, Path: root}

	walked, err := s.walkRoot(t.Context(), lib)

	// Three steps establish the root — the os.Root open, the directory open
	// beneath it, and the first batched read — and which of them a platform
	// refuses is that platform's business. All three answer the same way, and
	// that one answer is what is asserted: the root failed, whole.
	if err != nil {
		if !errors.Is(err, errRootUnreadable) {
			t.Fatalf("walkRoot() over a root it could not establish = %v, want errRootUnreadable "+
				"— a root that could not be read at all must fail rather than report an empty "+
				"mount, which the removal pass would then act on", err)
		}
		return
	}

	// Every step came back and only the lstats below were refused, so the walk
	// knows one name and nothing else about it: the file is retained, exactly
	// as it would be below an interior directory.
	if len(walked.files) != 0 {
		t.Errorf("walkResult.files = %v, want none", walked.files)
	}
	if !slices.Equal(walked.retained, []string{"Casablanca (1942).mp4"}) {
		t.Errorf("walkResult.retained = %v, want the one file the walk could not examine",
			walked.retained)
	}
}

func TestWalkRootProtectsWhatItCannotSearch(t *testing.T) {
	// Attributes checked: the returned error, walkResult.files, and — for
	// whichever arm this platform reaches — walkResult.retained and the
	// ReasonUnreadableFile finding, or walkResult.skipped and the
	// ReasonSubtreeUnreadable finding.
	t.Parallel()
	skipIfRoot(t)

	root := unsearchableTree(t, false)
	s := &Scanner{
		extensions: map[string]struct{}{".mp4": {}},
		logger:     storagetest.DiscardLogger(),
		imageIDKey: testImageIDKey,
	}
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie, Path: root}

	walked, err := s.walkRoot(t.Context(), lib)
	if err != nil {
		t.Fatalf("walkRoot() = %v, want nil: one directory it cannot search is not the root "+
			"itself failing, and the rest of the library still has to be walked", err)
	}
	if len(walked.files) != 0 {
		t.Errorf("walkResult.files = %v, want none — there is no size and no mtime to index the "+
			"file by, which is why it is protected rather than indexed", walked.files)
	}

	if listable(t, root, unsearchableDir) {
		// The listing came back and the lstat behind it was refused, so the
		// walk knows the file's name and nothing else about it.
		if !slices.Equal(walked.retained, []string{unsearchableFile}) {
			t.Errorf("walkResult.retained = %v, want [%q] — a file the walk could not stat is "+
				"still a file that is there, and this list is the whole of what stops the "+
				"removal pass from deleting its title", walked.retained, unsearchableFile)
		}
		if !slices.Contains(walked.findings, finding{unsearchableFile, ReasonUnreadableFile}) {
			t.Errorf("walkResult.findings = %v, want it to hold {%q, ReasonUnreadableFile} — the "+
				"household is told why, rather than left with a title that silently never "+
				"updates", walked.findings, unsearchableFile)
		}
		return
	}

	// The listing itself was refused, so the walk never learned the file's name
	// and can only protect the directory holding it. That is a wider protection
	// for a weaker claim, which is the right way round: everything the walk
	// could not confirm is left standing.
	if !slices.Equal(walked.skipped, []string{unsearchableDir}) {
		t.Errorf("walkResult.skipped = %v, want [%q] — a subtree the walk could not read is not a "+
			"subtree that has gone, and this list is what keeps every row below it standing",
			walked.skipped, unsearchableDir)
	}
	if !slices.Contains(walked.findings, finding{unsearchableDir, ReasonSubtreeUnreadable}) {
		t.Errorf("walkResult.findings = %v, want it to hold {%q, ReasonSubtreeUnreadable}",
			walked.findings, unsearchableDir)
	}
}

func TestScanRootDoesNotReadAnUnsearchableDirectoryAsRenamed(t *testing.T) {
	// Attributes checked: the reasons in the unmatched entries scanRoot
	// returns, that none of them is ReasonDirectoryRenamed, and whether the
	// stored row below the directory survived.
	//
	// The dot-prefixed sibling is the positive evidence the rename check keys
	// on, and the stored row is what it would protect. Both are staged so the
	// check actually runs; what is asserted is that a directory the walk plainly
	// still found — whichever protection it applied — is never reported as one
	// that has been renamed away, since that would be the wrong sentence to
	// hand a household about a permission problem.
	t.Parallel()
	skipIfRoot(t)

	db := liveIndex(t)
	root := unsearchableTree(t, true)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, root)

	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID: lib.ID, RelativePath: unsearchableFile, Playable: true,
	})
	if err != nil {
		t.Fatalf("seeding the row the rename check would protect: %v", err)
	}

	s := scanningScanner(t, t.Context(), db, proberPrinting(t, cannedProbeDocument),
		storagetest.DiscardLogger())

	_, unmatched, _, err := s.scanRoot(t.Context(), lib, scanMode{}, map[string]struct{}{})
	if err != nil {
		t.Fatalf("scanRoot() = %v, want nil", err)
	}

	var reasons []string
	for _, entry := range unmatched {
		reasons = append(reasons, entry.Reason)
		if entry.Reason == ReasonDirectoryRenamed {
			t.Errorf("the scan reported %q as %s — the directory is plainly still there under its "+
				"own name, and the walk found evidence of it to prove that",
				entry.Path, ReasonDirectoryRenamed)
		}
	}
	want := ReasonUnreadableFile
	if !listable(t, root, unsearchableDir) {
		want = ReasonSubtreeUnreadable
	}
	if !slices.Contains(reasons, want) {
		t.Errorf("the scan reported %v, want it to hold %q — the household is owed the one thing "+
			"it can act on here", reasons, want)
	}

	survivors, err := db.MediaFiles().ListByLibrary(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("listing the root's rows: %v", err)
	}
	if !slices.ContainsFunc(survivors, func(f library.MediaFile) bool { return f.ID == stored.ID }) {
		t.Errorf("the row for %q is gone; a file below a directory this scan could not look "+
			"inside must keep its row, whatever the reason it could not be looked inside",
			unsearchableFile)
	}
}

func TestScanRootResurrectsATombstonedRowWhoseWalkedPathIsOnlyRetained(t *testing.T) {
	// Attributes checked: MediaFile.DeletedAt after scanRoot.
	//
	// applyProbes builds current only from walked.files, so a path the walk
	// could merely retain never gets an entry there at all — this is exactly
	// the case the toResurrect pass' `file, ok = index.byPath[relPath]`
	// fallback exists for (see reconcile.go's own doc on it), and the case this
	// scenario forces by tombstoning a row and then making its own path
	// unlstat-able rather than unreadable outright, so the walk retains it
	// instead of skipping the whole directory.
	t.Parallel()
	skipIfRoot(t)

	root := unsearchableTree(t, false)
	if !listable(t, root, unsearchableDir) {
		// This platform refuses the batched directory read itself rather than
		// resolving each entry and refusing the lstat behind it — the walk
		// takes walkResult.skipped instead of walkResult.retained for this
		// exact fixture (see the file header and TestWalkRootProtectsWhatItCannotSearch),
		// and a skipped path is never marked present at all, so the
		// resurrection this scenario is about never has anything to fire on.
		// Measured on darwin; see the file header's own note.
		t.Skip("this platform's directory read refuses outright rather than the lstat behind it, " +
			"so the fixture yields walkResult.skipped rather than walkResult.retained — there is " +
			"nothing for a retained-path resurrection to observe here")
	}

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, root)

	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID: lib.ID, RelativePath: unsearchableFile, Playable: true,
	})
	if err != nil {
		t.Fatalf("seeding the row the retained fallback is meant to resurrect: %v", err)
	}
	if err := db.MediaFiles().TombstoneMany(t.Context(), []string{stored.ID}); err != nil {
		t.Fatalf("tombstoning the seeded row: %v", err)
	}

	s := scanningScanner(t, t.Context(), db, proberPrinting(t, cannedProbeDocument),
		storagetest.DiscardLogger())

	if _, _, _, err := s.scanRoot(t.Context(), lib, scanMode{}, map[string]struct{}{}); err != nil {
		t.Fatalf("scanRoot() = %v, want nil", err)
	}

	after, err := db.MediaFiles().Get(t.Context(), stored.ID)
	if err != nil {
		t.Fatalf("MediaFiles().Get() after the scan = %v, want the row", err)
	}
	if after.DeletedAt != nil {
		t.Errorf("MediaFile.DeletedAt = %v after a scan whose walk retained this row's path, want "+
			"nil — the file is present, only unstat-able, and applyProbes' toResurrect pass is "+
			"what has to notice that a path never reaching current can still be found through "+
			"index.byPath", after.DeletedAt)
	}
}
