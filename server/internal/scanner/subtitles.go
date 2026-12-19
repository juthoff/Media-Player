package scanner

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// subtitleSidecarsUnreadableWarning is the one line per root the discovery
// pass writes when subtitle files it set out to examine could not be opened —
// a permission refusal, an I/O error, a symbolic link standing in for the
// file. The aggregate, for sidecarsUnreadableWarning's reason, and a message
// of its own so an operator can tell a subtitle file from a .nfo; the per-file
// detail goes out at debug level.
const subtitleSidecarsUnreadableWarning = "subtitle sidecars under a library root could not be examined"

// subtitleSidecarsCappedWarning is the one line per root the discovery pass
// writes when a title had more subtitle files than maxSubtitleSidecarsPerFile.
const subtitleSidecarsCappedWarning = "a title under a library root has more subtitle sidecars than a scan records"

// maxSubtitleSidecarsPerFile bounds how many subtitle files one title records,
// ADR 0019's per-title cap. A release carries a handful, a fan-subbed one a
// dozen or two; past 32 the rest are a planted flood rather than a choice a
// viewer could make in a track menu, and each recorded one is a conversion
// the scan runs (#607). The first in path order win, so the cut is stable
// across scans and the no-op rescan holds.
const maxSubtitleSidecarsPerFile = 32

// maxSubtitleSidecarBytesPerRoot bounds the total size of the subtitle files
// one root records, ADR 0019's per-root cap (#607). It bounds the SSD the
// conversions' output may take and the time a scan spends converting, not
// memory — nothing here holds a sidecar — so it sits above any household root
// and below unbounded: a gibibyte is some seven thousand ordinary sidecars,
// or a hundred and twenty-eight at media.MaxSubtitleSidecarBytes, where the
// per-title cap alone would admit 256 MiB for a single planted title. Counted
// in path order like the per-title cap, and over every recorded file whether
// this scan opened it or skipped it on its fingerprint, so the cut is stable
// across scans. A file past it is treated as absent: not recorded, and a row
// an earlier scan stored for it goes with the removal pass.
const maxSubtitleSidecarBytesPerRoot = 1 << 30

// subtitleSidecarsBudgetWarning is the one line per root the discovery pass
// writes when the root's subtitle files passed maxSubtitleSidecarBytesPerRoot.
const subtitleSidecarsBudgetWarning = "a library root has more subtitle sidecar bytes than a scan records"

// subtitleCheck examines one subtitle file by its root-relative path, as
// media.CheckSubtitleSidecar does, returning its size and modification time.
// planSubtitles takes it as a parameter so its decisions can be tested without
// a filesystem.
type subtitleCheck func(relPath string) (int64, time.Time, error)

// subtitlePlan is what one root's subtitle files need written, as
// planSubtitles worked it out.
type subtitlePlan struct {
	// upserts are the rows to write: a file new to the index, one whose
	// examination found a size or time other than the stored row's, or, on a
	// full scan, one whose stored language or flags are not what its name now
	// gives (see sameLabel). Any of them makes SidecarSubtitleRepo.Apply clear
	// the row's cached WebVTT name and any recorded conversion failure.
	upserts []library.SidecarSubtitle
	// deletes are the rows to remove: a file gone from beside its video, one
	// past the size cap, or one past maxSubtitleSidecarsPerFile or
	// maxSubtitleSidecarBytesPerRoot.
	deletes []library.SidecarSubtitle
	// failures are the files whose examination failed, with why, for the
	// pass's debug lines.
	failures []subtitleFailure
	// unreadable counts the failures that said nothing about the file's
	// content, for subtitleSidecarsUnreadableWarning.
	unreadable int
	// capped counts the titles that had more than maxSubtitleSidecarsPerFile.
	capped int
	// budgeted counts the files refused because the root had passed
	// maxSubtitleSidecarBytesPerRoot before them.
	budgeted int
}

// subtitleFailure is one subtitle file planSubtitles could not record.
type subtitleFailure struct {
	// relPath is the subtitle file's root-relative path.
	relPath string
	// err is what the examination returned.
	err error
}

// subtitleCodec is the format a subtitle sidecar's extension names, as
// subtitleCodecs spells it, or "" for a name that is not a subtitle sidecar —
// which is how the walk tells one from every other file. The match is on the
// extension with its ASCII letters lowercased, the way indexes and isSidecar
// fold theirs (#90). name is a bare
// filename or a slash-separated root-relative path; either gives the same
// answer.
func subtitleCodec(name string) string {
	return subtitleCodecs[hostname.Lower(path.Ext(name))]
}

// maxSubtitleNameTags is how many dot-separated tags subtitleKey reads off the
// end of a subtitle's name: one language and one flag, the most a release
// names a sidecar with — Film.en.forced.srt.
const maxSubtitleNameTags = 2

