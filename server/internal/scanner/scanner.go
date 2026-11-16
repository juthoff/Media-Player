package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// Options configures New.
type Options struct {
	// DB is the open index. Required.
	DB *storage.DB
	// Prober inspects a file with ffprobe. Nil is legal and means this
	// deployment has no ffprobe: the server runs, the already-indexed library
	// stays serveable, and a scan fails immediately saying so rather than
	// walking the mount to no purpose.
	Prober *media.Prober
	// Extensions are the file extensions to index, lowercase and leading-dot,
	// as config.Scan supplies them. Required and non-empty — a scanner that
	// indexes nothing would report a full library as unmatched.
	Extensions []string
	// Logger receives what a scan did and what it could not do. Required.
	Logger *slog.Logger
	// ProbeConcurrency is how many files may be probed at once. Zero or
	// negative selects defaultProbeConcurrency.
	ProbeConcurrency int
	// Thumbnailer grabs a frame from a file with ffmpeg. Nil is legal and means
	// this deployment generates no new thumbnails, for whatever reason the
	// caller had: cmd/mediaserver passes nil when ffmpeg is missing and also
	// when the signing key ImageIDKey is derived from is too short to sign with,
	// so that no id minted under a guessable key reaches a list response.
	//
	// Weaker than a nil Prober, deliberately. A scan with no ffprobe is refused
	// outright, because nothing can be indexed without one; a scan with no
	// thumbnailer indexes and reports exactly as it otherwise would, and every
	// title keeps whatever image the index already held. A library without
	// pictures is still a library the household can watch.
	Thumbnailer *media.Thumbnailer
	// ThumbnailDir is where generated thumbnails are cached, as
	// config.ThumbnailDir supplies it. Required when Thumbnailer is set.
	ThumbnailDir string
	// ThumbnailConcurrency is how many frames may be extracted at once, and
	// equally how many subtitle tracks may be converted at once — the two passes
	// run one after the other and share the bound. Zero or negative selects
	// defaultThumbnailConcurrency.
	ThumbnailConcurrency int
	// ImageIDKey is what library.ImageID computes every thumbnail id with, as
	// library.DeriveImageIDKey supplies it — New refuses any key
	// library.ImageID would. Required even when Thumbnailer is nil: a scan
	// with no thumbnailer still computes ids to protect a prior scan's
	// cached frames from the sweep, over the identical code path a scan with
	// one takes. Since ADR 0010, a thumbnail's id is getImage's only
	// credential, so a Scanner minting ids under a zero-value key would mint
	// ids anyone could reproduce — see DeriveImageIDKey for why this is
	// derived from the same configured secret streaming.NewSigner derives its
	// own key from, rather than configured separately.
	//
	// It must also be the key the previous scan of this deployment used, which
	// deriving it from the configured secret is what makes true across a
	// restart: every id moves when the key does, so a Scanner built over a
	// different one re-extracts the entire thumbnail cache and strands what the
	// last one wrote. See library.ImageID for the whole of that cost.
	//
	// INVARIANT: the slice is retained, not copied. A caller that reuses or
	// zeroes it after New returns changes what this Scanner mints, silently and
	// for every id after the change.
	ImageIDKey []byte
	// SubtitleConverter turns a subtitle track into WebVTT with ffmpeg (#607,
	// ADR 0019). Nil is legal and means this deployment converts no subtitles,
	// on Thumbnailer's terms: cmd/mediaserver passes nil whenever it passes a
	// nil Thumbnailer, since both need the same ffmpeg and the same signing
	// key. A scan without one indexes and reports exactly as it otherwise
	// would, and every row keeps whatever cached name it already held.
	SubtitleConverter *media.SubtitleConverter
	// SubtitleDir is where converted subtitles are cached, as
	// config.SubtitleDir supplies it — its own directory beside the thumbnail
	// cache, never the same one. Required when SubtitleConverter is set.
	SubtitleDir string
	// SubtitleIDKey is what library.SubtitleID names every cached subtitle
	// with, as library.DeriveSubtitleIDKey supplies it. Required when
	// SubtitleConverter is set and refused on library.ValidateSubtitleIDKey's
	// rule; unlike ImageIDKey it is not required otherwise, because a name is
	// derived from converted bytes and never recomputed from a row, so a scan
	// with no converter has nothing to mint and protects the previous scan's
	// cached files through the rows that name them. Retained, not copied, on
	// ImageIDKey's terms.
	SubtitleIDKey []byte
	// NumberingOverrides forces the numbering mode internal/naming would
	// otherwise detect, for named series and seasons, as
	// config.Library.NumberingOverrides supplies it — keyed by library name,
	// then by series folder name. Nil is legal and means no overrides
	// anywhere: every lookup on it is safe on a nil map, so a Scanner built
	// without this field behaves exactly as one built before it existed.
	//
	// Keyed by library name rather than carried on library.Library because
	// that type round-trips through the index between config and here —
	// LibraryRepo.Sync persists only its name, type, path and identifiers —
	// so a field added there would silently vanish before reconcileSeries
	// ever saw it.
	NumberingOverrides map[string]map[string]naming.Override
	// BareSeasonFolders names, by library name, the series libraries whose
	// season folders may also be named with a bare number and a title — "04 -
	// The Final Case" — as config.Library.BareSeasonFolders supplies it (#613).
	// A library absent from the set reads only the "Season 04" / "Staffel 04"
	// form, and nil opts none in. Keyed by name rather than carried on
	// library.Library for the reason NumberingOverrides gives.
	//
	// Only series reconciliation consults it, so a movie library named here is
	// inert rather than refused; config.Validate is where that combination is
	// turned away. The map is retained, not copied, and read from the scan
	// goroutine, so a caller must not write to it after New returns.
	BareSeasonFolders map[string]struct{}
	// Roots is the set of library root paths cmd/mediaserver was actually
	// configured with this boot. A library row whose path is outside this set
	// is never walked, probed or thumbnailed, because the index is not evidence
	// of configuration: LibraryRepo.Sync never deletes a row, so a root an
	// earlier boot configured stays in the index for as long as that index
	// survives. streaming.Options.Roots holds the playback side to the same set.
	//
	// Membership is exact after filepath.Clean — not a prefix test, and no
	// symlink is resolved on either side. A caller should therefore pass the
	// same values it hands LibraryRepo.Sync rather than a separately derived
	// list. Duplicate entries are harmless, and empty ones are ignored.
	//
	// Nil or empty means no root is trusted and every scan covers nothing.
	// That is not an error: it is the correct state for a deployment that
	// configures no libraries at all.
	Roots []string
}

