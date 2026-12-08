// Package cachefile holds the layout of the two flat caches the scanner fills
// and the HTTP layer serves from — the thumbnail cache and the WebVTT subtitle
// cache — and the owner rule a directory this server writes into is held to.
//
// Three packages ask it. internal/scanner names every entry it writes, tells a
// finished entry from a half-written one, and takes a listed name apart again
// when it sweeps. internal/api turns the id in a request into the name of the
// file it opens. internal/storage holds the data directory and the index files
// to the owner rule the two caches are held to. The layout lives here so the
// writer, the sweep and the two handlers cannot drift apart: an extension or a
// prefix changed on one side alone would have getImage answer 404 for every
// frame, or the sweep unlink files the routes still serve. It is a leaf,
// importing internal/library alone, which imports nothing internal:
// internal/api and internal/scanner open the caches for unrelated purposes, and
// internal/storage has no business depending on either.
//
// # The layout
//
// A cache is one flat directory. An entry's name is the id it was minted
// under followed by the cache's extension (Kind.Name), and nothing else: no
// shard directories, no second name. For thumbnails that is a recorded decision
// rather than a convention. Since ADR 0010 an image id is the whole of
// getImage's authentication, and ADR 0012 keeps it as the on-disk name instead
// of storing frames under a second, undisclosed one the handler would need a
// key to derive: everyone who can list the directory can already read the
// frames the names fetch. A household's few thousand titles are a few thousand
// entries, which every filesystem this runs on indexes and only the sweep ever
// lists.
//
// # The id shape
//
// An id is the cache's prefix, an underscore and 26 characters of lowercase
// unpadded base32: exactly what library.ImageID and library.SubtitleID mint.
// Kind.Name refuses anything else and returns no name for it, so a string that
// did not come from a minter cannot become a path component. The shape is
// narrower than the contract's shared Id pattern on purpose (#364): an id with
// an uppercase letter would open the lowercase entry on a case-insensitive
// filesystem and miss on ext4, and admitting only what the minter emits makes
// the answer the same everywhere. The alphabet has no dot and no separator,
// which is what makes the check load-bearing: nothing that passes can spell
// ".", ".." or a path below or outside the cache directory.
//
// The sweep reads a name back more loosely (Kind.EntryID), by prefix and
// extension alone. What keeps an entry is membership in the set the index
// still names, not the width of its digest, and a sweep that matched the width
// would stop collecting orphans the day that width moved.
//
// # Half-written entries
//
// An entry is written under its finished name, a dot and a run of random
// digits, then renamed into place. Kind.TempGlob matches that residue when a
// process dies before the rename, and never a finished entry, whose name ends
// in the extension.
//
// # The owner rule
//
// ForeignOwner reports a directory or file owned by neither this process nor
// root. Mode bits cannot answer that question: the owner's own write bit
// survives every chmod, so a third, unprivileged owner can replace a cached
// file under its id, or plant an index journal, however narrow the mode is.
// The scanner will not write into or sweep such a cache directory, the HTTP
// layer will not serve from it, and storage refuses to boot on such a data
// directory.
//
// # Not covered
//
// Where a cache directory is, how it is opened and confined, its mode, and
// what to do with a refusal stay with each caller: a handler answers 404 or
// 500, a scan logs and caches nothing, a boot stops. Minting an id is
// internal/library's.
package cachefile