// subtitleLabel is what a subtitle sidecar's name says about it beyond which
// video it belongs to.
type subtitleLabel struct {
	// language is the canonical language its name gives, or nil for none.
	language *string
	// forced is whether its name carries the forced flag.
	forced bool
	// hearingImpaired is whether its name carries the sdh or cc flag.
	hearingImpaired bool
}

// add reads tag, one dot-separated segment of a subtitle's name, into l,
// reporting false for a tag that is neither a flag nor a language, or one of a
// kind l already holds. Flags are matched in any case: forced sets forced, sdh
// and cc set hearingImpaired. Anything else must be a language
// naming.LanguageCode accepts with nothing to trim.
//
// Flags are tried first, since LanguageCode keeps an unknown two- or
// three-letter code as written and would take cc for one; that shadows sdh,
// Southern Kurdish in ISO 639-3, which a sidecar name using it as a flag is
// far likelier to mean. hi is not a flag, though some tools write it for
// hearing-impaired: it is Hindi, and reading it otherwise would strip every
// Hindi subtitle of its language.
func (l *subtitleLabel) add(tag string) bool {
	// ASCII case only, as subtitleCodec folds the extension (#90).
	switch flag := hostname.Lower(tag); flag {
	case "forced", "sdh", "cc":
		// One flag per name: Film.forced.sdh.srt is either a forced track or an
		// SDH one, and which is a guess.
		if l.forced || l.hearingImpaired {
			return false
		}
		l.forced = flag == "forced"
		l.hearingImpaired = !l.forced
		return true
	}
	if l.language != nil {
		return false
	}
	lang, ok := naming.LanguageCode(tag)
	// LanguageCode trims what a filename tag must not carry: Film. en.srt
	// names no language. The comparison is with the tag and not with lang,
	// which is canonical and need not be spelled like it — ger comes back de.
	if !ok || strings.TrimSpace(tag) != tag {
		return false
	}
	l.language = &lang
	return true
}

// subtitleKey decides which media file the subtitle sidecar at relPath belongs
// to, and the language and flags its name gives it, reporting false for an
// orphan.
//
// The name without its extension is matched against a video's whole base
// first: Casablanca.srt belongs to Casablanca.mp4 with no language, and so does
// Film.en.srt to a video literally named Film.en.mp4. Failing that, up to
// maxSubtitleNameTags dot-separated tags are taken off the end of the file's
// own name one at a time, each read by subtitleLabel.add, and after each the
// rest is matched against a video again: Casablanca.en.srt is Casablanca.mp4's
// in English, Casablanca.en.forced.srt and Casablanca.forced.en.srt are its
// forced English track, Casablanca.pt-br.srt its pt-BR one (#625). The first
// match wins, so the longest base does: with Film.en.mp4 and Film.mp4 both
// present, Film.en.forced.srt is Film.en.mp4's forced track, as Film.en.srt is
// its plain one.
//
// Anything else is an orphan, never a nearest match. A tag that is neither a
// language nor a flag — Casablanca.director.srt — stops the search rather than
// being dropped to find a video, because dropping it would also attach
// Mr. Smith.srt to Mr.mp4, and a subtitle on the wrong film is a visible
// mistake where a missing one is not. So do two languages or two flags: which
// one the name meant is a guess.
//
// Each match is sidecarIndex.fileFor's: byte for byte, else in Unicode NFC, so
// a subtitle written in another normalisation than its video still finds it;
// the path returned is the video's as the walk found it.
//
// Unlike sidecarKey there are no folder names: a season.srt is not a season's
// subtitle, only a file's whose base name is season. Two media files sharing a
// base name give the subtitle to the first in path order, as indexForSidecars
// decides.
func subtitleKey(relPath string, index sidecarIndex) (string, subtitleLabel, bool) {
	// Split as written, not normalised: a dot is its own NFC form and combines
	// with nothing, so the cuts fall in the same places either way, and the
	// raw base is what fileFor's byte-for-byte match needs.
	base := strings.TrimSuffix(relPath, path.Ext(relPath))
	var label subtitleLabel
	if file, ok := index.fileFor(base); ok {
		return file, label, true
	}

	for range maxSubtitleNameTags {
		name := path.Base(base)
		dot := strings.LastIndexByte(name, '.')
		// A leading dot leaves no base for a video to match; the walk drops such
		// hidden names before they get here anyway.
		if dot <= 0 || !label.add(name[dot+1:]) {
			return "", subtitleLabel{}, false
		}
		base = strings.TrimSuffix(base, name[dot:])
		if file, ok := index.fileFor(base); ok {
			return file, label, true
		}
	}
	return "", subtitleLabel{}, false
}

