package media

import (
	"io/fs"
	"os"
	"syscall"
)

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
// merely could not read. Every other failure is the filesystem's, wrapped
// through pathFree with what was being attempted and stripped of the path it
// named, so errors.Is against fs.ErrNotExist and fs.ErrPermission still holds.
//
// One case falls outside that split: a component above the last that has become
// a link out of the root is refused by os.Root as it resolves, carrying neither
// the sentinel nor an fs error, so nothing downstream can tell it from a file
// that would not open. Issue #96, and Probe's own documentation.
func openInRoot(rootPath, name string) (*os.File, fs.FileInfo, error) {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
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
