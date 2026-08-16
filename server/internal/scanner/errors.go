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
	// hold. The request is refused whole rather than scanned for the roots that
	// do exist: a caller that mistyped one identifier asked for something this
	// server cannot do, and a partial scan reported as a success hides that.
	ErrNoSuchLibrary = errors.New("scanner: no such library")

	// ErrClosed reports a Start after Shutdown. The index is closing behind it,
	// so a scan admitted here would be writing into a handle about to go away.
	ErrClosed = errors.New("scanner: the scanner has been shut down")
)

// errRootUnreadable is what a walk returns when a directory below a root could
// not be read.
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
// empty. Reconciling that would delete every file row under the root, cascade
// through every title, and leave the household re-probing the whole library over
// SMB. A full scan is the way to tell the server a root really was emptied.
var errRootEmptied = errors.New("scanner: a library root that held files walked to nothing")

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
