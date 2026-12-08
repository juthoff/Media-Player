// Package textsafe makes untrusted text safe to show: it strips, tests, folds
// and escapes the characters that draw nothing, reorder what is drawn around
// them, or draw exactly like other characters, in text this server did not
// write and is about to put in a log line, a JSON response or the UI.
//
// The text is a file or folder name on a share anyone in the household — or
// anything with write access — can write to, a tag or sidecar inside such a
// file, a device name a pairing request sends, or a Host header. None of it is
// rejected for what it contains. Each function here answers one narrow
// question about it, and the caller decides what the answer means.
//
// # What belongs here
//
// Four groups of functions, one file each:
//
//   - The strip (strip.go). StripControlAndBidi removes control and format
//     characters from text that will be shown as a title or a line of display
//     text, SingleLine also collapses its whitespace, and VisiblyEmpty asks
//     whether what is left draws anything at all. DropsFromTitle, IsKeptJoiner,
//     DrawsNothing and IgnorableBeyondFormat are the rune predicates they are
//     built from, exported so that internal/naming's own trims and scrubs read
//     the same sets rather than restating them.
//   - The rendering fold (rendered.go). RenderedName, RenderedFileName and
//     RenderedPath reduce a name to what it looks like on screen, for comparing
//     two names and never for showing one.
//   - The script rule (script.go). ScriptTwins and MixedScripts ask whether
//     rendered titles differ, or are spelled, across scripts.
//   - The escapes (escape.go). EscapeControlAndBidi and EscapeLookalikePath
//     write a path out with every such character spelled as \u{HEX}, losing
//     nothing, so that a report row is a key that still decodes to the file;
//     EscapedControlAndBidiWidth and EscapedLookalikeWidth give the length of
//     that form without building it.
//
// IsASCII (ascii.go) is the byte test the lookalike escape short-circuits on
// and internal/config holds a host name to.
//
// The strip loses information and the escapes do not, which is the choice
// between them: a title drops what carries none of the title, while a path
// that keys a row has to stay one path.
//
// # What does not
//
// Nothing here parses a path. Which part of a name is a title, a year, a
// season or an episode number, which names claim one slot, which claimant
// wins and what is reported for the rest are internal/naming's rules, built on
// these functions. The doc comments in this package explain a rule by the
// title or the report row it protects, so they name internal/naming's
// functions — trimTitle, seriesTitle, scrubExtensionBoundary,
// markControlAndBidi and others; an unexported name in a comment here that
// this package does not declare is internal/naming's.
//
// Nor is this a general Unicode sanitiser. Nothing is case-folded, no
// compatibility form is folded, and no confusables table is carried: a
// character is removed, discounted or spelled out only where leaving it would
// let text render as something other than what it says, or as nothing.
//
// # A leaf
//
// The package imports the standard library and golang.org/x/text's
// normalisation tables and nothing else of this module, so every other
// package may import it — internal/naming, internal/scanner, internal/media,
// internal/api and internal/config do — and it can import none of them back.
// It touches no filesystem, reads no configuration, holds no state and
// returns no errors: every function is a pure function of its argument.
package textsafe
