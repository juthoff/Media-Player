// Tests for what a second scan does about a library that changed underneath it:
// files added, removed and renamed, folders emptied, and files that cannot be
// placed at all.
//
// The index is derived state — everything in it can be rebuilt by deleting the
// database and scanning again — which is why this package is as willing to
// delete as it is, and why the scenarios below are mostly about deletion being
// exactly as wide as it should be. A removal that reaches one row too far takes
// a title away from the household; one that reaches one row too few leaves a
// tile that plays nothing.
//
// Every scenario runs two scans against one directory tree, changing the tree
// in between, which is the only way to assert on reconciliation at all: the
// first scan is the state, the second is the subject. See scanner_test.go for
// the helpers.
//
// Package scanner_test: see scanner_test.go.
//
// Scenarios:
//  1. a removed file drops its row and the title that played from it — checks:
//     FilesRemoved, ErrNotFound from MediaFiles().Get, Movies().Get and
//     Episodes().Get, and the neighbouring rows' identifiers and UpdatedAt
//  2. a renamed file is one removal and one addition — checks: FilesAdded and
//     FilesRemoved, the new MediaFile.ID against the old, ErrNotFound for the
//     old one, and the resulting Episode.EpisodeNumber and Title
//  3. a movie renamed to a name that no longer parses is indexed and reported
//     at once — checks: Counts.FilesAdded, FilesRemoved and Unmatched;
//     ErrNotFound for the old MediaFileID; the new MediaFile.ID against the
//     old and its DurationSeconds; that the new path gets a media_file row
//     with Movies().List holding no title for it; and the report entry's
//     Path and Reason
//  4. an episode file renamed to a name with no leading number is indexed and
//     reported while its series stands — checks: Counts.FilesAdded,
//     FilesRemoved and Unmatched; ErrNotFound for the old MediaFileID; the
//     new MediaFile.ID against the old; the season's remaining episodes and
//     EpisodeCount; that the series row survives with its EpisodeCount; and
//     the report entry's Path and Reason
//  5. an emptied series folder leaves no orphan rows — checks: Series().List,
//     Seasons().ListBySeries and Series().Get for the emptied series, and the
//     other series' identifier and EpisodeCount
//  6. unmatched files are replaced rather than accumulated — checks: the Path
//     and Reason of each root's report entries after both scans, Counts.
//     Unmatched, and the episode the offending file became
//  7. two files claiming one episode slot are reported rather than resolved —
//     checks: the season's episodes, the loser's report entry and its Reason,
//     that the loser keeps its media_file row, and that a later unreadable
//     probe replaces its reason rather than adding a second entry
//  8. a file ffprobe refuses is reported and not indexed — checks: ErrNotFound
//     from storagetest.MediaFileByLocation, the report entry's Reason and that it
//     carries no path, and that the rest of the root is indexed
//  9. a symbolic link is reported rather than followed — checks: the report
//     entries and their Reason for a link to a file and a link to a directory,
//     Counts.FilesSeen, and that nothing below the linked directory was indexed
//  10. an indexed file replaced by a symbolic link has its row withdrawn at walk
//     time — checks: the report entry's Path and Reason, Counts.FilesSeen and
//     FilesRemoved, ErrNotFound from storagetest.MediaFileByLocation, and that the
//     film built from the file is gone too. The probe-time half of this same
//     asymmetry — the walk still sees a regular file, and only the probe's own
//     open meets the link — needs the deterministic afterProbing hook rather
//     than a real race, so it lives in substitution_unix_test.go instead (#250).
//  11. a probe that outlives its deadline costs one file rather than the title —
//     checks: the report entry's Reason, that the file keeps its media_file row
//     and its previously probed fields, and that nothing was removed
//  12. an already-indexed file that starts refusing opaquely keeps its row —
//     checks: Status.State, the five counters, the report entry's Path and
//     Reason, and that the file's MediaFile.ID, its DurationSeconds, and the
//     Movie built from it are the ones the first scan wrote
//  13. a series is stamped as changed when it gains or loses an episode —
//     checks: Series.UpdatedAt after an addition, after a removal, and after a
//     rescan that changed nothing
//  14. a root that walks to nothing is refused rather than emptied, and only
//     allowEmptyRoot lets it through — checks: Status.State and Status.Error,
//     that every media_file, movie and unmatched_file row survives both an
//     incremental and a full rescan, Counts.FilesRemoved for each, that a
//     second root in the same run is still reconciled, that a request carrying
//     allowEmptyRoot completes the removal for the root it names and leaves the
//     root it does not alone, and the warning that removal writes — its level,
//     its library, its count of doomed rows, and that it names no mount point
//  15. allowEmptyRoot changes nothing about a root that still has its files —
//     checks: the five counters, the paths ffprobe was asked about after the
//     first run, and every MediaFile.ID and Movie.ID
//  16. allowEmptyRoot naming no library is refused by the scanner itself —
//     checks: the error Start returns, Status.State afterwards, and that the
//     movie rows of a root that walked to nothing survive it
//  17. a lookalike folder added beside an indexed season withholds the number
//     rather than taking it (#399) — checks: the counters of three scans, the
//     season row's ID, FolderName and EpisodeCount, every episode's ID and
//     MediaFileID against the first scan's, every report entry's Path and
//     Reason — the plain folder's files under
//     ReasonConfusableSeasonFolderIndexed, the lookalike's under
//     ReasonConfusableSeasonFolder with its leading space escaped as \u{20}
//     (#424) — the lookalike's media_file row, and that an unchanged rescan
//     leaves all of it as it was
//  18. a lookalike file added beside an indexed episode withholds the slot
//     rather than taking it (#419) — checks: the counters of four scans, an
//     incremental, a full and an unchanged rescan among them; the season row
//     and every episode row against the first scan's, whole as sameSeasonRow
//     and sameEpisodeRow compare them; every report entry's Path and Reason —
//     the original under ReasonConfusableEpisodeIndexed, the twin under
//     ReasonConfusableEpisode with its grapheme joiner and diaeresis escaped
//     (#424); and the lookalike's media_file row. Alongside it, a lookalike
//     pair already present at the first scan — checks: the counters, that
//     neither claimant became episode 2, the report entries, both under
//     ReasonConfusableEpisode since nothing is indexed yet, the twin's path
//     escaped, and both claimants' media_file rows
//  19. a twin under another extension added beside an indexed episode
//     withholds the slot rather than taking it (#423) — checks: the counters
//     of four scans, an incremental, a full and an unchanged rescan among
//     them; the season row and every episode row against the first scan's,
//     whole as sameSeasonRow and sameEpisodeRow compare them; every report
//     entry's Path and Reason — the original under
//     ReasonConfusableEpisodeIndexed, the twin under ReasonConfusableEpisode
//     with nothing to escape; and the twin's media_file row. Alongside it, the
//     same for a separator twin, a hyphen ending the title that the app trims
//     off, so both claimants show as "Lügen" (#429) — checks: the same
//     attributes, the twin again reported with nothing to escape
//  20. a zero-width-space twin added beside an indexed episode keeps two
//     report rows a household can tell apart (#424) — checks: the counters of
//     three scans, the index's report entries by Path and Reason (the twin's
//     path with \u{200B} written out under ReasonConfusableEpisode, the
//     original under ReasonConfusableEpisodeIndexed), the same pairs in the
//     run's Status.Report.Unmatched, every episode's ID and MediaFileID against
//     the first scan's, and the twin's media_file row
//  21. a lookalike series folder added beside an indexed series withholds both
//     rather than indexing a second series (#414); it sits beside scenario 17
//     in the file, its counterpart one level up — checks: the counters of four
//     scans, an incremental, an unchanged and a recovering rescan among them;
//     the series rows' IDs and FolderNames, the season row's ID and
//     EpisodeCount, and every episode's ID and MediaFileID against the first
//     scan's; every report entry's Path and Reason — the original's files
//     under ReasonConfusableSeriesFolderIndexed, the twin's under
//     ReasonConfusableSeriesFolder with its grapheme joiner escaped as
//     \u{34F} — and the twin's media_file row; and, once the twin folder is
//     deleted, an empty report and the first scan's rows still in place
//  22. a lookalike file beside an episode of a season whose numbering an
//     override forces withholds the slot and leaves the forced numbering
//     standing (#426) — checks: the counters of five scans, an incremental, a
//     full, an unchanged and a recovering rescan among them; the first scan's
//     Season 02 NumberingMode and every episode's season, episode and
//     absolute number as a precondition; then, against the first scan's rows,
//     the series row's ID, UpdatedAt and EpisodeCount, every season's ID,
//     Number, FolderName, NumberingMode, EpisodeCount and UpdatedAt, and every
//     episode's ID, MediaFileID, SeasonID, SeasonNumber, EpisodeNumber,
//     AbsoluteNumber, Title and UpdatedAt; every report entry's Path and
//     Reason — the twin escaped under ReasonConfusableEpisode, the original
//     under ReasonConfusableEpisodeIndexed; the twin's media_file row; the
//     withheld warning's count and its Library and Slots; that no scan logs
//     the override as matching no season; and, once the twin is deleted, an
//     empty report and no further warning
//  23. lookalikes beside every episode of a series' only season withhold the
//     whole season, so the series is skipped, and its rows are kept (#426) —
//     checks: the counters of five scans as in scenario 22; against the first
//     scan's rows, the series row's ID, FolderName, UpdatedAt and
//     EpisodeCount, the season row's ID, Number, FolderName, NumberingMode,
//     EpisodeCount and UpdatedAt, and every episode's ID, MediaFileID,
//     SeasonID, SeasonNumber, EpisodeNumber, AbsoluteNumber, Title and
//     UpdatedAt; the four report entries by Path and Reason — both twins under
//     ReasonConfusableEpisode, both originals under
//     ReasonConfusableEpisodeIndexed; both twins' media_file rows; the
//     withheld warning's count and its Library and Slots; and, once both twins
//     are deleted, an empty report and no further warning
//  24. a pure cross-script lookalike pair present at the first scan, "Cap"
//     beside an all-Cyrillic "Сар", is reported under two rows a household
//     can tell apart (#504); it sits beside scenario 18's first-scan pair in
//     the file — checks: the counters, that neither claimant became episode
//     1, every report entry's Path and Reason — both under
//     ReasonConfusableEpisode, the Latin one as it is and the Cyrillic one
//     with every letter written out as \u{421}\u{430}\u{440} — that the two
//     Path values differ, and both claimants' media_file rows
//  25. the same pair lying loose in a series folder named in digits, "1883",
//     withheld because a grapheme-joiner twin of the folder stands beside it,
//     is reported under three rows a household can tell apart (#533); it sits
//     beside scenario 24 — checks: the counters, every report entry's Path
//     and Reason, in order — all three under ReasonConfusableSeriesFolder,
//     the Cyrillic title written out as \u{421}\u{430}\u{440} although no
//     other letter in its path is of another script — that the three Path
//     values differ, and every file's media_file row
//  26. a file renamed while keeping its episode number takes its own slot back
//     in one rescan rather than being reported as held by its old row (#375);
//     it sits beside scenario 2 — checks: Counts.FilesSeen, FilesAdded,
//     FilesRemoved and Unmatched, the root's report entries, ErrNotFound from
//     MediaFiles().Get for the old MediaFile.ID, the new path's live row and
//     its ID against the old, and each episode's EpisodeNumber, Title and
//     MediaFileID
//  27. the warning an allowEmptyRoot run writes counts only the live rows it is
//     about to remove, not those an earlier scan already tombstoned and the
//     index still holds for their retention window (#564); it sits beside
//     scenario 14 — checks: the counters of the run that tombstones one film,
//     that no warning precedes the allowEmptyRoot run, Status.State of that
//     run, and its one warning's message, library and file count
//  28. the same warning leaves out the rows under a subtree the walk skipped,
//     which removeVanished keeps (#564); it sits beside scenario 27 — checks:
//     Status.State and Counts of the allowEmptyRoot run, the shielded row's
//     liveness and RelativePath, and the one emptying warning's library and
//     file count
//
// Out of scope:
//   - The first scan itself and the incremental skip, which scan_test.go
//     drives.
//   - A file that changes between the walk and the probe of one run, which
//     substitution_unix_test.go drives through the fake ffprobe's afterProbing
//     hook. The scenarios here change the tree between two scans instead, which
//     is the household's own editing rather than a race.
//   - Numbering-mode overrides (#45) as such — their wiring is
//     series_internal_test.go's subject and the rules they force are
//     internal/naming's. Scenario 22 configures one only to show a withheld
//     slot leaves its forced numbering standing.
package scanner_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// The claimants of episode slot 2 in the lookalike-file scenarios (#419), the
// extension-twin scenario (#423), the separator-twin scenario (#429), the
// zero-width-space scenario (#424) and the withheld-slot scenarios (#426). The
// invisible runes are spliced in from the named constants below rather than
// written raw: a diff or an editor may not show a raw one, and an editor that
// stripped or normalized it would silently change what the scenario tests
// (#432).
const (
	// episodeTwo is "02 - Lügen.mp4" with a precomposed U+00FC.
	episodeTwo = "02 - Lügen.mp4"
	// episodeTwoTwin draws the same: a plain "u", U+034F COMBINING GRAPHEME
	// JOINER, then U+0308 COMBINING DIAERESIS. It sorts before episodeTwo, and
	// unlike a plain decomposed spelling no filesystem folds it into episodeTwo.
	episodeTwoTwin = "02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4"
	// episodeTwoExtensionTwin is episodeTwo under .m4v (#423): the app shows
	// the two identically, and it sorts first because "4" is below "p".
	episodeTwoExtensionTwin = "02 - Lügen.m4v"
	// episodeTwoSeparatorTwin is episodeTwo with a hyphen ending the title
	// (#429): the trim takes it off, so the app shows the title "Lügen" for
	// both, and it sorts first because "-" is below ".".
	episodeTwoSeparatorTwin = "02 - Lügen-.mp4"
	// episodeTwoZeroWidthTwin is episodeTwo with U+200B ZERO WIDTH SPACE
	// spliced in before the dot. It draws the same and sorts after episodeTwo,
	// and under the old scrub its report path would have been episodeTwo's own
	// (#424).
	episodeTwoZeroWidthTwin = "02 - Lügen" + zeroWidthSpace + ".mp4"
)

// The runes the twins above and lookalikeSeriesFolder below are built from,
// one per code point. None of them shows as itself in a diff — two draw
// nothing, and the diaeresis draws onto the letter before it — so each is
// named, and a reviewer reads what a twin carries rather than trusting bytes
// nobody can see.
const (
	// combiningGraphemeJoiner is U+034F COMBINING GRAPHEME JOINER: it draws
	// nothing and composes with nothing.
	combiningGraphemeJoiner = string(rune(0x034F))
	// combiningDiaeresis is U+0308 COMBINING DIAERESIS, the mark a decomposed
	// "ü" puts after its "u".
	combiningDiaeresis = string(rune(0x0308))
	// zeroWidthSpace is U+200B ZERO WIDTH SPACE.
	zeroWidthSpace = string(rune(0x200B))
)

// The report paths of the twins above, as textsafe.EscapeLookalikePath writes
// them into a lookalike row (#424): every difference textsafe.RenderedName folds away
// spelled out as a literal backslash escape, so the two claimants of a
// withheld slot are told apart on screen. Raw strings, so each backslash is
// the one a household reads.
const (
	// episodeTwoTwinEscaped is episodeTwoTwin with its grapheme joiner and the
	// combining diaeresis after it escaped; the diaeresis would otherwise draw
	// on the joiner's escape.
	episodeTwoTwinEscaped = `02 - Lu\u{34F}\u{308}gen.mp4`
	// episodeTwoZeroWidthTwinEscaped is episodeTwoZeroWidthTwin with its zero
	// width space escaped.
	episodeTwoZeroWidthTwinEscaped = `02 - Lügen\u{200B}.mp4`
	// lookalikeSeasonFolderEscaped is the " Season 01" folder of the
	// lookalike-folder scenario with its leading space escaped, since
	// textsafe.RenderedName trims it.
	lookalikeSeasonFolderEscaped = `\u{20}Season 01`
	// lookalikeSeriesFolderEscaped is lookalikeSeriesFolder with its
	// combining grapheme joiner escaped, since textsafe.RenderedName drops it (#414).
	lookalikeSeriesFolderEscaped = `Dark\u{34F}`
)

