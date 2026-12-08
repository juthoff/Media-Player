package media

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/juthoff/Media-Player/server/internal/rootdir"
)

// osErrPathEscapes is the text os.Root's own unexported errPathEscapes renders
// as (os/file.go: errors.New("path escapes from parent")). It is the only way
// to recognise that sentinel from outside the os package: export_test.go is
// the sole place it is exported, as of go1.26, and only for os's own tests.
//
// Which makes this the one comparison in this package a Go release can break
// without breaking a build. A reworded message stops matching, escapesRoot
// answers false, and the escape falls back through pathFree to an error
// carrying no sentinel the scanner recognises — where classifyProbeFailure's
// default arm records it as ReasonUnreadableFile, which is issue #96 exactly
// as it was first reported. Nothing about that regression is loud: no build
// fails, nothing panics, and the only trace is a household told that a
// substituted directory could not be read.
//
// What stands in the way is two tests that plant a real symbolic link and
// resolve it through a real os.Root rather than a fake: probe_test.go's "a
// directory replaced by a symlink out of the root" case, and
// thumbnail_unix_test.go's table entry for the same shape. A Go upgrade that
// moves this wording turns them red before it reaches a household.
const osErrPathEscapes = "path escapes from parent"

// escapesRoot reports whether err is os.Root refusing an intermediate path
// component that has become a symbolic link out of the root — as opposed to a
// directory or file that plainly does not exist, is not permitted, or could
// not otherwise be reached.
//
// Matched on the wrapped error's message rather than treated as a fallback for
// "everything that is not fs.ErrNotExist or fs.ErrPermission": the latter
// would file a failing disk under the same reason as a substituted symlink,
// which is the worse of the two errors to be wrong about. String-matching one
// exact, narrow phrase that only this one failure inside os.Root produces
// carries none of that risk, and is the only avenue open while the sentinel
// stays unexported (issue #96).
//
// It answers false for a nil error, for anything that is not an *fs.PathError,
// and for a genuine fs.ErrNotExist or fs.ErrPermission — which is the
// direction to fail in. An escape this does not recognise keeps the reporting
// it would have had anyway, where a disk failure wrongly recognised as an
// escape would accuse whoever can write to the share of something the hardware
// did.
//
// Reading it as "a symbolic link out of the root" is narrower than the
// sentinel itself, and depends on a precondition callers hold rather than on
// anything checked here: os returns errPathEscapes for a name beginning with a
// separator and for ".." components climbing above the root as well. Probe and
// Extract both take their name from storedName, which cleans it and then gates
// on filepath.IsLocal, before they ever reach openInRoot, so neither of those
// names arrives — they are refused earlier, as the plain error Probe's own
// documentation describes for a stored path that leaves its root. A future
// caller that drops that gate would silently reclassify them as
// ErrNotRegularFile and change Probe's contract without touching it. The
// Clean half of that gate matters as much as the IsLocal half: IsLocal alone
// accepts a name that stays lexically inside the root uncleaned too, and an
// uncleaned name reaching os.Root is what intermediateNotDir's own doc comment
// used to warn about (issue #327).
func escapesRoot(err error) bool {
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		return false
	}
	// pathErr.Err rather than pathErr: PathError.Error() prefixes the op and
	// the path, so the outer never matches. A Go reword fails #96's own tests.
	return pathErr.Err != nil && pathErr.Err.Error() == osErrPathEscapes
}

// intermediateNotDir reports whether err is the kernel refusing to resolve a
// path because a component above the last — one the walk saw as a directory —
// has since become something that cannot be traversed into: a regular file, a
// device node, or any other non-directory. Unlike escapesRoot's string match,
// this reads syscall.ENOTDIR, an ordinary POSIX errno with no reformulation
// risk across a Go upgrade.
//
// A substituted intermediate is the ordinary way this package's own calls
// produce it: openInRoot asks os.Root to resolve a name the walk classified as
// a file inside an indexed directory tree, so a non-directory blocking that
// resolution now is usually something that changed since the walk read it,
// the same kind of race escapesRoot exists to name honestly (issue #326, the
// regular-file sibling of #96's symlink case) rather than let read as an
// ordinary, unexplained I/O failure. Not the only way, though: a stored name
// with a trailing separator, or one with an internal ".." that never climbs
// out — filepath.IsLocal accepts either uncleaned — would resolve a trailing
// "regular file" component as if it needed to contain something and fail the
// same way without any substitution at all. The walk never records such a
// name, but a legacy or corrupted row could still carry one, so storedName
// cleans the name before the IsLocal gate rather than leaving that to
// this predicate (issue #327): what reaches openInRoot is either a name this
// case cannot misfire on, or a real substitution.
func intermediateNotDir(err error) bool {
	return errors.Is(err, syscall.ENOTDIR)
}