// Scanner reconciles the files on the mount against the index.
//
// One scan runs at a time, on its own goroutine, and Status reports on it while
// it does. A Scanner is safe for concurrent use, and is meant to be built once
// at startup and shut down once at the end: the run it owns outlives whichever
// request asked for it, so it holds its own context rather than borrowing one.
type Scanner struct {
	// db is the open index.
	db *storage.DB
	// prober inspects files, or is nil when this deployment has no ffprobe.
	prober *media.Prober
	// extensions is the configured list, as a set for the walk to test against.
	extensions map[string]struct{}
	// logger receives the scan's own account of itself.
	logger *slog.Logger
	// probeConcurrency bounds how many ffprobes run at once.
	probeConcurrency int
	// thumbnailer grabs frames, or is nil when this deployment generates none;
	// see Options.Thumbnailer for the reasons a caller passes nil.
	thumbnailer *media.Thumbnailer
	// thumbnailDir is where generated thumbnails are cached.
	thumbnailDir string
	// thumbnailConcurrency bounds how many ffmpegs run at once.
	thumbnailConcurrency int
	// imageIDKey is Options.ImageIDKey, unchanged and uncopied — the caller's
	// own slice. Passed to library.ImageID for every thumbnail id this Scanner
	// computes, since ADR 0010 makes that value getImage's entire
	// authentication — see Options.ImageIDKey for what keying it buys over the
	// plain content hash issue #8 originally used, and for the obligation
	// sharing the slice puts on whoever supplied it. The caller can overwrite
	// its bytes but not its length, and the length is all ImageID checks, so a
	// key New accepted is never refused mid-scan.
	imageIDKey []byte
	// subtitleConverter converts subtitle tracks, or is nil when this
	// deployment converts none; see Options.SubtitleConverter.
	subtitleConverter *media.SubtitleConverter
	// subtitleDir is where converted subtitles are cached.
	subtitleDir string
	// subtitleIDKey is Options.SubtitleIDKey, unchanged and uncopied, on
	// imageIDKey's terms.
	subtitleIDKey []byte
	// foreignOwner is the owner predicate sweepCache asks of a cache directory
	// before it lists or unlinks anything there (#708), or nil for
	// foreignCacheDirOwner — which is what New leaves it as. A field only so an
	// internal test can stand in a directory owned by a third uid, which a test
	// process cannot create; see ownerCheck.
	foreignOwner func(sys any) (uid uint32, foreign bool)
	// numberingOverrides is Options.NumberingOverrides, unchanged. Reads
	// against a nil map are safe, so reconcileSeries needs no separate check
	// for a Scanner with none configured.
	numberingOverrides map[string]map[string]naming.Override
	// bareSeasonFolders is Options.BareSeasonFolders, unchanged. Reads against
	// a nil map are safe, so a Scanner built without it opts no library in.
	bareSeasonFolders map[string]struct{}
	// roots is Options.Roots as a set, each entry filepath.Clean'd once here so
	// resolveRoots normalises only the stored row it is testing. Never nil, and
	// empty when no library was configured — in which state no root is scanned.
	roots map[string]struct{}

	// ctx is the lifetime of every scan this Scanner runs. It is stored rather
	// than passed in because a scan belongs to the process and not to the
	// request that triggered it: deriving a run from an HTTP request's context
	// would cancel the scan the instant the 202 was written.
	ctx context.Context
	// cancel stops the run in flight. Shutdown is its only caller.
	cancel context.CancelFunc

	// mu guards everything below it.
	mu sync.Mutex
	// closed records that Shutdown has been called, so that no further scan is
	// admitted against an index that is about to be closed.
	closed bool
	// done is closed when the run in flight finishes, and is nil when none is.
	// It is both the "a scan is running" flag and what Shutdown waits on.
	done chan struct{}
	// state is what the scanner is doing, or how its last run ended.
	state State
	// startedAt and finishedAt bound the current or most recent run. startedAt
	// is zero only before the first run; finishedAt is zero while one is going.
	startedAt, finishedAt time.Time
	// currentLibrary is the root being walked, and is empty otherwise.
	currentLibrary string
	// counts are the run's totals so far.
	counts Counts
	// counted records that a run has happened, which is what separates the
	// contract's "no counters" from a run whose counters are all zero.
	counted bool
	// report is the finished run's detail, and nil until one finishes.
	report *Report
	// failure is why the run failed, and empty otherwise.
	failure string
}

