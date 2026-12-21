package scanner

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/rootdir"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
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

// walkedSubtitle is one subtitle sidecar the walk found: where it is, and the
// fingerprint it had if the walk could stat it.
type walkedSubtitle struct {
	walkedFile
	// statted is whether size and modTime hold what lstat reported. A file the
	// walk saw and could not stat has no fingerprint to compare, so the
	// discovery pass examines it as though it had changed rather than reading
	// a zero size and time as a match or as the file being gone.
	statted bool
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
	// sidecars are the slash-relative paths of every Kodi-style .nfo the walk
	// saw, for the description pass to read (#583). They are in no other list:
	// a sidecar is not media, so it is never statted, probed, counted as
	// present or reported as a file this server cannot play — and not
	// retained either, since a title's row does not depend on its sidecar
	// being there. The walk only names them; readSidecars decides which title
	// each one describes, and an orphan is dropped there. Bounded like every
	// other entry: each one costs a slot against maxWalkedFiles and its path
	// bytes against maxWalkedBytes before it is ever appended here, so a
	// planted flood of .nfo files truncates the walk the same way a flood of
	// any other unindexed file does, and no separate cap is needed. Nil for a
	// root with none.
	sidecars []string
	// subtitles are the .srt, .vtt and .ass files the walk saw, each with the
	// size and modification time its lstat reported, for the discovery pass
	// that records them as their videos' tracks (#606). Like sidecars they are
	// in no other list — not media, never counted as present, never reported —
	// and bounded the same way, against maxWalkedFiles and maxWalkedBytes
	// before they are appended. Unlike a .nfo each carries its fingerprint,
	// because a subtitle file is not read every scan: the pass compares the
	// pair against the stored row and opens only what changed. Nil for a root
	// with none.
	subtitles []walkedSubtitle
	// posters are the season and series posters the walk saw in a series
	// library, and the films' posters in a movie library (ADR 0047), each
	// with the size and modification time its lstat reported, for the cover
	// pass (#75, ADR 0043). Like subtitles they are in no other list and are
	// bounded the same way, against maxWalkedFiles and maxWalkedBytes before
	// they are appended. Nil for a root with none.
	posters []walkedPoster
	// findings are the paths that could not be placed, with their reasons. An
	// entry carries no path when no single file is responsible for it — the
	// walk's own truncation, and a path that turned out not to be below the
	// root at all. An entry's path names a directory rather than a file when
	// the walk pruned a whole subtree instead of finishing it: the
	// ReasonSubtreeUnreadable and ReasonSubtreeTooDeep entries that pair with
	// skipped below carry the pruned directory's own relative path, because
	// nothing inside it was ever enumerated to have a path of its own this
	// run.
	findings []finding
	// skipped are the relative paths of subtrees the walk pruned rather than
	// finishing — an interior directory it could not open or read, or one it
	// refused to descend into for nesting too deep. Most never had anything
	// inside them enumerated at all; the one exception is a directory whose
	// handle went bad partway through a batched read, where some of what was
	// inside it was already processed before the failure. Either way, nothing
	// below a skipped path was confirmed still there or confirmed gone by this
	// run's end, which is what removeVanished needs to know: reconciling a
	// skipped subtree's previously-indexed rows against what this walk found
	// would read every one of them as gone. Each entry also has a finding of
	// its own (ReasonSubtreeUnreadable or ReasonSubtreeTooDeep), but the
	// finding alone is not enough for that — this is one of the two sources
	// scanRoot folds into the prefix set it hands removeVanished, by prefix,
	// rather than trying to recover the same information from findings'
	// reason strings. The other source is hiddenDirs, by way of a different
	// mechanism entirely — see scanRoot's own use of both.
	//
	// Its own path is charged against maxPrunedBytes, the same rule
	// hiddenDirs' own path is charged under — this set may hold only part of
	// what the walk actually pruned once that budget is spent, and a subtree
	// past it gets neither a finding nor a place here. What that costs is not
	// the pre-#57 treatment for that one subtree, though, which is what it
	// was between #239 and #283: a set that may be silently partial cannot be
	// reconciled against at all, since nothing in it says which prefixes are
	// missing. walkResult.prunedIncomplete records that it may be, and
	// scanRoot answers by withholding removeVanished from the whole root
	// rather than deleting rows under a subtree this walk can no longer name.
	// Every entry that is here still means exactly what it always meant; what
	// changes past that budget is how much of the root the caller is willing
	// to conclude anything about. See walkResult.prunedIncomplete's own doc.
	skipped []string
	// hiddenDirs are the relative paths of every dot-prefixed directory the
	// walk pruned, at any depth — not for any of the reasons that populate
	// skipped, which stands for a directory the walk positively found but
	// could not finish examining. Recorded so scanRoot can tell a directory
	// renamed to a dot-prefix from one genuinely deleted: both leave the
	// identical absence in files, findings, retained and skipped, since
	// neither ever produces a path for the name the index still has — but
	// only a rename leaves a same-named, dot-prefixed sibling behind for the
	// walk to see. Keyed by the sibling's own relative path, dot included,
	// which is exactly the string scanRoot's lookup builds by walking an
	// indexed row's own ancestor chain. See scanRoot's own use of this.
	//
	// Its own path is charged against maxPrunedBytes, on the same rule a
	// skipped subtree's is: it is retained for the rest of the run, so a
	// flood of long-named dot-prefixed directories can spend just as much of
	// that budget as a flood of long-named skipped subtrees can. This set may
	// hold only part of what the walk actually saw once that budget is
	// spent — and scanRoot's dot-rename pass does not run at all once that
	// happens (see walkResult.prunedIncomplete), for two reasons that arrive
	// together: a rename past that point left nothing here to be recognised
	// by, and the removal pass this whole mechanism exists to withhold a
	// directory from is itself skipped for that root, so the rows it would
	// have protected are already safe without it. What is lost there is the
	// ReasonDirectoryRenamed entry naming the directory, not the directory's
	// rows. Nil, not merely empty, on a walk that met no hidden
	// directory at all — the ordinary rescan, which must not allocate for a
	// feature it never uses.
	hiddenDirs map[string]struct{}
	// truncated is whether either of the walk's two whole-root bounds cut it
	// short — maxWalkedFiles on how many entries it visits, maxWalkedBytes on
	// how many path bytes those entries spend. Which one tripped is
	// deliberately not recorded: both raise the same single ReasonWalkTruncated
	// finding and have exactly the consequences below, so nothing downstream
	// has cause to distinguish them. The warning logged at the moment of the
	// cut names the cause and carries both counters, and is where an operator
	// tells them apart.
	//
	// Neither maxWalkDepth, maxWalkedIrregular nor maxPrunedBytes is one of
	// these two, and for the same reason: all three are cheap for whoever can
	// already write to the share to trip — a few dozen mkdir calls, or a
	// thousand or so ln -s calls — which says something about that one pocket
	// of the tree and nothing about the rest of it, so none of them cuts the walk
	// short the way these two do. maxWalkDepth prunes just the one over-deep
	// subtree, through skipped and a ReasonSubtreeTooDeep finding, the same
	// way an unreadable interior directory is handled. maxWalkedIrregular
	// stops adding new ReasonNotRegularFile findings once it is spent,
	// without stopping the walk itself — that bound itself never raises a
	// whole-root response, though a
	// large enough ln -s flood still can, through maxWalkedFiles, the same as
	// an equally large ordinary flood would. maxPrunedBytes stops granting
	// further skipped or hidden subtrees their protection and their finding
	// once it is spent, the same scoped response at the walk level, on the
	// same reasoning — see its own doc. See each constant's own doc for why
	// that asymmetry is the right call.
	//
	// The one place maxPrunedBytes does earn a whole-root response of its own
	// is removal: see walkResult.prunedIncomplete, which — unlike this field —
	// is set without the walk itself ever being cut short.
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
	// prunedIncomplete is whether maxPrunedBytes ran out before the walk did —
	// whether some subtree or hidden directory met after that point was
	// pruned without being added to skipped or hiddenDirs, and so without the
	// protection or the finding either would otherwise have earned it. It is
	// the copy chargePruned's own local prunedBudgetSpent leaves behind on
	// result, written on both of the paths that hand a usable result back —
	// the truncating one and the walk's own natural end — and it inherits
	// that variable's one-way latch: once true, every further skip or hidden
	// directory this walk meets falls into the same gap.
	//
	// Unlike truncated, nothing about it stops the walk itself — every entry
	// below the point the budget ran out is still visited, still classified,
	// and, for anything other than the pruned subtree or hidden directory
	// itself, still given its usual finding. What it costs is narrower at the
	// walk stage and wider downstream: scanRoot cannot tell, from skipped and
	// hiddenDirs alone, which of the subtrees pruned past that point actually
	// got recorded, so it treats the whole root the way it already treats a
	// truncated one for removal purposes — skipping removeVanished rather
	// than reconciling against a skippedSet that may be silently missing part
	// of what the walk pruned, which is what #283 closed and what the scoped
	// #239 response left open. The dot-rename pass is skipped on the same
	// doubt, and one pathless ReasonPruneBudgetExhausted finding records that
	// the root went a scan without a removal pass — unless truncated is set
	// too, as one walk can set both, in which case ReasonWalkTruncated already
	// reports that same consequence and scanRoot writes only the one entry.
	//
	// It does not suppress the empty-root refusal the way truncated does, and
	// should not: a walk that only set this reached its own natural end, so
	// FilesSeen is not the partial count a cut leaves behind. What it leaves
	// uncounted is whatever sits under a subtree the walk pruned — the same
	// gap an ordinary skipped subtree leaves, and the one emptyRootRisk
	// already weighs. Where a prefix missing from skippedSet makes that check
	// pessimistic, the refusal fires and the root is left exactly as the last
	// scan wrote it, which is the safe direction for this flag to be wrong
	// in. See scanRoot's own use of each flag.
	prunedIncomplete bool
}

