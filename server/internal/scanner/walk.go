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
	// size is the file's length in bytes, as stat reported it.
	size int64
	// modTime is the modification time stat reported. It decides nothing on its
	// own: change detection compares it and size as a pair, because neither is
	// trustworthy alone across SMB.
	modTime time.Time
}

// walkResult is everything one root's walk learned.
//
// A walk that failed returns the zero value instead, so every field here
// describes a walk that ran to its own end — truncated or not.
type walkResult struct {
	// files are the entries with an indexed extension that could be statted.
	files []walkedFile
	// retained are paths the walk saw but could not use — an unreadable entry,
	// mostly. They are not indexed, and they are deliberately still counted as
	// present, so that the removal pass does not delete the index entry of a
	// file that is plainly still on the mount.
	retained []string
	// findings are the paths that could not be placed, with their reasons. An
	// entry carries no path when no single file is responsible for it — the
	// walk's own truncation, and a path that turned out not to be below the
	// root at all.
	findings []finding
	// truncated is whether either of the walk's two budgets cut it short —
	// maxWalkedFiles on how many entries it visits, maxWalkedBytes on how many
	// path bytes those entries spend. Which one tripped is deliberately not
	// recorded: both raise the same single ReasonWalkTruncated finding and have
	// exactly the consequences below, so nothing downstream has cause to
	// distinguish them. The warning logged at the moment of the cut carries both
	// counters, and is where an operator tells the two apart.
	//
	// It is what stops a partial walk from being read as a complete account of
	// the root, and scanRoot consults it twice rather than once: it skips the
	// removal pass, so that nothing past the cut is read as gone from the
	// mount, and it suppresses the empty-root refusal, because a root that
	// spent its whole budget before reaching an indexed file reports no files
	// seen while being nothing like empty.
	//
	// Not the same flag as Status's Report.Truncated, which is the report's own
	// cap on how many entries it will carry. The two are independent: a root
	// whose walk stopped here but whose findings all fit reports Truncated false,
	// with the single ReasonWalkTruncated entry as the only sign of the cut.
	truncated bool
}

// maxWalkedFiles bounds how many entries one root's walk will visit — files,
// directories and findings alike — before it stops.
//
// A walkedFile is a string header plus an int64 and a time.Time, on the order
// of 50 bytes of struct alone; a finding or a retained path is close to just
// its own path bytes. At a generous 300 bytes per entry to cover a household's
// real filenames, 200,000 entries is around 60 MB — a rounding error against
// the roughly 1 GB this server has to work with on the Pi it targets, with
// room left for the rest of the process: ffprobe children forked concurrently,
// the HTTP server, SQLite. The number is chosen to be nowhere near a real
// deployment's file count rather than measured against one — 200,000 files
// under a single library root is not a plausible household library on this
// hardware to begin with — the same "provisional, reasoned rather than
// measured" treatment ProbeMemoryLimit documents for the same reason.
//
// Two things qualify that arithmetic, in opposite directions. It is a ceiling
// on what this cap itself accumulates, since the count below includes entries
// the walk retains nothing at all for — a root deep in directories trips the
// bound holding a fraction of it. But what it accumulates is all it covers: the
// stages downstream copy the same entries again, into the snapshot rootIndex
// holds of the index, the map applyProbes builds of what is currently there,
// the sorted path list the series grouping works from, and the concatenate,
// deduplicate and attribute pipeline a root's report passes through. A root
// sitting at this bound plausibly costs the process several times 60 MB at its
// peak. That still fits the budget above, but with less room than one line of
// arithmetic suggests, so read this figure as the cost of the cap rather than
// the cost of the scan.
//
// It counts every entry the walk visits, not only the ones that reach
// walkResult, and it counts them before the directory/file split and before the
// leading-dot check. A directory costs nothing in files, findings or retained —
// but costs a real os.ReadDir call, and an unbounded tree of subdirectories
// would otherwise run the walk forever without ever tripping a cap that only
// looked at what got kept. The same goes for the dot-named entries the walk
// drops in silence: they spend the budget without ever appearing in the report,
// so a share buried under AppleDouble forks can truncate a root on entries the
// household is never shown. A hidden directory is the one bargain in that — it
// spends one slot and its whole subtree spends none, because fs.SkipDir turns
// the walk back before it descends.
//
// Exactly this many entries are processed. The next entry visited is the one
// that trips the bound, and it is neither indexed nor reported as itself: the
// single ReasonWalkTruncated finding stands in its place, and the walk ends by
// returning fs.SkipAll rather than an error.
//
// What this number cannot bound is the cost of any single os.ReadDir call:
// filepath.WalkDir reads one directory's whole listing before invoking the
// callback for any entry in it, so one directory holding an enormous number of
// files pays that cost in full before the first of its entries is ever counted
// here. Closing that gap means not walking with filepath.WalkDir at all —
// reading each directory in bounded batches by hand — which is a larger change
// than this cap; tracked as #229.
const maxWalkedFiles = 200_000

