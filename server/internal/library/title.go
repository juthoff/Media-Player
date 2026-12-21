package library

import "time"

// NumberingMode is how the episode numbers in one season folder are to be read.
// It is resolved per season folder rather than per file, because a folder is
// numbered one way or the other: the numbers inside it are read together, and a
// single file is never evidence of a second convention.
type NumberingMode string

const (
	// NumberingSeasonRelative means an episode number restarts at 1 in each
	// season, which is the ordinary case.
	NumberingSeasonRelative NumberingMode = "season-relative"
	// NumberingAbsolute means episode numbers continue across seasons, so the
	// number on the file is an absolute one and the season-relative number has
	// to be derived from it.
	NumberingAbsolute NumberingMode = "absolute"
	// NumberingAmbiguous means the folder's numbers fit neither reading: too
	// high to be counting from the start of their own season, but not high
	// enough to be continuing from the previous one. A season numbered from 05
	// after a season that reached 63 is the shape of it, and so is any such
	// folder with no previous season to continue from at all.
	//
	// It is a resolved value rather than a failure — the season is indexed with
	// its numbers as written, rather than guessed at. A scan's report counts how
	// many seasons came back ambiguous but has nowhere to name them; this value
	// itself is read per season through the contract's getSeries operation. A
	// series root's config can force a named series or season away from this
	// value — see config.Library.NumberingOverrides.
	NumberingAmbiguous NumberingMode = "ambiguous"
)

// Overridable reports whether m is a mode an operator may force on a series or
// a season. It excludes NumberingAmbiguous, which is a detection result rather
// than something meaningful to configure, and the empty string, which each
// caller checks for separately because its meaning is the caller's: no
// override on a series-wide entry, and on a per-season one either a mistake
// (config.Validate) or a request for detection (scanner.New).
//
// The rule lives here so that it is stated once. internal/config applies it to
// a configuration file and internal/scanner applies it again to its own
// Options, because an Options value can be built without ever going through
// config.Validate (#307) — and neither of those packages imports the other, so
// each used to carry its own copy, kept equal by hand. This package imports
// nothing internal, so both can ask it instead (#1464).
func (m NumberingMode) Overridable() bool {
	return m == NumberingSeasonRelative || m == NumberingAbsolute
}

// Movie is a film: one media file, standing on its own under a movie root.
type Movie struct {
	// ID is the opaque identifier the API exposes.
	ID string
	// LibraryID is the root this film was found under.
	LibraryID string
	// MediaFileID is the file it plays from. A movie without a file cannot
	// exist, and deleting the file's row deletes the movie with it.
	//
	// A scan that stops finding the file no longer does that, though (#98): it
	// tombstones the file's row rather than deleting it, and the cascade only
	// fires on a real DELETE, so this row and its ID survive the file's
	// absence — hidden from every read path meanwhile, so that the progress
	// recorded against this identifier is still joinable if the file comes
	// back. The delete lands only once MediaFileRepo.ReapTombstoned takes the
	// file, a retention window later.
	MediaFileID string
	// Title is the display title: the file's own title tag when it carries one
	// that renders, the title parsed from the filename otherwise.
	Title string
	// Year is the release year: the file's date tag's year when it carries
	// one, the filename's bracketed year otherwise, nil when neither does.
	Year *int
	// DurationSeconds is the runtime, repeated from the probed media details so
	// that a list page can render without a second query per row.
	DurationSeconds *float64
	// ImageID is the cached thumbnail, absent until a scan has generated one.
	// It stays the film's frame whether or not the film has a poster (ADR
	// 0047).
	ImageID *string
	// PosterID is the film's portrait picture, composed from its poster file:
	// <video name>-poster beside it, else poster, folder or cover in a folder
	// that holds no other film (ADR 0047). Nil for a film no poster reaches.
	PosterID *string
	// Description is the plot text the film's own synopsis tag carried on the
	// last scan, or failing that its .nfo sidecar's. Nil when there was
	// neither, or when both have since gone: the file and the sidecar beside
	// it are the source of truth, so a scan that no longer finds either clears
	// this rather than carrying the stale text forward.
	Description *string
	// Genres are the film's genres in the order its source lists them: its
	// own ©gen tag when that names any, its .nfo sidecar's <genre> elements
	// otherwise, split by naming.SplitGenres. Nil when neither names one, on
	// the same source-of-truth terms as Description; never an empty slice, so
	// a scan's unchanged-row check compares like with like.
	Genres []string
	// AddedAt is when the scanner first indexed this film.
	AddedAt time.Time
	// UpdatedAt is when the index entry last changed, because the file was
	// replaced or re-probed.
	UpdatedAt time.Time
}