// maxWalkedFiles bounds how many entries one root's walk will visit — files,
// directories and findings alike — before it stops.
//
// A walkedFile is a string header plus an int64 and a time.Time, on the order
// of 50 bytes of struct alone; a finding or a retained path is close to just
// its own path bytes. Priced at the walk stage alone, 200,000 of them is a
// rounding error, on the order of tens of MB. But the walk's own copy is not
// what decides whether a saturated root fits on the Pi: every stage
// downstream holds a full copy of its own, at once. reconcile.go's rootIndex
// holds every row twice over — files and byPath, both keyed off the same
// library.MediaFile — and applyProbes' current map is a third copy of the
// same struct. A struct copy aliases its pointees rather than duplicating
// them, though, so what those three copies actually cost is one ~250-byte
// struct apiece — three string headers, three time.Time values, an int64, a
// bool and fourteen pointer fields, on a 64-bit build — and their map table
// overhead, not three deep copies of the probe-derived data every row also
// carries. files is a slice and holds its struct inline; byPath and current
// are maps, and a value that large is one a Swiss table (see below) keeps out
// of line, so each of their entries is a 24-byte key-and-pointer slot plus
// its own 256-byte allocation — about 875 bytes for the three copies
// together at the emptier end of the load range priced below. This section
// keeps the 1.3 KB it priced them at before Go 1.24, a deliberate round-up
// rather than a re-derived figure, so the ceiling errs high on stages it does
// not itemise. The sorted path list series grouping works from and the report's
// concatenate, deduplicate and attribute chain add more on top of that,
// lighter per entry but not free — on the order of 2 KB an entry all told,
// the walk's own copy and its path included.
//
// #268 added three more maps live during that same window, all built once
// per series root inside reconcileSeries. parsedPaths (map[string]struct{})
// holds one entry per path handed to naming.ParseSeries, sized to the root's
// own path count; pathByID and holders, both built together by slotHolders
// from the same rootIndex, are sized to the file count and the episode count
// respectively — an episode count that runs close to the file count for a
// series root, so all three scale with the same N this section already
// prices. pathByID's and holders' keys and values are aliases of strings
// loadRoot and applyProbes already hold — a relative path, a MediaFile ID, a
// SeasonID — the same aliasing the paragraph above relies on. parsedPaths'
// keys are not: each is built fresh as folder+"/"+below, so that map holds
// one more raw copy of every parsed path's bytes — 300 bytes an entry at this
// section's assumed path length, and never more in total than
// maxWalkedBytes, since every one of them is an ordinary file path that
// budget already charged.
//
// Beyond that copy, each entry costs a fixed number of pointer-and-length
// headers plus the map's own table overhead. Since Go 1.24 a map is a set of
// Swiss tables: groups of 8 slots, each group spending one 8-byte control
// word beside its 8 slots of key and value storage, at a power-of-two
// capacity that grows before it passes 7/8 full. A map made with a size
// hint, as all three are, therefore sits anywhere between 7/16 and 7/8 full
// depending on where N falls between two powers of two, and an entry costs
// (8+8·slot)/(8·load) bytes. Priced at the emptier end, 7/16: parsedPaths'
// entries — a 16-byte string header key and a zero-byte value, a slot that
// comes to 24 bytes if the compiler pads the trailing zero-size value the way
// it pads one ending a struct — run about 57 bytes each; pathByID's
// map[string]string entries (two 16-byte string headers, a 32-byte slot)
// about 75; and holders' map[episodeSlot]slotHolder entries — a 24-byte key
// (episodeSlot's own 16-byte string header plus its 8-byte int) and a 24-byte
// value (slotHolder's path header plus its written number, #427) — 112.
// Together that is on the order of 245 bytes per entry, rounded up to 250,
// and about half that for maps that happen to sit near full. The cost follows
// the size hint rather than how many entries end up stored, and all three are
// built lazily, only inside writeEpisodes' stall branch, so a scan that never
// stalls pays none of it. That table accounting is the same "provisional,
// reasoned rather than measured" treatment the rest of this figure already
// carries — see this doc's own close — not a measurement of this build's
// actual map layout, which Go does not commit to across releases.
//
// Summed across every stage a saturated root's entries are simultaneously
// live in — the ~2 KB above, the 250 bytes of map tables and parsedPaths'
// 300-byte key copy — one entry costs the process closer to 2.55 KB than the
// 300 bytes a walk-stage-only estimate would suggest, and 200,000 of them
// cost it closer to 510 MB at peak — about eight and a half times a
// walk-stage-only estimate.
//
// That figure assumes 300-byte paths. Longer ones are capped by the byte
// bounds, and at their own worst case they cost this much: maxWalkedBytes
// charges every ordinary file path at the width dedupeFindings writes its
// report row at, so raw and escaped ordinary paths come to at most 128 MiB
// between them; maxPrunedBytes caps a pruned subtree's raw and escaped copies
// at another 128 MiB; and maxWalkedIrregular's 1,024 entries come to at most
// 112 MiB, raw and escaped (#493). Those 368 MiB, plus up to 64 MiB more for
// parsedPaths' copies, replace the 300 bytes per entry the figure above
// assumes for a path rather than adding to them, so at worst-case path
// lengths the byte-bounded total is about 390 MB of per-entry overhead plus
// about 450 MB of path bytes (MB here is decimal: 432 MiB is about 453 MB) —
// on the order of 845 MB. rootIndex's own copy of each path, read back from
// SQLite rather than shared with the walk's, comes on top of that, and its
// count includes tombstoned rows an earlier walk wrote, so no walk's byte
// bound reaches it; reconcile.go's maxIndexedBytes caps it separately at
// another 64 MiB, about 67 MB, however long each path runs (#524), which
// brings the byte-bounded worst case to about 912 MB. These are live-heap
// figures, too: at the default GOGC the heap may grow well past what is live
// before a collection runs, which is what config.Runtime.MemoryLimitMiB exists
// to backstop.
//
// At the assumed path lengths that still fits the roughly 1 GB this server
// has to work with on the Pi it targets, but with meaningfully less room than
// a walk-stage estimate implies: closer to 490 MB left for the rest of the Go
// process — the HTTP server, SQLite — than the ~940 MB a 60 MB walk-stage
// estimate would suggest. At the byte-bounded worst case it fits on paper
// only, with about 88 MB to spare once rootIndex's paths are counted at their
// own bound. It says nothing about the ffprobe and ffmpeg children forked
// concurrently, which live in a separate address space
// bounded by their own RLIMIT_AS ceiling (internal/memlimit), entirely
// outside this arithmetic. The number is chosen to be nowhere near a
// real deployment's file count rather than measured against one — 200,000
// files under a single library root is not a plausible household library on
// this hardware to begin with — the same "provisional, reasoned rather than
// measured" treatment ProbeMemoryLimit documents for the same reason.
//
// One thing qualifies that arithmetic, and it makes the figure above a
// ceiling rather than a prediction: the count below includes entries the
// walk retains nothing at all for, and findings and retained paths are far
// lighter than a probed library.MediaFile row, so a root deep in directories
// or thin in matched media trips the bound while holding a fraction of what
// the figure above assumes. Read 510 MB — about 912 MB once every path the
// byte bounds reach runs to its worst-case length — as the cost of the cap
// at full saturation on real media, not the cost of an ordinary scan.
//
// It counts every entry the walk visits, not only the ones that reach
// walkResult, and it counts them before the directory/file split and before the
// leading-dot check — with one exception: a symbolic link or other
// non-regular entry is classified, and its own reporting decision made,
// before this counter ever gates either — so ordinary volume already charged
// here can never be the reason one goes unclassified. It still spends a slot
// here afterward, the same as any other entry: exempting it from that too
// would let an unbounded flood of irregular entries run the walk forever,
// rather than merely stop this counter from being the reason one is
// unclassified. See maxWalkedIrregular's own doc for what the ordering does
// and does not buy against ordinary volume. A directory costs nothing in
// files, findings or retained —
// but costs an open handle and at least one batched read, and an unbounded tree
// of subdirectories would otherwise run the walk forever without ever tripping
// a cap that only looked at what got kept. The same goes for the dot-named
// entries the walk drops in silence: they spend the budget without ever
// appearing in the report, so a share buried under AppleDouble forks can
// truncate a root on entries the household is never shown. A directory the
// walk never opens is the one bargain in that — it spends one slot and its
// whole subtree spends none, however much is under it. Three things reach that
// bargain: a hidden directory, one that could not be opened or read, and one
// nested too deep to descend into. The first is pruned in silence and the
// other two leave a finding naming the directory, but all three cost this
// budget one entry in place of everything below them.
//
// Exactly this many entries are processed. The next entry visited is the one
// that trips the bound, and it is never indexed as itself: the single
// ReasonWalkTruncated finding stands in its place, and the walk returns what
// it had accumulated rather than an error. The one exception is a symbolic
// link or other non-regular entry, which is classified — see
// maxWalkedIrregular's own doc — before it ever reaches this charge, so the
// entry that trips this bound can still carry its own ReasonNotRegularFile
// finding alongside the ReasonWalkTruncated one that stands for everything
// past it.
//
// It bounds the cost of any single directory's listing too, not only the
// total across the whole walk: walkRoot reads one directory in
// readDirBatchSize-sized batches rather than all at once, so a directory
// holding an extreme number of entries pays for one batch at a time instead of
// its whole listing up front. See readDirBatchSize and maxWalkDepth, the two
// constants that make that true.
const maxWalkedFiles = 200_000