// resolutionRefused reports whether err is os.Root declining to resolve name
// at all, for either reason this package recognises: an escaped symbolic link
// or a non-directory standing where an intermediate component needed to be a
// directory. Both call sites in openInRoot ask this one function rather than
// escapesRoot and intermediateNotDir separately, so a third refusal shape
// added later cannot be wired into one call site and forgotten at the other —
// the same hazard the comment on openInRoot's two syscalls warns about for a
// refactor that merges them outright.
func resolutionRefused(err error) bool {
	return escapesRoot(err) || intermediateNotDir(err)
}

// storedName is the two checks every open of a file by its stored path makes
// before anything touches the share: rootPath absolute, and relPath cleaned
// and then checked local. It returns the cleaned name in the operating
// system's own form, which is the one openInRoot takes.
//
// relPath is the stored form: slash-relative and never escaping, as the
// scanner's walk produces it. Checked anyway, because the value has been
// through a database since then and a corrupt row should be a refusal rather
// than a syscall.
//
// Cleaned before the locality check, not just converted: IsLocal accepts a
// name that stays lexically inside the root even uncleaned — a trailing
// separator, or an internal ".." that never climbs out — and either shape
// still reaches os.Root as a multi-component path. That resolves a
// "regular file" component as if it needed to contain something and
// fails with the same ENOTDIR a real substitution produces, misreading a
// row nothing happened to as issue #326's case. Clean collapses both
// shapes to the single name they actually mean before either predicate
// above ever sees the resulting error (issue #327).
//
// Both refusals are plain errors with one wording for every caller, and
// neither names a path, on the rule pathFree states.
func storedName(rootPath, relPath string) (string, error) {
	if !filepath.IsAbs(rootPath) {
		return "", errors.New("media: an absolute library root is required")
	}
	name := filepath.Clean(filepath.FromSlash(relPath))
	if !filepath.IsLocal(name) {
		return "", errors.New("media: a path inside the library root is required")
	}
	return name, nil
}