// New builds a Scanner over an open index.
//
// It refuses eight things, all of them programming faults rather than
// deployment ones: a nil index, a nil logger, an empty extension list — a
// scanner that indexes nothing would report a whole library as unmatched —
// a Thumbnailer with no ThumbnailDir to put its output in, a
// SubtitleConverter with no SubtitleDir, an ImageIDKey library.ImageID would
// refuse, a SubtitleConverter beside a SubtitleIDKey library.SubtitleID would
// refuse, and a NumberingOverrides entry naming a mode outside the two this
// package's own numbering logic resolves to. The
// Thumbnailer/ThumbnailDir pair is a pairing rather than a requirement of
// either alone: a nil Thumbnailer is legal and means this deployment generates
// no thumbnails, but one that exists with nowhere to write would fail per
// file, at scan time, having already forked ffmpeg. ImageIDKey, by contrast,
// is required unconditionally rather than paired with Thumbnailer — see its
// own field doc for why a Scanner with no thumbnailer still needs one.
//
// The NumberingOverrides check exists because config.Validate's own
// allowlist (config.overridableMode) is one layer away from here: a
// config.Config assembled without going through config.Load — the add-on's
// options schema is one such path — could reach New with an override mode
// that never went through Validate at all. Left unchecked, that string would
// flow through naming.ParseSeries into a season row and trip the
// numbering_mode CHECK constraint in migrations/0001_initial_schema.sql,
// aborting the scan with a bare constraint error instead of this one. See
// overridableMode's own doc for why the rule is duplicated here rather than
// imported.
//
// A missing ffprobe or ffmpeg is deliberately not among them. Both are facts
// about the machine, and cmd/mediaserver warns about each at startup rather than
// refusing to boot. Nor is anything about Roots: nil or empty is a deployment
// that configures no library, and its Scanner admits scans that cover nothing,
// while an entry the index holds no row for simply matches nothing.
func New(opts Options) (*Scanner, error) {
	switch {
	case opts.DB == nil:
		return nil, errors.New("scanner: an index is required")
	case opts.Logger == nil:
		return nil, errors.New("scanner: a logger is required")
	case len(opts.Extensions) == 0:
		return nil, errors.New("scanner: at least one file extension is required")
	case opts.Thumbnailer != nil && opts.ThumbnailDir == "":
		return nil, errors.New("scanner: a thumbnail cache directory is required alongside a thumbnailer")
	case opts.SubtitleConverter != nil && opts.SubtitleDir == "":
		return nil, errors.New("scanner: a subtitle cache directory is required alongside a subtitle converter")
	}
	// library's own rule rather than one restated here, so the key New
	// accepts and the key every scan then mints under cannot be judged by two
	// rules that drift apart.
	if err := library.ValidateImageIDKey(opts.ImageIDKey); err != nil {
		return nil, fmt.Errorf("scanner: a usable image-id key is required: %w", err)
	}
	// Paired with the converter rather than unconditional, for the reason
	// Options.SubtitleIDKey gives.
	if opts.SubtitleConverter != nil {
		if err := library.ValidateSubtitleIDKey(opts.SubtitleIDKey); err != nil {
			return nil, fmt.Errorf("scanner: a usable subtitle-id key is required alongside a subtitle converter: %w", err)
		}
	}

	if err := validateNumberingOverrides(opts.NumberingOverrides); err != nil {
		return nil, err
	}

	extensions := make(map[string]struct{}, len(opts.Extensions))
	for _, extension := range opts.Extensions {
		extensions[strings.ToLower(extension)] = struct{}{}
	}

	concurrency := opts.ProbeConcurrency
	if concurrency <= 0 {
		concurrency = defaultProbeConcurrency
	}

	thumbnailConcurrency := opts.ThumbnailConcurrency
	if thumbnailConcurrency <= 0 {
		thumbnailConcurrency = defaultThumbnailConcurrency
	}

	// Empty entries are skipped rather than cleaned: filepath.Clean("") is ".",
	// and keying that in would trust the process's working directory.
	roots := make(map[string]struct{}, len(opts.Roots))
	for _, r := range opts.Roots {
		if r == "" {
			continue
		}
		roots[filepath.Clean(r)] = struct{}{}
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Scanner{
		db:               opts.DB,
		prober:           opts.Prober,
		extensions:       extensions,
		logger:           opts.Logger,
		probeConcurrency: concurrency,

		thumbnailer:          opts.Thumbnailer,
		thumbnailDir:         opts.ThumbnailDir,
		thumbnailConcurrency: thumbnailConcurrency,
		imageIDKey:           opts.ImageIDKey,
		subtitleConverter:    opts.SubtitleConverter,
		subtitleDir:          opts.SubtitleDir,
		subtitleIDKey:        opts.SubtitleIDKey,
		numberingOverrides:   opts.NumberingOverrides,
		bareSeasonFolders:    opts.BareSeasonFolders,
		roots:                roots,

		ctx:    ctx,
		cancel: cancel,
		state:  StateIdle,
	}, nil
}

// validateNumberingOverrides checks every mode named in overrides against
// overridableMode, independent of whether config.Validate already enforced
// the identical rule for whatever built overrides in the first place (#307).
//
// overrides is keyed by library name and then by series folder name, the
// shape Options.NumberingOverrides itself documents. A zero-value Series or
// Seasons entry is left alone rather than rejected: naming.Override's own doc
// says the zero value means "no override" for Series and "detection" for a
// Seasons entry, and neither is a mode this function has any business
// refusing.
//
// It returns the first invalid mode found, after sorting both map levels, so
// that which one is reported does not depend on Go's randomised map
// iteration order.
func validateNumberingOverrides(overrides map[string]map[string]naming.Override) error {
	for _, libName := range slices.Sorted(maps.Keys(overrides)) {
		for _, series := range slices.Sorted(maps.Keys(overrides[libName])) {
			override := overrides[libName][series]

			if override.Series != "" && !overridableMode(override.Series) {
				return fmt.Errorf(
					"scanner: numbering override for library %q series %q: mode %q is not one of season-relative, absolute",
					libName, series, override.Series)
			}

			for _, season := range slices.Sorted(maps.Keys(override.Seasons)) {
				mode := override.Seasons[season]
				if mode != "" && !overridableMode(mode) {
					return fmt.Errorf(
						"scanner: numbering override for library %q series %q season %d: mode %q is not one of season-relative, absolute",
						libName, series, season, mode)
				}
			}
		}
	}
	return nil
}

// overridableMode reports whether m is a mode Options.NumberingOverrides may
// force. It excludes library.NumberingAmbiguous, which is a detection result
// rather than something meaningful to configure, and the empty string, which
// callers check for separately since its meaning differs between a series-wide
// default (no override) and a per-season entry (force detection) — see
// validateNumberingOverrides.
//
// This mirrors config.overridableMode's identical allowlist rather than
// importing internal/config to reuse it: Options carries no dependency on
// that package, the same way naming.Override's own doc says naming.ParseSeries
// does not, so a caller of either can build valid input without ever linking
// against config. The two allowlists have to be kept in sync by hand as a
// result — there is no compiler check that they agree.
func overridableMode(m library.NumberingMode) bool {
	return m == library.NumberingSeasonRelative || m == library.NumberingAbsolute
}

// Start admits a scan and returns the status describing it.
//
// ctx bounds the admission checks and nothing else. The run itself uses the
// Scanner's own context, so a caller that returns as soon as the scan is
// accepted — which is what the contract's 202 is — does not take the scan with
// it.
//
// It returns ErrUnscopedEmptyRoot when AllowEmptyRoot named no library,
// ErrScanInProgress when one is already running, ErrNoSuchLibrary when the
// request names a root the index does not hold or this boot was not configured
// with, and ErrClosed after Shutdown — or, if the index itself would not
// answer, whatever storage said, wrapped. A scan that is admitted and then
// fails reports that through Status.Error instead; by then the caller has
// already been told it began.
func (s *Scanner) Start(ctx context.Context, req Request) (Status, error) {
	// Refused before the index is even read. Everything else here is a question
	// about state that may have changed since the caller decided; this is a
	// request that is wrong however the index looks.
	if req.AllowEmptyRoot && len(req.LibraryIDs) == 0 {
		return Status{}, ErrUnscopedEmptyRoot
	}

	// Resolved before the lock is taken, because it reads the index and holding
	// a mutex across a query would block every Status poll for its duration. Two
	// callers racing here both resolve and one then loses the flag below, which
	// is the same outcome as resolving under the lock.
	roots, everyRoot, skipped, err := s.resolveRoots(ctx, req.LibraryIDs)
	if err != nil {
		return Status{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case s.closed:
		return Status{}, ErrClosed
	case s.done != nil:
		return Status{}, ErrScanInProgress
	}

	// Said only once a run is admitted: a refused Start skipped nothing, and a
	// client retrying a 409 would otherwise repeat these lines for scans that
	// never happened.
	for _, name := range skipped {
		s.logger.InfoContext(ctx, "skipped a library root this boot was not configured with", "library", name)
	}

	s.state = StateRunning
	s.startedAt = time.Now()
	s.finishedAt = time.Time{}
	s.currentLibrary = ""
	s.counts = Counts{}
	s.counted = true
	s.report = nil
	s.failure = ""
	s.done = make(chan struct{})

	done := s.done
	go s.run(roots, scanMode{
		full:           req.Full,
		allowEmptyRoot: req.AllowEmptyRoot,
		everyRoot:      everyRoot,
	}, done)

	return s.snapshotLocked(), nil
}

// Status returns a snapshot of the current or most recent run.
func (s *Scanner) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.snapshotLocked()
}

// Shutdown cancels the run in flight and waits for it to stop, or for ctx to
// expire.
//
// It has to return before the index is closed. A scan still writing into a
// handle that has gone away is the one failure mode this package can cause
// outside itself, which is why cmd/mediaserver declares this deferred call after
// the index's own — deferred calls run in reverse, so this one runs first.
//
// What a cancelled run leaves behind is deliberate. Every media_file row it
// already wrote stays, because each is a true statement about a file; and no
// root whose walk did not finish reaches its removal pass, so nothing is deleted
// for a root that was not fully walked. A root that was already past its walk
// can lose part of a removal it had begun, and each of those deletions is
// individually correct. The next scan reconciles from there and costs nothing
// extra, since the files it already indexed are unchanged.
//
// The wait is best-effort in one direction: if ctx expires first this returns
// ctx.Err with the run still going, and the caller has to decide whether to
// close the index anyway.
func (s *Scanner) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	done := s.done
	s.mu.Unlock()

	s.cancel()

	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		// Untested: reached only when the caller's deadline fires before the
		// run's own teardown closes done. Forcing that ordering means racing
		// a context deadline against however long the run's own goroutines
		// take to unwind after cancel(), which a test can bias with a short
		// deadline but not guarantee — a run that happens to finish first
		// makes the same test flaky rather than reliably exercising this arm.
		return ctx.Err()
	}
}