// planSubtitles works out what one root's subtitle files need written: which
// walked files are new or changed, which stored rows are gone, and which
// files could not be examined.
//
// Only files in indexed — the root's films and episodes this scan — are acted
// on; a stored row of any other file is never touched, since a file under a
// skipped subtree or a tombstoned one is not this scan's to judge. A walked
// subtitle whose stored row has the same size and modification time is not
// examined at all, unless full asks for every file again; anything else goes
// through check. What check's error means:
//
//   - media.ErrSidecarTooLarge is a fact about the file, so a stored row goes.
//   - Cancellation stops the plan, returned as the error.
//   - Anything else says nothing about the file: a stored row stays as it was,
//     and the file is counted in unreadable.
//
// A stored row the walk did not see is deleted only when removals is set — the
// walk was neither truncated nor short of its pruned-byte budget, so its
// absence means the file has gone — and the row is not under a skipped
// subtree, the same conditions removeVanished keeps for media files.
func planSubtitles(
	walked []walkedSubtitle,
	indexed map[string]library.MediaFile,
	stored map[string][]library.SidecarSubtitle,
	full, removals bool,
	skipped skippedPrefixes,
	check subtitleCheck,
) (subtitlePlan, error) {
	var plan subtitlePlan
	index := indexForSidecars(indexed)

	// Sorted so the per-title cap keeps the same files every scan.
	sorted := slices.SortedFunc(slices.Values(walked), func(a, b walkedSubtitle) int {
		return cmp.Compare(a.relPath, b.relPath)
	})

	// seen holds every stored row this scan accounts for, examined or not, so
	// the removal below leaves it alone; perFile counts each title's files
	// against the cap, and heldBytes the root's recorded files against the
	// byte budget.
	seen := make(map[string]map[string]struct{})
	perFile := make(map[string]int)
	var heldBytes int64
	for _, sub := range sorted {
		fileRel, label, ok := subtitleKey(sub.relPath, index)
		if !ok {
			continue
		}
		file := indexed[fileRel]
		perFile[file.ID]++
		if perFile[file.ID] > maxSubtitleSidecarsPerFile {
			// Past the cap the file is treated as absent, so a row an earlier
			// scan stored for it goes with the removal below.
			if perFile[file.ID] == maxSubtitleSidecarsPerFile+1 {
				plan.capped++
			}
			continue
		}
		// Checked before the file is accounted for, as readSidecars checks its
		// budget, so the total can end one file — at most
		// media.MaxSubtitleSidecarBytes — past it. Past the budget a file is
		// absent on the per-title cap's terms.
		if heldBytes >= maxSubtitleSidecarBytesPerRoot {
			plan.budgeted++
			continue
		}
		if seen[file.ID] == nil {
			seen[file.ID] = make(map[string]struct{})
		}
		seen[file.ID][sub.relPath] = struct{}{}

		prev, known := storedRow(stored[file.ID], sub.relPath)
		if known && !full && sub.statted && sameFingerprint(prev, sub.size, sub.modTime) {
			// Counted although not opened: the budget is over what the root
			// records, and this file stays recorded.
			heldBytes += prev.SizeBytes
			continue
		}

		var (
			size    int64
			modTime time.Time
			err     error
		)
		if sub.statted && sub.size > media.MaxSubtitleSidecarBytes {
			// The walk's lstat already measured it past the cap, so the open
			// would only say so again — on every scan, since a refused file
			// leaves no row to fingerprint it by.
			err = media.ErrSidecarTooLarge
		} else {
			size, modTime, err = check(sub.relPath)
		}
		switch {
		case err == nil:
			heldBytes += size
			// Re-examined and found as stored — a full scan's ordinary case —
			// is not a write, so a full scan of an untouched library moves no
			// row's updated_at either. Codec, language and flags follow from the
			// row's key, but the rule for reading them from it can change between
			// builds (#623 made ger de, #625 read the forced and SDH flags), so a
			// stored label that no longer matches is rewritten too — which a full
			// scan is how to get.
			if known && sameFingerprint(prev, size, modTime) && sameLabel(prev, label) {
				continue
			}
			plan.upserts = append(plan.upserts, library.SidecarSubtitle{
				MediaFileID:     file.ID,
				RelativePath:    sub.relPath,
				Codec:           subtitleCodec(sub.relPath),
				Language:        label.language,
				Forced:          label.forced,
				HearingImpaired: label.hearingImpaired,
				SizeBytes:       size,
				ModTime:         modTime,
			})
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return subtitlePlan{}, err
		case errors.Is(err, media.ErrSidecarTooLarge):
			plan.failures = append(plan.failures, subtitleFailure{sub.relPath, err})
			if known {
				plan.deletes = append(plan.deletes, prev)
			}
		default:
			plan.failures = append(plan.failures, subtitleFailure{sub.relPath, err})
			plan.unreadable++
			// A known row stays recorded, so it stays counted; the budget is over
			// what the root records, not over what this scan could open.
			if known {
				heldBytes += prev.SizeBytes
			}
		}
	}

	if !removals {
		return plan, nil
	}
	for _, fileRel := range slices.Sorted(maps.Keys(indexed)) {
		file := indexed[fileRel]
		for _, row := range stored[file.ID] {
			if _, ok := seen[file.ID][row.RelativePath]; ok || underSkippedSubtree(row.RelativePath, skipped) {
				continue
			}
			plan.deletes = append(plan.deletes, row)
		}
	}
	return plan, nil
}

