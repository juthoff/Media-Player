package rootdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ErrNotDirectory reports that the path, by Lstat, is not a directory. A
// symbolic link is one such path, however good the directory it points at.
var ErrNotDirectory = errors.New("not a directory")

// ErrReplaced reports that the directory os.OpenRoot opened is not the one the
// Lstat before it saw: something was swapped in at the path between the two
// calls, or the descriptor could not be stat'ed to tell. In the second case it
// is wrapped together with the stat's own cause, so match it with errors.Is.
var ErrReplaced = errors.New("the root directory changed after it was checked")

// OpenError reports that os.OpenRoot refused a path its Lstat had accepted as a
// directory — on a library root, almost always a permission it lacks. It is a
// type rather than a sentinel so that a caller can tell this step apart and
// still reach the errno underneath with a single unwrap.
type OpenError struct {
	// Err is the cause os.OpenRoot gave, already stripped of the path.
	Err error
}

// Error returns the cause's own text, which names no path.
func (e *OpenError) Error() string { return e.Err.Error() }

// Unwrap returns the cause, so errors.Is against fs.ErrPermission holds.
func (e *OpenError) Unwrap() error { return e.Err }

// Open opens the directory at path as an *os.Root, refusing one that is not a
// directory by Lstat or whose opened descriptor is not the directory that Lstat
// saw. The caller owns the root and must close it; on any error the root is nil
// and nothing is left open. See the package documentation for the error
// contract.
func Open(path string) (*os.Root, error) {
	checked, err := check(path)
	if err != nil {
		return nil, err
	}
	return enter(path, checked)
}

// check returns the Lstat of path, refusing anything that is not a directory.
// Lstat rather than Stat is the point: os.OpenRoot follows a symbolic link, so
// this is the one place a link standing in for the root is seen as one.
func check(path string) (fs.FileInfo, error) {
	checked, err := os.Lstat(path)
	if err != nil {
		return nil, bare(err)
	}
	if !checked.IsDir() {
		return nil, ErrNotDirectory
	}
	return checked, nil
}

// enter opens path with os.OpenRoot and confirms the descriptor is the
// directory checked describes. The Stat goes through the descriptor rather than
// resolving the path again, so it describes what was actually opened; os.SameFile
// then compares device and inode, which a substitute cannot match however it is
// named.
func enter(path string, checked fs.FileInfo) (*os.Root, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, &OpenError{Err: bare(err)}
	}
	opened, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		// Still ErrReplaced, since a root that cannot describe itself is not one
		// this can vouch for, but with the cause kept: an EIO here is a dying
		// mount, and logging it as a swap would send an operator looking for one.
		return nil, fmt.Errorf("%w: %w", ErrReplaced, bare(err))
	}
	if !os.SameFile(checked, opened) {
		_ = root.Close()
		return nil, ErrReplaced
	}
	return root, nil
}

// bare returns the cause inside a *fs.PathError, or err itself when it is not
// one. A library root's path is its mount point, and every caller of Open either
// logs the error or hands it on to something that does.
func bare(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}
