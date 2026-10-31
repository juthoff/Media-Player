// Package rootdir opens a library root as an *os.Root, and refuses one that is
// not the directory standing at its configured path.
//
// Three packages open a library root by name — internal/scanner once per walk
// (#279), internal/media and internal/streaming once per file or request (#351)
// — and internal/api opens the thumbnail cache directory the same way on every
// getImage request. Each needs the same assurance before resolving anything
// beneath it. The share
// is writable by anyone on it, so the directory a configured path names can have
// been swapped for a symbolic link to somewhere else, and os.OpenRoot follows
// one: it is a plain open(2) with no O_NOFOLLOW. Open therefore Lstats the path
// first, refusing a symbolic link or anything else that is not a directory, then
// opens it and compares that Lstat against a Stat taken through the opened
// descriptor with os.SameFile. Device and inode cannot be matched by a
// substitute, however it is named, so a directory swapped in between the two
// calls is refused as well. This lives in one place so that the four copies it
// replaced cannot drift apart.
//
// # Errors
//
// Every error tells the caller which step refused the root, so that each can map
// it to its own outcome — the scanner logs the open failure under a different
// message from the rest, media folds the two substitutions into its
// not-a-regular-file sentinel, streaming turns all of them into a 404, and api
// treats a missing cache directory as a thumbnail not cached yet:
//
//   - the Lstat failing returns the filesystem's own cause, so errors.Is against
//     fs.ErrNotExist and fs.ErrPermission holds;
//   - a path that is not a directory by Lstat returns ErrNotDirectory;
//   - os.OpenRoot failing returns an *OpenError wrapping its cause;
//   - a descriptor that is not the directory the Lstat saw returns ErrReplaced,
//     and one that cannot be stat'ed to tell returns ErrReplaced wrapped with
//     that stat's cause.
//
// None of them names the path. A library root's path is its mount point, and
// every caller either logs these errors or hands them to something that does;
// the *fs.PathError the standard library returns is stripped to its cause before
// it leaves the package.
//
// # Not covered
//
// Only the final component of the path is held to the check. The Lstat and the
// open both follow a symbolic link earlier in the path alike, so the comparison
// passes through it. Above the share's mount point that is the operator's own
// filesystem; below it, a root configured deeper than the mount leaves its
// intermediate directories as swappable by a share writer as the root itself.
//
// The open between the two checks can still block on a named pipe swapped in at
// the path, since os.OpenRoot takes no flags and so no O_NONBLOCK (#281). The
// callers' package documentation records what that residual costs each of them.
package rootdir