// resolveRoots returns the roots a request covers, ordered by name.
//
// By name because that is the order storage lists them in, and the property that
// matters is only that it does not depend on the request: two scans of the same
// library have to produce the same report whichever way the request was written,
// and a repeated identifier has to scan a root once.
//
// Only rows whose path is among Options.Roots are candidates at all. Every other
// row is a library an earlier boot configured and this one did not, and is
// skipped before the request is even matched, so naming one by identifier is the
// same mistake as naming a row that does not exist. A kept row is returned with
// its path cleaned, so that the walk opens exactly the string that was checked.
// For an unscoped request the third return names the skipped rows — by name,
// never by path — for Start to log once it has admitted a run.
//
// A request naming a root that is not a candidate is refused whole rather than
// scanned for the ones that are: a caller that mistyped one identifier asked for
// something this server cannot do, and reporting a partial scan as a success
// hides that.
//
// The second return reports whether those roots are every configured root. It is
// a scan-wide fact that exists nowhere else: only the resolved roots and a
// scanMode reach a run, so a pass that has to know it saw the whole library —
// the thumbnail sweep — is told here or is not told at all.
func (s *Scanner) resolveRoots(ctx context.Context, wanted []string) ([]library.Library, bool, []string, error) {
	indexed, err := s.db.Libraries().List(ctx)
	if err != nil {
		return nil, false, nil, fmt.Errorf("resolving the libraries to scan: %w", err)
	}

	all := make([]library.Library, 0, len(indexed))
	var skipped []string
	for _, root := range indexed {
		cleaned := filepath.Clean(root.Path)
		if _, ok := s.roots[cleaned]; !ok {
			skipped = append(skipped, root.Name)
			continue
		}
		root.Path = cleaned
		all = append(all, root)
	}

	// INVARIANT: "every root" leaves out rows this boot was not configured with;
	// the sweep stays safe only because ReferencedIDs reads the whole index,
	// those rows too.
	if len(wanted) == 0 {
		return all, true, skipped, nil
	}

	wantedIDs := make(map[string]struct{}, len(wanted))
	for _, id := range wanted {
		wantedIDs[id] = struct{}{}
	}

	// Selected by walking storage's order rather than the requested one, so that
	// a report reads the same however the request was written, and so that a
	// repeated identifier does not scan a root twice.
	roots := make([]library.Library, 0, len(wantedIDs))
	for _, root := range all {
		if _, asked := wantedIDs[root.ID]; asked {
			roots = append(roots, root)
			delete(wantedIDs, root.ID)
		}
	}
	if len(wantedIDs) > 0 {
		return nil, false, nil, ErrNoSuchLibrary
	}
	// A request that names every root covers the library as completely as one
	// that named none. What the sweep downstream needs to know is that every
	// root was reconciled, not how the request was spelled, and two requests
	// that scan the same library have to do the same thing.
	//
	// No skipped names come back from here: a scoped request never asked for
	// the rows this boot dropped, so leaving them out is not a skip worth saying.
	return roots, len(roots) == len(all), nil, nil
}

