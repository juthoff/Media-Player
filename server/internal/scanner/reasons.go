package scanner

import "unicode/utf8"

// Why the scan could not place a file, for the cases that arise before or
// instead of parsing.
//
// These sit beside internal/naming's Reason constants and are the same kind of
// thing: they are persisted in unmatched_file.reason and served to clients as
// UnmatchedFile.reason, which makes them API text rather than diagnostics.
// Changing one leaves rows written by an older build reading differently, so
// the set is kept visible at once.
//
// None of them contains a path, a folder name, an extension, or anything else
// copied off the mount. UnmatchedFile.Path is where a name goes, and a name on a
// shared drive is written by whoever can write to that drive. It is the file's
// own path for all but the two truncation reasons, which describe a condition no
// single file is responsible for and carry a folder's name or nothing at all.
const (
	// ReasonUnplayableExtension is a file whose extension is not one this
	// server indexes. It is recorded rather than skipped because a library that
	// is quietly smaller than the disk it came from gives the household no way
	// to discover what is missing — the same rule that governs everything else
	// in this table.
	ReasonUnplayableExtension = "the file's extension is not one this server plays"

	// ReasonNotRegularFile is a symbolic link, a device node, a socket or a
	// named pipe where a file was expected. Symbolic links in particular are
	// never followed: a link out of the root would produce a stored path that is
	// not below it, and a link back into the root a cycle the walk has no
	// defence against.
	//
	// Two passes write it. The walk records it for an entry that was already one
	// of those when it was classified; the probe pass records it for a file that
	// stopped being a file between the walk and the probe, a directory included.
	// The second is the ordinary case on a share the household can write to, and
	// it keeps whatever row the file already had rather than dropping it.
	ReasonNotRegularFile = "not a regular file"

	// ReasonUnreadableFile is a file the walk or the probe could not open,
	// which on this server usually means a permission the mount does not grant.
	// The file's existing index entry is kept: a file nobody can read this
	// minute is not a file that has gone.
	ReasonUnreadableFile = "the file could not be read"

	// ReasonProbeTimedOut is a file ffprobe did not finish reading in the time
	// allowed, which is what a wedged mount looks like from here. Kept for the
	// same reason as ReasonUnreadableFile: the timeout says nothing about the
	// file's content.
	ReasonProbeTimedOut = "the file could not be read within the time allowed"

	// ReasonProbeOutputTooLarge is a file ffprobe described at more length than
	// the probe will hold. A constant rather than the error's own text, which
	// renders with a Go package prefix and would reach a client through the scan
	// report.
	ReasonProbeOutputTooLarge = "the file's media details were too large to read"

	// ReasonWalkTruncated is not one file's own problem: this root holds more
	// than one walk will take on — more entries than it will visit, counting
	// directories and the names the walk drops in silence along with the files;
	// or more path bytes than it will hold; or more nesting than it will
	// descend — and whatever was past the point it stopped is neither indexed
	// nor reported this run. It is not treated as removed either: a walk that
	// never reached a file is not proof the file has left the mount, so
	// scanRoot skips its removal pass entirely for a truncated root, the same
	// protection an unreadable directory already gets.
	//
	// A rescan of an unchanged root stops in much the same place, but that is
	// an observation about the mount rather than a promise this package makes:
	// the walk visits entries in whatever order the filesystem returns them and
	// re-sorts nothing, so which entries fall past the cut can move if that
	// order does. What cannot move is the consequence — nothing past the cut is
	// read as removed, whichever entries landed there, and none of it rejoins
	// the index until the root shrinks back under the bound or the bound is
	// raised. Carries no path, the same convention naming.ReasonPathNotRelative
	// uses for a finding no single file is responsible for.
	ReasonWalkTruncated = "the scan stopped early because this library holds more files than one scan will process"

	// ReasonSeriesFolderTruncated is a series folder with more files below it
	// than one call into internal/naming will take at once: the whole-series
	// numbering rules need every file below a folder together, which is what
	// makes that folder's own size the caller's problem rather than naming's.
	// Files past the cap are not reported individually, the same way
	// ReasonWalkTruncated's are not: this one entry stands for all of them, and
	// its path is the folder's name rather than any one file's. What it costs
	// is much less, though — those files were walked, probed and indexed before
	// the grouping ever saw them, so they keep their rows and stay playable, and
	// only their season and episode numbers are missing.
	ReasonSeriesFolderTruncated = "this series folder holds more files than one scan will number at once"
)

// maxReasonRunes bounds a reason built from ffprobe's own diagnostic.
//
// Every other reason in this package and in internal/naming is a constant, so
// this bound applies to exactly one source: the message inside a
// *media.ProbeError, which ffprobe composed from a file this household did not
// necessarily write. It is stored in the index and served in a scan report, and
// two hundred runes is far more than any real ffprobe message and far less than
// a filename crafted to bloat the report.
const maxReasonRunes = 200

// truncateReason bounds a reason to maxReasonRunes, cutting on a rune boundary
// so that a multi-byte character is never split into invalid UTF-8 on its way
// into a STRICT TEXT column.
func truncateReason(reason string) string {
	if utf8.RuneCountInString(reason) <= maxReasonRunes {
		return reason
	}

	runes := 0
	for offset := range reason {
		if runes == maxReasonRunes {
			return reason[:offset]
		}
		runes++
	}
	return reason
}