// maxWalkedBytes bounds how many path bytes one root's walk will spend on
// ordinary file paths, on top of maxWalkedFiles' bound on their count. A path
// the walk prunes rather than keeps — a skipped subtree's, a hidden
// directory's, an irregular entry's — is never charged here; see
// maxPrunedBytes and maxWalkedIrregular for what bounds each of those.
//
// maxWalkedFiles' own arithmetic assumes 300 bytes per entry, a generous
// figure for a household's real filenames — but a relative path is built from
// whatever names are actually on the mount, and a share is written to by
// whatever wrote the files on it. This reasoning does not lean on a
// filesystem's PATH_MAX to cap that path: relPath is built by concatenation,
// and openDirInRoot hands its name to *os.Root, which promises containment but
// not that a kernel path-length limit applies to the whole name. The ceiling it
// relies on is the walk's own, maxWalkDepth components of up to NAME_MAX's 255
// bytes and the separators between them: 16,383 bytes, about 55x that
// assumption (#526). The 255 is an assumption about the mount rather than
// something the walk enforces — it holds for the filesystems a NAS formats its
// volumes with — and it is only the count-bounded maxWalkedIrregular whose
// sizing depends on it; this budget charges whatever bytes actually arrive.
// At exactly maxWalkedFiles entries of that length, the walk would hold closer
// to 3.3 GB of path bytes alone — several times what the Pi has — while never
// tripping the entry-count cap at all.
// 64 MiB is chosen so that maxWalkedFiles' own documented case (200,000
// entries at the assumed 300 bytes, ~60 MB) finishes comfortably under it,
// while entries at that ceiling trip this bound after about 4,100 of them —
// as few as about 680 once every byte is charged at its widest escape below —
// rather than after two hundred thousand.
//
// A path is charged at the width its report row is written at, not at its
// width on disk (#493). Every finding's path leaves dedupeFindings through
// textsafe.EscapeLookalikePath or textsafe.EscapeControlAndBidi, and an escape is
// wider than what it stands for: a control byte becomes a five- or six-byte
// \u{HEX} — \u{1} to \u{1F} — an invalid byte a six-byte \x{HEX}, and a
// two-byte combining mark a seven-byte \u{HEX}, so a name made of nothing
// else is written at up to six times its own length, the most
// EscapeControlAndBidi's doc promises any byte can grow by. Charged raw,
// 64 MiB of such paths would reach ReplaceForLibrary as up to 384 MiB of
// escaped copies, held beside the raw ones — the documented worst case,
// missed by a factor the household never sees. So reportedWidth charges each
// ordinary file path at the length EscapeLookalikePath writes it, the wider of
// the two forms and the one any indexed file can end up reported in — on a
// movie root too, since #601 lets one hold a series of TV-Show-tagged files.
// That length is never less than the raw
// one: the raw copies the walk holds stay under this budget, and the escaped
// copies dedupeFindings adds beside them are under it too. What the walk and
// the report hold between them at peak is therefore at most twice this figure
// in ordinary file path bytes —
// raw and escaped, each under 64 MiB — rather than raw plus up to six times
// it. For most Latin, CJK or Korean filenames nothing moves: ASCII text, and
// precomposed text in Latin or in the scripts UTS #39 lets stand beside it —
// Han, Kana, Bopomofo, Hangul — is written exactly as it is, so 200,000
// entries at 300 such bytes still cost the ~60 MB above. A share a Mac wrote
// decomposed costs a little more, each combining mark at seven or eight bytes
// rather than its own two or three. So does a path mixing
// scripts beyond those combinations, each letter outside its dominant script
// spelled out (#504) — a Cyrillic or Greek letter in a Latin path at seven
// bytes rather than two, a Latin letter in a Cyrillic path at six rather than
// one — and a path with no Latin letter, nor one of a script that may stand
// beside Latin, is spelled out letter by letter (#533), each two-byte
// Cyrillic, Greek or Arabic letter at seven bytes. A library named wholly in
// such a script, of either type, therefore holds fewer files under this bound:
// a 300-byte path of about 130 such letters is charged about 950 bytes, so the
// walk truncates after roughly 70,000 of them rather than maxWalkedFiles'
// 200,000 — still several times a household's video library, and the price of
// their report rows reading apart from a Latin twin's. From #547 to #601 a
// movie root was spared that, charged the ordinary form's raw-letter width
// because it could raise no lookalike row; reportedWidth's doc says why it no
// longer is. A root of control-character names
// trips this bound after as little as a sixth of the raw volume an ordinary
// root affords — about 11 MiB of it — which is the point: the report those
// names would produce is the thing being bounded.
//
// Charged the way maxWalkedFiles is charged for a file — on being visited, not
// on being kept — with two exempt classes: a symbolic link or other
// non-regular entry, and any path the walk prunes rather than keeps. A
// symbolic link or other non-regular entry is exempt entirely, unlike
// maxWalkedFiles, which it still spends a slot of after its own
// classification is decided. A flood of irregular entries should trip
// maxWalkedIrregular, not this bound — its path bytes are not charged here or
// anywhere else; the entry is counted against maxWalkedIrregular instead, and
// that count is sized against the worst-case path length precisely so that it
// bounds those bytes transitively without this budget ever seeing them. A
// directory the walk descends into has no relative path computed for it at
// all, so it costs nothing here — nor does one the walk prunes rather than
// descends into: an unreadable or over-deep interior directory, or a hidden
// one, charges its own relative path against maxPrunedBytes instead, a
// separate budget sized the same way but spent only by what this walk prunes
// rather than enumerates for itself — see its own doc for why splitting it
// out from this one matters. A flood of
// dot-named files with long names still costs real allocation and comparison
// work even though none of them are retained, and a budget that only charged
// what got kept would miss exactly the entries this exists to bound; an
// unbounded tree of directories that descends rather than being pruned is the
// other two bounds' to catch instead — a wide one maxWalkedFiles', since every
// directory does spend a slot there, and a deep one maxWalkDepth's.
const maxWalkedBytes = 64 << 20

// maxPrunedBytes bounds how many path bytes one root's walk will retain for
// subtrees it pruned rather than finishing — an interior directory it could
// not open or read, one it refused to descend into for nesting too deep, and
// a hidden directory it never opened at all — separately from maxWalkedBytes'
// identical bound on ordinary file paths.
//
// Both budgets are charged the same way — on being computed, whether or not
// the path ends up kept, the tipping one included, and at the width the
// report would write the path rather than its width on disk (#493) — but what
// they bound differs: maxWalkedBytes prices every ordinary file path this
// walk computes, kept or not; this one prices only what a pruned subtree's
// path stands in for — everything below it that this walk will never
// enumerate for itself, whether that subtree ends up individually protected
// or not. What differs is what floods them — real file volume on the mount for
// maxWalkedBytes, a bare flood of mkdir calls for this one, no file content
// required at all — so keeping them separate is what stops the cheaper flood
// from reaching the same consequence the more expensive one earns. Sized
// identically to maxWalkedBytes, by definition rather than a second
// independently-reasoned figure, because nothing about the cost per byte
// differs between the two; the two move together if maxWalkedBytes is ever
// retuned.
//
// The written width here is textsafe.EscapedLookalikeWidth's whatever the root's
// kind — the width reportedWidth charges every root's files against
// maxWalkedBytes. A
// pruned path is only ever reported under ReasonSubtreeTooDeep or
// ReasonSubtreeUnreadable, or not at all for a hidden directory, and neither is
// a lookalike reason — but dedupeFindings also writes an
// ordinary row in the lookalike form when its raw path draws like a surviving
// lookalike row's in the same report (#494), and any number of distinct raw
// names can draw like one claimant, so a pruned row there is not bound to the
// ordinary form. The lookalike form is never narrower than the raw path and at
// most six times it, so this budget bounds the raw copy retained in
// result.skipped or result.hiddenDirs and the escaped copy dedupeFindings
// writes, whichever form that copy takes.
//
// The price is measurement: textsafe.EscapedLookalikeWidth builds one transient
// tokens slice per path charged, eight bytes per rune since #498, where the
// ordinary form's measure, textsafe.EscapedControlAndBidiWidth, allocates
// nothing for a path with nothing to escape. That is paid for every pruned
// path until the budget is spent and for none after, since chargePruned stops
// measuring once it refuses — so a bare flood of mkdir calls buys transient
// allocation bounded by this budget, not retained memory.
//
// One class of pruned path is over-charged by that width, deliberately: a
// hidden directory is never reported at all and so can only ever cost its raw
// copy. It is kept so one width covers every path this budget prices rather
// than splitting it by a distinction the bound gains nothing from.
//
// Unlike maxWalkedBytes, spending this budget does not stop the walk: past
// this many bytes, chargePruned simply stops granting further skipped or
// hidden subtrees the protection result.skipped and result.hiddenDirs give —
// see their own docs for what that costs — while the walk continues
// everywhere else exactly as if the bound did not exist. skipSubtree also
// withholds the subtree's finding once chargePruned refuses it, not only its
// protection: a household is never told about a subtree this run cannot also
// protect, the same choice maxWalkedIrregular makes once its own bound runs
// out, and the one that keeps this budget bounding what the report retains
// as well as what removeVanished consults. One WARN line at the point it is
// spent records the moment, logged once by chargePruned itself. It never sets
// walkResult.truncated — the walk itself is never in doubt, only some of what
// it pruned — but it does set walkResult.prunedIncomplete, and scanRoot reads
// that the same way it reads truncated at the removeVanished call site: a
// skippedSet built from a walk that may be silently missing part of what it
// actually pruned cannot be trusted to tell a genuinely vanished row from one
// still there under an unprotected prune, so removal is skipped for the rest
// of that root's scan rather than risk it. One pathless
// ReasonPruneBudgetExhausted entry says so in the report, which is what keeps
// this budget from costing a row in silence the way it could between #239 and
// #283 — the finding withheld above is withheld per subtree, not instead of
// telling the household anything at all. See walkResult.prunedIncomplete's
// own doc.
const maxPrunedBytes = maxWalkedBytes

// reportedWidth is what one ordinary file path costs against maxWalkedBytes:
// the length a report writes it at, never less than the raw length (#493).
//
// That is textsafe.EscapeLookalikePath's length, the wider of the two forms a
// report row can take. Any file kept can end up a lookalike claimant — every
// ReasonConfusable* finding is raised on an indexed file's path — so the
// lookalike width is the honest worst case, and charging it keeps both the
// raw copy the walk holds and the escaped copy dedupeFindings later adds
// inside the one budget. A path mixing scripts beyond the combinations UTS #39
// lets mix is wider than its raw length, each letter outside its dominant
// script charged at its escape (#504), and so is a path whose letters are in
// no script that may stand beside Latin — one wholly in Cyrillic, Greek or
// Arabic, say — every letter of which is charged at its escape (#533).
//
// Every root is charged it, whatever its type. From #547 to #601 a movie root
// was charged textsafe.EscapeControlAndBidi's narrower length instead, since
// only a series root's plan raised lookalike rows; a TV-Show-tagged file can
// now give a movie root a series of its own, whose slots raise them too, and
// whether one will is not known until the probe pass, long after the walk has
// spent its budget. The price is a film library named wholly in Cyrillic,
// Greek or Arabic truncating at roughly maxWalkedBytes' 70,000 files rather
// than maxWalkedFiles' 200,000.
//
// For a path with nothing to escape, almost every path a household has, the
// width is the raw length.
//
// The measure runs the escaper's own marking passes and sums what it would
// write, so the width is read off textsafe's rules rather than off a second
// copy of them kept in step by hand, and no string is built to be measured and
// dropped (#490). textsafe.EscapedLookalikeWidth always builds one tokens slice, eight bytes per
// rune (#498), released at once; its NFC segment checks allocate nothing for
// ASCII text and once for each segment holding anything else, and its script
// count spills to the heap only for a path spelling more than four scripts. A
// non-ASCII path also costs it a script-table lookup for each script it
// spells, CPU rather than memory.
//
// That is transient allocation inside a walk that is bounded on every axis and
// spends its time in the filesystem, so it is paid rather than approximated — a
// context-free over-approximation that charged every rune the lookalike form
// escapes only in context (a space at a segment's edge, a mark after an
// escape) at its escaped width would bill every space in an ordinary
// library's names six times over, and every mark of a decomposed one, and
// could trip the budget on a large library with nothing to escape at all.
func reportedWidth(relPath string) int {
	return textsafe.EscapedLookalikeWidth(relPath)
}