// run scans every root and records how it went.
//
// It is the only writer of the terminal state, and it closes done last of all —
// after the lock is released — so that anything waiting on the channel observes
// a Status that is already final.
func (s *Scanner) run(roots []library.Library, mode scanMode, done chan struct{}) {
	defer close(done)

	report, failure := s.scanAll(roots, mode)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.finishedAt = time.Now()
	s.currentLibrary = ""
	s.report = report
	// Cleared here, before the deferred close above fires, which is why run
	// holds the channel as a parameter rather than reading it back off the
	// Scanner: doing that would close a nil channel and panic on every scan.
	s.done = nil

	// report.Truncated is the same signal Report.droppedByTier's own doc
	// promises to break out by tier — logged here, rather than left for a
	// caller to notice ScanReport.truncated on a poll, so a same-tier flood
	// (#262) shows up to whoever reads this server's logs even if no client
	// ever asks for a report. Checked ahead of the failure branch below, and
	// guarded on report itself rather than relying on that ordering, so a run
	// that truncated on one root and then failed on another still logs what
	// it dropped instead of losing the signal to the failure: scanAll's one
	// nil report — the deployment with no ffprobe — always comes with a
	// failure string, but nothing here should depend on that staying true.
	if report != nil && report.Truncated {
		// The per-tier keys come from tierLogKeys, so a tier added in
		// status.go is logged without touching this call; the tierCount doc
		// lists what else a new tier needs.
		s.logger.WarnContext(s.ctx, "the scan report dropped unmatched entries past its cap",
			report.droppedByTierAttrs()...)
	}

	if failure != "" {
		s.state = StateFailed
		s.failure = failure
		s.logger.ErrorContext(s.ctx, "the library scan did not complete", "error", failure)
		return
	}

	s.state = StateCompleted
	s.logger.InfoContext(s.ctx, "library scan finished",
		"seen", s.counts.FilesSeen, "added", s.counts.FilesAdded,
		"updated", s.counts.FilesUpdated, "removed", s.counts.FilesRemoved,
		"unmatched", s.counts.Unmatched)
}

