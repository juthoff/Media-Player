package library

import "time"

// UnmatchedFile is a file the scanner found but could not place: no leading
// episode number, no season folder, an extension this server never plays, or a
// file it could not read at all.
//
// Nothing is dropped silently. A file that cannot be placed under a title is
// recorded with a reason and surfaced in the scan report, whether or not it
// also has a media_file row — a file ffprobe could read keeps that row
// regardless of whether a name could be built from it, so this record does
// not imply the file went unindexed. The alternative to recording it at all
// — a library that is quietly smaller than the disk it came from — gives the
// household no way to find out what is missing.
type UnmatchedFile struct {
	// ID is the opaque identifier of this record.
	ID string
	// LibraryID is the root the file was found under. Nil when the walk failed
	// before it could attribute the file to a root.
	LibraryID *string
	// Path is the file's path relative to its library root: always relative,
	// always cleaned, never containing a parent segment and never a resolved
	// symlink target outside the root. The mount point is not disclosed.
	//
	// The value comes from a filename, so it is attacker-influenced in the same
	// sense every title in this index is. Render it as text.
	//
	// It is not always the bytes on disk. The scanner scrubs control and bidi
	// characters from it and writes a backslash as \u{5C}, and under the
	// lookalike reasons writes it through naming.EscapeLookalikePath instead, so
	// a backslash escape such as \u{200B} stands for a rune that would otherwise
	// draw alike (#424) and never for text in the name. Do not open a file by
	// it.
	Path string
	// Reason says why the file could not be placed, in terms a human reading a
	// scan report can act on.
	Reason string
	// SeenAt is when the most recent scan encountered it.
	SeenAt time.Time
}