// maxWalkedBytes bounds how many path bytes one root's walk will spend across
// every relative path it computes, on top of maxWalkedFiles' bound on their
// count.
//
// maxWalkedFiles' own arithmetic assumes 300 bytes per entry, a generous
// figure for a household's real filenames — but a relative path is built from
// whatever names are actually on the mount, and a share is written to by
// whatever wrote the files on it. Nested far enough, a path can run past 4 KB
// before hitting a filesystem's own PATH_MAX, which is 13x that assumption. At
// exactly maxWalkedFiles entries of that length, the walk would hold closer to
// 800 MB of path bytes alone — enough on its own to take the Pi down — while
// never tripping the entry-count cap at all. 64 MiB is chosen so that
// maxWalkedFiles' own documented case (200,000 entries at the assumed 300
// bytes, ~60 MB) finishes comfortably under it, while an entry near PATH_MAX
// trips this bound after only a few tens of thousands of them rather than
// after two hundred thousand.
//
// Charged the way maxWalkedFiles is charged for a file — on being visited, not
// on being kept — but not for a directory: nothing here has a relative path to
// charge until relativeTo runs, and that only happens once an entry has
// already been ruled a file. A flood of dot-named files with long names still
// costs real allocation and comparison work even though none of them are
// retained, and a budget that only charged what got kept would miss exactly
// the entries this exists to bound; an unbounded tree of directories is
// maxWalkedFiles' problem to catch instead, which it does, since every
// directory does spend a slot there.
const maxWalkedBytes = 64 << 20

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
// An ordinary file or directory whose name begins with "." is excluded outright
// — not descended into, not statted, not reported — whatever its extension
// says, and the root itself is exempt however it is named. That makes it the
// one thing this walk drops without a finding to show for it. What an entry is
// outranks what it is called, though: a dot-named symbolic link or device node
// is still reported as the irregular thing it is, because a name is a weaker
// claim than a file type when the question is whether the entry could lead
// somewhere outside the root.
//
// A directory that cannot be read aborts the whole root. It is never treated as
// an empty directory: doing so would make a mount that hiccuped indistinguishable
// from a library somebody emptied, and the removal pass would then delete every
// title below it. The caller leaves the root's rows exactly as they were.
//
// A root that would otherwise visit more than maxWalkedFiles entries — files
// and directories both — stops instead: one ReasonWalkTruncated finding is
// recorded and nothing past that point is walked, statted or reported. The
// bound counts what this walk drops as well as what it keeps — the hidden names
// above included, which is why a root can be cut short by entries that appear
// nowhere in its report; maxWalkedFiles carries the whole rule. A second,
// independent bound — maxWalkedBytes — stops the walk the same way on the axis
// entry count cannot reach at all: names long enough that a plausible count of
// them would still hold more path bytes than this server can spare, however
// few entries that took.
// filepath.WalkDir visits one root's directories in a fixed, lexical order, so
// a rescan of an unchanged tree keeps the same entries and stops in the same
// place — a pathological root reports the same truncated shape every time
// rather than a different arbitrary slice.
//
// The result says whether this happened (walkResult.truncated), which is what
// keeps a partial walk from being mistaken for proof that everything past the
// cut is gone: the caller skips its removal pass entirely on a truncated root,
// the same protection errRootUnreadable already gives a directory that could
// not be read, rather than deleting rows for files this run never got far
// enough to see.
//
// That bound is on entries visited and not on what visiting one costs: a single
// enormous directory is still read whole before any of it is counted. See
// maxWalkedFiles, which is where the limitation and its remedy are recorded.
//
// The error is errRootUnreadable, ctx.Err, or nil — never the underlying
// *fs.PathError, whose message embeds the absolute path.
func (s *Scanner) walkRoot(ctx context.Context, lib library.Library) (walkResult, error) {
	var result walkResult
	var visited, pathBytes int

	// Shared by both budgets below, so that tripping either one leaves the same
	// single finding, the same warning shape, and the same fs.SkipAll — a
	// second, differently-worded truncation would be exactly the kind of
	// divergence dedupeFindings' path-keyed dedup does not protect against for
	// a pathless reason.
	truncate := func(cause string, limit int) error {
		// fs.SkipAll unwinds the whole walk and filepath.WalkDir never calls the
		// callback again, so neither site can reach this twice: belt and braces.
		if !result.truncated {
			// Logged before the truncation finding below is appended, so files
			// and findings report what the walk actually accumulated rather than
			// counting the one entry that announces the cut. visited and
			// pathBytes are logged regardless of which one tripped, so an
			// operator can tell a library that has genuinely outgrown the bound
			// from a flood of entries the report never names — a large visited
			// with a small files/findings count, or a small pathBytes with an
			// enormous visited, points at the latter.
			s.logger.WarnContext(ctx, "a library root holds more than the walk will process in one scan",
				"library", lib.Name, "cause", cause, "limit", limit,
				"visited", visited, "pathBytes", pathBytes,
				"files", len(result.files), "findings", len(result.findings))
			result.findings = append(result.findings, finding{reason: ReasonWalkTruncated})
			result.truncated = true
		}
		return fs.SkipAll
	}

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

		// Counted before the directory/file split, and before isHidden: every
		// entry reaching this point already cost a slot in its parent
		// directory's listing, whatever it turns out to be. A directory
		// contributes nothing to files, findings or retained on its own — but
		// an unbounded tree of subdirectories, or an unbounded run of
		// dot-named ones, would otherwise never trip a cap that only counted
		// what ended up kept.
		visited++
		// Post-increment then a strict ">" is what makes the bound inclusive; the
		// end-to-end walk-bound scenario counts findings against that arithmetic.
		if visited > maxWalkedFiles {
			return truncate("entries", maxWalkedFiles)
		}

		if entry.IsDir() {
			// The root itself is never a candidate for skipping, whatever it is
			// called.
			if path != lib.Path && isHidden(entry.Name()) {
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

		// Charged for every relative path this walk computes, not only the ones
		// that end up kept: a symbolic link, a device node and a dot-named file
		// all compute one before anything decides whether to retain it, and a
		// flood of any of them under long enough names spends real allocation
		// and comparison work whether or not the name is ever reported. See
		// maxWalkedBytes — this is the axis maxWalkedFiles cannot bound, since
		// a household's real filenames are the assumption behind its count, not
		// a guarantee about what is actually on the mount.
		pathBytes += len(relPath)
		if pathBytes > maxWalkedBytes {
			return truncate("bytes", maxWalkedBytes)
		}

		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			// Checked before isHidden and the extension: a symbolic link is
			// reported as what it is regardless of what its name looks like,
			// because a link is the one thing here that could point outside the
			// root. A dot-named link is rarer than an ordinary dotfile and worth
			// the report; #50's flood is entirely ordinary regular files, so
			// nothing this issue exists to fix is lost by checking here first.
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			return nil

		case !entry.Type().IsRegular():
			// Checked ahead of isHidden for the same reason: a named pipe or a
			// device node is worth reporting as what it is, dot-named or not.
			//
			// This also moved it ahead of the extension check below, which is a
			// real change and not just a side effect to overlook: a pipe or
			// device node named with an unindexed extension used to report
			// ReasonUnplayableExtension, and now reports ReasonNotRegularFile
			// regardless of its name. The new answer matches what that reason
			// already claims to cover — "a symbolic link, a device node, a
			// socket or a named pipe" — with no extension caveat.
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			return nil

		case isHidden(entry.Name()):
			// Checked ahead of the extension check specifically, because
			// "._Foo.mp4" carries the same extension as the real sibling it
			// shadows and would otherwise be probed as if it were media.
			// Silently skipped rather than reported: these are artifacts of the
			// client that wrote them, not something the household can act on,
			// and reporting one per real file is the flood issue #50 exists to
			// stop.
			//
			// Skipped is not retained: the name reaches neither list, so a row
			// an earlier version indexed for a fork is removed on this run.
			return nil

		case !s.indexes(entry.Name()):
			result.findings = append(result.findings, finding{relPath, ReasonUnplayableExtension})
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

// isHidden reports whether a name is one the walk excludes outright: a
// directory it will not descend into, or a file it will not treat as media.
//
// It is true for any name starting with ".": ".DS_Store" and a "._" AppleDouble
// resource fork are what a macOS client leaves beside every real file on an SMB
// share, in quantity, and a directory like ".AppleDouble" or ".Trashes" is the
// same problem one level up. Neither macOS itself nor this server has any use
// for the walk descending into or reporting on any of it.
//
// It judges a base name and not a path, so exempting the library root is the
// caller's job: a household that mounted its share somewhere hidden configured
// that path deliberately, and a walk that pruned the root it was handed would
// report a clean run over an empty library.
//
// The two callers return differently on true, and that is deliberate rather
// than an inconsistency to tidy away: the directory branch returns fs.SkipDir
// to stop descent, while the file case — reached only for an entry already
// ruled an ordinary regular file — returns plain nil. fs.SkipDir from a
// non-directory is not the no-op it looks like: WalkDir reads it as "skip the
// rest of the containing directory", so returning it beside a ".DS_Store"
// would drop the real films that sort after it in the same folder.
func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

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