// maxWalkedIrregular bounds how many non-regular entries one root's walk will
// individually report, out of however many it classifies — a symbolic link, a
// device node, a socket or a named pipe, and equally anything else the walk
// cannot confirm is an ordinary file or a directory. Classification itself is
// never bounded by this, or by maxWalkedFiles or maxWalkedBytes: an irregular
// entry the walk reaches is always classified, whatever any of the three
// already held. Only whether that classification earns its own finding is.
//
// A symbolic link is the one entry a root escape has to be, and its
// ReasonNotRegularFile finding is the only signal this package ever produces
// that one was attempted — internal/streaming's own os.OpenRoot and
// filepath.IsLocal checks are the actual containment, untouched by any of
// this, but a finding nobody ever sees is a real loss to a household trying
// to notice a device on their own share doing something it should not.
// Charging that finding's entry against the same two bounds every ordinary
// file spends from meant two different things could suppress it (issue #231).
// On the byte axis, a flood of irregular entries alone could exhaust
// maxWalkedBytes cheaply — a long name trips it far sooner than maxWalkedFiles
// — with no ordinary volume needed at all. On either axis, the one entry
// landing exactly where a bound's count or byte total ran out lost its own
// classification to nothing more than that coincidence. Exempting a symbolic
// link or other non-regular entry from maxWalkedBytes entirely closes the
// byte axis on both counts: no flood of them can trip it, and no coincidence
// of timing can either. maxWalkedFiles is closed only on the second count: an
// irregular entry the walk reaches is always classified regardless of what
// visited already held, but it still spends a slot of that budget afterward,
// so a large enough flood of them still trips it eventually — the same
// proportionate response an ordinary flood gets, and what keeps the walk's
// own termination guarantee intact. See below for why the two axes get
// different treatment.
//
// What this does not fix, and #231 is left open for: ordinary file and path-
// byte volume ahead of an irregular entry, in whatever order the filesystem
// hands entries back, can still exhaust maxWalkedFiles or maxWalkedBytes
// before the walk ever reaches it — precisely as before this constant existed.
// This bound only ever helps an irregular entry the walk gets to; it cannot
// make the walk get to one sooner. See doc.go's "Known and accepted limits"
// for the fuller accounting of what is and is not closed.
//
// The reporting decision still needs a bound of its own, or the flood those
// two bounds exist to stop simply moves to this axis instead: an attacker who
// can write to the share could otherwise plant an unbounded number of
// long-named symbolic links or device nodes and grow result.findings without
// limit — maxWalkedFiles alone would still end the walk eventually, but not
// before result.findings, and everything downstream that copies it, had
// grown past what maxWalkedFiles' own memory arithmetic assumes. Reasoned the
// way maxWalkedBytes second-guesses maxWalkedFiles' own household-typical
// assumption rather than against a typical count: an irregular entry's
// relative path can, like any other, run out to the walk's own ceiling of
// maxWalkDepth components before this walk notices, so this bound is sized
// against that worst case directly. At roughly 16 KB an entry —
// maxWalkedBytes' own documented worst case, argued from maxWalkDepth rather
// than from PATH_MAX (#526) — 1,024 of them
// cost at most 16 MiB retained in result.findings, and, once
// dedupeFindings has written each out — through textsafe.EscapeControlAndBidi,
// or through textsafe.EscapeLookalikePath for a row drawn like a lookalike row's
// in the same report (#494), both of them at most six times the raw path — up
// to six times that in the stored report if every byte of every name needed
// escaping (#493): 96 MiB, one and a half times maxWalkedBytes' own ceiling
// rather than the quarter the raw figure suggests. With the 16 MiB of raw
// copies that is 112 MiB, a little over a tenth of the roughly 1 GB this
// server has to work with, and part of the 368 MiB of worst-case path bytes
// maxWalkedFiles' doc sums with the other two bounds' own. It
// takes 1,024 symbolic links each named in control bytes and buried
// maxWalkDepth components deep to reach. The count was 4,096 while this
// arithmetic assumed a 4 KB PATH_MAX; at the real ceiling that many would
// have cost about 448 MiB, so it came down by the same factor of four the
// ceiling went up by, and TestWalkIrregularBoundFitsPathCeiling holds the two
// together. The count is kept exempt from the byte budgets even so — charging
// an irregular entry's written width against maxWalkedBytes is exactly what
// #231 undid, since a flood of them could then exhaust it before the walk
// reached anything else. It is nowhere near a plausible household's count of
// symbolic links, device nodes, sockets or named pipes under one root — the
// same "provisional, reasoned rather than measured" treatment the other three
// bounds get. A single count bound is enough here,
// unlike maxWalkedFiles and maxWalkedBytes: because the count is already
// sized against the worst-case byte cost rather than a typical one, it
// transitively bounds the reported total's bytes too, written form included.
//
// Unlike maxWalkedFiles and maxWalkedBytes, tripping this bound does not stop
// the walk: a flood of irregular entries is cheap for whoever can already
// write to the share to produce — a thousand or so ln -s calls, no real volume —
// which says something about that one axis and nothing about the rest of the
// root, the same reasoning maxWalkDepth's own doc gives for its identical
// asymmetry. Past this many, the walk simply stops adding a ReasonNotRegularFile
// finding for each further irregular entry it classifies — irregular is still
// counted, but result.findings stops growing per entry on this axis — and
// continues walking everything else exactly as if the bound did not exist. One
// WARN line at the end of a walk that ran past this bound records how many
// irregular entries were found in total, the same aggregate treatment
// skipSubtree's own counters get, and one pathless ReasonIrregularEntriesTruncated
// finding is appended alongside it — added once per root, not once per entry
// past the cap, which is what keeps this from becoming the very flood the cap
// exists to stop (#270, closing the gap #231's own review flagged: before this,
// that WARN line was the only place the cut showed up at all, an operator's
// signal that never reached the household-facing report). It does not set
// walkResult.truncated: nothing about the rest of the root is in doubt, so the
// removal pass and the empty-root refusal both run normally.
//
// That scoped response is deliberately not the whole story, though: an
// irregular entry still spends one maxWalkedFiles slot, charged right after
// its own classification is decided rather than before it. Exempting
// irregular entries from maxWalkedFiles too, on top of exempting them from
// reporting past this bound, would leave nothing to stop an unbounded flood
// of them from running the walk forever — memory would stay bounded (nothing
// past this count is ever appended to result.findings), but wall-clock time
// would not be, and a scan that never finishes wedges Scanner's single-flight
// admission for every other root behind it. Charging maxWalkedFiles here is
// what keeps that from being true: a sufficiently large flood still ends the
// walk, exactly as a flood of ordinary files would, just through
// maxWalkedFiles' own truncation rather than this bound's scoped one.
const maxWalkedIrregular = 1_024

// maxWalkDepth bounds how many directories deep the walk will hold open at
// once — the root counts as depth 1, so a chain of maxWalkDepth-1 further
// nested subdirectories completes and the next one trips the bound.
//
// This is what maxWalkedFiles cannot reach on its own: it counts a directory
// once, however deep it sits, so a chain of many small directories — cheap
// individually, expensive as a chain — spends the same one slot per level
// that a chain of ten spends, while the walk holds one open *os.File and one
// in-flight readDirBatchSize-sized read per level on the way down. A real
// library never nests past library-root / series-folder / season-folder —
// three levels of directory before the files themselves — so 64 is chosen
// for headroom over any plausible household layout rather than against a
// measured one, the same "provisional" treatment the other three bounds get.
// Deep enough to need this cap is deep enough that nothing this server would
// index lives down there anyway.
//
// It bounds two costs at once, because the walk holds one directory open per
// level: the entries buffered on the way down, which readDirBatchSize's own doc
// works out, and the open file descriptors themselves, which never exceed this
// many however the tree below the root is shaped — comfortably inside any limit
// the add-on runs under.
//
// It measures true nesting depth only because walkRoot descends into a
// subdirectory the moment it meets one, rather than queueing that directory's
// siblings first; a traversal that pushed siblings would leave this bounding
// how wide a directory is instead of how deep the tree goes. See walkRoot.
//
// Unlike maxWalkedFiles and maxWalkedBytes, tripping this bound by itself does
// not stop the walk. Those two need genuine volume to reach — a real
// accumulation of files or path bytes, which is itself the signal that a root
// has outgrown this server — so stopping outright is proportionate.
// maxWalkedIrregular shares this bound's asymmetry rather than theirs, for the
// same reason: it is cheap to trip and says nothing about the rest of the
// root, so it gets the same scoped response — see its own doc.
// A chain of nested, otherwise-empty directories has no such property: reaching
// this bound costs whoever can already write to the share a few dozen mkdir calls
// and nothing else, which says something about that one pocket of the tree
// and nothing about the rest of it. So the response is scoped to match what
// tripped it — the one over-deep directory is never opened, walkResult.skipped
// records its path, and one ReasonSubtreeTooDeep finding names it, the same
// treatment an interior directory the walk cannot open or read gets. The walk
// continues with the rest of the root exactly as if that one directory were
// not there, and removeVanished is told to leave its previously-indexed rows
// standing rather than reading them as gone, since nothing under a skipped
// path was ever visited to say otherwise.
//
// "By itself" still means something, though: skipSubtree charges the skipped
// directory's own path against maxPrunedBytes, the same separate budget a
// hidden or unreadable directory's path is charged against, so a flood of
// over-deep directories, named long enough, still spends that budget and can
// exhaust it. What changes is the consequence: exhausting maxPrunedBytes
// stops granting further skips their individual protection, it does not stop
// the walk — see maxPrunedBytes' own doc. One over-deep directory never comes
// close to spending it; enough of them, named long enough, still can, just
// without taking the rest of the root down with them.
const maxWalkDepth = 64

// readDirBatchSize bounds how many entries walkRoot asks for in one
// (*os.File).ReadDir call — the mechanism, not a household-facing budget like
// the four above it, so it gets a shorter rationale.
//
// os.ReadDir(path), which filepath.WalkDir uses internally, reads and sorts a
// directory's entire listing in one call — the gap #229 exists to close, since
// a single directory of extreme size pays for that whole read before
// maxWalkedFiles' own counter, which only sees entries one at a time after the
// fact, ever gets a chance to run. (*os.File).ReadDir(n) reads at most n at a
// time instead, so one call's own transient cost is bounded by n regardless of
// how large the directory actually is. 512 keeps that cost trivial — a few
// hundred DirEntry values, each not much more than a name and a type bit —
// while still finishing a typical library directory's few dozen to few
// hundred files in one or two calls, which is what keeps a rescan of an
// untouched library cheap.
//
// Together with maxWalkDepth it is the whole of what the traversal holds beyond
// the result it is building: one batch per open level, so at most maxWalkDepth
// batches of this size — on the order of thirty thousand fs.DirEntry values at
// the figures above — are buffered at any moment, whatever the largest
// directory on the mount actually holds. That product rather than either
// constant alone is what closes #229.
//
// Unlike os.ReadDir, this form makes no ordering promise: see walkRoot's own
// doc comment for what that costs and why it is safe to give up.
const readDirBatchSize = 512

