package cachefile

import (
	"regexp"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// Kind names one of the server's flat, id-named caches. Its methods are the
// cache's layout: what an entry is called, which names are entries, and which
// are the residue of an interrupted write.
//
// The two kinds are constants, so no importer can alter one. The zero Kind and
// any value other than the two names no cache, and every method answers for it
// with nothing: no noun, no name, no entry, and a glob that matches no file.
type Kind uint8

const (
	// Thumbnails is the cache of frames, one JPEG per image id
	// (library.ImageID), that getImage serves.
	Thumbnails Kind = iota + 1
	// Subtitles is the cache of converted subtitle tracks, one WebVTT file per
	// subtitle id (library.SubtitleID), that getSubtitle serves.
	Subtitles
)

// layout is what distinguishes one cache's entries from the other's.
type layout struct {
	// prefix is the identifier prefix every entry's id starts with, without the
	// underscore that follows it.
	prefix string
	// extension is what a finished entry's name ends in, dot included.
	extension string
	// noun is the word for the cache, and for one entry in it, in a log line
	// or an error message.
	noun string
	// id matches exactly the ids this cache's minter produces.
	id *regexp.Regexp
}

// layouts holds each Kind's layout at the index the Kind is. Index zero is the
// zero Kind's, and holds nothing.
var layouts = [...]layout{
	Thumbnails: newLayout(library.PrefixImage, ".jpg", "thumbnail"),
	Subtitles:  newLayout(library.PrefixSubtitle, ".vtt", "subtitle"),
}

// newLayout builds the layout of the cache whose ids carry prefix, compiling
// the id shape from it: the prefix, an underscore and 128 bits as 26 characters
// of lowercase unpadded base32, which is what library.ImageID and
// library.SubtitleID mint.
func newLayout(prefix, extension, noun string) layout {
	return layout{
		prefix:    prefix,
		extension: extension,
		noun:      noun,
		id:        regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `_[a-z2-7]{26}$`),
	}
}

// layout returns k's layout, and false for a Kind that names no cache.
func (k Kind) layout() (layout, bool) {
	if k != Thumbnails && k != Subtitles {
		return layout{}, false
	}
	return layouts[k], true
}

// Noun returns the word a log line or an error message names the cache by,
// and one entry in it: "thumbnail" or "subtitle". It is empty for a Kind that
// names no cache.
func (k Kind) Noun() string {
	l, _ := k.layout()
	return l.noun
}

// Name returns the name, within the cache directory, the entry with this id is
// stored under: the id followed by the cache's extension. It reports false, and
// no name, for an id that is not exactly the shape the cache's minter produces.
//
// The shape is checked before anything is joined, and this is the only function
// that builds an entry's name, so a caller cannot hold a name for an id that
// was not checked. That is what lets a handler pass an id straight out of a URL:
// a name this returns is a single path component with no separator and no dot
// segment in it, whatever the id was. It is a property of the string, not of
// what the name resolves to; a caller still opens it through an *os.Root, which
// is what refuses a symlink standing at the name.
//
// The package comment gives the reasons for the flat layout and for the narrow
// shape.
func (k Kind) Name(id string) (name string, ok bool) {
	l, known := k.layout()
	if !known || !l.id.MatchString(id) {
		return "", false
	}
	return id + l.extension, true
}

// EntryID returns the id a listed name would be the finished entry of: name
// without the cache's extension, when name ends in that extension and what is
// left starts with the cache's prefix and an underscore. It reports false for
// any other name, which is not this cache's to touch.
//
// It is Name read backwards, deliberately more loosely: the prefix and the
// extension, not the full id shape. The sweep that calls it decides what to
// keep by whether the index still names the id, and matching the digest width
// as well would quietly stop collecting orphans the day that width moved, a
// leak rather than a deletion, but an unnoticed one. An id it returns is
// therefore not one to hand to a path; Name is.
//
// A half-written entry's name ends in a dot and digits rather than in the
// extension, so it is never an entry here. TempGlob matches those.
func (k Kind) EntryID(name string) (id string, ok bool) {
	l, known := k.layout()
	if !known {
		return "", false
	}
	id, ok = strings.CutSuffix(name, l.extension)
	if !ok || !strings.HasPrefix(id, l.prefix+"_") {
		return "", false
	}
	return id, true
}

// TempGlob returns the filepath.Match pattern for the half-written entries a
// write leaves in the cache when a process dies between creating its temporary
// file and renaming it into place.
//
// A temporary is named with the finished name, a dot and a run of random
// digits, so the pattern is a complete entry name with ".*" after it, and the
// trailing dot is what keeps a finished entry out of it. It is composed from
// the prefix and the extension rather than written out, so a change to either
// carries the litter sweep with it. What it cannot follow is a change to the
// dot and digits themselves, which internal/scanner's createTemp appends.
//
// Match it against an entry's bare name, never against a joined path: a cache
// directory whose own name holds a glob metacharacter would otherwise match
// nothing. For a Kind that names no cache it is the empty pattern, which
// matches no file name.
func (k Kind) TempGlob() string {
	l, known := k.layout()
	if !known {
		return ""
	}
	return l.prefix + "_*" + l.extension + ".*"
}