// Series is a folder of seasons under a series root.
type Series struct {
	// ID is the opaque identifier the API exposes.
	ID string
	// LibraryID is the root this series was found under.
	LibraryID string
	// FolderName is the directory name below the root. It is the series'
	// natural key — a series is its folder — and is kept separate from Title so
	// that a parsed or overridden title can change without moving anything.
	FolderName string
	// Title is the display title: the show name most of its episodes embed
	// when any carries one, the title parsed from the folder name otherwise.
	Title string
	// Year is the first-broadcast year, when the folder name carried one.
	Year *int
	// ImageID is the cached thumbnail, absent until a scan has generated one.
	ImageID *string
	// PosterID is the series' portrait picture, composed from the poster file
	// its ImageID's cover came from: its own, else its first season's (ADR
	// 0046). Nil for a series no poster reaches, whose ImageID is then an
	// episode frame, and for one whose portrait has not been composed yet.
	PosterID *string
	// Description is the plot text the series folder's tvshow.nfo carried on
	// the last scan. Nil when there was none — see Movie.Description.
	Description *string
	// Genres are the genres a client sees: those of the series' episodes rolled
	// up by RollupGenres, over only the episodes whose file is not tombstoned,
	// and FolderGenres instead when none of those episodes carries any — never
	// the two merged (ADR 0024). Resolved when the series is read through
	// SeriesRepo.Get or List and never stored as such: SeriesRepo.Upsert ignores
	// it, and the scanner's own ListIncludingTombstoned snapshot leaves it nil,
	// comparing FolderGenres instead. Nil when neither names one.
	Genres []string
	// FolderGenres are the <genre> elements the series folder's tvshow.nfo
	// carried on the last scan, split by naming.SplitGenres, in the order
	// written. Stored, and written by the scanner beside Description; Genres
	// falls back to them. Nil, never empty, when there were none — and always
	// nil for a series keyed by its show tag (ADR 0022), which has no folder.
	FolderGenres []string
	// AddedAt is when the scanner first indexed this series.
	AddedAt time.Time
	// NewestEpisodeAddedAt is when the scanner first indexed the series' newest
	// episode — the latest AddedAt among its episodes whose file is not
	// tombstoned, the same episodes EpisodeCount counts — and AddedAt for a
	// series with no such episode. It is what the contract serves as a series'
	// addedAt, so a series that gains an episode moves up a list ordered by
	// arrival as a newly added film does (#1313). Read at query time, like the
	// counts, and never written: SeriesRepo.Upsert ignores it.
	NewestEpisodeAddedAt time.Time
	// UpdatedAt is when the series or any of its episodes last changed in the
	// index. The contract specifies it as that aggregate rather than as a row
	// timestamp, so a client can tell that a series gained an episode without
	// fetching it.
	//
	// The storage layer stamps it when the series row itself is written, and
	// the scanner moves it through SeriesRepo.Touch when one of the series'
	// episodes changed without the series row being rewritten.
	UpdatedAt time.Time
	// SeasonCount is how many seasons this series has. It is counted at read
	// time rather than stored: a stored counter has to be corrected on every
	// scanner path that adds, removes or re-parents an episode.
	SeasonCount int
	// EpisodeCount is how many episodes this series has, counted at read time
	// for the same reason as SeasonCount. Counts only an episode whose media
	// file is not currently tombstoned — one whose file has vanished is not
	// offered for playback, so it does not count as an episode a household
	// can watch (#98).
	EpisodeCount int
}

