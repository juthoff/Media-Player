package media

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// maxSidecarBytes is the most of a sidecar ReadSidecar will read. A Kodi
// .nfo is a few kilobytes of XML; one past this is a fact about the file
// rather than about any plot it might hold, and the whole of it is never
// buffered — the cap bounds the read itself, not only what is kept.
const maxSidecarBytes = 64 << 10

// maxDescriptionRunes is the longest description ReadSidecar returns, in
// characters. A plot is a paragraph or two; the cap keeps a row and an API
// response bounded by something other than the sidecar cap, and counts runes
// rather than bytes so a cut never lands inside a character.
const maxDescriptionRunes = 4000

// maxDescriptionBytes is the same cap in bytes, applied alongside the rune
// cap. Four thousand runes of a four-byte script are 16 KiB, and a series
// of several thousand episodes serves every one of its descriptions in one
// response, so the byte form is what bounds that response rather than the
// character form (a scan's per-root budget is internal/scanner's own). A
// text that is longer in bytes than this is cut at the last whole rune that
// fits.
const maxDescriptionBytes = 8 << 10

var (
	// ErrNoDescription reports that the sidecar was read and holds nothing
	// usable: no root element this package knows, no <plot> or <outline>
	// under it, only blank ones, or a plot the decoder gave up inside — and a
	// file that is not XML at all, which a Kodi sidecar occasionally is when
	// a scraper wrote a bare URL and nothing else. It is a fact about that
	// file, worth a debug line and nothing more; the scanner records no
	// description and carries on.
	ErrNoDescription = errors.New("media: the sidecar carries no description")

	// ErrSidecarTooLarge reports that the sidecar is larger than
	// maxSidecarBytes and was not read. Nothing that size is a plot, so it is
	// a fact about the file's content on the same terms as ErrNoDescription.
	ErrSidecarTooLarge = errors.New("media: the sidecar exceeded the size limit")
)

// sidecarRoots are the Kodi root elements this package reads a plot from,
// one per kind of title: a movie's own .nfo, a series folder's tvshow.nfo, a
// season folder's season.nfo and an episode's own .nfo.
var sidecarRoots = map[string]bool{
	"movie":          true,
	"tvshow":         true,
	"season":         true,
	"episodedetails": true,
}

// lineBreakElements are the HTML elements a scraper leaves inside a plot
// that stand for a line break. Each contributes a newline to the text, so
// the words on either side do not run together once the tag itself is gone.
var lineBreakElements = map[string]bool{
	"br": true,
	"p":  true,
}