// openInRoot opens name beneath rootPath and returns it with the stat of the
// descriptor it actually got. name is already in the operating system's own form
// and has already been checked local.
//
// The caller owns the file and must close it; nothing is left open on any error
// path. The fs.FileInfo describes the descriptor rather than the name, so the
// size it reports is the size of the bytes that will be read from it, whatever
// the name resolves to by then.
//
// os.Root rather than a filepath.Join and an lstat afterwards. The mount is
// writable by anyone on the share, and a join validates the path this process
// composed while the kernel resolves the one that is on disk — every component
// of which could have become a symbolic link since the walk classified it.
// os.Root refuses an escape at each component as it resolves, which is a
// guarantee a check cannot reconstruct.
//
// A new root per call, not a cached one, for the reason internal/streaming
// records: a cached *os.Root is a descriptor to a directory, and a directory
// survives an SMB remount as a handle to the old filesystem.
//
// The three steps do three different jobs, and only the last two are what the
// caller is safe on. See the package documentation.
//
// Returns ErrNotRegularFile when the name resolves to anything but a regular
// file, which is the one outcome the scanner has to tell apart from a file it
// merely could not read. That now includes a component above the last that has
// become a symbolic link out of the root, or a component above the last that
// has become a non-directory: os.Root refuses to resolve either as it walks
// the name, escapesRoot and intermediateNotDir recognise the two refusals, and
// both are folded into the same sentinel as the final-component case rather
// than left to read as a plain I/O failure (issue #96 for the symlink case,
// #326 for the non-directory one). Every other failure is the filesystem's,
// wrapped through pathFree with what was being attempted and stripped of the
// path it named, so errors.Is against fs.ErrNotExist and fs.ErrPermission
// still holds.
//
// Either of the two syscalls below can be the one that refuses an escape or a
// substitution, so both ask. Which gets there first depends on where the
// changed component sits and on whether the name still resolves to anything at
// all; neither is the designated place for the check. A refactor that folds
// the two error paths together has to keep both asking, or it restores #96 or
// #326 for whichever half it drops, as silently as the original.
//
// The sentinel says nothing about which component escaped, and does not
// separate an escape from a substitution. That is deliberate rather than
// discarded: the scanner has one reason for both, so a caller told them apart
// would have nowhere to put the difference.
//
// The root itself gets the same treatment. The walk checks it once per scan
// (#279), but this reopens it by name for every file after that check has run,
// and os.OpenRoot follows a symbolic link — so a root swapped for one mid-scan
// would have its files probed and their frames cached from wherever the link
// points. rootdir.Open refuses a root that is not a directory by Lstat, or whose
// opened descriptor is not the directory that Lstat saw; either is another
// substitution and is refused with ErrNotRegularFile on the same reasoning: the
// file the walk classified is not the one this would open. internal/streaming
// makes the identical check per request (#351).
func openInRoot(rootPath, name string) (*os.File, fs.FileInfo, error) {
	root, err := rootdir.Open(rootPath)
	if errors.Is(err, rootdir.ErrNotDirectory) || errors.Is(err, rootdir.ErrReplaced) {
		return nil, nil, ErrNotRegularFile
	}
	if err != nil {
		// One wording for the Lstat failing and the open failing: an unmounted
		// share fails at the Lstat, and what the scanner reports is the same
		// whichever step it was.
		return nil, nil, pathFree("opening the library root", err)
	}
	defer root.Close()

	// Lstat rather than Stat, and IsRegular rather than !IsDir: this states the
	// policy, refusing a directory, a device node, a socket, a named pipe, and a
	// symbolic link as the final component even one that stays inside the root.
	// os.Root would follow that one — it refuses only an escape, resolving a link
	// that lands back inside itself — and what the walk classified was a regular
	// file, so a link in its place is a substitution whoever can write to the
	// share made.
	//
	// The O_NOFOLLOW os.Root adds is not this check: it catches its own ELOOP and
	// retries against the link's target (os/root_unix.go, rootOpenFileNolog).
	info, err := root.Lstat(name)
	if err != nil {
		// Ahead of pathFree: neither carries an fs sentinel of its own, so
		// wrapped either reaches classifyProbeFailure as ReasonUnreadableFile
		// instead of the honest ReasonNotRegularFile — #96's symptom for a
		// symlinked intermediate, #326's for one replaced by a non-directory.
		if resolutionRefused(err) {
			return nil, nil, ErrNotRegularFile
		}
		return nil, nil, pathFree("looking at the file", err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, ErrNotRegularFile
	}

	// O_NONBLOCK is what bounds this call. open(2) on a named pipe waits for a
	// writer, and no context cancels a syscall stuck in the kernel — two
	// substituted pipes would hold both probe slots for the life of the process,
	// leaving every later scan refused as one already running. On a regular file
	// the flag is a no-op for reads and for ReadAt. What keeps this inside the
	// mount is os.Root resolving each component and refusing an escape, not the
	// O_NOFOLLOW it ORs in — see the Lstat above.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		// The Lstat already refuses an escape or a non-directory substitution;
		// this catches one that landed in the window between the two, as the
		// fstat below does for the last.
		if resolutionRefused(err) {
			return nil, nil, ErrNotRegularFile
		}
		return nil, nil, pathFree("opening the file", err)
	}

	// The Lstat above states a policy about a name; this states a fact about the
	// descriptor. It is what closes the window between the two rather than merely
	// narrowing it: whatever was substituted in between, the handle this returns
	// is a regular file inside the root or nothing is returned at all.
	stat, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, pathFree("reading the file's size", err)
	}
	if !stat.Mode().IsRegular() {
		file.Close()
		return nil, nil, ErrNotRegularFile
	}
	return file, stat, nil
}
