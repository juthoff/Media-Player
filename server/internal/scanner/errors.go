package scanner

import "errors"

// The sentinels Start can return, each an answer about the request rather than
// about the library. Start can also pass through a wrapped storage error, when
// the index will not answer the question of which roots a request covers.
//
// A scan that has begun reports its problems through Status.Error instead,
// because by then the caller has already been told the run was accepted.
var (
	// ErrScanInProgress reports that a scan is already running. One runs at a
	// time: a second scan of the same tree is the same work, and the contract
	// answers 409 for it rather than queueing. The run in flight is unaffected,
	// and Status still describes it.
	ErrScanInProgress = errors.New("scanner: a scan is already running")

	// ErrNoSuchLibrary reports that the request named a root the index does not
	// hold, or one it still holds that this boot was not configured with — see
	// Options.Roots. The request is refused whole rather than scanned for the
	// roots that do exist: a caller that mistyped one identifier asked for
	// something this server cannot do, and a partial scan reported as a success
	// hides that.
	ErrNoSuchLibrary = errors.New("scanner: no such library")

	// ErrClosed reports a Start after Shutdown. The index is closing behind it,
	// so a scan admitted here would be writing into a handle about to go away.
	ErrClosed = errors.New("scanner: the scanner has been shut down")

	// ErrUnscopedEmptyRoot reports an AllowEmptyRoot that named no library.
	//
	// Empty LibraryIDs means every configured root, and the outage the guard
	// exists for — a share that did not come back — is the one where every root
	// walks to nothing at once. So the unscoped form is the single request that
	// can empty the whole index, and it is refused here rather than only at the
	// transport: this package is where the deletion happens, and a rule about an
	// irreversible operation that lives one caller away is a rule the next caller
	// does not have.
	ErrUnscopedEmptyRoot = errors.New("scanner: an empty root must name the libraries it applies to")
)

// errRootUnreadable is what a walk returns when the root itself could not be
// read: its own stat failing, the configured path turning out not to be a
// directory, its open failing, one of its own batched reads failing partway
// through, or the directory os.OpenRoot and openDirInRoot resolved turning
// out not to be the one the earlier stat approved (#279). Every one of those
// gives the whole root up, and the caller leaves every row under it exactly
// as the index already had it.
//
// A directory below the root failing the same way is specifically not this.
// That case is scoped rather than fatal — the walk prunes just that subtree,
// names it with a ReasonSubtreeUnreadable finding and returns normally — so
// matching on this sentinel means the root, and nothing narrower.
//
// It carries no cause on purpose. The cause is an *fs.PathError naming the
// absolute path, and this value's only job is to be matched: rootFailure turns
// it into the sentence the contract serves, which names the library instead. The
// cause is logged where the walk failed, with the path unwrapped out of it, and
// goes no further — so nothing has to remember not to render this error's text.
var errRootUnreadable = errors.New("scanner: a library root could not be read")

// errRootEmptied is what a scan returns when a root that the index holds files
// for walks to nothing at all.
//
// The walk succeeded, so nothing above catches it, and on this deployment it is
// the likeliest way to lose a library: Home Assistant maps each root in as a
// host directory, and when the NAS is down or the host's CIFS mount has not come
// back after a reboot, the mount point is still there and still readable — just
// empty. Reconciling that would tombstone every file row under the root, take
// every title out of the listings until the mount came back, and — once the reap
// cascaded through them — leave the household re-probing the whole library over
// SMB.
//
// AllowEmptyRoot on the scan request is the only way past this, and it is a flag
// of its own rather than a meaning of Full for what the difference costs: a full
// scan is expensive, safe and repeatable, while getting past this tombstones
// every row under the root, and once those rows are reaped takes every title
// with it and — because identifiers are minted rather than derived from a path —
// leaves the household's viewing history pointing at titles no later scan will
// recreate. Full carried both meanings until #65, so an operator asking to
// re-probe after a parser change was also, silently, asking for this.
var errRootEmptied = errors.New("scanner: a library root that held files walked to nothing")