// ReadSidecar reads the plot of the Kodi-style .nfo at relPath beneath
// rootPath and returns it cleaned: trimmed, with every control and format
// character other than newline and tab removed, and cut to
// maxDescriptionRunes and maxDescriptionBytes.
//
// relPath is the slash-separated, root-relative form the walk recorded, the
// same shape Probe and Extract take. It is cleaned and checked local before
// anything is opened, and the open goes through openInRoot, so a sidecar
// swapped for a symbolic link, or a component above it that has become one,
// is refused with ErrNotRegularFile exactly as a media file would be — the
// scanner must not read text from anywhere a link planted on the share
// points.
//
// The description is the text of the first <plot> under the first root
// element sidecarRoots names, falling back to the first non-blank <outline>
// when there is no non-blank <plot>. Reading stops at that plot, or at the
// end of the root element, so the bare URL Kodi leaves after </movie> and a
// second <episodedetails> in a multi-episode file are never parsed. The
// decoder is non-strict, resolves HTML entities and auto-closes HTML void
// elements, because scrapers leave &eacute;, &nbsp; and <br> inside a plot
// as a matter of course; a <br> or <p> inside the plot becomes a newline.
// Encodings are UTF-8 and whatever single-byte encoding the WHATWG index
// knows by label — the Windows and ISO families — through the x/text tables
// the module already carries; a label outside that index, and UTF-16 (see
// sidecarCharset), is refused rather than read wrongly.
//
// ctx is honoured before the open, for consistency with Probe and Extract;
// a read already parked on a wedged mount cannot be cancelled, and the
// package comment's section on bounds says as much.
//
// Errors: ErrSidecarTooLarge for a file past maxSidecarBytes,
// ErrNoDescription (possibly wrapping the decoder's own complaint) for a file
// with nothing usable in it, ErrNotRegularFile and the fs errors openInRoot
// returns for one that could not be opened, ctx.Err() for a cancelled
// caller, and a plain error for a root that is not absolute or a relPath
// that leaves it. The first two are facts about the file's content; the
// scanner tells them apart from the rest, which say nothing about it. None
// names the file: a scan logs these beside a library name, and the package
// rule pathFree states applies.
func ReadSidecar(ctx context.Context, rootPath, relPath string) (string, error) {
	if !filepath.IsAbs(rootPath) {
		return "", errors.New("media: an absolute library root is required")
	}
	// Cleaned before the locality check, for the reason Extract's identical
	// lines give (#327).
	name := filepath.Clean(filepath.FromSlash(relPath))
	if !filepath.IsLocal(name) {
		return "", errors.New("media: a path inside the library root is required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	file, info, err := openInRoot(rootPath, name)
	if err != nil {
		return "", err
	}
	defer file.Close()

	// The fstat is of the descriptor about to be read, so this refuses the
	// file as it is rather than as the walk saw it. The LimitReader below
	// still bounds the read for a file that grows in between; a plot it cuts
	// short is refused by firstPlot rather than stored as a fragment.
	if info.Size() > maxSidecarBytes {
		return "", ErrSidecarTooLarge
	}

	decoder := xml.NewDecoder(&controlFreeReader{src: io.LimitReader(file, maxSidecarBytes)})
	decoder.Strict = false
	decoder.Entity = xml.HTMLEntity
	decoder.AutoClose = xml.HTMLAutoClose
	decoder.CharsetReader = sidecarCharset

	return firstPlot(decoder)
}

// firstPlot walks the decoder's tokens to the description ReadSidecar
// describes, and returns ErrNoDescription when there is none. It reads no
// further than it must: a non-blank <plot> returns at once, and the end of
// the root element returns whatever <outline> was seen.
//
// A plot the decoder gave up inside — a bare "<" in the text, or a file the
// byte cap cut short — is never returned, even when some of it was read: a
// fragment stored as the whole plot would be a quiet lie on the detail page,
// where no description at all is an honest gap. The outline, if one was
// read whole before that point, stands in instead.
func firstPlot(decoder *xml.Decoder) (string, error) {
	// depth is how many elements are open. The root is depth 1 and the plot
	// is a direct child of it; the decoder's non-strict mode tolerates a
	// mismatched end tag, so the count can drift on a malformed file, which
	// costs that file its description and nothing more.
	depth := 0
	outline := ""
	for {
		token, err := decoder.Token()
		if err != nil {
			return settle(outline, err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			local := strings.ToLower(t.Name.Local)
			if depth == 1 {
				if !sidecarRoots[local] {
					return "", ErrNoDescription
				}
				continue
			}
			if depth != 2 || (local != "plot" && local != "outline") {
				continue
			}
			text, err := elementText(decoder)
			if err != nil {
				return settle(outline, err)
			}
			// elementText consumed this element's own end tag.
			depth--
			cleaned := cleanDescription(text)
			if cleaned == "" {
				continue
			}
			if local == "plot" {
				return cleaned, nil
			}
			if outline == "" {
				outline = cleaned
			}
		case xml.EndElement:
			depth--
			if depth <= 0 {
				return settle(outline, io.EOF)
			}
		}
	}
}

// settle is what firstPlot returns once it will read no further: the
// outline it has, or ErrNoDescription — bare at a clean end of input, and
// wrapping the decoder's own complaint otherwise, so the debug line the
// scanner writes says why.
func settle(outline string, err error) (string, error) {
	if outline != "" {
		return outline, nil
	}
	if errors.Is(err, io.EOF) {
		return "", ErrNoDescription
	}
	return "", fmt.Errorf("%w: %w", ErrNoDescription, err)
}

// elementText returns the character data inside the element whose start tag
// the decoder has just returned, through to its end tag, with any nested
// element's tags dropped and its text kept — a <b> inside a plot contributes
// its words and nothing else, and a <br> or <p> contributes a line break in
// their place. On a decoder error it returns what it had read along with
// the error; firstPlot decides that a partial read is not worth keeping.
func elementText(decoder *xml.Decoder) (string, error) {
	var text strings.Builder
	nested := 0
	for {
		token, err := decoder.Token()
		if err != nil {
			return text.String(), err
		}
		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.StartElement:
			nested++
			if lineBreakElements[strings.ToLower(t.Name.Local)] {
				text.WriteByte('\n')
			}
		case xml.EndElement:
			if nested == 0 {
				return text.String(), nil
			}
			nested--
		}
	}
}

// cleanDescription turns the raw text of a plot element into what the index
// stores: surrounding whitespace trimmed, every control and format character
// other than newline and tab dropped, and the result cut to
// maxDescriptionRunes and maxDescriptionBytes.
//
// naming.StripControlAndBidi does most of the dropping, for the reason it
// exists: a sidecar is as writable by anyone on the share as a filename is.
// It keeps the whitespace controls a title may carry, though — carriage
// return, vertical tab, form feed, NEL — and a plot has no use for any of
// them, so a second pass takes those too and leaves exactly the two the
// contract names. Invalid UTF-8 the decoder let through is replaced rune by
// rune rather than cut around.
//
// The result is a fresh copy. The decoder's buffer for a plot can be the
// whole 64 KiB read, and strings.Map and strings.TrimSpace return a slice of
// their input when they change nothing, so without the clone every stored
// description would pin the buffer it was cut from for as long as the scan
// holds it (a scan holds a root's worth at once).
func cleanDescription(raw string) string {
	text := naming.StripControlAndBidi(strings.ToValidUTF8(raw, "�"))
	text = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	text = strings.TrimSpace(text)

	// Whichever cap is reached first ends the cut, always on a rune boundary;
	// trimmed again because a cut can leave whitespace at the new end.
	cut := 0
	for runes := 0; cut < len(text) && runes < maxDescriptionRunes; runes++ {
		_, size := utf8.DecodeRuneInString(text[cut:])
		if cut+size > maxDescriptionBytes {
			break
		}
		cut += size
	}
	return strings.Clone(strings.TrimSpace(text[:cut]))
}

// sidecarCharset is the decoder's CharsetReader: it resolves the declared
// encoding through the WHATWG encoding index x/text carries — which treats
// ISO-8859-1 as windows-1252, as every browser does, so the curly quotes
// and dashes Windows-written text carries in 0x80-0x9F decode as the
// punctuation they are rather than as C1 controls — and refuses a label the
// index does not know. Reading a file in a guessed encoding would store
// text that is confidently wrong, where refusing it costs one description
// and leaves a debug line saying why. The decoder never asks for UTF-8,
// which it reads itself.
//
// UTF-16 is refused by name even though the index knows it. The byte filter
// controlFreeReader runs ahead of the decoder, before any declaration has
// been read, and every ASCII character of a UTF-16 file has a zero byte the
// filter would drop — so by the time the decoder found the label the stream
// would already be ruined, and what it handed here could not be decoded.
// Refusing is honest where decoding would be garbage; no scraper this
// package knows of writes UTF-16, so the cost is a text editor's rare
// default rather than a library's worth of plots.
func sidecarCharset(label string, input io.Reader) (io.Reader, error) {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(label)), "utf-16") {
		return nil, fmt.Errorf("media: the sidecar declares an unsupported encoding %q", label)
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return nil, fmt.Errorf("media: the sidecar declares an unsupported encoding %q", label)
	}
	return enc.NewDecoder().Reader(input), nil
}