// walkRoot walks one library root and reports what is under it.
//
// The walk is deliberately cheap on the two operations that cost something
// over SMB: a directory is read in small batches rather than statted entry by
// entry, and Info is called only for entries whose extension is one the
// server indexes, so a root full of subtitles and artwork costs a couple of
// directory reads per directory and nothing else. That difference is most of
// what makes a rescan of an untouched library nearly free.
//
// An ordinary file or directory whose name begins with "." is excluded outright
// — not descended into, not statted, not reported — whatever its extension
// says, and the root itself is exempt however it is named. That makes it the
// one thing this walk drops without a finding to show for it. What an entry is
// outranks what it is called, though: a dot-named symbolic link or device node
// is still reported as the irregular thing it is, because a name is a weaker
// claim than a file type when the question is whether the entry could lead
// somewhere outside the root. That precedence only reaches an entry the walk
// actually looks at: a dot-named directory is never opened, so an irregular
// entry placed inside one — a symlink under ".AppleDouble", say — is pruned
// along with everything else in there and never gets the same chance to be
// classified. Accepted rather than fixed (#226) — see doc.go's "What the walk
// decides" for the reasoning.
//
// The root itself failing to open or read aborts the whole root. It is never
// treated as an empty directory: doing so would make a mount that hiccuped
// indistinguishable from a library somebody emptied, and the removal pass
// would then delete every title below it. The caller leaves the root's rows
// exactly as they were — this function returns the zero walkResult alongside
// the error on that path, not whatever it had accumulated before the failure.
//
// An interior directory failing the same way is treated differently: only that
// one subtree is skipped, not the whole root. Its path goes into
// walkResult.skipped and one ReasonSubtreeUnreadable finding names it — most
// of the time before anything inside it is opened, statted or reported at
// all, since most of these failures happen at the open itself; see
// walkResult.skipped for the one case where a batch of it was already
// processed before the handle failed. Either way the walk continues with
// everything else in the root exactly as if that directory were not there.
// The asymmetry with the root's own case is deliberate — the alternative
// (aborting on any unreadable directory anywhere in the tree) makes one bad
// permission bit or one SMB-share hiccup several levels down disable
// reconciliation for the entire library, which is disproportionate to what
// actually went wrong. See ReasonSubtreeUnreadable's own doc.
//
// Two independent bounds can stop the whole walk short of the rest of the
// tree instead of failing it outright: maxWalkedFiles on how many entries the
// walk visits, and maxWalkedBytes on how many path bytes those entries spend.
// Whichever one trips, the consequence is identical — nothing past the cut is
// walked, statted or reported, one ReasonWalkTruncated finding stands in for
// everything past it, and the moment is logged naming which bound it was. See
// each constant's own doc for its reasoning.
//
// A third bound, maxWalkedIrregular, classifies a symbolic link or other
// non-regular entry before either of those two counters ever gates that
// classification — it is charged against maxWalkedBytes not at all, and
// against maxWalkedFiles only afterward, once its own finding (or the absence
// of one, past maxWalkedIrregular) is already decided — so that a flood of
// irregular entries cannot exhaust either budget on its own, and so that an
// irregular entry the walk does reach is always classified whatever either
// budget already held at that moment; the charge against maxWalkedFiles
// afterward is what keeps that same flood from running the walk forever
// instead. That is narrower than it may sound: ordinary file and path-byte
// volume ahead of an irregular entry can still exhaust maxWalkedFiles or
// maxWalkedBytes before the walk ever reaches it, exactly as before this
// bound existed — this only ever helps an entry the walk gets to, it cannot
// make the walk get to one sooner. See maxWalkedIrregular's own doc, and
// doc.go's "Known and accepted limits", for the fuller accounting.
//
// A fourth bound, maxWalkDepth, stops the walk from holding too many
// directories open at once. It and maxWalkedIrregular — which stops the walk
// from individually reporting more than so many irregular entries — are both
// scoped rather than whole-root, unlike the two bounds above: maxWalkDepth
// skips the one over-deep directory, the same treatment an unreadable
// interior directory gets, and maxWalkedIrregular simply stops adding a new
// per-entry finding on that one axis, appending one aggregate
// ReasonIrregularEntriesTruncated finding in their place, once per root
// (#270). Neither one aborts the rest of the walk. See each constant's own
// doc for why that asymmetry is the right call.
//
// A fifth bound, maxPrunedBytes, prices the paths of the subtrees this
// function prunes rather than enumerates — the skipped and the hidden ones
// the two paragraphs above produce — and it is the one bound whose response
// is split between the walk and its caller. Spending it never stops the walk
// and never sets walkResult.truncated: past it, a pruned subtree simply earns
// neither a place in walkResult.skipped or hiddenDirs nor a finding of its
// own, and everything else continues as if the bound did not exist. What it
// does set is walkResult.prunedIncomplete, which tells the caller those two
// sets are no longer a complete account of what this walk pruned — see that
// field, and maxPrunedBytes' own doc, for why the caller answers that by
// withholding the removal pass from the whole root rather than from the one
// subtree it can no longer name.
//
// The result says whether either of the two whole-root bounds tripped
// (walkResult.truncated) — maxWalkDepth and maxWalkedIrregular never set it,
// because neither one leaves any doubt about the rest of the root — and that
// flag is what keeps a partial walk from being mistaken for proof that
// everything past the cut is gone: the caller skips its removal pass entirely
// on a truncated root, the same protection errRootUnreadable already gives a
// root that could not be read at all, rather than deleting rows for files this
// run never got far enough to see.
//
// walkResult.skipped carries the parallel obligation for the scoped case, and
// the caller owes it the same care for the same reason: a row under one of
// those prefixes was neither confirmed present nor confirmed gone, so it must
// be handed to the removal pass rather than left to be read as a deletion, and
// a walk that found no files but skipped a subtree must not be read as an
// empty root. The difference from truncated is how much it costs: skipped
// suspends nothing, and everything outside those prefixes is reconciled
// normally in the same scan — for as long as the set is a complete account of
// what was pruned, which walkResult.prunedIncomplete is what reports on.
//
// The traversal is depth-first and takes exactly one entry per step, so a
// subdirectory is opened and explored to its end before any of its parent's
// remaining entries are looked at. That is what makes the number of directories
// held open equal the tree's true nesting depth rather than the number of
// siblings waiting behind it, which is the number maxWalkDepth has to bound. No
// directory is ever read whole: at most one readDirBatchSize batch per open
// level is buffered, so a single folder holding an extreme number of entries is
// paid for one batch at a time instead of in full before the first of its
// entries has been counted. What the walk accumulates past that is its own
// result, and maxWalkedFiles and maxWalkedBytes are what bound that.
//
// Ordering: entries are visited in whatever order the filesystem returns them.
// No lexical order is promised, nor any other, and none is recoverable without
// buffering a directory whole — the one cost the batching above exists to
// avoid. Nothing downstream depends on it: dedupeFindings re-sorts the report
// by path however findings arrived, and reconcileSeries sorts from a map built
// out of walkResult.files rather than from the order they arrived in. The one
// place this order is still visible is presentation — probeAll forks children
// and logs their failures in the order this function left walkResult.files in —
// and nothing turns on that either.
//
// What a rescan of a truncated root wants is narrower than an order anyway:
// that the set of entries kept before the cut is the same across two scans of
// an unchanged tree, so its report does not move between runs nothing prompted.
// That holds as long as the filesystem hands one unchanged directory's entries
// back the same way twice, which is an observation about real mounts rather
// than a promise any of them makes — and it is deliberately not something
// safety rests on. scanRoot's removal-pass skip and its empty-root suppression
// key on walkResult.truncated alone, never on which entries landed on which
// side of a cut. Where the observation fails, a truncated root reports a
// different shape from one scan to the next and the rows it has already indexed
// accumulate rather than being withdrawn: never a row deleted for a file that
// is still there, and never a scan refused that could have completed. This
// package's doc comment records the same trade under "Known and accepted
// limits".
//
// The error is errRootUnreadable, ctx.Err, or nil — never the underlying
// *fs.PathError, whose message embeds the absolute path.
func (s *Scanner) walkRoot(ctx context.Context, lib library.Library) (walkResult, error) {
	var result walkResult
	var visited, pathBytes, prunedBytes, unreadableSkips, tooDeepSkips, irregular int
	var prunedBudgetSpent bool

	// Shared by both whole-root bounds above, so that tripping either one
	// leaves the same single finding and the same warning shape, with "cause"
	// naming which. Every call site below returns immediately after calling
	// this, so it cannot run twice for one walk and needs no re-entry guard;
	// a third whole-root bound added here must keep that. It is not a
	// correctness guard — dedupeFindings' path-keyed dedup already collapses
	// any two pathless findings to the first, empty path included, so a
	// second call could never corrupt the write — but it would silently cost
	// the second truncation's own cause and counters, kept only in this call's
	// log line and nowhere in the persisted report.
	truncate := func(cause string, limit int) {
		// Logged before the truncation finding below is appended, so files
		// and findings report what the walk actually accumulated rather than
		// counting the one entry that announces the cut — except when that
		// entry is itself irregular: its own ReasonNotRegularFile finding was
		// already appended before this call, on the maxWalkedFiles path, so
		// findings there includes it. visited and
		// pathBytes are logged regardless of which one tripped, so an
		// operator can tell a library that has genuinely outgrown the bound
		// from a flood of entries the report never names — a large visited
		// with a small files/findings count, or a small pathBytes with an
		// enormous visited, points at the latter. pathBytes is the charged
		// width, each path as wide as its report row could be written (see
		// reportedWidth), so for a root of control-character names it runs
		// well past the bytes actually on the mount. irregular, unreadableSkips
		// and tooDeepSkips ride along too, for the same reason: a truncating
		// return here skips the aggregate lines each of them would otherwise
		// get at the end of this function entirely (see maxWalkedIrregular's
		// own doc for its own, non-terminating response, and skipSubtree for
		// the other two), so this is the only place a run that both spent one
		// of those and then separately truncated on ordinary file volume gets
		// to say how many.
		s.logger.WarnContext(ctx, "a library root holds more than the walk will process in one scan",
			"library", lib.Name, "cause", cause, "limit", limit,
			"visited", visited, "pathBytes", pathBytes, "irregular", irregular,
			"files", len(result.files), "findings", len(result.findings),
			"unreadable", unreadableSkips, "tooDeep", tooDeepSkips)
		result.findings = append(result.findings, finding{reason: ReasonWalkTruncated})
		result.truncated = true
		// INVARIANT: every return that hands back a non-zero result copies
		// prunedBudgetSpent — here and at this function's tail, the only two;
		// a further early return added past either owes the same copy (#283).
		result.prunedIncomplete = prunedBudgetSpent
	}

	// chargePruned charges relPath against maxPrunedBytes, the budget shared
	// by every skipped or hidden subtree's own path, and reports whether the
	// caller may still retain it — append it to result.skipped or
	// result.hiddenDirs. The charge is textsafe.EscapedLookalikeWidth, the
	// wider of the two forms a report row can take and never less than its
	// raw length: a pruned path's finding is an ordinary row, but
	// dedupeFindings writes it in the lookalike form when it draws like a
	// surviving lookalike row's path (#494), so the escaped copy
	// dedupeFindings keeps is inside this budget as well as the raw one
	// whichever form it takes (#493). It is that width whatever lib.Type is,
	// the same one reportedWidth charges: see maxPrunedBytes for the per-path
	// measuring cost and why the hidden-directory over-charge is kept.
	// Unlike truncate, exhausting this budget never stops the walk: once
	// spent, it stays spent for the rest of this run, and every further skip
	// or hidden directory is still pruned and still costs nothing to its own
	// subtree — it just stops being
	// individually protected from removeVanished, falling back to the
	// pre-#57/#238 treatment for that one entry. What "everything else"
	// keeps is narrower than it once was (#283): a subtree already recorded
	// in result.skipped or result.hiddenDirs before the budget ran out keeps
	// that record, but the record stops being enough on its own once
	// walkResult.prunedIncomplete is set — removeVanished does not run at all
	// for the rest of this root's scan past that point, so no subtree's
	// removal-pass protection is actually exercised this run, recorded or
	// not. Logged exactly once, on the call that spends it, guarded by
	// prunedBudgetSpent the same way truncate's own callers guard against
	// calling it twice.
	chargePruned := func(relPath string) bool {
		if prunedBudgetSpent {
			return false
		}
		// Charged before the check, so the refused path's width stays in the
		// prunedBytes the WARN reports; the escaped-flood tests pin that figure.
		prunedBytes += textsafe.EscapedLookalikeWidth(relPath)
		if prunedBytes > maxPrunedBytes {
			prunedBudgetSpent = true
			s.logger.WarnContext(ctx, "a library root pruned more subtrees than this scan will individually protect",
				"library", lib.Name, "limit", maxPrunedBytes, "prunedBytes", prunedBytes,
				"skipped", len(result.skipped), "hiddenDirs", len(result.hiddenDirs),
				"unreadable", unreadableSkips, "tooDeep", tooDeepSkips)
			return false
		}
		return true
	}

	// relativeOrReport returns path — an entry's path as the walk builds it,
	// joined onto lib.Path — as the relative path relativeTo makes of it. Where
	// relativeTo refuses the path it appends one pathless
	// naming.ReasonPathNotRelative finding and reports false. That is
	// unreachable in practice, since every path handed to it is built by
	// joining onto the root this function opened; it is reported rather than
	// dropped, because the one thing this package must never do is lose a file
	// silently. A hidden directory's path is the one the walk relates without
	// this closure: see the hidden-directory branch below for why that failure
	// is left unrecorded.
	relativeOrReport := func(path string) (string, bool) {
		relPath, ok := relativeTo(lib.Path, path)
		if !ok {
			result.findings = append(result.findings, finding{reason: naming.ReasonPathNotRelative})
		}
		return relPath, ok
	}

	// skipSubtree records that one interior directory was pruned without being
	// enumerated at all — too deep to open, or failed to open or read. dirPath
	// is absolute; what gets recorded is the relative path relativeTo makes of
	// it, which is what removeVanished later consults, by prefix, to leave
	// that subtree's previously-indexed rows standing rather than reading
	// them as gone, since nothing under a skipped path was ever visited to
	// say otherwise. Falling back to a pathless finding on the
	// vanishingly-unreachable case relativeTo fails matches
	// naming.ReasonPathNotRelative's own fallback for a file in the same
	// position — but a pathless finding here cannot protect anything by
	// prefix, since there is no prefix to protect; that gap is accepted the
	// same way the file case already is, on the same "unreachable in
	// practice" grounds.
	// It never stops the walk: chargePruned's own budget can run out from
	// underneath it, but exhausting that budget only withholds this one
	// subtree's protection at the walk level, rather than aborting anything —
	// see chargePruned's own doc for what it costs beyond the walk itself.
	skipSubtree := func(dirPath string, reason string) {
		relPath, ok := relativeOrReport(dirPath)
		if !ok {
			return
		}
		// Counted here rather than logged here: a directory of many small
		// unreadable or over-deep subdirectories could otherwise write one
		// WARN record per subtree — up to maxWalkedFiles of them — to logs
		// that end up on the Home Assistant supervisor. One aggregate line at
		// the end of the walk, keyed by these two counters, carries the same
		// information without the flood.
		// A switch on the two known reasons rather than an else, so a third
		// skip reason added later is neither silently attributed to
		// "unreadable" nor left uncounted — it would fall through to
		// neither counter and stand out against len(result.skipped) in the
		// aggregate log instead of quietly inflating the wrong one. Counted
		// regardless of chargePruned's own verdict below, unlike the finding
		// and result.skipped themselves: an operator's aggregate view of how
		// many subtrees this walk met should not go quiet just because the
		// pruned-byte budget ran out partway through meeting them.
		switch reason {
		case ReasonSubtreeTooDeep:
			tooDeepSkips++
		case ReasonSubtreeUnreadable:
			unreadableSkips++
		}
		// The finding is gated on chargePruned's own verdict, not recorded
		// unconditionally: relPath is retained by finding{relPath, reason}
		// exactly as it is by result.skipped, so a household-facing finding
		// this walk cannot also protect is not just a false promise — its
		// own reasons.go doc claims the previously-indexed rows are "left
		// standing" whenever this reason is reported — it would also be an
		// unbounded second copy of the same string, on the same "flood of
		// long-named directories" axis maxPrunedBytes exists to bound.
		// Gating both on the one call is what keeps a report entry and its
		// protection from ever disagreeing, the same way maxWalkedIrregular
		// stops adding new findings, not just new retained entries, once its
		// own bound runs out.
		if chargePruned(relPath) {
			result.skipped = append(result.skipped, relPath)
			result.findings = append(result.findings, finding{relPath, reason})
		}
	}

	// dirFrame is one directory the traversal is currently holding open: the
	// handle batched reads come from, its absolute path (for joining onto
	// entry names and for the one log line that still needs it, unwrapped by
	// bareCause before it is ever written, the same as every other path this
	// function logs), and the slice of entries read but not yet processed.
	//
	// pending exists so that this directory's own remaining entries wait
	// while a subdirectory found among them is fully explored first, rather
	// than all being read up front. Reading the whole batch and then pushing
	// every subdirectory it contains before descending into any of them would
	// make the stack's depth track how many siblings are pending, not how
	// deep the walk actually is — which is exactly the number maxWalkDepth
	// has to bound correctly. Processing one entry per turn through the loop
	// below, and pushing a new frame the moment a subdirectory is found, is
	// what keeps len(stack) equal to true nesting depth: a wide directory of
	// many subdirectories grows the stack by one and shrinks it by one, over
	// and over, never by more than one at a time.
	type dirFrame struct {
		// file is the open handle this frame's batched reads come from. It is
		// closed when the frame pops, or by the deferred sweep below on any
		// path that leaves before it does.
		file *os.File
		// path is the directory's own absolute path, joined onto entry names.
		path string
		// rootRelPath is the same directory named relative to the library
		// root, in the OS's own separator form — what openDirInRoot resolves
		// through the single *os.Root this walk holds for its whole run. "."
		// for the root's own frame. Carried on the frame rather than derived
		// from path with relativeTo, because that function's output is a
		// storage key rather than a lookup path: it is slash-separated
		// whatever the platform, and false for the root itself. At most
		// maxWalkDepth of these are live at once, so unlike a path the walk
		// retains it costs maxWalkedBytes nothing.
		rootRelPath string
		// pending is what the last batch read and this frame has not processed
		// yet, drained one entry at a time from the front.
		pending []fs.DirEntry
		// atEOF is whether the handle has been read to its end — not whether
		// this frame is finished, since a batch may still be pending behind it.
		// The frame is closed and popped only once both hold.
		atEOF bool
	}

	// The interior irregular-entry check in the main loop below (entry type
	// read from the dirent, never followed) only ever runs for something this
	// walk found inside the root — nothing there stops the configured root
	// itself from being a symbolic link, or from being swapped for one, or for
	// another directory entirely, between being checked and being opened. A
	// library's root is operator-configured, not attacker-chosen, but the share
	// it points at is writable by every device on it, and replacing the root's
	// own directory with a link elsewhere — to a private share, or to "/" —
	// costs whoever can already write to the mount nothing. rootdir.Open
	// refuses all of these (#279), and a root it refuses is treated like an
	// unreadable one: nothing below it is ever opened, walked or indexed.
	//
	// The log line separates only os.OpenRoot refusing a directory the Lstat
	// accepted, which reads as any other directory that could not be opened.
	// A root that is missing, not a directory, or swapped mid-establishment
	// shares one message: an operator cannot act differently on "the root was
	// swapped" than on "the root could not be read", and a distinct message
	// would be a distinct branch for scanRoot to get right for no gain the
	// household could name.
	//
	// What os.Root buys is everything resolved through it afterward: every
	// directory this walk descends into is confined to lib.Path's subtree at
	// open time, not merely checked against it beforehand. Held for the whole
	// walk and closed once here, not renewed per directory: minting a nested
	// *os.Root per level instead would still close the escape this way does,
	// but Root.OpenRoot takes no flags of its own (O_NOFOLLOW|O_CLOEXEC only —
	// os/root_unix.go, openRootInRoot), so it cannot carry O_NONBLOCK and would
	// leave every level's own open blockable on a substituted FIFO, which is
	// the other half of what openDirInRoot exists to close.
	root, err := rootdir.Open(lib.Path)
	if err != nil {
		message := "a library root could not be read"
		if _, ok := errors.AsType[*rootdir.OpenError](err); ok {
			message = "a directory under a library root could not be read"
		}
		s.logger.WarnContext(ctx, message, "library", lib.Name, "error", bareCause(err))
		return walkResult{}, errRootUnreadable
	}
	defer root.Close()

	// Opened again as ".": *os.Root exposes no ReadDir and no accessor for
	// the descriptor it holds, and its one listing route, Root.FS(), reads a
	// directory whole and sorts it — exactly what readDirBatchSize and #229
	// exist to avoid. "." is resolved against the descriptor rootdir.Open has
	// already compared with the Lstat, not looked up by name again, so this is
	// the directory that check approved.
	rootDir, err := openDirInRoot(root, ".")
	if err != nil {
		s.logger.WarnContext(ctx, "a directory under a library root could not be read",
			"library", lib.Name, "error", bareCause(err))
		return walkResult{}, errRootUnreadable
	}

	stack := []dirFrame{{file: rootDir, path: lib.Path, rootRelPath: "."}}
	// Whatever is still on the stack when this function returns — by success,
	// an aborted root or a truncation — is closed here. A directory finishing
	// normally closes and pops itself as it goes, so by the time this runs on
	// the happy path the stack is already empty and there is nothing left to
	// do.
	defer func() {
		for _, frame := range stack {
			// Read-only directory handles, nothing buffered: there is no
			// flush to fail and nothing here could act on the error.
			_ = frame.file.Close()
		}
	}()

	// popTop closes the current top frame's handle, clears its slot and
	// shrinks the stack by one — the one way a frame ever leaves the stack
	// before the walk ends. Not a use-after-free hazard — a string or a
	// *os.File a caller already read out of the old top, including a path
	// handed to skipSubtree, stays valid on its own — but stack shrinks by
	// one underneath whatever index a caller was using, so call this last:
	// deriving top.path or top.file again afterward reads a different frame
	// or panics on an out-of-range index, not the one just popped. The clear
	// (rather than a bare reslice) is what keeps the closed handle and its
	// path from staying reachable through the backing array until some later
	// push happens to overwrite them, on a function whose purpose is
	// bounding what the walk holds onto; the reslice rather than the clear
	// is what keeps this from being a double close against the deferred
	// sweep above, which ranges over stack as it stands at return, not as it
	// stood at defer.
	popTop := func() {
		// Same reasoning as the deferred sweep's Close: a read-only
		// directory handle has nothing buffered, so there is no flush to
		// fail and nothing here could act on the error.
		_ = stack[len(stack)-1].file.Close()
		stack[len(stack)-1] = dirFrame{}
		stack = stack[:len(stack)-1]
	}

	// The root itself is visited too, the same as every directory below it —
	// see maxWalkedFiles' own doc for why a directory has to spend a slot.
	visited++

	for len(stack) > 0 {
		// Checked at the top of every turn through this loop, and every turn
		// either fetches one directory's next batch or processes exactly one
		// entry from what is already pending — never a whole batch or a whole
		// directory at once — so this is effectively per-entry: a directory
		// holding many batches' worth of entries still notices a shutdown
		// promptly rather than after it had read all of them.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return walkResult{}, ctxErr
		}

		// A pointer into the stack's backing array, so it is only valid
		// until the append below may move it: read and mutate top before
		// pushing a frame, never after.
		top := &stack[len(stack)-1]

		if len(top.pending) == 0 {
			if top.atEOF {
				popTop()
				continue
			}
			entries, readErr := top.file.ReadDir(readDirBatchSize)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				if len(stack) == 1 {
					// top is the root's own frame: stack[0] is the root's
					// and is never popped before the walk ends, so
					// len(stack) == 1 is exactly top == &stack[0] — on
					// the root's later batches too, after subtrees below
					// it have been walked and popped, not only on its
					// first. A read failure here, after the root's own
					// Open already succeeded, is still the root itself
					// failing to read — the same abort as that Open
					// failing, not the scoped treatment an interior
					// directory gets below.
					s.logger.WarnContext(ctx, "a directory under a library root could not be read",
						"library", lib.Name, "error", bareCause(readErr))
					return walkResult{}, errRootUnreadable
				}
				// An interior directory's handle went bad partway through
				// reading it — rarer than the open itself failing, but
				// reachable the same way: a permission or mount change
				// between the open above and this read. Skipped exactly
				// like that open failing would have been, including the
				// pop below, which this frame would otherwise never get
				// since it is not at EOF and has nothing pending. Logged
				// once, in aggregate, at the end of the walk — see
				// skipSubtree. Earlier batches from this handle were
				// already processed, so unlike the other two skip sites
				// this one protects rows the walk did enumerate, not only
				// ones it never reached — see walkResult.skipped.
				skipSubtree(top.path, ReasonSubtreeUnreadable)
				popTop()
				continue
			}
			// An empty batch ends the frame even without io.EOF:
			// (*os.File).ReadDir(n>0) documents io.EOF as the end, but on
			// a nil-error empty batch this loop would otherwise spin
			// forever — nothing is popped, so no counter moves and none
			// of the bounds below can fire.
			top.atEOF = errors.Is(readErr, io.EOF) || len(entries) == 0
			top.pending = entries
			continue
		}

		// INVARIANT: one entry per turn, never the whole batch. A
		// subdirectory found here is pushed and becomes the new top on the
		// very next turn, before any of this frame's remaining pending
		// entries are looked at — true depth-first, which is what makes
		// len(stack) mean what maxWalkDepth needs it to mean. Pushing a
		// batch's subdirectories before descending into any of them makes
		// len(stack) count pending siblings instead: the 2,000-sibling
		// fixture in walk_internal_test.go then trips the depth bound at
		// depth 2.
		entry := top.pending[0]
		top.pending = top.pending[1:]

		// A symbolic link or other non-regular entry is classified here,
		// ahead of the pathBytes/maxWalkedBytes charge below, ahead of its own
		// maxWalkedFiles charge, and ahead of the reporting decision
		// maxWalkedIrregular governs — "what an entry is outranks what it is
		// called" (see walkRoot's own doc) starts its ordering here, not in
		// the switch further down — so that neither a flood of irregular
		// entries nor ordinary volume already charged against either
		// whole-root bound can be the reason this one goes unclassified. See
		// maxWalkedIrregular's own doc for what this does and does not
		// guarantee. !entry.IsDir() is load-bearing in both directions here,
		// not belt-and-braces: a real directory is non-regular by Type() too,
		// so dropping this term would classify every directory as irregular
		// and the walk would descend into nothing; a symlink pointing at a
		// directory is IsDir() == false, the same dirent-type read the
		// directory case below relies on, so it correctly still lands here
		// rather than being descended into.
		if !entry.IsDir() && !entry.Type().IsRegular() {
			irregular++
			// maxWalkedIrregular's own bound: past it, this walk stops adding
			// a new ReasonNotRegularFile finding for each further irregular
			// entry — a flood of them is cheap to produce and says nothing
			// about the rest of the root, the same reasoning maxWalkDepth's
			// doc gives for its own scoped response — but the classification
			// decision itself, made above, is never gated behind this check.
			// The aggregate WARN line at the end of this function records how
			// many were found in total.
			if irregular <= maxWalkedIrregular {
				// A path relativeTo refuses has its pathless finding already,
				// from relativeOrReport, and earns no second one here.
				if relPath, ok := relativeOrReport(filepath.Join(top.path, entry.Name())); ok {
					result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
				}
			}
			// Charged against maxWalkedFiles after the decision above, not
			// before it: an irregular entry's own classification can never
			// depend on how much of this budget ordinary volume has already
			// spent. It still costs a slot, though — exempting it here as
			// well would leave irregular entries outside every terminating
			// bound, unlike a flood of dot-named or unplayable ordinary
			// files, and an unbounded flood of them would then run the walk
			// forever rather than merely stop it reporting on this one axis.
			// maxWalkedBytes is not charged here: maxWalkedIrregular's own
			// doc already prices its worst-case bytes into that bound's
			// size, and an entry past maxWalkedIrregular never computes a
			// path to charge in the first place.
			visited++
			if visited > maxWalkedFiles {
				truncate("entries", maxWalkedFiles)
				return result, nil
			}
			continue
		}

		// Counted before the directory/file split, and before isHidden: every
		// entry reaching this point already cost a slot in its parent
		// directory's listing, whatever it turns out to be. A directory
		// contributes nothing to files, findings or retained on its own —
		// but an unbounded tree of subdirectories, or an unbounded run of
		// dot-named ones, would otherwise never trip a cap that only counted
		// what ended up kept.
		visited++
		// Post-increment then a strict ">" is what makes the bound inclusive;
		// the end-to-end walk-bound scenario counts findings against that
		// arithmetic.
		if visited > maxWalkedFiles {
			truncate("entries", maxWalkedFiles)
			return result, nil
		}

		// A symlink pointing at a directory never reaches here: the irregular-
		// entry check above already claimed it, on the identical IsDir() read,
		// and charged its own slot there — a link back up the tree cannot make
		// the walk loop. Only an entry the walk found to genuinely be a
		// directory arrives at this point.
		if entry.IsDir() {
			if isHidden(entry.Name()) {
				// The root itself can never reach here — it was opened
				// directly above and is never discovered as an entry of
				// itself. Not pushed, and its subtree never read: the same
				// "one slot, no subtree cost" bargain hidden directories get
				// from the other bounds.
				//
				// Its own relative path is recorded before the continue, at
				// the cost of a byte charge against maxPrunedBytes — see
				// hiddenDirs' own doc for why, and skipSubtree just above for
				// the identical charge on a skipped directory's path.
				// relativeTo's failure case is left unrecorded rather than
				// falling back to a pathless finding, the same as every
				// other hidden entry: the one thing this walk drops without
				// a finding to show for it.
				//
				// chargePruned running out from underneath this leaves
				// hiddenDirs partial for the rest of the walk, while the
				// walk itself keeps going regardless. What that partial set
				// costs downstream is no longer scoped to just this one
				// directory (#283): scanRoot skips its dot-rename detection
				// pass entirely once walkResult.prunedIncomplete is set,
				// rather than read a dot-rename past this point as an
				// ordinary deletion off a set it knows may be silently
				// incomplete — and removeVanished does not run at all for
				// the rest of this root's scan either. See
				// walkResult.prunedIncomplete's own doc.
				hiddenPath := filepath.Join(top.path, entry.Name())
				if relPath, ok := relativeTo(lib.Path, hiddenPath); ok && chargePruned(relPath) {
					if result.hiddenDirs == nil {
						result.hiddenDirs = make(map[string]struct{})
					}
					result.hiddenDirs[relPath] = struct{}{}
				}
				continue
			}
			dirPath := filepath.Join(top.path, entry.Name())
			// Checked against the depth the push would create, and before
			// the open — the bound is on handles held at once, so a
			// directory this walk refuses to descend into never costs an
			// fd. Unlike the two whole-root bounds, tripping maxWalkDepth
			// itself does not stop the walk: see maxWalkDepth's own doc for
			// why one over-deep directory is skipped rather than aborting
			// everything after it. A flood of over-deep directories can still
			// spend chargePruned's own budget, but never the walk itself —
			// see maxPrunedBytes' own doc.
			if len(stack)+1 > maxWalkDepth {
				// Logged once, in aggregate, at the end of the walk — see
				// skipSubtree.
				skipSubtree(dirPath, ReasonSubtreeTooDeep)
				continue
			}
			childRelPath := filepath.Join(top.rootRelPath, entry.Name())
			dir, openErr := openDirInRoot(root, childRelPath)
			if openErr != nil {
				// Interior, always — the root's own open happens once,
				// above this loop, and aborts on failure there instead.
				// Skipped rather than aborting, the same as an interior
				// ReadDir failure a few lines up, and logged the same
				// aggregated way. openDirInRoot fails the same way whether
				// the open itself failed or it opened something this
				// dirent's own IsDir() no longer agrees with by the time the
				// open resolved — either way there is nothing here to
				// descend into, which is what this branch already handles.
				skipSubtree(dirPath, ReasonSubtreeUnreadable)
				continue
			}
			stack = append(stack, dirFrame{file: dir, path: dirPath, rootRelPath: childRelPath})
			continue
		}

		relPath, ok := relativeOrReport(filepath.Join(top.path, entry.Name()))
		if !ok {
			// Reported by relativeOrReport, which also says why this is
			// unreachable in practice.
			continue
		}

		// Charged for every relative path this walk computes, not only the
		// ones that end up kept: a dot-named file computes one before
		// anything decides whether to retain it, and a flood of them under
		// long enough names spends real allocation and comparison work
		// whether or not the name is ever reported. See maxWalkedBytes — this
		// is the axis maxWalkedFiles cannot bound, since a household's real
		// filenames are the assumption behind its count, not a guarantee
		// about what is actually on the mount. Charged at the width this
		// root's report would write the path, not its width on disk, so the escaped
		// copy a finding carries is inside the bound too — see reportedWidth
		// (#493). A symbolic link or other non-regular entry never reaches
		// this charge at all — see the irregular-entry check above.
		pathBytes += reportedWidth(relPath)
		if pathBytes > maxWalkedBytes {
			truncate("bytes", maxWalkedBytes)
			return result, nil
		}

		// This switch's case order carries none of "what an entry is
		// outranks what it is called" (walkRoot's own doc): an irregular
		// entry never reaches here, having been classified well above. What
		// it does carry is the hidden-before-extension order the first case
		// explains.
		switch {
		case isHidden(entry.Name()):
			// Checked ahead of the extension check specifically, because
			// "._Foo.mp4" carries the same extension as the real sibling it
			// shadows and would otherwise be probed as if it were media.
			// Silently skipped rather than reported: these are artifacts of
			// the client that wrote them, not something the household can
			// act on, and reporting one per real file is the flood issue #50
			// exists to stop.
			//
			// Skipped is not retained: the name reaches neither list, so a
			// row an earlier version indexed for a fork is removed on this
			// run.
			continue

		case isSidecar(entry.Name()):
			// After the hidden check, for the same "._Foo.nfo" reason, and
			// before the extension check, because a sidecar is the one
			// unindexed extension that is read rather than reported: its
			// text becomes a title's description in the pass that follows the
			// walk (#583). Nothing else happens to it here — see sidecars'
			// own doc for everything it deliberately stays out of.
			result.sidecars = append(result.sidecars, relPath)
			continue

		case subtitleCodec(entry.Name()) != "":
			// A subtitle file the discovery pass records: one whose extension
			// subtitleCodec names a format for. After the hidden check for the
			// "._Foo.srt" reason, and before the extension check for the .nfo's:
			// a subtitle file beside a video is one of its tracks (#606), not a
			// file the household should be told cannot be played. An orphan is
			// dropped by the discovery pass, not here, since only it has the
			// videos to match against.
			sub := walkedSubtitle{relPath: relPath}
			if info, infoErr := entry.Info(); infoErr == nil {
				sub.size, sub.modTime, sub.statted = info.Size(), info.ModTime(), true
			}
			result.subtitles = append(result.subtitles, sub)
			continue

		case isPoster(relPath, lib.Type):
			// A season's, series' or film's poster the cover pass composes
			// (#75, ADRs 0043 and 0047): an
			// image whose name and position posterFor reads as one. After the
			// hidden check for the "._poster.jpg" reason, and before the
			// extension check for the .nfo's: it is read rather than reported.
			// Any other image falls through and is reported as before. Whether
			// its season exists is the cover pass's to find out, since only it
			// has the indexed files.
			poster := walkedPoster{relPath: relPath}
			if info, infoErr := entry.Info(); infoErr == nil {
				poster.size, poster.modTime, poster.statted = info.Size(), info.ModTime(), true
			}
			result.posters = append(result.posters, poster)
			continue

		case !s.indexes(entry.Name()):
			result.findings = append(result.findings, finding{relPath, ReasonUnplayableExtension})
			continue
		}

		info, infoErr := entry.Info()
		if infoErr != nil {
			s.logger.WarnContext(ctx, "a file under a library root could not be examined",
				"library", lib.Name, "error", bareCause(infoErr))
			result.findings = append(result.findings, finding{relPath, ReasonUnreadableFile})
			result.retained = append(result.retained, relPath)
			continue
		}

		result.files = append(result.files, walkedFile{
			relPath: relPath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
	}

	// One line for the whole walk rather than one per skip — see skipSubtree.
	// unreadableSkips and tooDeepSkips count every skip attempted, so once
	// chargePruned's own budget has refused any of them they run ahead of
	// len(result.skipped) by that many, on top of whatever fell into the
	// pathless-fallback case skipSubtree accepts as unreachable in practice —
	// the two no longer simply add up the way they did before #239.
	//
	// Keyed on the counters rather than on len(result.skipped): a root whose
	// very first skip already found chargePruned's budget spent by an earlier
	// flood of hidden directories would otherwise write no line here at all,
	// even though unreadableSkips or tooDeepSkips is not zero.
	if unreadableSkips > 0 || tooDeepSkips > 0 {
		s.logger.WarnContext(ctx, "one or more subtrees were skipped rather than walked in this scan",
			"library", lib.Name, "skipped", len(result.skipped),
			"unreadable", unreadableSkips, "tooDeep", tooDeepSkips)
	}

	// The maxWalkedIrregular counterpart of the line above. Reached only on
	// this success return: truncate carries irregular on its own line instead
	// (see its own comment), and a cancelled or aborted walk discards result
	// wholesale. irregular counts every classified irregular entry, whether or
	// not this walk still had budget left to report it individually, so this
	// fires only when that count has actually run past what got reported.
	if irregular > maxWalkedIrregular {
		s.logger.WarnContext(ctx, "more irregular entries were found under one library root than this scan will report individually",
			"library", lib.Name, "irregular", irregular, "limit", maxWalkedIrregular)
		// The household-facing counterpart of the WARN line just above (#270):
		// one pathless, aggregate finding standing in for every
		// ReasonNotRegularFile finding this walk could not afford to keep
		// making past maxWalkedIrregular, the same one-for-many bargain
		// ReasonWalkTruncated makes for everything past the walk's own bound.
		// Appended exactly once, at the same point the log line above fires
		// and on no other path: a walk that truncates on maxWalkedFiles or
		// maxWalkedBytes instead never reaches here, and truncate's own log
		// line already carries this same irregular count for that run — see
		// ReasonIrregularEntriesTruncated's own doc for why that path is
		// deliberately not given a second entry here as well.
		result.findings = append(result.findings, finding{reason: ReasonIrregularEntriesTruncated})
	}

	// The non-truncating half of truncate's own copy of this. The error returns
	// above omit it on purpose: a zero walkResult is what says the walk failed.
	result.prunedIncomplete = prunedBudgetSpent
	return result, nil
}