// Season is one numbered season inside a series: a season folder, or a season
// only its episodes' embedded season tags name.
type Season struct {
	// ID is the opaque identifier the API exposes.
	ID string
	// SeriesID is the series this season belongs to.
	SeriesID string
	// Number is the season number, read from the season folder's name or from
	// the embedded season tag of the files placed in it. Nothing in a filename
	// overrides a folder's number; a file's season tag does, for that file.
	Number int
	// FolderName is the directory name below the series folder. Empty for a
	// season no folder claims.
	FolderName string
	// Title is whatever the folder name carried beyond the number. Nil when it
	// carried nothing else, and for a season with no folder.
	Title *string
	// NumberingMode is how this folder's episode numbers are read. Every season
	// has a resolved mode; ambiguous is a value, not an absence.
	NumberingMode NumberingMode
	// Description is the plot text the season folder's season.nfo carried on
	// the last scan. Nil when there was none — see Movie.Description.
	Description *string
	// ImageID is the season's own cover, composed from a poster file in the
	// library (ADR 0043). Nil when the season has no poster, which is most
	// seasons: a listing then borrows a frame for it (ADR 0041).
	ImageID *string
	// PosterID is the portrait picture composed from the same poster file as
	// ImageID's cover (ADR 0046). Nil when the season has no poster.
	PosterID *string
	// EpisodeCount is how many episodes this season has, counted at read
	// time. Counts only an episode whose media file is not currently
	// tombstoned — see Series.EpisodeCount's own doc for why.
	EpisodeCount int
	// AddedAt is when the scanner first indexed this season.
	AddedAt time.Time
	// UpdatedAt is when the season row last changed.
	UpdatedAt time.Time
}

// Episode is one media file inside a season folder.
type Episode struct {
	// ID is the opaque identifier the API exposes.
	ID string
	// SeriesID is the series this episode belongs to. It is carried alongside
	// SeasonID rather than reached through it, so that ordering a whole series
	// by season and episode number is a single-table index scan and so that
	// fetching one episode on its own can answer without a join. It must be the
	// series SeasonID belongs to: the index refuses any other value with
	// storage.ErrConflict rather than store an episode the by-series listings
	// would file under the wrong title.
	SeriesID string
	// SeasonID is the season this episode belongs to.
	SeasonID string
	// MediaFileID is the file it plays from. Deleting the file's row deletes
	// the episode with it; a scan that merely stops finding the file does not,
	// for the reason Movie.MediaFileID sets out. This row outliving a
	// tombstoned file is also what keeps the season's (SeasonNumber,
	// EpisodeNumber) slot occupied meanwhile — see ADR 0011's Consequences —
	// until a file a complete walk found present claims that slot, at which
	// point the scan reaps the tombstoned file early and this row goes with it
	// (ADR 0013).
	MediaFileID string
	// SeasonNumber is the number of the containing season, denormalised for the
	// same reasons as SeriesID.
	SeasonNumber int
	// EpisodeNumber is the resolved episode number, always season-relative,
	// whichever way the folder itself was numbered.
	EpisodeNumber int
	// AbsoluteNumber is the number as written on the file, kept when the file's
	// folder was numbered absolutely as the row was written, and nil otherwise
	// — always nil for an episode numbered by its embedded episode tag, which
	// is season-relative by definition.
	// It normally matches the season's NumberingMode, but a season row a
	// winning folder relabelled keeps the losing folder's rows, so a
	// season-relative season can hold episodes that carry one.
	AbsoluteNumber *int
	// Title is the display title: the file's own title tag when it carries one
	// that renders, the title parsed from the filename otherwise.
	Title string
	// DurationSeconds is the runtime, repeated from the probed media details so
	// a season listing needs no extra query per episode.
	DurationSeconds *float64
	// ImageID is the cached thumbnail, absent until a scan has generated one.
	ImageID *string
	// Description is the plot text the episode's own synopsis tag carried on
	// the last scan, or failing that its .nfo sidecar's. Nil when there was
	// neither — see Movie.Description.
	Description *string
	// Genres are the episode's genres, from its own ©gen tag or failing that
	// its .nfo sidecar — see Movie.Genres.
	Genres []string
	// AddedAt is when the scanner first indexed this episode.
	AddedAt time.Time
	// UpdatedAt is when the index entry last changed.
	UpdatedAt time.Time
}