// lookalikeSeriesFolder is the series folder of the lookalike-series scenario
// (#414): "Dark" with combiningGraphemeJoiner appended. It draws exactly like
// "Dark". A plain decomposed spelling would be the commoner twin, but APFS
// folds it into the precomposed name on disk, while no filesystem folds the
// joiner away.
const lookalikeSeriesFolder = "Dark" + combiningGraphemeJoiner

// withheldSlot is the state checkWithheldSlot holds a later scan to in the
// episode-twin scenarios (#419, #423, #429): what the first scan indexed for
// Dark's only season, and the report a twin of episode 2 must produce.
type withheldSlot struct {
	// db is the index the scans write.
	db *storage.DB
	// libraryID is the root the series sits under, whose report is compared.
	libraryID string
	// seriesID is Dark's Series.ID.
	seriesID string
	// season is the first scan's only season row, which a later scan must leave
	// as it found it on every field sameSeasonRow compares, episode count and
	// UpdatedAt included.
	season library.Season
	// episodes are the first scan's episode rows, in the order episodesOf
	// returns them, since a later scan's rows are matched to them by position
	// and held to every field sameEpisodeRow compares.
	episodes []library.Episode
	// report is the root's wanted report as unmatchedPairs renders it, so
	// sorted: the twin's entry and the original's, and nothing else.
	report []string
	// twin names the second claimant for the failure message — "a lookalike
	// file", say — since each scenario's twin is a different kind of lookalike.
	twin string
}

// checkWithheldSlot asserts the state every scan after a twin appears must
// leave: the first scan's season and episode rows intact, whole rows as
// sameSeasonRow and sameEpisodeRow judge them — so episode 2 still on the
// original file — and both claimants of slot 2 reported for the collision.
// scan names the run for the failure message. A wrong episode count is fatal,
// since the per-row comparison would then pair the wrong rows.
func checkWithheldSlot(t *testing.T, slot withheldSlot, scan string) {
	t.Helper()

	seasons := seasonsOf(t, slot.db, slot.seriesID)
	// The twin has its own media_file row but holds no slot, so the episode count
	// stays the first scan's even though the season folder now has three files.
	// Every row is held whole, UpdatedAt included: upsertSeason and
	// episodeUnchanged skip writing a season or episode the scan finds as it
	// was, and on an untouched file a full rescan's re-probe and thumbnail come
	// out the same. UpdatedAt is stored to the second, so it catches a rewrite
	// only when the scans straddle a second boundary; it backs up the other
	// fields rather than proving on its own that no row was rewritten.
	if len(seasons) != 1 || !sameSeasonRow(seasons[0], slot.season) {
		t.Errorf("after %s, Dark's seasons are %+v, want the first scan's season row %+v "+
			"untouched — a withheld slot writes nothing, so it removes nothing either",
			scan, seasons, slot.season)
	}

	episodes := episodesOf(t, slot.db, slot.seriesID)
	if len(episodes) != len(slot.episodes) {
		t.Fatalf("after %s, Dark's episodes are %v, want the first scan's %v — %s must not "+
			"take a household's indexed episode away", scan, episodes, slot.episodes, slot.twin)
	}
	// ListBySeries orders by season then episode number, one row per slot, so
	// index i names the same slot in both scans once the lengths agree.
	for i, episode := range episodes {
		if !sameEpisodeRow(episode, slot.episodes[i]) {
			t.Errorf("after %s, episode row %d is %+v, want the first scan's row %+v untouched — "+
				"same file, so the slot still plays what the household put there",
				scan, i, episode, slot.episodes[i])
		}
	}

	if got := unmatchedPairs(unmatchedFor(t, slot.db, slot.libraryID)); !slices.Equal(got, slot.report) {
		t.Errorf("after %s, the root reports %q, want %q — both claimants of the slot, the "+
			"original included, and nothing else", scan, got, slot.report)
	}
}