// sameFingerprint reports whether a stored row's size and modification time
// are size and modTime. The times are compared as the Unix nanoseconds the row
// stores them in, as needsProbe compares a media file's, so a time outside
// what that integer can hold — one anyone who can write to the share may set —
// still compares equal to itself rather than reading as changed every scan.
func sameFingerprint(row library.SidecarSubtitle, size int64, modTime time.Time) bool {
	return row.SizeBytes == size && row.ModTime.UnixNano() == modTime.UnixNano()
}

// sameLabel reports whether a stored row carries the language and flags label
// gives its name. It is what lets a full scan relabel a row whose file never
// changed: the rule for reading a name can change between builds, and an
// unchanged fingerprint alone would keep the old reading for ever.
func sameLabel(row library.SidecarSubtitle, label subtitleLabel) bool {
	return samePtr(row.Language, label.language) &&
		row.Forced == label.forced && row.HearingImpaired == label.hearingImpaired
}

// storedRow finds the row at relPath among one file's stored sidecars.
func storedRow(rows []library.SidecarSubtitle, relPath string) (library.SidecarSubtitle, bool) {
	for _, row := range rows {
		if row.RelativePath == relPath {
			return row, true
		}
	}
	return library.SidecarSubtitle{}, false
}

// discoverSubtitles records the subtitle files the walk found beside one
// root's films and episodes as their tracks (#606): it reads the root's stored
// rows, plans the changes through planSubtitles with
// media.CheckSubtitleSidecar as the check, and applies them in one write.
//
// A rescan with every subtitle file unchanged costs the one read and nothing
// else — no open, no write — for every file that has a row. A file that never
// earned one because no open of it has ever succeeded has no fingerprint to
// skip by, so it is opened, and counted on the warning, again each scan; one
// the walk measured past media.MaxSubtitleSidecarBytes is refused without an
// open. Nothing here ever fails the scan on a subtitle
// file's account: an unreadable one is a debug line and a count on one
// warning per root, never a finding, since the file is not media and the
// household has a video that plays either way. A read or write of the index
// that fails comes back bare and fails the root, like every other pass past
// applyProbes' first write.
//
// Of the pass it reads rp.walked — its subtitles and its two incompleteness
// flags — rp.indexed, rp.skippedSet and rp.mode.full. plan is the subtitle
// plan planSubtitles returns, a local, and not rp.plan, which it never reads.
func (rp *rootPass) discoverSubtitles(ctx context.Context) error {
	stored, err := rp.scanner.db.SidecarSubtitles().ListByLibrary(ctx, rp.lib.ID)
	if err != nil {
		return err
	}

	check := func(relPath string) (int64, time.Time, error) {
		return media.CheckSubtitleSidecar(ctx, rp.lib.Path, relPath)
	}
	// The same two conditions that skip removeVanished: a walk that did not
	// reach the end of the root, or lost track of what it pruned, cannot say a
	// subtitle file it did not list has gone.
	removals := !rp.walked.truncated && !rp.walked.prunedIncomplete
	plan, err := planSubtitles(rp.walked.subtitles, rp.indexed, stored, rp.mode.full, removals, rp.skippedSet, check)
	if err != nil {
		return err
	}

	for _, failure := range plan.failures {
		// The relative path, never the mount's, as readSidecars' lines carry.
		rp.scanner.logger.DebugContext(ctx, "a subtitle sidecar could not be recorded",
			"library", rp.lib.Name, "file", failure.relPath, "error", failure.err)
	}
	if plan.unreadable > 0 {
		rp.scanner.logger.WarnContext(ctx, subtitleSidecarsUnreadableWarning, "library", rp.lib.Name, "count", plan.unreadable)
	}
	if plan.capped > 0 {
		rp.scanner.logger.WarnContext(ctx, subtitleSidecarsCappedWarning,
			"library", rp.lib.Name, "count", plan.capped, "limit", maxSubtitleSidecarsPerFile)
	}
	if plan.budgeted > 0 {
		rp.scanner.logger.WarnContext(ctx, subtitleSidecarsBudgetWarning,
			"library", rp.lib.Name, "count", plan.budgeted, "limit", maxSubtitleSidecarBytesPerRoot)
	}
	return rp.scanner.db.SidecarSubtitles().Apply(ctx, plan.upserts, plan.deletes)
}