// errRootIndexTooLarge is what loadRoot returns when the index still holds
// more media_file rows for one root than maxIndexedFiles allows, or more bytes
// of relative path than maxIndexedBytes does, once its early reap has run —
// both checked before a single row is read.
//
// Still, because a root over either bound first gives up just enough of its
// oldest tombstones to fit (MediaFileRepo.ReapOldestTombstonedToFit, ADR
// 0014). Tombstones alone therefore no longer hold a root here: reaching this
// means the live rows, plus any tombstones the walk just found present again
// and so spared, exceed a bound by themselves, and the reap took nothing.
//
// The index does not shrink on its own. Only removeVanished retires a row —
// it tombstones it, and only a tombstoned row is ever reaped, once
// mediaFileReapAfter has passed or early as above — and scanRoot skips that
// pass for any root
// whose walk was truncated or whose pruned-byte budget ran out
// (walkResult.truncated, walkResult.prunedIncomplete — see reconcile.go's
// "Nothing is dropped silently" reasoning for why). A root a household, or
// whoever can write to its share, keeps over either bound scan after scan
// therefore never has its stale rows pruned back, and can accumulate them
// without limit across repeated scans even though no single scan ever indexes
// more than maxWalkedFiles files or maxWalkedBytes of path — the gap #233
// closed for the count and #524 for the bytes. This sentinel is the backstop:
// once the index already holds more rows than maxIndexedFiles allows, or more
// path bytes than maxIndexedBytes does, loadRoot refuses to read the table at
// all, rather than materialize an ever-larger slice and map into memory on
// every scan that follows, and scanRoot's own probe-and-write pass never runs
// to grow it further either.
//
// Unlike a truncated walk, an ordinary rescan does not get a root past this
// on its own: nothing below loadRoot ever runs again for a root that trips
// it, so nothing removeVanished would prune is ever pruned, and the early reap
// has nothing to offer a root whose live rows are what is over. Getting the root
// scanning again means clearing whatever kept its walk truncated or its
// pruned-byte budget spent, or pruning its excess rows directly — the same
// trade errRootEmptied already makes for a different failure, where only an
// explicit action gets a root unstuck rather than time alone. The byte half is
// the cheaper of the two to reach: two truncated walks of paths at the walk's
// own depth ceiling, about 16 KB each, take some eight thousand files, where
// the count takes hundreds of thousands, so a share anyone can write to
// reaches it far sooner. That trade is the same one #233 accepted, at a lower
// price, not a new one.
//
// It carries no cause, the same as errRootUnreadable: which bound tripped it,
// and by how much, is not the household's business, only that the root did —
// and the remedy is the same for either. loadRoot logs both for the operator.
var errRootIndexTooLarge = errors.New("scanner: a library root's index holds more than one scan will read")

// rootUntouchedError marks a scanRoot failure that happened before that
// root's scan attempted a single database write: the empty-root guard, a
// probe pass, or a walk failure whose own fallback read of the root's
// media_file rows still answers. A root that fails at any of those points
// leaves the index, and so the thumbnail cache's referenced-id set, exactly
// as the previous scan left them: nothing this run could have swept out from
// under a title it did not touch. It also cached no new frame of its own,
// since every one of those points precedes thumbnailAll — the other
// direction the sweep could be wrong in.
//
// A root's own index read failing on its ordinary path is never one of
// these, and neither is a walk failure whose own fallback read also fails:
// both are left bare rather than wrapped, because the read that would say
// what to protect is exactly the one that did not answer.
//
// scanAll is what reads this: a root wrapped in it still names the run's
// overall failure the same as any other, but it is left out of the narrower
// list that decides whether the cache sweep runs, so one unreachable root does
// not disable the sweep for every root that did reconcile (#201) — a household
// with one drive unplugged used to reclaim no cache byte for as long as it
// stayed unplugged, on every other root too.
//
// It wraps rather than replaces the underlying error, via Unwrap, so that
// rootFailure's own errors.Is switch and scanAll's context.Canceled check
// still see straight through it.
//
// untouched is this package's only route to constructing one: it calls
// protectIndexed with the files a wrap site has in hand — the empty-root
// guard and a probe failure already have index.files from an earlier loadRoot,
// and the walk-failure path reads its own with a plain
// MediaFiles().ListByLibrary rather than loadRoot's full read, since a series
// root's season and episode queries have nothing to do with protecting a
// frame — before returning the wrapped error, so a rootUntouchedError can
// never exist without the protection its safety argument depends on. When
// protectIndexed fails, which only a refused image-id key can make it do,
// untouched returns the failure bare instead of constructing one at all.
type rootUntouchedError struct {
	// err is the failure being marked, never nil: untouched, this package's
	// only route to one, always passes an error a call just returned.
	err error
}

// Error returns the wrapped error's message, unchanged — this type exists to
// be matched with errors.As, not read from.
func (e *rootUntouchedError) Error() string { return e.err.Error() }

// Unwrap exposes the wrapped error to errors.Is and errors.As: rootFailure's
// sentinel switch and scanAll's context.Canceled check both match straight
// through this wrapper because of it.
func (e *rootUntouchedError) Unwrap() error { return e.err }

// failureProbeUnavailable is what a scan reports when the deployment has no
// ffprobe.
//
// It is a message rather than an error because it never travels as one: it is
// written straight into Status.Error, which the contract serves to clients. So
// it carries no package prefix, names no binary path, and reads as a sentence an
// operator can act on — the same standard the reason strings are held to.
const failureProbeUnavailable = "ffprobe is not installed on the server"

// failureInterrupted is what a scan reports when it was shut down partway.
//
// Nothing reads it in the usual case, because the process is leaving. It exists
// so that a run cut short is never recorded as a completed one: every row it
// wrote is still true, but the roots it did not reach were not reconciled.
const failureInterrupted = "the scan was interrupted"