// scanAll walks the roots in turn and assembles the report.
//
// A root that fails does not stop the ones after it. Refusing to scan the third
// root because the second one's NAS is down is the same mistake cmd/mediaserver
// already declines to make at startup, and the contract's failed state is
// explicit that whatever a run managed to index before it stopped stays indexed.
//
// A cancelled run is the one exception: there is no point walking the remaining
// roots when the process is leaving.
//
// It keeps two accounts of a run's root failures rather than one: failures,
// the whole list, becomes Status.Error regardless of what follows; blocking, a
// subset of it, is what the cache sweep's eligibility is judged on.
// rootUntouchedError is the discriminator scanRoot marks a failure with, and
// the split changes only whether the cache is swept, never the run's own
// verdict — a run with a root failure that left blocking untouched still
// records failed and still names that root (#201).
func (s *Scanner) scanAll(roots []library.Library, mode scanMode) (*Report, string) {
	if s.prober == nil {
		// Refused before anything is walked. Every file would fail its probe
		// identically, which would fill the report with thousands of entries
		// saying one thing about the machine.
		return nil, failureProbeUnavailable
	}

	report := &Report{}
	var failures []string
	// The subset of failures that leave the sweep unsafe to run. Every root
	// failure joins failures, which is what the run's own Status.Error reports
	// regardless of the sweep; only the ones that were not a rootUntouchedError
	// join this list too, which is what sweepable and sweepBlockedBy are asked
	// about instead — so a root whose scan failed before it wrote anything does
	// not disable the sweep for every root that did reconcile.
	var blocking []string
	// recordFailure is what keeps the two lists above from drifting apart: the
	// risk of appending to one and forgetting the other, by hand, at three call
	// sites, is exactly issue #201 again — silently, with a green build. The
	// parameter is named rootUntouched rather than untouched so it cannot
	// shadow the package-level untouched function this loop calls indirectly
	// through scanRoot.
	recordFailure := func(message string, rootUntouched bool) {
		failures = append(failures, message)
		if !rootUntouched {
			blocking = append(blocking, message)
		}
	}
	// Every frame any root has in the cache: the ones extracted this run, the
	// ones already there that thumbnailAll found, the ones untouched added on
	// a root's behalf when its failure left it out of blocking, and the ones
	// protectSurvivors added on behalf of a row a reconciled or truncated root
	// left unconfirmed. The sweep spares all of them alongside the ones the
	// rows name. Every subtitle this run converted or found cached joins the
	// same set (convertSubtitles), under names a frame's cannot collide with.
	produced := make(map[string]struct{})

	for _, root := range roots {
		if s.ctx.Err() != nil {
			recordFailure(failureInterrupted, false)
			break
		}

		s.beginRoot(root)

		summary, unmatched, collisions, err := s.scanRoot(s.ctx, root, mode, produced)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				// Recorded as blocking here too, not left to runErr alone:
				// sweepBlockedBy checks this list for failureInterrupted
				// precisely because a root can report Canceled while s.ctx is
				// not Err() yet.
				recordFailure(failureInterrupted, false)
				break
			}
			s.logger.ErrorContext(s.ctx, "a library root could not be scanned",
				"library", root.Name, "error", err)
			var untouchedErr *rootUntouchedError
			recordFailure(rootFailure(root, err), errors.As(err, &untouchedErr))
			continue
		}

		// Order matters: addUnmatched ranks this batch by currentRoot(), which is
		// len(Libraries)-1, so this root's summary has to land in Libraries first.
		report.Libraries = append(report.Libraries, summary)
		report.addUnmatched(unmatched, collisions)
		// INVARIANT: the list caps, the count does not. finishRoot is given this
		// root's own findings, never len(report.Unmatched), or #27's cap would
		// silently understate the total the household is shown.
		s.finishRoot(summary, len(unmatched))
	}

	// After every root and before the report is handed back, so the run is still
	// in its running state while this happens: a caller — or a test — polling
	// until the state leaves running must not be able to observe a completed
	// scan whose sweep has not finished.
	// Read once and used twice: the decision and the sentence explaining it have
	// to be about the same context, or a cancellation landing between them would
	// have the log describe a run that was never refused for that reason.
	runErr := s.ctx.Err()
	if sweepable(mode, blocking, runErr) {
		// Both caches under the one decision: the argument sweepable makes is
		// about whether every root reconciled, which is the same question for a
		// frame and for a subtitle. One produced set serves both, since the two
		// kinds of name cannot collide.
		s.sweepThumbnails(s.ctx, produced)
		s.sweepSubtitles(s.ctx, produced)
	} else {
		// Said out loud, because a suppressed sweep is otherwise invisible: the
		// scan reports success, the cache keeps growing, and nothing connects the
		// two. An operator who scans one library at a time never sweeps; so does
		// one whose root failed after it had already written something this run
		// cannot untangle from what the referenced set now shows. Naming the
		// clause that failed is what makes that diagnosable rather than
		// mysterious.
		s.logger.InfoContext(s.ctx, "the thumbnail and subtitle caches were not swept",
			"reason", sweepBlockedBy(mode, blocking, runErr))
	}

	return report, strings.Join(failures, "; ")
}