// TestRescan checks how a scan reconciles a library that changed. See the file
// header for the scenario list.
func TestRescan(t *testing.T) {
	t.Parallel()

	t.Run("a removed file tombstones its row and hides the title that played from it", func(t *testing.T) {
		// Attributes checked: Counts.FilesRemoved and FilesSeen; MediaFile.DeletedAt
		// for the vanished file; ErrNotFound from Movies().Get and Episodes().Get;
		// and the surviving film's and episode's ID and UpdatedAt.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})

		gone := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		var goneFilm library.Movie
		var keptFilm library.Movie
		for _, film := range moviesUnder(t, db, roots[0].ID) {
			if film.MediaFileID == gone.ID {
				goneFilm = film
			} else {
				keptFilm = film
			}
		}
		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("the first scan indexed %d episodes, want 2", len(episodesBefore))
		}

		removeUnder(t, films, "Casablanca.mp4")
		removeUnder(t, series, "Dark/Staffel 01/01 - Geheimnisse.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, removed: 2})

		// Tombstoning the media_file row is the whole of the removal since issue
		// #98: the row and the title that played from it both survive, and every
		// read a household reaches them by filters on deleted_at instead. What
		// the household sees is identical to the cascade this replaced — the
		// title is gone from every listing — but the identifier is still there
		// for a later scan to resurrect.
		tombstonedFile(t, db, gone.ID)
		if _, err := db.Movies().Get(t.Context(), goneFilm.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Movies().Get() after its file was tombstoned = %v, want ErrNotFound", err)
		}
		if _, err := db.Episodes().Get(t.Context(), episodesBefore[0].ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Episodes().Get() after its file was tombstoned = %v, want ErrNotFound", err)
		}

		// A removal that reached the neighbours would be the worst kind of bug
		// here: it costs the household titles nothing on disk went missing from.
		filmsAfter := moviesUnder(t, db, roots[0].ID)
		if len(filmsAfter) != 1 {
			t.Fatalf("the movie root holds %d films after one was deleted, want 1", len(filmsAfter))
		}
		if filmsAfter[0].ID != keptFilm.ID {
			t.Errorf("the surviving film is %q, was %q", filmsAfter[0].ID, keptFilm.ID)
		}
		if !filmsAfter[0].UpdatedAt.Equal(keptFilm.UpdatedAt) {
			t.Errorf("Movie{%s}.UpdatedAt moved from %v to %v because a different film was "+
				"deleted", keptFilm.Title, keptFilm.UpdatedAt, filmsAfter[0].UpdatedAt)
		}

		episodesAfter := episodesOf(t, db, dark.ID)
		if len(episodesAfter) != 1 {
			t.Fatalf("Dark holds %d episodes after one was deleted, want 1", len(episodesAfter))
		}
		if episodesAfter[0].ID != episodesBefore[1].ID {
			t.Errorf("the surviving episode is %q, was %q", episodesAfter[0].ID, episodesBefore[1].ID)
		}
		if episodesAfter[0].EpisodeNumber != 2 {
			t.Errorf("Episode.EpisodeNumber = %d, want 2 unchanged — a deletion must not "+
				"renumber the episodes that are still there", episodesAfter[0].EpisodeNumber)
		}
		if seasons := seasonsOf(t, db, dark.ID); len(seasons) != 1 || seasons[0].EpisodeCount != 1 {
			t.Errorf("the season is %v, want it kept with one episode left", seasons)
		}
	})

	t.Run("a renamed file is one removal and one addition", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded and FilesRemoved, the new
		// MediaFile.ID against the old, ErrNotFound for the old one, and the
		// resulting Episode.EpisodeNumber and Episode.Title.
		t.Parallel()

		// A file's identity is its path, so this is the documented cost of a
		// rename: a new identifier, and the playback progress recorded against the
		// old one orphaned. The alternative — an identifier derived from content —
		// costs a full read of every file on every scan, over the network.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")

		// Renamed to a number the season does not hold, which is what somebody
		// correcting a mis-numbered file does.
		renameUnder(t, series,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/03 - Geheimnisse.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, removed: 1})

		// Tombstoned rather than deleted since #98, but the consequence for a
		// rename is unchanged: the old path's row is marked gone and plays
		// nothing, and the new path is a row of its own.
		tombstonedFile(t, db, before.ID)
		after := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/03 - Geheimnisse.mp4")
		if after.ID == before.ID {
			t.Errorf("the renamed file kept the identifier %q; a path is what this index keys "+
				"a file by, so a rename mints a new one", after.ID)
		}

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes after the rename, want 2", len(episodes))
		}
		if episodes[0].EpisodeNumber != 2 || episodes[1].EpisodeNumber != 3 {
			t.Errorf("the season holds episodes %d and %d, want 2 and 3 — the number is read "+
				"from the new name, not carried over from the old one",
				episodes[0].EpisodeNumber, episodes[1].EpisodeNumber)
		}
		if episodes[1].Title != "Geheimnisse" || episodes[1].MediaFileID != after.ID {
			t.Errorf("episode 3 is %q playing from %q, want %q playing from the renamed file",
				episodes[1].Title, episodes[1].MediaFileID, "Geheimnisse")
		}
	})

	t.Run("a file renamed while keeping its episode number takes its slot back in one rescan", func(t *testing.T) {
		// Attributes checked: Counts.FilesSeen, FilesAdded, FilesRemoved and
		// Unmatched; the root's report entries; ErrNotFound for the old
		// MediaFile.ID; the new path's live row and its ID against the old; and
		// each episode's EpisodeNumber, Title and MediaFileID.
		t.Parallel()

		// The everyday rename, as distinct from the one above: only the title
		// changes, so the new path wants exactly the slot the old one held.
		// Before #375 the tombstone left the old episode row in that slot for
		// the whole retention window, and the renamed file was reported as
		// blocked by a file that no longer exists.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")

		renameUnder(t, series,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/01 - Das Geheimnis.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, removed: 1})

		if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); len(got) != 0 {
			t.Errorf("the root reports %q, want nothing — the renamed file is the only file on "+
				"the mount claiming episode 1, so there is nothing for it to be held by", got)
		}
		// Reaped, not merely tombstoned: the old row's episode is what held the
		// slot, and the cascade from media_file is the only thing that takes it.
		if _, err := db.MediaFiles().Get(t.Context(), before.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFiles().Get() for the old path's row = %v, want ErrNotFound — a "+
				"tombstoned row whose slot another file has claimed can never be resurrected "+
				"into it, so it is reaped this scan rather than thirty days from now", err)
		}
		after := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/01 - Das Geheimnis.mp4")
		if after.ID == before.ID {
			t.Errorf("the renamed file kept the identifier %q; a path is what this index keys "+
				"a file by, so a rename mints a new one", after.ID)
		}

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes after the rename, want 2", len(episodes))
		}
		if episodes[0].EpisodeNumber != 1 || episodes[1].EpisodeNumber != 2 {
			t.Errorf("the season holds episodes %d and %d, want 1 and 2 — the rename kept the "+
				"number", episodes[0].EpisodeNumber, episodes[1].EpisodeNumber)
		}
		if episodes[0].Title != "Das Geheimnis" || episodes[0].MediaFileID != after.ID {
			t.Errorf("episode 1 is %q playing from %q, want %q playing from the renamed file %q",
				episodes[0].Title, episodes[0].MediaFileID, "Das Geheimnis", after.ID)
		}
	})

	t.Run("a movie renamed to a name that no longer parses is indexed and reported at once", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded, FilesRemoved and Unmatched;
		// ErrNotFound for the old MediaFileID; the new MediaFile.ID against
		// the old and its DurationSeconds; that the new path gets a
		// media_file row with Movies().List holding no title for it; and the
		// report entry's Path and Reason.
		t.Parallel()

		// The old identifier is torn down like any other rename, above. What
		// is new is the new one: ffprobe reads it before ParseMovie ever sees
		// the name, so it gets a media_file row regardless of whether that
		// name parses — the same state a duplicate episode slot's loser is
		// already left in, not a gap this rename introduces.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Der Schuh des Manitu (2001).mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4")
		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
			t.Fatalf("the first scan holds %v, want the one film before its rename", movies)
		}

		// Separators with nothing between them: naming.ParseMovie has no title
		// left to read from this name, but it does not start with "." — the
		// walk's dotfile exception is a different case from this one.
		renameUnder(t, films, "Der Schuh des Manitu (2001).mp4", "- -.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 1, added: 1, removed: 1, unmatched: 1})

		tombstonedFile(t, db, before.ID)

		after := liveFile(t, db, roots[0].ID, "- -.mp4")
		if after.ID == before.ID {
			t.Errorf("the renamed file kept the identifier %q; a path is what this index "+
				"keys a file by, so a rename mints a new one", after.ID)
		}
		if !equal(after.DurationSeconds, ptr(defaultDuration)) {
			t.Errorf("MediaFile.DurationSeconds = %s, want the %v ffprobe read — the row comes "+
				"from a real probe, not a placeholder for a file nothing could name",
				show(after.DurationSeconds), defaultDuration)
		}

		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 0 {
			t.Errorf("Movies().List() = %v, want none — the new name left no title for a "+
				"movie row to hold", movies)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "- -.mp4" {
			t.Fatalf("the root reports %v, want the one file under its new, unparseable name", report)
		}
		if report[0].Reason != naming.ReasonNoTitle {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the file is both indexed, because "+
				"ffprobe already read it, and reported, because its name is not one a title "+
				"can be built from", report[0].Reason, naming.ReasonNoTitle)
		}
	})

	t.Run("an episode file renamed to a name with no leading number is indexed and reported while its series stands", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded, FilesRemoved and Unmatched;
		// ErrNotFound for the old MediaFileID; the new MediaFile.ID against
		// the old; the season's remaining episodes and EpisodeCount; that the
		// series row survives with its EpisodeCount; and the report entry's
		// Path and Reason.
		t.Parallel()

		// The movie case above shows a name with no title at all. This is the
		// same state reached the other way a file can fail to parse: the
		// folder still says which series and season it belongs to, but
		// nothing in the filename says which episode, so ParseSeries has no
		// slot to give it. The file keeps its media_file row for the same
		// reason the movie case does.
		db := openIndex(t)
		fake := newFFprobe(t)
		// Two episodes, because what is asserted here is what survives: with
		// only the renamed file in it, the season and series rows would be pruned.
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		dark := seriesNamed(t, db, roots[0].ID, "Dark")

		// Still inside its season folder, so only the number is missing:
		// ParseSeries reads it from the start of the filename or nowhere else.
		renameUnder(t, series,
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Staffel 01/Lügen ohne Nummer.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, removed: 1, unmatched: 1})

		tombstonedFile(t, db, before.ID)
		after := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/Lügen ohne Nummer.mp4")
		if after.ID == before.ID {
			t.Errorf("the renamed file kept the identifier %q; a rename mints a new one", after.ID)
		}

		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 1 || episodes[0].EpisodeNumber != 1 {
			t.Errorf("Dark holds episodes %v, want only episode 1 — the renamed file lost its "+
				"slot rather than keeping the old one", episodes)
		}
		if seasons := seasonsOf(t, db, dark.ID); len(seasons) != 1 || seasons[0].EpisodeCount != 1 {
			t.Errorf("the season is %v, want it kept with the one episode still in it", seasons)
		}
		if still := seriesNamed(t, db, roots[0].ID, "Dark"); still.EpisodeCount != 1 {
			t.Errorf("Series.EpisodeCount = %d, want 1 — the series stands, it just lost an "+
				"episode, the same as any other file that stops parsing", still.EpisodeCount)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Dark/Staffel 01/Lügen ohne Nummer.mp4" {
			t.Fatalf("the root reports %v, want the one file under its new, unparseable name", report)
		}
		if report[0].Reason != naming.ReasonNoEpisodeNumber {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the file is both indexed and "+
				"reported, the same as the movie case above", report[0].Reason,
				naming.ReasonNoEpisodeNumber)
		}
	})

	t.Run("a file renamed back to a parseable name recovers its title and clears its report entry", func(t *testing.T) {
		// Attributes checked: the Unmatched report before and after the
		// recovery; the five counters on the recovering scan; that the episode
		// is rebuilt under the recovered path; that the
		// recovered file's MediaFile.ID is the tombstoned row's own identifier
		// rather than the unparsed path's or a freshly minted one; and its
		// DeletedAt and DurationSeconds.
		t.Parallel()

		// #62 established that a file can be both indexed and reported at
		// once, right after a rename to an unparseable name. What that left
		// untested is whether the household can actually resolve that state
		// by fixing the name — this proves the second rename, back to
		// something parseable, is not a dead end.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		// Taken before the rename that hides it: since #98 the row at this path
		// is tombstoned rather than deleted, so this identifier is the one the
		// recovery below has to hand back.
		original := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")

		renameUnder(t, series,
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Staffel 01/Lügen ohne Nummer.mp4")
		runScan(t, s, scanner.Request{})

		unparsed := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/Lügen ohne Nummer.mp4")
		tombstonedFile(t, db, original.ID)
		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Dark/Staffel 01/Lügen ohne Nummer.mp4" {
			t.Fatalf("the root reports %v after the unparseable rename, want the one file under "+
				"its new name — this is the setup this test recovers from, not what it proves",
				report)
		}

		// Back to a name ParseSeries can read again — the household acting on
		// the report by fixing the file's name.
		renameUnder(t, series,
			"Dark/Staffel 01/Lügen ohne Nummer.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4")
		status := runScan(t, s, scanner.Request{})
		// Neither an addition nor an update since #98, which is worth stating
		// rather than leaving as a blank: the recovered path still holds the
		// tombstoned row the first rename left behind, and the file it now names
		// is byte-for-byte the one that row was written from — same size, same
		// mtime — so needsProbe says no, nothing is re-probed, and neither
		// counter moves. The resurrection happens through applyProbes'
		// ClearTombstones pass instead, which is deliberately not a probe and so
		// deliberately not counted as one. FilesRemoved is the unparsed name
		// going away in the same pass. The recovery is observable in the rows
		// below, not in the counters.
		checkCounts(t, status.Counts, counts{seen: 2, removed: 1})

		if report := unmatchedFor(t, db, roots[0].ID); len(report) != 0 {
			t.Errorf("UnmatchedFile report = %v, want none — the recovered name is parseable "+
				"again, so nothing should still read as unmatched", report)
		}

		// A path is what this index keys a file by, so the recovery does not
		// inherit anything from the unparsed name it came back from. What it
		// does inherit is the row that was already sitting at the recovered
		// path, tombstoned: same identifier, deleted_at cleared (#98). That is
		// what keeps a progress row recorded before the mis-rename joinable
		// afterwards.
		recovered := liveFile(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		if recovered.ID == unparsed.ID {
			t.Errorf("MediaFile.ID = %q after recovery, want the recovered path's own row — a "+
				"rename never carries the identifier of the name it came from", recovered.ID)
		}
		if recovered.ID != original.ID {
			t.Errorf("MediaFile.ID = %q after recovery, want %q — the tombstoned row at this "+
				"path is resurrected rather than replaced, which is the whole of #98's promise "+
				"that a file coming back keeps the identifier progress was recorded against",
				recovered.ID, original.ID)
		}
		if !equal(recovered.DurationSeconds, unparsed.DurationSeconds) {
			t.Errorf("DurationSeconds = %s after recovery, want %s — the fake probe is "+
				"deterministic, so a fresh probe at the new path should read the same duration",
				show(recovered.DurationSeconds), show(unparsed.DurationSeconds))
		}

		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds episodes %v, want both back — the recovered file should rebuild "+
				"its episode slot, not just clear its report entry", episodes)
		}
		still := seriesNamed(t, db, roots[0].ID, "Dark")
		if still.ID != dark.ID || still.EpisodeCount != 2 {
			t.Errorf("Dark is %+v, want the same series back at 2 episodes", still)
		}
	})

	t.Run("an emptied series folder leaves no orphan rows", func(t *testing.T) {
		// Attributes checked: Series().List and Series().Get for the emptied
		// series, Seasons().ListBySeries for it, and the other series' ID and
		// EpisodeCount.
		t.Parallel()

		// The cascade from media_file reaches an episode but not the season it
		// hung from, so without the prune an emptied folder leaves a season row a
		// series listing still counts — a series that claims two seasons and shows
		// one.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Der Tatortreiniger (2011)/Staffel 01/01 - Der Fluch.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		tatort := seriesNamed(t, db, roots[0].ID, "Der Tatortreiniger (2011)")

		// The files go and the directories stay, which is what a household
		// clearing a series out actually leaves behind: nothing observes a folder
		// disappearing, only the files that are no longer in it.
		removeUnder(t, series, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		removeUnder(t, series, "Dark/Staffel 01/02 - Lügen.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 1, removed: 2})

		remaining := seriesUnder(t, db, roots[0].ID)
		if len(remaining) != 1 || remaining[0].ID != tatort.ID {
			t.Fatalf("the root holds %v, want only the series that still has files — an empty "+
				"series is a tile the household cannot open", remaining)
		}
		if remaining[0].EpisodeCount != 1 {
			t.Errorf("the surviving series reports %d episodes, want 1 untouched",
				remaining[0].EpisodeCount)
		}
		if _, err := db.Series().Get(t.Context(), dark.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Series().Get() for the emptied series = %v, want ErrNotFound", err)
		}
		if seasons := seasonsOf(t, db, dark.ID); len(seasons) != 0 {
			t.Errorf("the emptied series still has the seasons %v — seasons are pruned before "+
				"series, because a series is empty only once its last season has gone", seasons)
		}
	})

	t.Run("a season's last remaining episode renamed to an unparseable name prunes the season, not the series", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded, FilesRemoved and Unmatched;
		// Seasons().ListBySeries for the pruned season and the surviving one;
		// the surviving series' ID and EpisodeCount; that the renamed file
		// still gets a media_file row; and the report entry's Path and Reason.
		t.Parallel()

		// Two seasons, so pruning can be pinned at the season, not the whole
		// series: Staffel 01 loses its only episode to the rename below, while
		// Staffel 02 stands, the same way "an emptied series folder leaves no
		// orphan rows" pins it for a season emptied by deletion rather than by
		// a rename that leaves the file both indexed and reported.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 02/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := mediaFileAt(t, db, roots[0].ID, "Dark/Staffel 01/01 - Anfang.mp4")

		// Still inside its season folder, so only the number is missing — the
		// same rename shape as the no-leading-number case above, just landing
		// on a season's only episode instead of one of several.
		renameUnder(t, series,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/Ohne Nummer.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, removed: 1, unmatched: 1})

		// Tombstoned rather than deleted (#98) — and this is the case that shows
		// why SeasonRepo.DeleteEmptyForLibrary had to change with it: the
		// episode row that played from this file survives the tombstone, so
		// "the season holds no episode rows" would never again be true and
		// Staffel 01 would stand forever. "No episode with a live media file"
		// is what prunes it, and the assertion below is what pins that.
		tombstonedFile(t, db, before.ID)
		// The renamed file keeps a media_file row even though it lost its
		// episode slot: ffprobe reads it before ParseSeries ever sees the
		// name, the same as the movie and no-leading-number cases above.
		liveFile(t, db, roots[0].ID, "Dark/Staffel 01/Ohne Nummer.mp4")

		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 || seasons[0].Number != 2 {
			t.Fatalf("Dark's seasons are %v, want only Staffel 02 — Staffel 01 lost its last "+
				"episode to the rename and should be pruned the same way an emptied folder is",
				seasons)
		}
		if seasons[0].EpisodeCount != 2 {
			t.Errorf("the surviving season reports %d episodes, want 2 untouched",
				seasons[0].EpisodeCount)
		}

		still := seriesNamed(t, db, roots[0].ID, "Dark")
		if still.ID != dark.ID {
			t.Errorf("Dark's identifier changed across the rescan; a series row should survive " +
				"in place when it still has a season left")
		}
		if still.EpisodeCount != 2 {
			t.Errorf("Series.EpisodeCount = %d, want 2 — the series stands on its one remaining "+
				"season, it just lost the other", still.EpisodeCount)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Dark/Staffel 01/Ohne Nummer.mp4" {
			t.Fatalf("the root reports %v, want the one file under its new, unparseable name", report)
		}
		if report[0].Reason != naming.ReasonNoEpisodeNumber {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the file is both indexed and "+
				"reported, the same as the no-leading-number case above", report[0].Reason,
				naming.ReasonNoEpisodeNumber)
		}
	})

	t.Run("unmatched files are replaced rather than accumulated", func(t *testing.T) {
		// Attributes checked: the Path and Reason of each root's report entries
		// after the first scan and after the second, Counts.Unmatched, and the
		// episode the offending file became.
		t.Parallel()

		// Nothing is dropped silently: a library quietly smaller than the disk it
		// came from gives the household no way to discover what is missing. The
		// other half of that promise is that the report empties again once the
		// household has acted on it, which is why a root's whole set is replaced
		// rather than merged into.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Der Schuh des Manitu (2001).mp4")
		writeUnder(t, films, "Der Schuh des Manitu (2001).jpg", []byte("\xff\xd8\xff\xe0"))
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Lose Datei.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		// The loose file has an extension this server indexes, so the walk counts
		// it and the probe reads it; what it has not got is a season folder above
		// it. The cover image beside the film is neither seen nor indexed, only
		// reported.
		checkCounts(t, status.Counts, counts{seen: 3, added: 3, unmatched: 2})

		filmReport := unmatchedFor(t, db, roots[0].ID)
		if len(filmReport) != 1 {
			t.Fatalf("the movie root reports %v, want the image beside the film", filmReport)
		}
		if filmReport[0].Path != "Der Schuh des Manitu (2001).jpg" {
			t.Errorf("UnmatchedFile.Path = %q, want the path relative to the root",
				filmReport[0].Path)
		}
		if filmReport[0].Reason != scanner.ReasonUnplayableExtension {
			t.Errorf("UnmatchedFile.Reason = %q, want %q", filmReport[0].Reason,
				scanner.ReasonUnplayableExtension)
		}

		seriesReport := unmatchedFor(t, db, roots[1].ID)
		if len(seriesReport) != 1 {
			t.Fatalf("the series root reports %v, want the file lying loose in it", seriesReport)
		}
		if seriesReport[0].Path != "Lose Datei.mp4" {
			t.Errorf("UnmatchedFile.Path = %q, want %q", seriesReport[0].Path, "Lose Datei.mp4")
		}
		if seriesReport[0].Reason != naming.ReasonNoSeasonFolder {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the reason is what tells the "+
				"household which folder to make", seriesReport[0].Reason, naming.ReasonNoSeasonFolder)
		}

		// The household reads the report and acts on it.
		removeUnder(t, films, "Der Schuh des Manitu (2001).jpg")
		renameUnder(t, series, "Lose Datei.mp4", "Dark/Staffel 01/02 - Jetzt richtig.mp4")

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, removed: 1})

		if report := unmatchedFor(t, db, roots[0].ID); len(report) != 0 {
			t.Errorf("the movie root still reports %v after the image was deleted — a report "+
				"that only grows is one nobody can clear", report)
		}
		if report := unmatchedFor(t, db, roots[1].ID); len(report) != 0 {
			t.Errorf("the series root still reports %v after the file was filed correctly", report)
		}
		if len(status.Report.Unmatched) != 0 {
			t.Errorf("the run's report lists %v, want nothing", status.Report.Unmatched)
		}

		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 || episodes[1].EpisodeNumber != 2 || episodes[1].Title != "Jetzt richtig" {
			t.Errorf("Dark holds %v, want the reported file to have become episode 2", episodes)
		}
	})

	t.Run("a file renamed out of its season folder withdraws its episode and reports once, not accumulating", func(t *testing.T) {
		// Attributes checked: the season's remaining episodes and
		// EpisodeCount; the series' EpisodeCount; the report entry's Path and
		// Reason after the move; that the moved file still gets a media_file
		// row; and that an unchanged rescan reports the same single entry
		// rather than a second, duplicate one.
		t.Parallel()

		// "unmatched files are replaced rather than accumulated" above covers
		// a file that starts loose and is then filed correctly. This is the
		// other direction: a file that starts properly filed and is moved
		// loose between two scans, which has to withdraw an existing episode
		// row rather than simply never creating one.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		dark := seriesNamed(t, db, roots[0].ID, "Dark")

		// Out of Staffel 01 and into the series folder directly — still under
		// Dark, just no longer exactly one season folder above the file.
		renameUnder(t, series,
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Lügen.mp4")

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, removed: 1, unmatched: 1})

		// The loose file still has an indexed extension, so it keeps a
		// media_file row even though it lost its episode slot — the same
		// both-indexed-and-reported state every other unparseable rename in
		// this file leaves.
		mediaFileAt(t, db, roots[0].ID, "Dark/Lügen.mp4")

		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 || seasons[0].EpisodeCount != 1 {
			t.Fatalf("Dark's seasons are %v, want Staffel 01 kept with its one remaining episode",
				seasons)
		}
		if still := seriesNamed(t, db, roots[0].ID, "Dark"); still.EpisodeCount != 1 {
			t.Errorf("Series.EpisodeCount = %d, want 1 — the series stands, it just lost the "+
				"episode that moved out of its season folder", still.EpisodeCount)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Dark/Lügen.mp4" {
			t.Fatalf("the root reports %v, want the one file lying loose in its series folder", report)
		}
		if report[0].Reason != naming.ReasonNoSeasonFolder {
			t.Errorf("UnmatchedFile.Reason = %q, want %q", report[0].Reason,
				naming.ReasonNoSeasonFolder)
		}

		// Nothing changed on disk this time — proving the report does not
		// grow a second entry for the same file across repeated scans.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, unmatched: 1})
		if report := unmatchedFor(t, db, roots[0].ID); len(report) != 1 {
			t.Errorf("the root reports %v after an unchanged rescan, want still exactly the one "+
				"entry — a report that grows on every scan is one the household cannot trust",
				report)
		}
	})

	t.Run("a folder renamed to collide with an already-indexed season keeps its episodes indexed while reporting them as duplicates", func(t *testing.T) {
		// Attributes checked: the losing season's episodes and EpisodeCount
		// before and after the collision; the winning folder's own season
		// row; every report entry the collision produces, by path and
		// Reason; and that the losing folder's files keep their media_file
		// rows.
		t.Parallel()

		// naming.ParseSeries breaks a season-number tie by folder name, and a
		// plain "Season N" folder always beats "Staffel NN" (see
		// numbering_test.go's "an English and a German spelling of one
		// season number"). So "Staffel 01" is deliberately the folder
		// indexed first here, and "Season 1" is deliberately the name the
		// rename introduces — the only ordering that makes an
		// already-indexed folder LOSE its number to a later rename, rather
		// than the renamed folder simply losing to whatever the scanner
		// already preferred.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Bonus/03 - Zusatz.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 3, unmatched: 1})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].FolderName != "Staffel 01" || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Staffel 01 alone with its two episodes", before)
		}

		// Rename an unrelated folder — its one file, "03 - Zusatz.mp4", is not
		// itself under a season folder yet, so scan 1 reports it as
		// ReasonNoSeasonFolder and it plays no part in the season-1 claim —
		// so it collides with the already-indexed season number. Nothing
		// under Staffel 01 itself changes on disk.
		renameUnder(t, series, "Dark/Bonus", "Dark/Season 1")

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, removed: 1, unmatched: 2})

		// "Season 1" wins the tie against "Staffel 01" — plain "Season N"
		// beats "Staffel NN" whenever neither carries a title (see
		// naming.beatsClaim) — so the folder the rename introduced now owns
		// the number, and its FolderName is what the season row now carries.
		//
		// What is NOT true, and is exactly the thing this test exists to
		// pin: Staffel 01's two episodes are not withdrawn. A season row is
		// keyed by (series, number), so the pre-existing season 1 row
		// persists across the folder-name change, and reconcileSeries only
		// ever adds/updates the episodes a parse actually produces for a
		// season — it never removes an episode whose file is still walked
		// and still indexed just because a later scan's parse no longer
		// produces it. Both Anfang and Lügen keep their original episode
		// rows (same ID, same AddedAt) and stay fully playable under
		// "Season 1" alongside the new "Zusatz" entry, at the same time as
		// being reported below as ReasonDuplicateSeasonFolder — a stronger
		// and stranger state than the "file indexed but not an episode"
		// pattern #246/#247/#248 exercise above: here the file is BOTH a
		// live, playable title AND a duplicate-collision report entry.
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 || seasons[0].FolderName != "Season 1" || seasons[0].EpisodeCount != 3 {
			t.Fatalf("Dark's seasons are %v, want Season 1 alone, holding all three episodes — "+
				"see the comment above for why Staffel 01's two are not withdrawn", seasons)
		}
		kept := episodesOf(t, db, dark.ID)
		wantTitles := map[string]bool{"Anfang": true, "Lügen": true, "Zusatz": true}
		if len(kept) != 3 {
			t.Fatalf("Dark's episodes are %v, want all three — Anfang and Lügen's original rows "+
				"survive the collision untouched", kept)
		}
		for _, ep := range kept {
			if !wantTitles[ep.Title] {
				t.Errorf("unexpected episode %+v", ep)
			}
		}

		// The two files that lost their season claim are ALSO reported as
		// duplicates — simultaneously indexed as playable episodes (above)
		// and flagged in the report as having lost their season to another
		// folder.
		report := unmatchedFor(t, db, roots[0].ID)
		byPath := make(map[string]library.UnmatchedFile, len(report))
		for _, entry := range report {
			byPath[entry.Path] = entry
		}
		if len(report) != 2 {
			t.Fatalf("the root reports %v, want exactly the two Staffel 01 files as duplicates",
				report)
		}
		for _, path := range []string{
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		} {
			entry, ok := byPath[path]
			if !ok {
				t.Errorf("no report entry for %q, want one with Reason %q", path,
					naming.ReasonDuplicateSeasonFolder)
				continue
			}
			if entry.Reason != naming.ReasonDuplicateSeasonFolder {
				t.Errorf("UnmatchedFile.Reason for %q = %q, want %q", path, entry.Reason,
					naming.ReasonDuplicateSeasonFolder)
			}
			// The file is untouched on disk, still indexed, and — per the
			// comment above — still a playable episode besides.
			mediaFileAt(t, db, roots[0].ID, path)
		}

		// Nothing changed on disk this time — proving the report and the
		// season/episode rows are stable rather than churning on every scan
		// of an unchanged, still-colliding tree.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 2})
		if again := unmatchedFor(t, db, roots[0].ID); len(again) != 2 {
			t.Errorf("the root reports %v after an unchanged rescan, want still exactly the two "+
				"duplicate entries", again)
		}
		if again := seasonsOf(t, db, dark.ID); len(again) != 1 || again[0].EpisodeCount != 3 {
			t.Errorf("Dark's seasons are %v after an unchanged rescan, want still Season 1 alone "+
				"with all three episodes", again)
		}
	})

	t.Run("a lookalike folder beside an indexed season withholds the number and keeps what was indexed", func(t *testing.T) {
		// Attributes checked: Counts after each of three scans; the season
		// row's ID, FolderName and EpisodeCount; every episode's ID and
		// MediaFileID against the first scan's; every report entry by path
		// and Reason; that the lookalike's file has a media_file row; and
		// that an unchanged rescan reports the same set again.
		t.Parallel()

		// The leading space is the lookalike that can be made on every
		// filesystem the scanner runs on, unlike a carriage return, and it
		// sorts before "Season 01" — so the byte tie-break alone would hand
		// the number to the newcomer and renumber the indexed season out from
		// under its own folder (#399). Unlike the duplicate scenario above,
		// naming.ParseSeries withholds the number entirely here, so nothing
		// is written for season 1 at all and the first scan's rows have to
		// survive on their own.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].FolderName != "Season 01" || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Season 01 alone with its two episodes", before)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		writeMedia(t, series, "Dark/ Season 01/01 - Kopie.mp4", defaultFiller)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 3})

		// The plain folder's files back the indexed episodes, so they carry the
		// Indexed variant; the lookalike's path is escaped, which also sorts it
		// after them (#424).
		wantReport := []string{
			"Dark/Season 01/01 - Geheimnisse.mp4: " + scanner.ReasonConfusableSeasonFolderIndexed,
			"Dark/Season 01/02 - Lügen.mp4: " + scanner.ReasonConfusableSeasonFolderIndexed,
			"Dark/" + lookalikeSeasonFolderEscaped + "/01 - Kopie.mp4: " + naming.ReasonConfusableSeasonFolder,
		}
		// checkConfusableState asserts the state both later scans must leave:
		// the first scan's season and episode rows intact, and all three
		// files reported for the collision. scan names the run for the
		// failure message.
		checkConfusableState := func(t *testing.T, scan string) {
			t.Helper()

			seasons := seasonsOf(t, db, dark.ID)
			if len(seasons) != 1 || seasons[0].ID != before[0].ID ||
				seasons[0].FolderName != "Season 01" || seasons[0].EpisodeCount != 2 {
				t.Errorf("after %s, Dark's seasons are %v, want the first scan's season row %q "+
					"untouched — FolderName Season 01, two episodes — since a withheld number "+
					"writes nothing for the season", scan, seasons, before[0].ID)
			}

			episodes := episodesOf(t, db, dark.ID)
			if len(episodes) != len(episodesBefore) {
				t.Fatalf("after %s, Dark's episodes are %v, want the first scan's %v — a lookalike "+
					"folder must not take a household's indexed episodes away", scan, episodes,
					episodesBefore)
			}
			for i, episode := range episodes {
				if episode.ID != episodesBefore[i].ID || episode.MediaFileID != episodesBefore[i].MediaFileID {
					t.Errorf("after %s, episode %d is %+v, want the first scan's row %+v — same ID, "+
						"same file", scan, i, episode, episodesBefore[i])
				}
			}

			if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, the root reports %q, want %q — every file under every "+
					"folder claiming the number, the plain folder's included", scan, got, wantReport)
			}
		}

		checkConfusableState(t, "the rescan that added the lookalike")
		// The lookalike's file is walked and probed like any other; it is
		// reported rather than refused, so it has its row.
		mediaFileAt(t, db, roots[0].ID, "Dark/ Season 01/01 - Kopie.mp4")

		// Nothing changed on disk: the withheld state is stable rather than
		// churning, and the indexed season stays exactly as the first scan
		// left it.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 3})
		checkConfusableState(t, "an unchanged rescan")
	})

	t.Run("a lookalike series folder beside an indexed series withholds both and keeps what was indexed", func(t *testing.T) {
		// Attributes checked: Counts after each of four scans; the series rows'
		// IDs and FolderNames; the season row's ID and EpisodeCount; every
		// episode's ID and MediaFileID against the first scan's; every report
		// entry by path and Reason; that the twin's file has a media_file row;
		// and that deleting the twin empties the report and leaves the rows.
		t.Parallel()

		// Scenario 17's counterpart one level up (#414). Before the fix the
		// twin folder was simply a second series — "Dark" twice in the
		// household's library, and nothing telling which tile was the real one.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Season 01 alone with its two episodes", before)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		const twinFile = lookalikeSeriesFolder + "/Season 01/01 - Geheimnisse.mp4"
		writeMedia(t, series, twinFile, defaultFiller)

		// The original's files back the indexed episodes, so they carry the
		// Indexed variant; the twin's path is escaped, and "\" sorting after "/"
		// puts it last (#424).
		wantReport := []string{
			"Dark/Season 01/01 - Geheimnisse.mp4: " + scanner.ReasonConfusableSeriesFolderIndexed,
			"Dark/Season 01/02 - Lügen.mp4: " + scanner.ReasonConfusableSeriesFolderIndexed,
			lookalikeSeriesFolderEscaped + "/Season 01/01 - Geheimnisse.mp4: " + naming.ReasonConfusableSeriesFolder,
		}
		// checkFirstScanRows asserts what every later scan must leave of the
		// first one: Dark as the root's only series, under its first ID, and
		// its season and episode rows untouched. scan names the run for the
		// failure message.
		checkFirstScanRows := func(t *testing.T, scan string) {
			t.Helper()

			all := seriesUnder(t, db, roots[0].ID)
			if len(all) != 1 || all[0].ID != dark.ID || all[0].FolderName != "Dark" {
				t.Errorf("after %s, the root's series are %v, want the first scan's %q alone — a "+
					"lookalike folder must neither become a second series nor replace the first",
					scan, all, dark.ID)
			}

			seasons := seasonsOf(t, db, dark.ID)
			if len(seasons) != 1 || seasons[0].ID != before[0].ID || seasons[0].EpisodeCount != 2 {
				t.Errorf("after %s, Dark's seasons are %v, want the first scan's season row %q with "+
					"both episodes — a withheld series writes nothing, so it removes nothing either",
					scan, seasons, before[0].ID)
			}

			episodes := episodesOf(t, db, dark.ID)
			if len(episodes) != len(episodesBefore) {
				t.Fatalf("after %s, Dark's episodes are %v, want the first scan's %v", scan, episodes,
					episodesBefore)
			}
			for i, episode := range episodes {
				if episode.ID != episodesBefore[i].ID || episode.MediaFileID != episodesBefore[i].MediaFileID {
					t.Errorf("after %s, episode %d is %+v, want the first scan's row %+v — same ID, "+
						"same file", scan, i, episode, episodesBefore[i])
				}
			}
		}
		checkWithheld := func(t *testing.T, scan string) {
			t.Helper()

			checkFirstScanRows(t, scan)
			if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, the root reports %q, want %q — every file under both folders, "+
					"the indexed one's marked, the twin's path escaped so the two read apart",
					scan, got, wantReport)
			}
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 3})
		checkWithheld(t, "the rescan that added the twin")
		// Walked and probed like any other file, and reported rather than
		// refused, so it has its row.
		mediaFileAt(t, db, roots[0].ID, twinFile)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 3})
		checkWithheld(t, "an unchanged rescan")

		// The household deletes the twin: the series stands alone again, and
		// nothing about it was lost while it was withheld.
		removeDirUnder(t, series, lookalikeSeriesFolder)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, removed: 1})
		checkFirstScanRows(t, "the rescan after the twin was deleted")
		if got := unmatchedFor(t, db, roots[0].ID); len(got) != 0 {
			t.Errorf("after the twin was deleted, the root reports %v, want nothing", unmatchedPairs(got))
		}
	})

	t.Run("a lookalike file beside an indexed episode withholds the slot and keeps what was indexed", func(t *testing.T) {
		// Attributes checked: Counts after each of four scans; the season row
		// and every episode row against the first scan's, field by field as
		// sameSeasonRow and sameEpisodeRow compare them; every report entry by
		// path and Reason; and that the lookalike's file has a media_file row.
		//
		// The episode-level counterpart to the scenario above (#419), and the
		// one that sees most use: a combining grapheme joiner between the "u"
		// and its diaeresis draws nothing, so the twin looks exactly like
		// "02 - Lügen.mp4" — and it sorts first, so the byte tie-break alone
		// would hand it the slot and move the household's episode 2 onto a file
		// nobody can tell apart from the one they put there.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Season 01 alone with its two episodes", before)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		// A combining grapheme joiner rather than the plain decomposed spelling,
		// and not for the attack's sake: APFS compares names
		// normalization-insensitively, so writing "Lu" plus U+0308 on macOS
		// would overwrite the original rather than create a twin beside it. The
		// joiner is not part of any canonical decomposition, so every
		// filesystem keeps the two names apart.
		writeMedia(t, series, "Dark/Season 01/"+episodeTwoTwin, defaultFiller)

		// The first scan's rows, and the report every later scan must leave:
		// the twin's path escaped, the original's raw under the Indexed
		// variant, since it is the file episode 2 still plays from (#424).
		slot := withheldSlot{
			db:        db,
			libraryID: roots[0].ID,
			seriesID:  dark.ID,
			season:    before[0],
			episodes:  episodesBefore,
			report: []string{
				"Dark/Season 01/" + episodeTwoTwinEscaped + ": " + naming.ReasonConfusableEpisode,
				"Dark/Season 01/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
			},
			twin: "a lookalike file",
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 2})
		checkWithheldSlot(t, slot, "the rescan that added the lookalike")
		// Walked and probed like any other file, and reported rather than
		// refused, so it has its row.
		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoTwin)

		// The incumbent on a full rescan, which re-reads every file rather than
		// skipping the unchanged ones: it must reach the same answer, or a
		// household pressing "rescan everything" loses the episode the
		// incremental scan kept. A full scan re-probes and so counts every file
		// as updated, exactly as scan_test.go's full-scan scenario shows.
		status = runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 3, updated: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "a full rescan")

		// Nothing changed on disk: the withheld state is stable rather than
		// churning.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "an unchanged rescan")
	})

	t.Run("an extension twin beside an indexed episode withholds the slot and keeps what was indexed", func(t *testing.T) {
		// Attributes checked: Counts after each of four scans; the season row
		// and every episode row against the first scan's, field by field as
		// sameSeasonRow and sameEpisodeRow compare them; every report entry by
		// path and Reason; and that the twin's file has a media_file row.
		//
		// The #423 counterpart to the scenario above: "m4v" sorts below "mp4",
		// and the app shows neither extension, so without the withholding rule
		// the twin would take slot 2 under the very title the household expects.
		// An .m4v rather than an .MP4 twin because a case-insensitive volume, as
		// APFS is by default, would open the original rather than create a
		// second file.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Season 01 alone with its two episodes", before)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		writeMedia(t, series, "Dark/Season 01/"+episodeTwoExtensionTwin, defaultFiller)

		// The first scan's rows, and the report every later scan must leave. An
		// extension twin has nothing to escape — the difference is drawn — so
		// only the original's reason changes, to the Indexed variant (#424).
		slot := withheldSlot{
			db:        db,
			libraryID: roots[0].ID,
			seriesID:  dark.ID,
			season:    before[0],
			episodes:  episodesBefore,
			report: []string{
				"Dark/Season 01/" + episodeTwoExtensionTwin + ": " + naming.ReasonConfusableEpisode,
				"Dark/Season 01/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
			},
			twin: "a twin under another extension",
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 2})
		checkWithheldSlot(t, slot, "the rescan that added the twin")
		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoExtensionTwin)

		// A full rescan re-reads every file and must reach the same answer, as
		// in the scenario above.
		status = runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 3, updated: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "a full rescan")

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "an unchanged rescan")
	})

	t.Run("a separator twin beside an indexed episode withholds the slot and keeps what was indexed", func(t *testing.T) {
		// Attributes checked: Counts after each of four scans; the season row
		// and every episode row against the first scan's, field by field as
		// sameSeasonRow and sameEpisodeRow compare them; every report entry by
		// path and Reason; and that the twin's file has a media_file row.
		//
		// The #429 counterpart to the extension twin above: the trailing hyphen
		// is trimmed off the title, so the app shows both files as "Lügen",
		// and the twin sorts first, so without the title comparison it would
		// take slot 2 from the file the household put there.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		before := seasonsOf(t, db, dark.ID)
		if len(before) != 1 || before[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %v, want Season 01 alone with its two episodes", before)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		writeMedia(t, series, "Dark/Season 01/"+episodeTwoSeparatorTwin, defaultFiller)

		// The first scan's rows, and the report every later scan must leave. A
		// separator twin has nothing to escape — the hyphen is drawn on the
		// share, and only the app's title drops it — so only the original's
		// reason changes, to the Indexed variant (#424).
		slot := withheldSlot{
			db:        db,
			libraryID: roots[0].ID,
			seriesID:  dark.ID,
			season:    before[0],
			episodes:  episodesBefore,
			report: []string{
				"Dark/Season 01/" + episodeTwoSeparatorTwin + ": " + naming.ReasonConfusableEpisode,
				"Dark/Season 01/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
			},
			twin: "a twin the app shows under the same title",
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 2})
		checkWithheldSlot(t, slot, "the rescan that added the twin")
		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoSeparatorTwin)

		// A full rescan re-reads every file and must reach the same answer.
		status = runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 3, updated: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "a full rescan")

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 2})
		checkWithheldSlot(t, slot, "an unchanged rescan")
	})

	t.Run("a zero-width twin beside an indexed episode is reported under a path that tells the two apart", func(t *testing.T) {
		// Attributes checked: Counts after each of three scans; every report
		// entry by Path and Reason in the index; the same pairs in the run's
		// Status.Report.Unmatched; and every episode's ID and MediaFileID
		// against the first scan's.
		//
		// The #424 case itself. The zero-width space is exactly what the old
		// report scrub removed, so the twin's row used to land on the
		// original's path and one of the two rows was dropped as a repeat —
		// the household saw one entry and no way to know which file it meant.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %v, want the two under Season 01", episodesBefore)
		}

		writeMedia(t, series, "Dark/Season 01/"+episodeTwoZeroWidthTwin, defaultFiller)

		// "." sorts below "\", so the original comes first.
		wantReport := []string{
			"Dark/Season 01/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
			"Dark/Season 01/" + episodeTwoZeroWidthTwinEscaped + ": " + naming.ReasonConfusableEpisode,
		}
		// checkTwoRows asserts the index's report, the run's own report and the
		// episode rows for one scan. scan names the run for the failure message.
		checkTwoRows := func(t *testing.T, scan string, status scanner.Status) {
			t.Helper()

			if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, the root reports %q, want %q — two rows, one per claimant, the "+
					"twin's zero-width space written out and the original marked as one that plays",
					scan, got, wantReport)
			}

			// getScanStatus serves the run's Report rather than the index, so it
			// has to carry the same escaped path.
			if status.Report == nil {
				t.Fatalf("after %s, Status.Report is nil, want the finished run's report", scan)
			}
			if got := unmatchedPairs(status.Report.Unmatched); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, Status.Report.Unmatched is %q, want %q — the report a household "+
					"reads through getScanStatus must tell the two claimants apart too",
					scan, got, wantReport)
			}

			episodes := episodesOf(t, db, dark.ID)
			if len(episodes) != len(episodesBefore) {
				t.Fatalf("after %s, Dark's episodes are %v, want the first scan's %v", scan, episodes,
					episodesBefore)
			}
			for i, episode := range episodes {
				if episode.ID != episodesBefore[i].ID || episode.MediaFileID != episodesBefore[i].MediaFileID {
					t.Errorf("after %s, episode %d is %+v, want the first scan's row %+v", scan, i,
						episode, episodesBefore[i])
				}
			}
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 1, unmatched: 2})
		checkTwoRows(t, "the rescan that added the twin", status)
		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoZeroWidthTwin)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, unmatched: 2})
		checkTwoRows(t, "an unchanged rescan", status)
	})

	t.Run("a lookalike pair present at the first scan indexes neither as the episode", func(t *testing.T) {
		// Attributes checked: Counts; the season's episodes, by number and
		// title; every report entry by path and Reason; and that both
		// claimants have a media_file row.
		t.Parallel()

		// With no incumbent there is nothing to keep, so the slot is simply
		// empty: neither twin is trusted with it, and both are still indexed
		// files the report names.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
			"Dark/Season 01/"+episodeTwoTwin,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 3, unmatched: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 1 || episodes[0].EpisodeNumber != 1 || episodes[0].Title != "Geheimnisse" {
			t.Errorf("Dark's episodes are %+v, want episode 1 Geheimnisse alone — slot 2's claimants "+
				"look the same, so neither may take it", episodes)
		}

		// Nothing is indexed yet, so neither claimant is the incumbent and both
		// keep the base reason; the twin's path is still escaped (#424).
		wantReport := []string{
			"Dark/Season 01/" + episodeTwoTwinEscaped + ": " + naming.ReasonConfusableEpisode,
			"Dark/Season 01/" + episodeTwo + ": " + naming.ReasonConfusableEpisode,
		}
		if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
			t.Errorf("the root reports %q, want %q", got, wantReport)
		}

		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwo)
		mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoTwin)
	})

	t.Run("a cross-script lookalike pair present at the first scan is reported under rows that tell the two apart", func(t *testing.T) {
		// Attributes checked: Counts; the season's episodes, by number and
		// title; every report entry by Path and Reason; that the two claimants'
		// Path values differ; and that both claimants have a media_file row.
		t.Parallel()

		// Every letter of the twin's title is Cyrillic and draws exactly like
		// the Latin "Cap", so raw the two report rows read the same (#504).
		// Spliced from named runes for the reason the twins above are (#432).
		const (
			// cyrillicCap is "Сар": U+0421 CYRILLIC CAPITAL LETTER ES, U+0430
			// CYRILLIC SMALL LETTER A and U+0440 CYRILLIC SMALL LETTER ER.
			cyrillicCap = string(rune(0x0421)) + string(rune(0x0430)) + string(rune(0x0440))
			// cyrillicCapEscaped is cyrillicCap as textsafe.EscapeLookalikePath
			// writes it in a Latin path: one escape per letter.
			cyrillicCapEscaped = `\u{421}\u{430}\u{440}`
		)

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Show/Season 1/01 - Cap.mp4",
			"Show/Season 1/01 - "+cyrillicCap+".mp4",
			"Show/Season 1/02 - Pilot.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 3, unmatched: 2})

		show := seriesNamed(t, db, roots[0].ID, "Show")
		episodes := episodesOf(t, db, show.ID)
		if len(episodes) != 1 || episodes[0].EpisodeNumber != 2 || episodes[0].Title != "Pilot" {
			t.Errorf("Show's episodes are %+v, want episode 2 Pilot alone — slot 1's claimants "+
				"look the same, so neither may take it", episodes)
		}

		// Sorted as unmatchedPairs sorts: "C" is below the backslash.
		wantReport := []string{
			"Show/Season 1/01 - Cap.mp4: " + naming.ReasonConfusableEpisode,
			"Show/Season 1/01 - " + cyrillicCapEscaped + ".mp4: " + naming.ReasonConfusableEpisode,
		}
		rows := unmatchedFor(t, db, roots[0].ID)
		if got := unmatchedPairs(rows); !slices.Equal(got, wantReport) {
			t.Errorf("the root reports %q, want %q — the Cyrillic claimant's letters left raw draw "+
				"exactly like the Latin one's, so a household cannot tell which file a row means", got, wantReport)
		}
		if paths := reportPaths(rows); len(paths) == 2 && paths[0] == paths[1] {
			t.Errorf("both claimants are reported at %q — two files share one report row", paths[0])
		}

		mediaFileAt(t, db, roots[0].ID, "Show/Season 1/01 - Cap.mp4")
		mediaFileAt(t, db, roots[0].ID, "Show/Season 1/01 - "+cyrillicCap+".mp4")
	})

	t.Run("a cross-script pair in a withheld series folder of digits is reported under rows that tell the two apart", func(t *testing.T) {
		// Attributes checked: Counts; every report entry by Path and Reason, in
		// order; that the three Path values differ; and that every file has a
		// media_file row.
		t.Parallel()

		// "1883" has no letters, so the Cyrillic title is the only script its
		// path spells and there is no Latin around it to be foreign to (#533).
		// The joiner twin of the folder is what withholds "1883" whole, so the
		// pair is reported under the series-folder reason, loose files and
		// all, rather than parsed as an episode slot.
		const (
			// cyrillicCap is "Сар", spelled as in the subtest above.
			cyrillicCap = string(rune(0x0421)) + string(rune(0x0430)) + string(rune(0x0440))
			// cyrillicCapEscaped is cyrillicCap written out letter by letter.
			cyrillicCapEscaped = `\u{421}\u{430}\u{440}`
			// combiningGraphemeJoiner is U+034F, which textsafe.RenderedName drops, so
			// "1883" with it appended draws like "1883".
			combiningGraphemeJoiner = string(rune(0x034F))
			// seriesTwin is the 1883 folder with the joiner appended.
			seriesTwin = "1883" + combiningGraphemeJoiner
		)

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"1883/01 - Cap.mp4",
			"1883/01 - "+cyrillicCap+".mp4",
			seriesTwin+"/Season 1/01 - Pilot.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 3, unmatched: 3})

		// Sorted as unmatchedPairs sorts: "/" is below the backslash, and so is
		// the Latin "C".
		wantReport := []string{
			"1883/01 - Cap.mp4: " + naming.ReasonConfusableSeriesFolder,
			"1883/01 - " + cyrillicCapEscaped + ".mp4: " + naming.ReasonConfusableSeriesFolder,
			`1883\u{34F}/Season 1/01 - Pilot.mp4: ` + naming.ReasonConfusableSeriesFolder,
		}
		rows := unmatchedFor(t, db, roots[0].ID)
		if got := unmatchedPairs(rows); !slices.Equal(got, wantReport) {
			t.Errorf("the root reports %q, want %q — the Cyrillic claimant's letters left raw draw "+
				"exactly like the Latin one's, so a household cannot tell which file a row means", got, wantReport)
		}
		paths := reportPaths(rows)
		if len(paths) == 3 && (paths[0] == paths[1] || paths[1] == paths[2] || paths[0] == paths[2]) {
			t.Errorf("the withheld files are reported at %q — two files share one report row", paths)
		}

		mediaFileAt(t, db, roots[0].ID, "1883/01 - Cap.mp4")
		mediaFileAt(t, db, roots[0].ID, "1883/01 - "+cyrillicCap+".mp4")
		mediaFileAt(t, db, roots[0].ID, seriesTwin+"/Season 1/01 - Pilot.mp4")
	})

	t.Run("a lookalike file beside an episode of an override-numbered season withholds the slot and keeps the forced numbering", func(t *testing.T) {
		// Attributes checked: Counts after each of five scans; the series row's
		// ID, UpdatedAt and EpisodeCount; every season's ID, Number,
		// FolderName, NumberingMode, EpisodeCount and UpdatedAt; every
		// episode's ID, MediaFileID, SeasonID, SeasonNumber, EpisodeNumber,
		// AbsoluteNumber, Title and UpdatedAt against the first scan's; every
		// report entry by path and Reason; the twin's media_file row; the
		// withheld warning's count and attributes; and that no scan logs the
		// override as matching no season.
		//
		// Issue #426. A withheld slot drops one file from what ParseSeries
		// places, and the season it sits in must still resolve under the mode
		// the household forced on it. Season 02 is the one detection alone
		// would read season-relative — its lowest number, 2, is within
		// naming.MaxSeasonRelativeStart and above Season 01's highest — so a
		// withheld scan that lost the override would renumber both of its
		// episodes rather than leave them where the household put them.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 02/"+episodeTwo,
			"Dark/Season 02/03 - Schuld.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingScannerFrom(t, scanner.Options{
			DB:         db,
			Prober:     fake.prober(t),
			Extensions: indexedExtensions,
			NumberingOverrides: map[string]map[string]naming.Override{
				"Serien": {"Dark": {Seasons: map[int]library.NumberingMode{2: library.NumberingAbsolute}}},
			},
		})

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, added: 3})

		// The precondition the rest rests on: the override took, so Season 02
		// is absolute and its files sit at E1 and E2 carrying 2 and 3 as their
		// absolute numbers. Without it the scenario would prove nothing about
		// the override surviving a withheld scan.
		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, dark.ID)
		if len(seasonsBefore) != 2 || seasonsBefore[1].NumberingMode != library.NumberingAbsolute ||
			seasonsBefore[1].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %+v, want Season 01 and an absolute Season 02 with two episodes",
				seasonsBefore)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		type slot struct {
			// season is Episode.SeasonNumber.
			season int
			// number is Episode.EpisodeNumber.
			number int
			// absolute is Episode.AbsoluteNumber, rendered by show.
			absolute string
		}
		var gotSlots []slot
		for _, episode := range episodesBefore {
			gotSlots = append(gotSlots, slot{episode.SeasonNumber, episode.EpisodeNumber, show(episode.AbsoluteNumber)})
		}
		wantSlots := []slot{{1, 1, "nil"}, {2, 1, "2"}, {2, 2, "3"}}
		if !slices.Equal(gotSlots, wantSlots) {
			t.Fatalf("Dark's episodes sit at %+v, want %+v — S2 forced absolute, so 02 and 03 are E1 "+
				"and E2 carrying their written numbers", gotSlots, wantSlots)
		}
		checkWithheldWarnings(t, recorder, "the first scan", 0, withheldWarning{})

		// INVARIANT: with 02 withheld, Season 02's lowest number is still at most
		// MaxSeasonRelativeStart, so only the override holds Schuld at E2.
		// Number 03 above it and this passes vacuously.
		if 3 > naming.MaxSeasonRelativeStart {
			t.Fatalf("naming.MaxSeasonRelativeStart is %d: detection alone would now read a Season 02 "+
				"starting at 03 as absolute, so the withheld-slot scans could no longer show the override "+
				"surviving — renumber this layout", naming.MaxSeasonRelativeStart)
		}
		writeMedia(t, series, "Dark/Season 02/"+episodeTwoTwin, defaultFiller)

		wantReport := []string{
			"Dark/Season 02/" + episodeTwoTwinEscaped + ": " + naming.ReasonConfusableEpisode,
			"Dark/Season 02/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
		}
		// checkFirstScanRows asserts the rows every later scan must leave
		// exactly as the first one wrote them — the series, both seasons with
		// Season 02 still absolute, and every episode at its forced slot — and
		// that no scan reported the override as matching nothing. scan names
		// the run for the failure message.
		checkFirstScanRows := func(t *testing.T, scan string) {
			t.Helper()

			// UpdatedAt is stored to the second and these scans run within one,
			// so it backs up the other fields rather than proving on its own
			// that no row was rewritten.
			all := seriesUnder(t, db, roots[0].ID)
			if len(all) != 1 || all[0].ID != dark.ID || !all[0].UpdatedAt.Equal(dark.UpdatedAt) ||
				all[0].EpisodeCount != 3 {
				t.Errorf("after %s, the root's series are %+v, want the first scan's %+v alone with "+
					"three episodes and its UpdatedAt unmoved", scan, all, dark)
			}

			seasons := seasonsOf(t, db, dark.ID)
			if len(seasons) != len(seasonsBefore) {
				t.Fatalf("after %s, Dark's seasons are %+v, want the first scan's %+v", scan, seasons,
					seasonsBefore)
			}
			for i, season := range seasons {
				was := seasonsBefore[i]
				if !sameSeasonRow(season, was) {
					t.Errorf("after %s, season %d is %+v, want the first scan's %+v — a withheld slot "+
						"must leave the forced numbering mode standing", scan, i, season, was)
				}
			}

			episodes := episodesOf(t, db, dark.ID)
			if len(episodes) != len(episodesBefore) {
				t.Fatalf("after %s, Dark's episodes are %+v, want the first scan's %+v", scan, episodes,
					episodesBefore)
			}
			for i, episode := range episodes {
				was := episodesBefore[i]
				if !sameEpisodeRow(episode, was) {
					t.Errorf("after %s, episode %d is %+v (absolute %s), want the first scan's %+v "+
						"(absolute %s) — renumbered under detected numbering, the season's episodes "+
						"would move off the slots the household forced", scan, i, episode,
						show(episode.AbsoluteNumber), was, show(was.AbsoluteNumber))
				}
			}

			if slices.Contains(recorder.messages(t), "a configured numbering override matched no season") {
				t.Errorf("after %s, the scan logged the override as matching no season — Season 02 "+
					"was parsed, so the override was consulted and the line misleads an operator", scan)
			}
		}
		// checkWithheld is checkFirstScanRows plus what a withholding scan
		// adds: both claimants reported, the twin's own row, and one more
		// withheld warning. warnings is how many the run should leave logged.
		checkWithheld := func(t *testing.T, scan string, warnings int) {
			t.Helper()

			checkFirstScanRows(t, scan)
			if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, the root reports %q, want %q — both claimants of the slot, the "+
					"original included, and nothing else", scan, got, wantReport)
			}
			mediaFileAt(t, db, roots[0].ID, "Dark/Season 02/"+episodeTwoTwin)
			checkWithheldWarnings(t, recorder, scan, warnings, withheldWarning{Library: "Serien", Slots: 1})
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 4, added: 1, unmatched: 2})
		checkWithheld(t, "the rescan that added the twin", 1)

		status = runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 4, updated: 4, unmatched: 2})
		checkWithheld(t, "a full rescan", 2)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 4, unmatched: 2})
		checkWithheld(t, "an unchanged rescan", 3)

		// The household deletes the twin: the slot is no longer withheld, and
		// Season 02 is parsed whole again under the same override.
		removeUnder(t, series, "Dark/Season 02/"+episodeTwoTwin)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 3, removed: 1})
		checkFirstScanRows(t, "the rescan after the twin was deleted")
		if got := unmatchedFor(t, db, roots[0].ID); len(got) != 0 {
			t.Errorf("after the twin was deleted, the root reports %v, want nothing", unmatchedPairs(got))
		}
		checkWithheldWarnings(t, recorder, "the rescan after the twin was deleted", 3,
			withheldWarning{Library: "Serien", Slots: 1})
	})

	t.Run("lookalikes beside every episode of a series' only season withhold the season and keep its rows", func(t *testing.T) {
		// Attributes checked: Counts after each of five scans; the series row's
		// ID, FolderName, UpdatedAt and EpisodeCount; the season row's ID,
		// Number, FolderName, NumberingMode, EpisodeCount and UpdatedAt; every
		// episode's ID, MediaFileID, SeasonID, SeasonNumber, EpisodeNumber,
		// AbsoluteNumber, Title and UpdatedAt against the first scan's; every
		// report entry by path and Reason; both twins' media_file rows; and
		// the withheld warning's count and attributes.
		//
		// Issue #426. With every slot withheld, ParseSeries places nothing at
		// all and the series is skipped before any row is written — the path a
		// lone withheld slot never reaches. Skipped must mean left alone: the
		// series, its season and its episodes all stay as the first scan wrote
		// them rather than being pruned as a series with nothing in it. What
		// keeps them is that nothing in a scan deletes a still-present file's
		// episode row, not the skip itself, so this pins the outcome either way.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/"+episodeTwo,
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, dark.ID)
		if len(seasonsBefore) != 1 || seasonsBefore[0].EpisodeCount != 2 {
			t.Fatalf("Dark's seasons are %+v, want Season 01 alone with its two episodes", seasonsBefore)
		}
		episodesBefore := episodesOf(t, db, dark.ID)
		if len(episodesBefore) != 2 {
			t.Fatalf("Dark's episodes are %+v, want the two under Season 01", episodesBefore)
		}
		checkWithheldWarnings(t, recorder, "the first scan", 0, withheldWarning{})

		// One twin per slot: an extension twin for episode 1, whose difference
		// is drawn, and the grapheme-joiner twin for episode 2, whose is not.
		const episodeOneTwin = "01 - Geheimnisse.m4v"
		writeMedia(t, series, "Dark/Season 01/"+episodeOneTwin, defaultFiller)
		writeMedia(t, series, "Dark/Season 01/"+episodeTwoTwin, defaultFiller)

		wantReport := []string{
			"Dark/Season 01/" + episodeOneTwin + ": " + naming.ReasonConfusableEpisode,
			"Dark/Season 01/01 - Geheimnisse.mp4: " + scanner.ReasonConfusableEpisodeIndexed,
			"Dark/Season 01/" + episodeTwoTwinEscaped + ": " + naming.ReasonConfusableEpisode,
			"Dark/Season 01/" + episodeTwo + ": " + scanner.ReasonConfusableEpisodeIndexed,
		}
		// checkFirstScanRows asserts the rows every later scan must leave
		// exactly as the first one wrote them: the series, its one season and
		// both episodes. scan names the run for the failure message.
		checkFirstScanRows := func(t *testing.T, scan string) {
			t.Helper()

			all := seriesUnder(t, db, roots[0].ID)
			if len(all) != 1 || all[0].ID != dark.ID || all[0].FolderName != dark.FolderName ||
				!all[0].UpdatedAt.Equal(dark.UpdatedAt) || all[0].EpisodeCount != 2 {
				t.Errorf("after %s, the root's series are %+v, want the first scan's %+v alone with "+
					"both episodes and its UpdatedAt unmoved — a series whose every slot is withheld "+
					"is skipped, not emptied", scan, all, dark)
			}

			seasons := seasonsOf(t, db, dark.ID)
			if len(seasons) != 1 {
				t.Fatalf("after %s, Dark's seasons are %+v, want the first scan's %+v", scan, seasons,
					seasonsBefore)
			}
			was := seasonsBefore[0]
			if season := seasons[0]; !sameSeasonRow(season, was) {
				t.Errorf("after %s, Dark's season is %+v, want the first scan's %+v", scan, season, was)
			}

			episodes := episodesOf(t, db, dark.ID)
			if len(episodes) != len(episodesBefore) {
				t.Fatalf("after %s, Dark's episodes are %+v, want the first scan's %+v — lookalikes "+
					"must not take a household's indexed episodes away", scan, episodes, episodesBefore)
			}
			for i, episode := range episodes {
				was := episodesBefore[i]
				if !sameEpisodeRow(episode, was) {
					t.Errorf("after %s, episode %d is %+v, want the first scan's %+v", scan, i, episode, was)
				}
			}
		}
		// checkWithheld is checkFirstScanRows plus what a withholding scan
		// adds: all four claimants reported, both twins' own rows, and one more
		// withheld warning. warnings is how many the run should leave logged.
		checkWithheld := func(t *testing.T, scan string, warnings int) {
			t.Helper()

			checkFirstScanRows(t, scan)
			if got := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Equal(got, wantReport) {
				t.Errorf("after %s, the root reports %q, want %q — every claimant of both slots, the "+
					"originals marked as the files that still play", scan, got, wantReport)
			}
			mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeOneTwin)
			mediaFileAt(t, db, roots[0].ID, "Dark/Season 01/"+episodeTwoTwin)
			checkWithheldWarnings(t, recorder, scan, warnings, withheldWarning{Library: "Serien", Slots: 2})
		}

		// This pins the outcome, not the skip: the rows would survive without
		// it, since reconcile deletes an episode row only by reaping a tombstoned
		// holder, and nothing here is tombstoned, and the prune drops only empty
		// seasons and series.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 4, added: 2, unmatched: 4})
		checkWithheld(t, "the rescan that added the twins", 1)

		status = runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 4, updated: 4, unmatched: 4})
		checkWithheld(t, "a full rescan", 2)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 4, unmatched: 4})
		checkWithheld(t, "an unchanged rescan", 3)

		// The household deletes both twins: the season is parsed whole again,
		// and nothing about it was lost while it was withheld.
		removeUnder(t, series, "Dark/Season 01/"+episodeOneTwin)
		removeUnder(t, series, "Dark/Season 01/"+episodeTwoTwin)

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, removed: 2})
		checkFirstScanRows(t, "the rescan after the twins were deleted")
		if got := unmatchedFor(t, db, roots[0].ID); len(got) != 0 {
			t.Errorf("after the twins were deleted, the root reports %v, want nothing", unmatchedPairs(got))
		}
		checkWithheldWarnings(t, recorder, "the rescan after the twins were deleted", 3,
			withheldWarning{Library: "Serien", Slots: 2})
	})

	t.Run("two files claiming one episode slot are reported rather than resolved", func(t *testing.T) {
		// Attributes checked: the season's episodes and the winner's Title and ID,
		// the loser's report entry and its Reason, that the loser keeps its
		// media_file row, and the report entry after the loser becomes unreadable.
		t.Parallel()

		// One of them silently overwriting the other is the alternative, and the
		// household would find out during an evening. The winner is decided by
		// path order so that two scans of an unchanged library agree.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Anfang.mp4",
			"Dark/Staffel 01/01 - Zweitkopie.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2, unmatched: 1})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 1 {
			t.Fatalf("the season holds %d episodes, want the one that took the slot", len(episodes))
		}
		if episodes[0].Title != "Anfang" {
			t.Errorf("Episode.Title = %q, want %q — the file whose path sorts first takes the "+
				"slot, so that two scans of the same folder agree", episodes[0].Title, "Anfang")
		}

		const loser = "Dark/Staffel 01/01 - Zweitkopie.mp4"
		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != loser {
			t.Fatalf("the root reports %v, want the one file that could not take a slot", report)
		}
		if report[0].Reason != naming.ReasonDuplicateEpisode {
			t.Errorf("UnmatchedFile.Reason = %q, want %q", report[0].Reason, naming.ReasonDuplicateEpisode)
		}
		// It is still a file on the mount, so it is still an indexed file; what it
		// has not got is an episode to play from it.
		loserFile := mediaFileAt(t, db, roots[0].ID, loser)

		if os.Geteuid() == 0 {
			t.Skip("skipping the rest: running as root, which can read a file with no read bit")
		}

		// One file can fail in more than one way, and one root's report shows it
		// once. Made unreadable and given a new modification time so that the next
		// scan probes it and fails, on top of the duplicate it already was: the
		// probe's reason wins, because "the file could not be read" is more
		// actionable than "another file has this number".
		loserPath := filepath.Join(series, filepath.FromSlash(loser))
		if err := os.Chmod(loserPath, 0o000); err != nil {
			t.Fatalf("making the file unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(loserPath, 0o600)
		})
		moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
		if err := os.Chtimes(loserPath, moved, moved); err != nil {
			t.Fatalf("moving the modification time: %v", err)
		}

		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, unmatched: 1})

		report = unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 {
			t.Fatalf("the root reports %v, want one entry for the one file — unmatched_file is "+
				"unique on (library, path), so a second entry would have taken the whole "+
				"report down with it", report)
		}
		if report[0].Reason != scanner.ReasonUnreadableFile {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the first reason wins, in "+
				"walk-then-probe-then-parse order", report[0].Reason, scanner.ReasonUnreadableFile)
		}
		if after := mediaFileAt(t, db, roots[0].ID, loser); after.ID != loserFile.ID {
			t.Errorf("the unreadable file is now %q, was %q — a file nobody can read this "+
				"minute is not a file that has gone", after.ID, loserFile.ID)
		}
		if kept := episodesOf(t, db, dark.ID); len(kept) != 1 || kept[0].ID != episodes[0].ID {
			t.Errorf("the season holds %v, want the winner's episode untouched", kept)
		}
	})

	t.Run("a file ffprobe refuses is reported and not indexed", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded and Unmatched, ErrNotFound from
		// storagetest.MediaFileByLocation, the report entry's Path and Reason and that
		// the reason carries no filesystem path, and the film indexed beside it.
		t.Parallel()

		// ffprobe read the file and refused it, so this is a fact about the file
		// rather than about the machine: it is not a title, and the removal pass
		// is allowed to take whatever the index held for it. The reason is
		// ffprobe's own -show_error text, which names the fault without naming the
		// file — the stderr line that does name it is logged inside internal/media
		// and goes no further.
		db := openIndex(t)
		fake := newFFprobe(t)
		fake.refuses(t, "Kaputt.mp4", "Invalid data found when processing input")
		films := writeTree(t, "Gut.mp4", "Kaputt.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q (%s), want %q — one broken file is not a failed scan",
				status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, unmatched: 1})

		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "Kaputt.mp4"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFileByLocation() for the refused file = %v, want ErrNotFound — a file "+
				"ffprobe would not read must not reach a client as a playable title", err)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Kaputt.mp4" {
			t.Fatalf("the root reports %v, want the one file ffprobe refused", report)
		}
		if got, want := report[0].Reason,
			"ffprobe rejected the file: Invalid data found when processing input"; got != want {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — it carries ffprobe's own description "+
				"of the fault, which is the only part a household can act on", got, want)
		}
		if strings.Contains(report[0].Reason, films) || strings.Contains(report[0].Reason, "/") {
			t.Errorf("UnmatchedFile.Reason = %q, want no filesystem path in it: this string is "+
				"persisted and served to clients", report[0].Reason)
		}

		// The rest of the root is indexed regardless: one file ffprobe cannot read
		// says nothing about the file beside it.
		gut := mediaFileAt(t, db, roots[0].ID, "Gut.mp4")
		if !gut.Playable {
			t.Errorf("MediaFile{Gut.mp4}.Playable = false with reason %s, want the file beside "+
				"the broken one indexed normally", show(gut.PlayabilityReason))
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 || films[0].Title != "Gut" {
			t.Errorf("the root holds %v, want the one film that probed cleanly", films)
		}
	})

	t.Run("a file that refuses opaquely on its first scan is reported and not indexed", func(t *testing.T) {
		// Attributes checked: Counts.FilesAdded and Unmatched, ErrNotFound from
		// storagetest.MediaFileByLocation, the report entry's Path and Reason, and
		// the film indexed beside it.
		t.Parallel()

		// #213 taught an already-indexed file to keep its row when ffprobe
		// refuses it without explanation — "an already-indexed file that
		// starts refusing opaquely keeps its row" below. This is the other
		// half of that reason: a file that has never been indexed at all
		// behaves the same as any other refused file — no row, one report
		// entry — rather than the opaque-refusal handling reading as
		// "nothing happened" for a file it has nothing to keep.
		db := openIndex(t)
		fake := newFFprobe(t)
		fake.refusesOpaquely(t, "Kaputt.mp4")
		films := writeTree(t, "Gut.mp4", "Kaputt.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q (%s), want %q — a refusal ffprobe did not explain is "+
				"not a failed scan even on a file's very first scan",
				status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 2, added: 1, unmatched: 1})

		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "Kaputt.mp4"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFileByLocation() for the refused file = %v, want ErrNotFound — a file "+
				"never successfully probed must not reach a client as a playable title", err)
		}

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Kaputt.mp4" {
			t.Fatalf("the root reports %v, want the one file ffprobe refused opaquely", report)
		}
		if report[0].Reason != scanner.ReasonProbeRefusalUnexplained {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the refusal named no fault to blame "+
				"the file for, on a first scan the same as on any later one",
				report[0].Reason, scanner.ReasonProbeRefusalUnexplained)
		}

		gut := mediaFileAt(t, db, roots[0].ID, "Gut.mp4")
		if !gut.Playable {
			t.Errorf("MediaFile{Gut.mp4}.Playable = false with reason %s, want the file beside "+
				"the refused one indexed normally", show(gut.PlayabilityReason))
		}
	})

	t.Run("a symbolic link is reported rather than followed", func(t *testing.T) {
		// Attributes checked: the report entries' Path and Reason for a link to a
		// file and a link to a directory, Counts.FilesSeen and FilesAdded, and
		// that the file below the linked directory was not indexed.
		t.Parallel()

		// Links are never followed. One out of the root would produce a stored
		// path that is not below it, and one back into the root a cycle the walk
		// has no defence against — so both are reported as what they are. The link
		// with no extension proves the order of the checks: a symbolic link is
		// reported as a link rather than as a file with an unrecognised extension.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		elsewhere := writeTree(t, "Versteckt.mp4")

		if err := os.Symlink(filepath.Join(films, "Casablanca.mp4"),
			filepath.Join(films, "Verweis.mp4")); err != nil {
			t.Fatalf("staging a link to a file: %v", err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(films, "Anderswo")); err != nil {
			t.Fatalf("staging a link to a directory: %v", err)
		}

		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 1, added: 1, unmatched: 2})

		wantEntries := []struct{ path, reason string }{
			{path: "Anderswo", reason: scanner.ReasonNotRegularFile},
			{path: "Verweis.mp4", reason: scanner.ReasonNotRegularFile},
		}
		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != len(wantEntries) {
			t.Fatalf("the root reports %v, want both links — nothing below a root is dropped "+
				"silently, links included", report)
		}
		for i, want := range wantEntries {
			if report[i].Path != want.path || report[i].Reason != want.reason {
				t.Errorf("the report's entry %d is %q because %q, want %q because %q",
					i, report[i].Path, report[i].Reason, want.path, want.reason)
			}
		}

		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "Anderswo/Versteckt.mp4"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("the file below the linked directory = %v, want ErrNotFound: descending "+
				"into it would store a path that is not below the root", err)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 || films[0].Title != "Casablanca" {
			t.Errorf("the root holds %v, want the one real film — a link indexed alongside its "+
				"target is the same film twice", films)
		}
	})

	t.Run("an indexed file replaced by a symbolic link has its row withdrawn at walk time", func(t *testing.T) {
		// Attributes checked: the report entry's Path and Reason, Counts.FilesSeen
		// and FilesRemoved, ErrNotFound from storagetest.MediaFileByLocation, and that
		// the film built from the file is gone too.
		t.Parallel()

		// doc.go's "Nothing is dropped silently" section draws the line this
		// scenario pins: a non-regular entry the walk itself finds in a file's
		// place withdraws the row before a probe is ever attempted, the same way
		// a vanished file's row is withdrawn. The scenario above already covers a
		// link present from the start of a scan; this one replaces an
		// already-indexed file between two scans instead, so the row it withdraws
		// is a real one rather than a row that was never written (#250). The
		// probe-time counterpart — the walk still sees a regular file, and only
		// the probe's own open meets the link — is TestFileReplacedBySymlinkMidProbe
		// in substitution_unix_test.go, since staging that narrower window
		// deterministically needs the afterProbing hook rather than this file's
		// two-scan pattern.
		db := openIndex(t)
		fake := newFFprobe(t)
		// A second, untouched file so the root does not walk to nothing once
		// Casablanca becomes a link: FilesSeen == 0 against an index that already
		// holds files is the empty-root guard's own trigger (reconcile.go), and
		// this scenario means to reach removeVanished rather than that refusal.
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		elsewhere := writeTree(t, "Versteckt.mp4")

		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		first := runScan(t, newScanner(t, db, fake), scanner.Request{})
		checkCounts(t, first.Counts, counts{seen: 2, added: 2})
		if _, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "Casablanca.mp4"); err != nil {
			t.Fatalf("reading the file the first scan indexed: %v", err)
		}

		// Between the two scans, not during either one: the household's own
		// editing rather than a race. The file is removed and a symbolic link to
		// something outside the library put in its exact place, the same
		// substitution the scenario above stages, but this time over a path the
		// index already has a row for.
		removeUnder(t, films, "Casablanca.mp4")
		if err := os.Symlink(elsewhere, filepath.Join(films, "Casablanca.mp4")); err != nil {
			t.Fatalf("staging the replacement link: %v", err)
		}

		second := runScan(t, newScanner(t, db, fake), scanner.Request{})
		checkCounts(t, second.Counts, counts{seen: 1, removed: 1, unmatched: 1})

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Casablanca.mp4" || report[0].Reason != scanner.ReasonNotRegularFile {
			t.Fatalf("the report reads %v, want one entry for %q because %q", report, "Casablanca.mp4",
				scanner.ReasonNotRegularFile)
		}

		// MediaFileByLocation is unfiltered on deleted_at, as the listing it
		// reads through is — the scanner reads that listing to decide whether to
		// resurrect a row — so the withdrawal is visible as the tombstone rather
		// than as ErrNotFound.
		withdrawn, err := storagetest.MediaFileByLocation(t.Context(), db, roots[0].ID, "Casablanca.mp4")
		if err != nil {
			t.Fatalf("storagetest.MediaFileByLocation(%q) = %v, want the row still there and marked",
				"Casablanca.mp4", err)
		}
		if withdrawn.DeletedAt == nil {
			t.Errorf("MediaFile{%s}.DeletedAt is nil — the walk classified the replacement before "+
				"any probe ran, which withdraws the row on the same rule a vanished file's row is "+
				"withdrawn", withdrawn.ID)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 || films[0].Title != "Metropolis" {
			t.Errorf("the root holds %v, want the one untouched film — the title that played from "+
				"the replaced file must not survive its row", films)
		}
	})

	t.Run("a probe that outlives its deadline costs one file rather than the title", func(t *testing.T) {
		// Attributes checked: the report entry's Path and Reason, the five
		// counters, and the file's MediaFile.ID and DurationSeconds afterwards.
		t.Parallel()

		// A wedged mount is what this looks like from here, and the timeout says
		// nothing about the file's content — so the file stays present, keeps
		// whatever the index already held for it, and is reported rather than
		// removed. Removing it would cost the household a title because the NAS
		// was busy.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		// The first scan runs with the ordinary per-probe deadline, so that what it
		// indexes does not depend on how loaded the machine is.
		runScan(t, newScanner(t, db, fake), scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")

		// Slow enough to outlive any deadline, and re-stamped so that the second
		// scan probes it at all.
		fake.dawdles(t, 30)
		moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the modification time: %v", err)
		}

		// A second scanner over the same index, with a deadline short enough that
		// the scenario need not wait out the thirty seconds a real deployment
		// allows one file.
		s := scannerFor(t, db, fake.proberWithTimeout(t, 500*time.Millisecond))

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q (%s), want %q — one file's deadline is not the run's",
				status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, unmatched: 1})

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Casablanca.mp4" {
			t.Fatalf("the root reports %v, want the one file that timed out", report)
		}
		if report[0].Reason != scanner.ReasonProbeTimedOut {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — a timeout is a fact about the mount, "+
				"and the reason has to say so rather than blame the file's contents",
				report[0].Reason, scanner.ReasonProbeTimedOut)
		}

		after := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		if after.ID != before.ID {
			t.Errorf("the file is now %q, was %q", after.ID, before.ID)
		}
		if !equal(after.DurationSeconds, ptr(defaultDuration)) {
			t.Errorf("MediaFile.DurationSeconds = %s, want the %v the earlier probe read: a "+
				"probe that never finished has nothing to write", show(after.DurationSeconds), defaultDuration)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 {
			t.Errorf("the root holds %d films after a probe timed out, want the one it already "+
				"had", len(films))
		}
	})

	t.Run("an already-indexed file that starts refusing opaquely keeps its row", func(t *testing.T) {
		// Attributes checked: Status.State, the five counters, the report
		// entry's Path and Reason, and that the file's MediaFile.ID, its
		// DurationSeconds, and the Movie built from it are the ones the first
		// scan wrote.
		t.Parallel()

		// -max_pixels and -max_alloc's own refusal (#206) is verified to carry
		// no -show_error object — a *media.ProbeError with a zero Code and an
		// empty Message — indistinguishable here from an honestly oversized
		// file. Before #213 this read as the file having gone, and the second
		// scan deleted a row a household could still play; it must not.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		runScan(t, newScanner(t, db, fake), scanner.Request{})
		before := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		beforeFilms := moviesUnder(t, db, roots[0].ID)
		if len(beforeFilms) != 1 {
			t.Fatalf("the first scan indexed %d films, want 1", len(beforeFilms))
		}

		fake.refusesOpaquely(t, "Casablanca.mp4")
		moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the modification time: %v", err)
		}

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q (%s), want %q — a refusal ffprobe did not explain is not "+
				"a failed scan", status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, unmatched: 1})

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "Casablanca.mp4" {
			t.Fatalf("the root reports %v, want the one file ffprobe refused opaquely", report)
		}
		if report[0].Reason != scanner.ReasonProbeRefusalUnexplained {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the refusal named no fault to blame "+
				"the file for", report[0].Reason, scanner.ReasonProbeRefusalUnexplained)
		}

		after := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		if after.ID != before.ID {
			t.Errorf("the file is now %q, was %q — an unexplained refusal must not read as the "+
				"file having gone", after.ID, before.ID)
		}
		if !equal(after.DurationSeconds, ptr(defaultDuration)) {
			t.Errorf("MediaFile.DurationSeconds = %s, want the %v the earlier probe read: a "+
				"probe ffprobe refused without explanation has nothing to overwrite it with",
				show(after.DurationSeconds), defaultDuration)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 || films[0].ID != beforeFilms[0].ID {
			t.Errorf("the movie built from this file did not survive: %v", films)
		}
	})

	t.Run("a file that both fails to parse and refuses opaquely reports only the probe refusal", func(t *testing.T) {
		// Attributes checked: the report entry's Path and Reason, that it is
		// the only entry for the path, and that the file's MediaFile.ID and
		// DurationSeconds are the ones the earlier, successful probe wrote.
		t.Parallel()

		// reconcile.go concatenates a run's findings probe-then-parse before
		// deduplicating one entry per path, first-wins — so a path that both
		// fails to parse a title and, on a later scan, starts refusing to
		// probe at all should read as the probe refusal alone: the more
		// actionable of the two, and the reason this scenario pins.
		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Der Schuh des Manitu (2001).mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})

		// Renamed to a name naming.ParseMovie cannot build a title from — the
		// same unparseable name "a movie renamed to a name that no longer
		// parses is indexed and reported at once" above uses. ffprobe still
		// reads it, so this scan alone leaves it indexed and reported for
		// naming.ReasonNoTitle only — the starting state this scenario builds
		// its own case on top of.
		renameUnder(t, films, "Der Schuh des Manitu (2001).mp4", "- -.mp4")
		runScan(t, s, scanner.Request{})
		unparseable := mediaFileAt(t, db, roots[0].ID, "- -.mp4")

		if report := unmatchedFor(t, db, roots[0].ID); len(report) != 1 || report[0].Reason != naming.ReasonNoTitle {
			t.Fatalf("the root reports %v after the rename, want the one %q entry the sibling "+
				"scenario above already pins — this scenario starts from that same state",
				report, naming.ReasonNoTitle)
		}

		// The same, still-unparseable name now also refuses to probe at all.
		// Keyed on the fixture's original base name, not its current path:
		// the fake identifies a file by a marker written into its own bytes
		// at creation (see fixtureNameOffset), the same way #95 made the
		// real ffprobe read /dev/fd/3 rather than a path — a rename changes
		// neither. Its modification time has to move too, or the
		// incremental scan skips re-probing an unchanged file entirely —
		// the same reason the sibling opaque-refusal scenario above moves
		// it — and the fake would never be asked, leaving no probe finding
		// to take precedence over the parse finding this scenario means to
		// test.
		fake.refusesOpaquely(t, "Der Schuh des Manitu (2001).mp4")
		moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(films, "- -.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the modification time: %v", err)
		}

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q (%s), want %q — an unexplained refusal is not a "+
				"failed scan", status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 1, unmatched: 1})

		report := unmatchedFor(t, db, roots[0].ID)
		if len(report) != 1 || report[0].Path != "- -.mp4" {
			t.Fatalf("the root reports %v, want exactly one entry for the one file that both "+
				"fails to parse and now refuses to probe", report)
		}
		if report[0].Reason != scanner.ReasonProbeRefusalUnexplained {
			t.Errorf("UnmatchedFile.Reason = %q, want %q — the probe-side reason has to win "+
				"over the parser's own, superseded complaint, not add a second entry beside it",
				report[0].Reason, scanner.ReasonProbeRefusalUnexplained)
		}

		after := mediaFileAt(t, db, roots[0].ID, "- -.mp4")
		if after.ID != unparseable.ID {
			t.Errorf("the file is now %q, was %q — an unexplained refusal must not read as "+
				"the file having gone, even for a file naming could never title",
				after.ID, unparseable.ID)
		}
		if !equal(after.DurationSeconds, ptr(defaultDuration)) {
			t.Errorf("MediaFile.DurationSeconds = %s, want the %v the earlier probe read: a "+
				"probe ffprobe refused without explanation has nothing to overwrite it with",
				show(after.DurationSeconds), defaultDuration)
		}
	})

	t.Run("a series is stamped as changed when it gains or loses an episode", func(t *testing.T) {
		// Attributes checked: Series.UpdatedAt after an episode is added, after
		// one is removed, and after a rescan that changed nothing.
		t.Parallel()

		// The contract specifies Series.UpdatedAt as an aggregate — the last time
		// the series or any of its episodes changed — so that a client can tell a
		// series gained an episode without fetching it.
		db := openIndex(t)
		fake := newFFprobe(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Anfang.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		indexed := seriesNamed(t, db, roots[0].ID, "Dark")

		// Timestamps are stored to the second, so the clock has to move for any of
		// the three comparisons below to mean anything.
		time.Sleep(1100 * time.Millisecond)
		writeMedia(t, series, "Dark/Staffel 01/02 - Mehr davon.mp4", defaultFiller)
		runScan(t, s, scanner.Request{})

		afterAdd := seriesNamed(t, db, roots[0].ID, "Dark")
		if !afterAdd.UpdatedAt.After(indexed.UpdatedAt) {
			t.Errorf("Series.UpdatedAt = %v after an episode was added, want it later than %v — "+
				"a client polling for changes would never fetch the new episode",
				afterAdd.UpdatedAt, indexed.UpdatedAt)
		}

		time.Sleep(1100 * time.Millisecond)
		removeUnder(t, series, "Dark/Staffel 01/02 - Mehr davon.mp4")
		runScan(t, s, scanner.Request{})

		afterRemove := seriesNamed(t, db, roots[0].ID, "Dark")
		if !afterRemove.UpdatedAt.After(afterAdd.UpdatedAt) {
			t.Errorf("Series.UpdatedAt = %v after an episode was removed, want it later than "+
				"%v — the mapping is taken before the removal pass deletes the rows that carry "+
				"it, precisely so that this works", afterRemove.UpdatedAt, afterAdd.UpdatedAt)
		}

		time.Sleep(1100 * time.Millisecond)
		runScan(t, s, scanner.Request{})

		afterNoop := seriesNamed(t, db, roots[0].ID, "Dark")
		if !afterNoop.UpdatedAt.Equal(afterRemove.UpdatedAt) {
			t.Errorf("Series.UpdatedAt moved from %v to %v across a rescan that changed nothing "+
				"— a timestamp that moves every scan tells a client everything changed",
				afterRemove.UpdatedAt, afterNoop.UpdatedAt)
		}
	})
}

