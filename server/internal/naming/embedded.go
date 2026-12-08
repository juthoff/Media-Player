package naming

import "github.com/juthoff/Media-Player/server/internal/textsafe"

// Embedded is what one file's own metadata says about where it belongs in a
// series — the MP4 atoms tvsn, tves and ©nam — handed to ParseSeries through
// Override.Embedded so that each field outranks the path it would otherwise be
// read from (#599). A nil field is a tag the file does not carry, and leaves
// that field to the path exactly as before.
//
// Plain values rather than internal/media's or internal/library's types:
// internal/media imports this package for its bounds, so this package cannot
// import it back, and a caller reading tags from anywhere else hands over the
// same three numbers.
type Embedded struct {
	// Season is the season number the file says it belongs to. It wins outright
	// over the season folder, so a file tagged with one needs no recognised
	// season folder above it at all — loose in the series folder, nested deeper,
	// or in a folder that lost its number to another. Zero is specials, as for a
	// folder.
	Season *int
	// Episode is the season-relative episode number the file says it is. It
	// wins over the digits at the front of the filename, and so places a file
	// whose name has none. Being season-relative by definition, it never reads
	// as an absolute number, whatever the folder's other files do.
	Episode *int
	// Title is the episode title the file says it has, taken in place of what
	// followed the filename's number when EmbeddedTitle accepts it.
	Title *string
}

// EmbeddedTitle is the title an embedded tag supplies, or nil when it supplies
// none: tag is nil, or holds only characters that render as nothing.
//
// A tag is as writable as a filename, and its text reaches this package already
// scrubbed by internal/media but never asked whether it draws anything. A ©nam
// made of a Hangul filler alone would otherwise outrank a perfectly good
// filename and index the title under a blank — the case textsafe.VisiblyEmpty already
// refuses for a title read off a path (#342), so a tag is held to the same rule
// rather than to a weaker one.
func EmbeddedTitle(tag *string) *string {
	if tag == nil || textsafe.VisiblyEmpty(*tag) {
		return nil
	}
	return tag
}
