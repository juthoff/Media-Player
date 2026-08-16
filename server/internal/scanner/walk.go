package scanner

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// walkedFile is one file the walk found and could stat: where it is, and the
// pair that decides whether it needs probing again.
type walkedFile struct {
	// relPath is the file's path below the root, cleaned and slash-separated.
	// It is the natural key media_file is stored under, so it has to be the
	// same string on every platform the server is built for.
	relPath string
	// size is the size stat reported.
	size int64
	// modTime is the modification time stat reported.
	modTime time.Time
}

// walkResult is everything one root's walk learned.
type walkResult struct {
	// files are the entries with an indexed extension that could be statted.
	files []walkedFile
	// retained are paths the walk saw but could not use — an unreadable entry,
	// mostly. They are not indexed, and they are deliberately still counted as
	// present, so that the removal pass does not delete the index entry of a
	// file that is plainly still on the mount.
	retained []string
	// findings are the paths that could not be placed, with their reasons.
	findings []finding
}

// walkRoot walks one library root and reports what is under it.
//
// The walk is deliberately cheap on the two operations that cost something over
// SMB. filepath.WalkDir reads a directory once and hands back entries that
// already know whether they are directories, so nothing is statted to find that
// out; and Info is called only for entries whose extension is one the server
// indexes, so a root full of subtitles and artwork costs one directory read per
// directory and nothing else. That difference is most of what makes a rescan of
// an untouched library nearly free.
//
// A directory that cannot be read aborts the whole root. It is never treated as
// an empty directory: doing so would make a mount that hiccuped indistinguishable
// from a library somebody emptied, and the removal pass would then delete every
// title below it. The caller leaves the root's rows exactly as they were.
//
// The error is errRootUnreadable, ctx.Err, or nil — never the underlying
// *fs.PathError, whose message embeds the absolute path.
func (s *Scanner) walkRoot(ctx context.Context, lib library.Library) (walkResult, error) {
	var result walkResult

	err := filepath.WalkDir(lib.Path, func(path string, entry fs.DirEntry, err error) error {
		// Checked per entry rather than per directory: a root with one enormous
		// flat folder would otherwise not notice a shutdown until it finished.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if err != nil {
			// WalkDir reports an error either for the root itself, where entry
			// is nil, or for a directory it could not read. Both are the abort
			// case above. The cause is logged here, with the path unwrapped out
			// of it the way cmd/mediaserver does, and does not travel further.
			if entry == nil || entry.IsDir() {
				s.logger.WarnContext(ctx, "a directory under a library root could not be read",
					"library", lib.Name, "error", bareCause(err))
				return errRootUnreadable
			}
			// Unreachable: WalkDir reports an error only for the root and for a
			// directory it could not read, both of which are handled above. A
			// file that cannot be examined surfaces through entry.Info below,
			// which reports it rather than dropping it.
			return nil
		}

		if entry.IsDir() {
			// The root itself is never a candidate for skipping, whatever it is
			// called. skipDir is where issue #50 attaches: it decides nothing
			// today, and dotfile and AppleDouble handling belongs in it.
			if path != lib.Path && skipDir(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}

		relPath, ok := relativeTo(lib.Path, path)
		if !ok {
			// Unreachable in practice — WalkDir builds every path by joining
			// onto the root it was given. Reported rather than dropped, because
			// the one thing this package must never do is lose a file silently.
			result.findings = append(result.findings, finding{reason: naming.ReasonPathNotRelative})
			return nil
		}

		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			// Checked before the extension so that a symbolic link to a
			// directory is reported as what it is rather than as a file with an
			// unrecognised extension. Links are never followed; see
			// ReasonNotRegularFile.
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			return nil

		case !s.indexes(entry.Name()):
			result.findings = append(result.findings, finding{relPath, ReasonUnplayableExtension})
			return nil

		case !entry.Type().IsRegular():
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			s.logger.WarnContext(ctx, "a file under a library root could not be examined",
				"library", lib.Name, "error", bareCause(err))
			result.findings = append(result.findings, finding{relPath, ReasonUnreadableFile})
			result.retained = append(result.retained, relPath)
			return nil
		}

		result.files = append(result.files, walkedFile{
			relPath: relPath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return walkResult{}, err
	}

	// WalkDir walks each directory in lexical order, so files and findings
	// arrive sorted and nothing downstream has to sort them to be reproducible.
	return result, nil
}

// indexes reports whether a filename's extension is one this server indexes.
//
// The comparison is on the lowercased extension, because a mount populated from
// several machines carries both ".MP4" and ".mp4" and they are the same file
// format. The configured list is already lowercase — config.Validate refuses
// anything else — so only the filename needs folding.
func (s *Scanner) indexes(name string) bool {
	_, ok := s.extensions[strings.ToLower(filepath.Ext(name))]
	return ok
}

// skipDir reports whether a directory should not be descended into.
//
// Nothing is skipped today, and this function exists so that there is one place
// for that to change. Issue #50 is the change it is waiting for: a macOS client
// writing to an SMB share leaves a ".DS_Store" and a "._" resource fork beside
// every real file, and each of those becomes its own unmatched row until the
// walk declines to look at them.
func skipDir(string) bool { return false }

// relativeTo returns path as a cleaned, slash-separated path below root.
//
// ToSlash is not cosmetic. The relative path is media_file's natural key and is
// served to clients as UnmatchedFile.path, so it has to be the same string
// whether the server was built for the Pi it deploys to or the machine it was
// developed on.
//
// It reports false for a path that is not below root, which also rejects the
// parent segments filepath.Rel would otherwise produce — a stored path that
// climbs out of its root would put a piece of the mount layout in a value the
// contract promises never discloses one.
func relativeTo(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", false
	}

	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// bareCause strips the context a filesystem error carries so that it can be
// logged.
//
// An *fs.PathError renders the absolute path it failed on, and a library root
// is a mount point. Unwrapping leaves the errno — "no such file or directory",
// "permission denied" — which is the part an operator can act on; the library's
// configured name, logged alongside, is what identifies which root it was. This
// is the same treatment cmd/mediaserver gives the same class of error at
// startup.
func bareCause(err error) error {
	if unwrapped := errors.Unwrap(err); unwrapped != nil {
		return unwrapped
	}
	return err
}