// beginRoot records which root is being walked, so that a poll during a long
// scan can say where it has got to.
func (s *Scanner) beginRoot(root library.Library) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.currentLibrary = root.ID
}

// finishRoot folds a root's totals into the run's.
//
// Unmatched is added per root rather than counted over the whole report,
// because deduplication happens per root — unmatched_file is unique on
// (library_id, path), so two roots may legitimately report the same path.
//
// The caller counts the root's own findings and not what the report accepted of
// them. Those are two different numbers as soon as Report.addUnmatched starts
// capping, and this is the one that has to stay true: it is what a client polls
// and what a truncated report sends the household to instead of its own list.
func (s *Scanner) finishRoot(summary LibrarySummary, unmatched int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.counts.add(summary)
	s.counts.Unmatched += unmatched
}

// snapshotLocked builds the value Status hands out. The caller holds mu.
//
// Everything reachable from the result is a copy, including the timestamps
// behind the pointers, so a caller can hold a Status across a whole scan and see
// the moment it was taken rather than a value shifting underneath it.
func (s *Scanner) snapshotLocked() Status {
	status := Status{State: s.state, Error: s.failure, Report: s.report.clone()}

	if !s.startedAt.IsZero() {
		startedAt := s.startedAt
		status.StartedAt = &startedAt
	}
	if !s.finishedAt.IsZero() {
		finishedAt := s.finishedAt
		status.FinishedAt = &finishedAt
	}
	if s.currentLibrary != "" {
		currentLibrary := s.currentLibrary
		status.CurrentLibraryID = &currentLibrary
	}
	if s.counted {
		counts := s.counts
		status.Counts = &counts
	}
	return status
}