// indexes reports whether a filename's extension is one this server indexes.
//
// The comparison is on the lowercased extension, because a mount populated from
// several machines carries both ".MP4" and ".mp4" and they are the same file
// format. Only ASCII letters are lowercased (#90): Unicode case mapping turns
// a Kelvin sign into k, and would index a look-alike of .mkv as one. The
// configured list is folded the same way by New.
func (s *Scanner) indexes(name string) bool {
	_, ok := s.extensions[hostname.Lower(filepath.Ext(name))]
	return ok
}

// sidecarExtension is the extension of a Kodi-style metadata sidecar, the one
// file beside a title this server reads for something other than playback.
const sidecarExtension = ".nfo"

// isSidecar reports whether a filename is a Kodi-style .nfo sidecar, on the
// extension with its ASCII letters lowercased, as indexes folds it (#90): a
// share written from several machines carries both spellings of the same kind
// of file, and a non-ASCII capital that Unicode maps onto an ASCII letter is
// never taken for one. The base
// name is not consulted here — tvshow.nfo, season.nfo and a media file's
// own <base>.nfo are told apart by readSidecars, which has the media files
// to match them against.
func isSidecar(name string) bool {
	return hostname.Lower(filepath.Ext(name)) == sidecarExtension
}

// subtitleCodecs maps each subtitle sidecar extension to the format it names,
// in ffprobe's codec names so a sidecar reads like an embedded track: SubRip,
// WebVTT and Advanced SubStation Alpha, the three text formats ADR 0019
// converts to WebVTT.
//
// INVARIANT: no value is empty. subtitleCodec answers "" for an extension
// that is not listed, and the walk reads that answer as "not a subtitle
// sidecar".
var subtitleCodecs = map[string]string{
	".srt": "subrip",
	".vtt": "webvtt",
	".ass": "ass",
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
// Both callers skip the entry outright, and what skipping costs differs by
// which one it was. A hidden directory is never opened or descended into, so it
// spends one entry of the walk's budget and its whole subtree spends none —
// nothing below it is read, statted or reported. It spends a second thing too:
// its own relative path is retained in walkResult.hiddenDirs and charged
// against maxPrunedBytes the same as any other retained pruned-subtree path,
// at any depth — see hiddenDirs' own doc for why. A hidden file is only left
// unrecorded, which is not the same as being retained: the name reaches
// neither list, so a row an earlier build indexed for a resource fork is
// read as gone and removed.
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
//
// It runs for every file path the walk computes and for the one directory path
// per subtree the walk prunes rather than descends into. Both get the same
// answer on the same terms, which is what makes the two comparable later:
// walkResult.skipped holds this function's output, so a skipped prefix is
// cleaned and slash-separated exactly as the stored file paths removeVanished
// matches it against are.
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

// openDirInRoot opens name — a path relative to root, in the OS's own
// separator form — for batched directory reads, refusing to return anything
// but an open directory beneath root.
//
// The caller owns the handle and must close it; nothing is left open on any
// error path. walkRoot discharges that by pushing it onto its frame stack,
// where popTop and the deferred sweep close it.
//
// root rather than a join-then-check: a name this walk read from a dirent
// could have had any of its components replaced with a symlink pointing
// outside root since that dirent was read, and root refuses an escape at
// each component as it resolves name — a guarantee filepath.Join and a check
// afterward cannot give, since the swap could land in the gap between the
// check and a later open (#236). media.openInRoot and streaming's own
// openInRoot close the equivalent gap for a regular file; what those two
// state with an Lstat of their own, this walk has already stated from the
// dirent it classified, so only their open-then-stat half is here.
//
// O_NONBLOCK bounds name's own, final open: open(2) on a named pipe
// substituted for what the dirent classified as a directory would otherwise
// wait for a writer that will never come, and no context can cancel a
// syscall already parked in the kernel — the hazard issue #56 closed for a
// probed file, applied here to a directory. Every intermediate component
// root resolves on the way to name is opened with O_DIRECTORY (os/root_unix.go,
// rootOpenDir), which the kernel refuses immediately against anything but a
// directory during path resolution rather than reaching a FIFO's own
// blocking-open behavior; the final component carries the same flag here
// (#280) so the whole path, not just the components leading to it, is
// refused the same way.
//
// The open itself is what closes the window between the walk's dirent-based
// classification and this call, not merely narrows it: O_DIRECTORY is
// checked against whatever the kernel actually resolves during this one
// open(2), not whatever was there at some earlier moment a separate check
// might have read. That is a narrower policy than the dirent check that sent
// the walk here: a name that became a symbolic link to another directory
// still inside root in that window is followed and descended into rather
// than refused, exactly as media.openInRoot admits a link to a regular file
// substituted into its own window. Containment is unaffected — root refuses
// the link that leaves it — and an in-root cycle made that way costs at most
// maxWalkDepth levels before the walk prunes it.
//
// A non-directory substituted for name — #280's own case, and #236's
// original motivation for a post-open Stat here before O_DIRECTORY covered
// it — now fails at the open itself with ENOTDIR, rather than needing a
// separate Stat call and a synthesized error to say the same thing. That
// collapses what used to be three distinguishable failures (the open, a
// Stat, and a descriptor that turned out not to be a directory) into one:
// the open. Nothing here or at either call site ever told them apart in the
// first place — the root's own open aborts the whole root, an interior one
// is skipped as ReasonSubtreeUnreadable — so losing the distinction costs
// nothing. root.OpenFile's own *fs.PathError already names the file by
// root's own absolute name rather than by name relative to root, which is
// why it is bareCause at each call site, not name being relative here, that
// keeps the mount point out of a log line.
func openDirInRoot(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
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