// TestEmptiedRoot covers scenarios 14 to 16, 27 and 28 in the file header: a
// root the walk finds nothing in, which on this deployment is far likelier to
// be a mount that has not come back than a library somebody emptied, and the
// flag that says otherwise — what it takes to arm, what it does not reach, and
// what it costs.
func TestEmptiedRoot(t *testing.T) {
	t.Parallel()

	t.Run("a root that walks to nothing is refused rather than emptied, and only allowEmptyRoot lets it through", func(t *testing.T) {
		// Attributes checked: Status.State, Status.Error, Counts.FilesRemoved,
		// the surviving media_file and movie rows, the surviving report entries,
		// that a second root in the same run is still reconciled, that a full
		// scan is refused just as an incremental one is, that allowEmptyRoot
		// lets the removal through for the root it names only, and the level,
		// message, library, file count and mount point of the warning it logs.
		t.Parallel()

		movies := writeTree(t, "Kalt ist der Abendhauch (2019).mp4", "Nachtblende.mp4")
		writeUnder(t, movies, "Beiwerk.jpg", []byte("\xff\xd8"))
		series := writeTree(t, "Dark/Staffel 01/01 - Gestern und heute.mp4")

		db := openIndex(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: movies},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		fake := newFFprobe(t)
		// The log is read back here rather than discarded: the warning below is
		// written just before the rows go, and once they have gone it is the
		// only record that they were ever there.
		s, recorder := recordingScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		indexed := mediaFileAt(t, db, roots[0].ID, "Kalt ist der Abendhauch (2019).mp4")

		// What a Home Assistant network-storage mount looks like when the NAS is
		// down: the directory is there and readable, and holds nothing.
		removeUnder(t, movies, "Kalt ist der Abendhauch (2019).mp4")
		removeUnder(t, movies, "Nachtblende.mp4")
		removeUnder(t, movies, "Beiwerk.jpg")

		refused := runScan(t, s, scanner.Request{})

		if refused.State != scanner.StateFailed {
			t.Errorf("Status.State = %q, want %q — a root that walks to nothing has to fail "+
				"loudly, because the alternative is deleting the household's whole library "+
				"every time a mount is slow to come back", refused.State, scanner.StateFailed)
		}
		if !strings.Contains(refused.Error, "Filme") {
			t.Errorf("Status.Error = %q, want it to name the Filme root — the operator has to "+
				"know which mount to go and look at", refused.Error)
		}
		if strings.Contains(refused.Error, movies) {
			t.Errorf("Status.Error = %q, want it to disclose no mount point — this string is "+
				"served to clients and the contract forbids an absolute path in one", refused.Error)
		}

		survived := mediaFileAt(t, db, roots[0].ID, "Kalt ist der Abendhauch (2019).mp4")
		if survived.ID != indexed.ID {
			t.Errorf("MediaFile.ID = %q after the refused scan, want %q — the row has to be "+
				"the one the first scan wrote, untouched", survived.ID, indexed.ID)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("Movies().List returned %d films after the refused scan, want 2 — the "+
				"refusal exists precisely so that neither of them is deleted", len(films))
		}
		if entries := unmatchedFor(t, db, roots[0].ID); len(entries) != 1 {
			t.Errorf("the Filme root has %d report entries after the refused scan, want 1 — a "+
				"root that was not reconciled must keep the previous scan's report rather "+
				"than a half-erased one", len(entries))
		}
		if refused.Counts != nil && refused.Counts.FilesRemoved != 0 {
			t.Errorf("Counts.FilesRemoved = %d, want 0 — nothing may be removed for a root the "+
				"scan refused to reconcile", refused.Counts.FilesRemoved)
		}

		// The other root is untouched by the first one's refusal, which is the
		// same judgement cmd/mediaserver makes about an unreachable mount at
		// startup: one bad root does not take the rest with it.
		if episodes := episodesOf(t, db, seriesUnder(t, db, roots[1].ID)[0].ID); len(episodes) != 1 {
			t.Errorf("the Serien root has %d episodes after the refused scan, want 1 — a root "+
				"that failed must not stop the roots after it", len(episodes))
		}

		// A full scan is not the escape hatch, and this is the whole of #65: full
		// means "re-probe the files that look unchanged", which is expensive,
		// safe and repeatable, and an operator asking for it after a parser
		// change was getting the irreversible removal below thrown in.
		full := runScan(t, s, scanner.Request{Full: true})

		if full.State != scanner.StateFailed {
			t.Errorf("Status.State = %q for a full scan of the emptied root, want %q — a "+
				"household that asks for a thorough scan while the NAS is down is asking to "+
				"re-read its files, not to lose them", full.State, scanner.StateFailed)
		}
		if survived := mediaFileAt(t, db, roots[0].ID, "Kalt ist der Abendhauch (2019).mp4"); survived.ID != indexed.ID {
			t.Errorf("MediaFile.ID = %q after the full scan, want %q — the row has to be the one "+
				"the first scan wrote, untouched", survived.ID, indexed.ID)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("Movies().List returned %d films after the full scan, want 2 — the two "+
				"meanings full used to carry are split precisely so that neither of them is "+
				"deleted by a request that only asked to re-probe", len(films))
		}
		if full.Counts != nil && full.Counts.FilesRemoved != 0 {
			t.Errorf("Counts.FilesRemoved = %d for the full scan, want 0 — nothing may be removed "+
				"for a root the scan refused to reconcile", full.Counts.FilesRemoved)
		}
		if warnings := recorder.warnings(t); len(warnings) != 0 {
			t.Errorf("the two refused scans logged %+v, want no warning — a warning about rows "+
				"being deleted, on a run that deleted none, is the line an operator reading a "+
				"log after an outage would act on", warnings)
		}

		// allowEmptyRoot, naming the root it applies to, is how an operator who
		// has stood in front of the mount says it really is empty. It names the
		// root because the handler refuses the unscoped form: during the outage
		// this guard exists for, every root walks to nothing at once.
		emptied := runScan(t, s, scanner.Request{
			AllowEmptyRoot: true,
			LibraryIDs:     []string{roots[0].ID},
		})

		if emptied.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q for an allowEmptyRoot scan of the emptied root, want %q "+
				"— allowEmptyRoot is the escape hatch, so it has to actually let the removal "+
				"through", emptied.State, scanner.StateCompleted)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 0 {
			t.Errorf("Movies().List returned %d films after the allowEmptyRoot scan, want 0 — a "+
				"root the operator confirmed is empty has to end up empty", len(films))
		}
		if entries := unmatchedFor(t, db, roots[0].ID); len(entries) != 0 {
			t.Errorf("the Filme root has %d report entries after the allowEmptyRoot scan, want 0 "+
				"— the previous scan's report describes files that are no longer there", len(entries))
		}
		// The flag is a permission for the root that walked to nothing, not an
		// instruction to empty roots that did not. This one was not even named
		// by the request, and its files are all still on disk.
		if episodes := episodesOf(t, db, seriesUnder(t, db, roots[1].ID)[0].ID); len(episodes) != 1 {
			t.Errorf("the Serien root has %d episodes after the allowEmptyRoot scan, want 1 — the "+
				"flag confirms the root the request named is empty and says nothing about any "+
				"other", len(episodes))
		}

		warnings := recorder.warnings(t)
		if len(warnings) != 1 {
			t.Fatalf("the allowEmptyRoot scan logged the warnings %+v, want exactly one — this is "+
				"the only record that the household's films were ever indexed, and it is "+
				"written at warning level because no later scan can put them back", warnings)
		}
		warning := warnings[0]
		if !strings.Contains(warning.Message, "emptying") {
			t.Errorf("the warning says %q, want it to say that a root is being emptied — an "+
				"operator searching a log after a library vanished has only the message to "+
				"search on", warning.Message)
		}
		if warning.Library != "Filme" {
			t.Errorf("the warning names the library %q, want %q — an operator has to know which "+
				"of the configured roots was emptied", warning.Library, "Filme")
		}
		if warning.Files != 2 {
			t.Errorf("the warning counts %d files, want the 2 indexed rows it was about to "+
				"delete — the count is what tells an operator whether a mount came back "+
				"half-populated", warning.Files)
		}
		if strings.Contains(warning.Raw, movies) {
			t.Errorf("the warning is %s, want it to disclose no mount point: no message this "+
				"package produces carries an absolute filesystem path", warning.Raw)
		}
	})

	t.Run("the emptying warning counts only the live rows it is about to remove, not those already tombstoned (#564)", func(t *testing.T) {
		// Attributes checked: Counts of the run that tombstones one film, that
		// no warning is logged before the allowEmptyRoot run, and the message,
		// library and file count of the one warning that run logs.
		t.Parallel()

		// A tombstoned row stays in media_file for mediaFileReapAfter, so a root
		// an operator empties within that window still carries rows that an
		// earlier scan already removed. The warning's count is read as "this
		// many titles are about to go", and those rows are not about to go:
		// they went last time.
		names := []string{
			"Kalt ist der Abendhauch (2019).mp4",
			"Nachtblende.mp4",
			"Wer früher stirbt ist länger tot (2006).mp4",
		}
		movies := writeTree(t, names...)

		db := openIndex(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: movies})
		s, recorder := recordingScanner(t, db, newFFprobe(t))

		runScan(t, s, scanner.Request{})

		removeUnder(t, movies, names[0])
		tombstoned := runScan(t, s, scanner.Request{})
		checkCounts(t, tombstoned.Counts, counts{seen: 2, removed: 1})
		if warnings := recorder.warnings(t); len(warnings) != 0 {
			t.Fatalf("the scans before the allowEmptyRoot run logged %+v, want no warning — a "+
				"warning already here would be miscounted below as the emptying one", warnings)
		}

		removeUnder(t, movies, names[1])
		removeUnder(t, movies, names[2])
		emptied := runScan(t, s, scanner.Request{
			AllowEmptyRoot: true,
			LibraryIDs:     []string{roots[0].ID},
		})
		if emptied.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q for the allowEmptyRoot scan, want %q — the warning below "+
				"is only written on the way to a removal that goes through",
				emptied.State, scanner.StateCompleted)
		}

		warnings := recorder.warnings(t)
		if len(warnings) != 1 {
			t.Fatalf("the allowEmptyRoot scan logged the warnings %+v, want exactly one", warnings)
		}
		warning := warnings[0]
		if !strings.Contains(warning.Message, "emptying") {
			t.Errorf("the warning says %q, want it to say that a root is being emptied",
				warning.Message)
		}
		if warning.Library != "Filme" {
			t.Errorf("the warning names the library %q, want %q", warning.Library, "Filme")
		}
		if warning.Files != 2 {
			t.Errorf("the warning counts %d files, want the 2 live rows this run is about to "+
				"tombstone — the row an earlier scan already removed is still in the index for "+
				"its retention window, but counting it tells an operator a title vanished now "+
				"that vanished a scan ago", warning.Files)
		}
	})

	t.Run("the emptying warning leaves out the rows a skipped subtree protects (#564)", func(t *testing.T) {
		// Attributes checked: Status.State and Counts of the allowEmptyRoot
		// run, that the row under the skipped subtree is still live and its
		// RelativePath, the number of warnings that say a root is being
		// emptied, and that one warning's library and file count.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// The other half of what the count leaves out. A row under a subtree
		// the walk could not read is not about to go: removeVanished leaves it
		// standing, so counting it would tell an operator a title is being
		// removed that this run keeps.
		names := []string{
			"Kalt ist der Abendhauch (2019).mp4",
			"Nachtblende.mp4",
			"Archiv/Das Boot (1981).mp4",
		}
		movies := writeTree(t, names...)

		db := openIndex(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: movies})
		s, recorder := recordingScanner(t, db, newFFprobe(t))

		runScan(t, s, scanner.Request{})
		shielded := mediaFileAt(t, db, roots[0].ID, names[2])

		makeUnreadableDir(t, filepath.Join(movies, "Archiv"))
		removeUnder(t, movies, names[0])
		removeUnder(t, movies, names[1])
		emptied := runScan(t, s, scanner.Request{
			AllowEmptyRoot: true,
			LibraryIDs:     []string{roots[0].ID},
		})
		if emptied.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s) for the allowEmptyRoot scan, want %q — the warning "+
				"below is only written on the way to a removal that goes through",
				emptied.State, emptied.Error, scanner.StateCompleted)
		}
		checkCounts(t, emptied.Counts, counts{seen: 0, removed: 2, unmatched: 1})
		// The premise of the count: the shielded row really is kept by this run.
		if got := liveFileID(t, db, shielded.ID); got.RelativePath != shielded.RelativePath {
			t.Errorf("the shielded row's RelativePath = %q, want %q", got.RelativePath,
				shielded.RelativePath)
		}

		// The walk also warns about the skipped subtree, so the emptying
		// warning is picked out by its message rather than by position.
		var emptying []logRecord
		for _, record := range recorder.warnings(t) {
			if strings.Contains(record.Message, "emptying") {
				emptying = append(emptying, record)
			}
		}
		if len(emptying) != 1 {
			t.Fatalf("the allowEmptyRoot scan logged the emptying warnings %+v, want exactly one",
				emptying)
		}
		if emptying[0].Library != "Filme" {
			t.Errorf("the warning names the library %q, want %q", emptying[0].Library, "Filme")
		}
		if emptying[0].Files != 2 {
			t.Errorf("the warning counts %d files, want the 2 live rows this run is about to "+
				"tombstone — the row under the unreadable subtree is kept by removeVanished, so "+
				"counting it tells an operator a title is going that this run leaves standing",
				emptying[0].Files)
		}
	})

	t.Run("allowEmptyRoot changes nothing about a root that still has its files", func(t *testing.T) {
		// Attributes checked: the five counters, the paths the fake ffprobe was
		// asked about after the first scan, and every MediaFile.ID and Movie.ID.
		t.Parallel()

		// The other half of the split: allowEmptyRoot is a permission to delete
		// rows for a root that walked to nothing, and nothing else. In
		// particular it is not the thorough scan — that is Full — so a root the
		// walk found its files under is reconciled exactly as an ordinary
		// request would reconcile it, down to not forking ffprobe once.
		names := []string{
			"Kalt ist der Abendhauch (2019).mp4",
			"Nachtblende.mp4",
			"Wer früher stirbt ist länger tot (2006).mp4",
		}

		db := openIndex(t)
		fake := newFFprobe(t)
		movies := writeTree(t, names...)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: movies})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		if len(firstProbes) != len(names) {
			t.Fatalf("the first scan probed %d files, want the %d it indexed",
				len(firstProbes), len(names))
		}

		indexed := make(map[string]library.MediaFile, len(names))
		for _, name := range names {
			indexed[name] = mediaFileAt(t, db, roots[0].ID, name)
		}
		filmsBefore := moviesUnder(t, db, roots[0].ID)

		// The tree is untouched between the two runs, which is what makes every
		// assertion below one about the flag rather than about the library.
		status := runScan(t, s, scanner.Request{
			AllowEmptyRoot: true,
			LibraryIDs:     []string{roots[0].ID},
		})
		checkCounts(t, status.Counts, counts{seen: len(names)})

		if reprobed := probesAfter(t, fake, firstProbes); len(reprobed) != 0 {
			t.Errorf("allowEmptyRoot re-probed %v, want nothing — a household that confirms one "+
				"empty mount must not pay for a full re-read of every other file it owns, "+
				"over the network", reprobed)
		}
		for _, name := range names {
			if after := mediaFileAt(t, db, roots[0].ID, name); after.ID != indexed[name].ID {
				t.Errorf("MediaFile{%s}.ID = %q, was %q — a re-minted identifier strands the "+
					"progress rows that pointed at the old one", name, after.ID, indexed[name].ID)
			}
		}
		filmsAfter := moviesUnder(t, db, roots[0].ID)
		if len(filmsAfter) != len(filmsBefore) {
			t.Fatalf("the root holds %d films after the allowEmptyRoot scan, want the %d it "+
				"already had", len(filmsAfter), len(filmsBefore))
		}
		for i, film := range filmsAfter {
			if film.ID != filmsBefore[i].ID {
				t.Errorf("the film %q is now %q, was %q — the tile the household opens has to be "+
					"the same one it was before the scan", film.Title, film.ID, filmsBefore[i].ID)
			}
		}
	})

	t.Run("allowEmptyRoot naming no library is refused before anything is walked", func(t *testing.T) {
		// Attributes checked: the error Start returns, Status.State afterwards,
		// and that every movie row of an emptied root survives.
		t.Parallel()

		// Empty LibraryIDs means every configured root, and the outage this
		// guard exists for is the one where every root walks to nothing at once
		// — so the unscoped form is the single request that can empty the whole
		// index. internal/api refuses it too, and this asserts the package that
		// does the deleting does not lean on that: a second caller of Start must
		// not be able to lose the rule by not knowing it is there.
		movies := writeTree(t, "Kalt ist der Abendhauch (2019).mp4", "Nachtblende.mp4")

		db := openIndex(t)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: movies})
		s := newScanner(t, db, newFFprobe(t))

		runScan(t, s, scanner.Request{})
		removeUnder(t, movies, "Kalt ist der Abendhauch (2019).mp4")
		removeUnder(t, movies, "Nachtblende.mp4")

		_, err := s.Start(t.Context(), scanner.Request{AllowEmptyRoot: true})
		if !errors.Is(err, scanner.ErrUnscopedEmptyRoot) {
			t.Fatalf("Start() = %v, want ErrUnscopedEmptyRoot — the one request that can empty "+
				"every root at once has to be refused by the package that empties them, not "+
				"only by the handler in front of it", err)
		}
		if state := s.Status().State; state == scanner.StateRunning {
			t.Errorf("Status.State = %q after the refusal, want no run at all — a request "+
				"refused on its own terms must not have started one", state)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 2 {
			t.Errorf("Movies().List returned %d films after the refusal, want 2 — the root "+
				"walked to nothing, so a request that got past this guard would have deleted "+
				"both", len(films))
		}
	})
}