// controlFreeReader drops the C0 control bytes XML forbids — everything
// below 0x20 other than tab, newline and carriage return — before the decoder
// sees them. encoding/xml refuses such a byte as an illegal character even in
// non-strict mode, which would cost a file its whole plot over one stray
// byte a scraper or an editor left behind; cleanDescription would drop the
// character anyway, so removing it a step earlier changes nothing about the
// result and keeps the file readable. Byte-level, ahead of any charset
// mapping, which is sound for every encoding sidecarCharset returns: in
// UTF-8 and in every single-byte encoding these byte values are the same
// control characters, and no multibyte UTF-8 sequence contains one. It is
// not sound for UTF-16, whose ordinary characters carry zero bytes, which
// is why sidecarCharset refuses that label outright.
type controlFreeReader struct {
	// src is the unfiltered input.
	src io.Reader
}

// Read implements io.Reader, filtering in place in p. It never returns zero
// bytes with a nil error after src made progress: a batch that was all
// forbidden bytes is followed by another read rather than reported as nothing,
// since a zero-byte nil-error return is one io.Reader callers may treat as no
// progress. Each round consumes src, so the loop ends when src does.
func (r *controlFreeReader) Read(p []byte) (int, error) {
	for {
		n, err := r.src.Read(p)
		kept := 0
		for _, b := range p[:n] {
			if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
				continue
			}
			p[kept] = b
			kept++
		}
		if kept == 0 && n > 0 && err == nil {
			continue
		}
		return kept, err
	}
}
