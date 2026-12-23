// Tests for what a scan does with a season's and a series' poster file: which
// image files it recognises as one, the cover it composes from each and caches
// beside the frames, the season and series rows that name that cover, a
// season's fall back to its series' poster, and what a rescan, a changed, a
// removed, a refused or an unreadable poster does to it (ADR 0043, #75, #86).
//
// Every scenario runs a real scan over a real tree and reads the result back
// through the repositories and the cache directory, for the reasons
// thumbnail_test.go gives. The fake ffmpeg there stands in for the
// composition: it prints its canned JPEG for a poster as it does for a frame,
// so a cover cached under a season's identifier is recognisable by its bytes,
// and its log is what says whether a rescan ran ffmpeg for a poster at all.
// Each JPEG poster carries its own fixture name in a comment segment placed
// where the fake reads one (see namedPosterJPEG), so that log names the poster
// rather than whatever bytes an encoder put there. Scenario 13 alone runs the
// real ffmpeg, and skips without one, to show the cached cover is a 640x360
// JPEG.
//
// Package scanner_test: see scanner_test.go. posterFor, the rule that says
// which paths are posters, is unexported and tabled in
// poster_internal_test.go.
//
// Scenarios:
//  1. a season's own poster and a numbered one beside the season folders
//     become those seasons' covers, and a season without one has none —
//     checks: Status.State, Season.ImageID of each of three seasons against
//     library.ImageID recomputed under media.PosterRecipe from the poster's
//     path, size and modification time, the bytes cached under each, and the
//     root's unmatched_file rows
//  2. a season folder's own poster wins over the numbered one beside it —
//     checks: Season.ImageID against the folder poster's identifier and not
//     the numbered one's, and the root's unmatched_file rows
//  3. the specials' posters and a PNG work like a JPEG — checks:
//     Season.ImageID of season 0 for season-specials-poster.png and for
//     season00-poster.jpg, of season 1 for a poster.png, and the bytes cached
//     under each
//  4. the names are matched without regard to case — checks: Season.ImageID
//     of the season with Poster.JPG and of the season with
//     Season02-Poster.Jpeg, and the root's unmatched_file rows
//  5. every image file that is not a season's, a series' or (since #109) a
//     film's poster is still reported, and such a poster is not, under any of
//     the names poster, folder and cover and <stem>-poster, in a movie root
//     and (since #113) in a series root, at any depth there — checks: every
//     unmatched_file row of a series root and of a movie root by Path and
//     Reason, Counts.Unmatched, and that a dot-named poster is in neither
//     report
//  6. a rescan of an untouched library composes no cover again and rewrites
//     no season — checks: the lines the fake ffmpeg's log gained, every cache
//     file's name, size and modification time, each season row by
//     sameSeasonRow and its ImageID, and the rescan's Counts
//  7. a poster whose size or modification time changed gets a new cover and
//     the season moves to it, and the old cover is swept — checks, for a
//     rewrite to another size and for a touch that moves only the time:
//     Season.ImageID against the first scan's and against the recomputed
//     identifier, which poster ffmpeg was run for on the rescan, the bytes
//     cached under the new identifier, and that nothing is cached under the
//     old one after that rescan
//  8. a removed poster takes its cover with it, a later clean scan sweeps that
//     cover, and a cover a season still names stays — checks: Season.ImageID
//     of both seasons after the scan that finds the poster gone, and the
//     presence of each cover in the cache after a further clean scan
//  9. a poster no season claims is never composed and never reported — checks,
//     for season09-poster.jpg in a series with no season 9 and for poster.jpg
//     in an Extras folder that holds no episode: which files the fake ffmpeg
//     was run for, that nothing is cached under either poster's identifier,
//     the ImageID of every season, and the root's unmatched_file rows
//  10. a poster refused for its content leaves the season with no cover, and
//     fails nothing — checks, for a file that is not an image and for one
//     larger than media.MaxPosterBytes, each replacing a poster that had
//     given the season a cover: Status.State, Season.ImageID, which posters
//     ffmpeg was run for on the rescan, that nothing is cached under the
//     refused poster's identifier, and the root's unmatched_file rows
//  11. a poster that cannot be read keeps the cover the season has — checks:
//     Status.State, Season.ImageID against the first scan's, that the earlier
//     cover is still cached, and that nothing is cached under the unreadable
//     poster's identifier
//  12. a scan with no ffmpeg composes nothing and reports no poster, and keeps
//     the cover of a season whose poster is still there: it knows its
//     posters and cannot compose them, and keeping is what loses nothing —
//     checks: Status.State, Season.ImageID for a first scan with no
//     thumbnailer and for one following a scan with a thumbnailer, and the
//     root's unmatched_file rows
//  13. the Continue watching card of an episode in a postered season carries
//     the composed cover, a 640x360 JPEG (real ffmpeg) — checks:
//     ContinueWatchingItem.SeasonImageID against the recomputed identifier,
//     and that the bytes cached under it decode as a JPEG of 640x360
//  14. the work a scan does for posters is bounded by the seasons it writes —
//     checks, for one real season beside 199 planted numbered posters
//     (season0002 to season0200): which files the fake ffmpeg was run for on
//     the first scan and on a rescan, that nothing is cached under any planted
//     poster's identifier, the season's ImageID, and the root's unmatched_file
//     rows; and, for a season whose poster ffmpeg refuses, which files it was
//     run for on each of two scans (the refused poster once per scan) and the
//     season's ImageID after each
//  15. a season folder's poster that is refused does not fall back to the
//     numbered poster for the same season — checks: Season.ImageID, which
//     files the fake ffmpeg was run for, that nothing is cached under the
//     numbered poster's identifier, and the root's unmatched_file rows
//  16. of two files claiming one season's poster, the first in path order
//     wins, on every scan — checks, for poster.jpeg beside poster.jpg in a
//     season folder and for season01-poster.jpg beside season1-poster.jpg:
//     Season.ImageID after each of two scans, which files the fake ffmpeg was
//     run for on each, that nothing is cached under the other file's
//     identifier, and the root's unmatched_file rows
//  17. a season with no folder, placed by its episode's embedded tags alone,
//     takes the numbered poster, and the folder its episode sits in lends it
//     none — checks: the series' seasons by Number and FolderName, the
//     season's ImageID, which files the fake ffmpeg was run for, that nothing
//     is cached under the folder poster's identifier, and the root's
//     unmatched_file rows
//  18. a season folder's folder.jpg or cover.jpg is its cover as poster.jpg
//     is, and of several, poster beats folder beats cover whatever the path
//     order — checks, for each name alone and for each contest:
//     Season.ImageID, which files the fake ffmpeg was run for, that nothing
//     is cached under a losing file's identifier, and the root's
//     unmatched_file rows
//  19. a series' own poster.jpg, folder.jpg or cover.jpg becomes the series'
//     image, and of several, poster beats folder beats cover — checks, for
//     each name alone and for each contest: Series.ImageID as listed and as
//     read by id, against the recomputed identifier, the bytes cached under
//     it, which files the fake ffmpeg was run for, that nothing is cached
//     under a losing file's identifier, and the root's unmatched_file rows
//  20. a rescan of an untouched library composes the series' cover no more
//     and writes neither the series nor its seasons — checks: the lines the
//     fake ffmpeg's log gained, the series row's ImageID and UpdatedAt, each
//     season row by sameSeasonRow and its ImageID, and the rescan's Counts
//  21. a series with no poster carries its earliest episode's frame, and its
//     seasons no cover — checks: Series.ImageID against the episode's frame
//     identifier, and Season.ImageID
//  22. a removed series poster returns the series to the episode frame and
//     clears the cover its seasons borrowed, and a later clean scan sweeps
//     the cover — checks: Series.ImageID and Season.ImageID after the scan
//     that finds the poster gone, and the cover's presence in the cache
//     after a further clean scan
//  23. a series poster refused for its content gives the series the episode
//     frame and its seasons no cover, and fails nothing — checks, for a file
//     that is not an image and one larger than media.MaxPosterBytes, each
//     replacing a poster that had given the series a cover, and for a poster
//     refused from the first scan: Status.State, Series.ImageID against the
//     episode's frame, Season.ImageID, which posters ffmpeg was run for, that
//     nothing is cached under the refused poster's identifier, and the
//     root's unmatched_file rows
//  24. a series poster that cannot be read keeps the cover the series and its
//     seasons have — checks: Status.State, Series.ImageID and Season.ImageID
//     against the first scan's cover, that the cover is still cached, and
//     that nothing is cached under the unreadable poster's identifier
//  25. a scan with no ffmpeg reports no series poster, and keeps the image of
//     a series whose poster is still there, as scenario 12 keeps a season's —
//     checks: Status.State, Series.ImageID for a first scan with no
//     thumbnailer and for one following a scan with a thumbnailer,
//     Season.ImageID after the latter, and the root's unmatched_file rows
//  26. a series poster whose size or modification time changed gets a new
//     cover and the series and its seasons move to it, and the old cover is
//     swept — checks, for a rewrite to another size and for a touch:
//     Series.ImageID and Season.ImageID against the recomputed identifier,
//     which posters ffmpeg was run for on the rescan (the changed one, once),
//     and that nothing is cached under the old identifier
//  27. a season with no poster of its own takes the series' cover, after its
//     folder's and its numbered poster, and the series' poster is composed
//     once however many seasons share it — checks: Season.ImageID of four
//     seasons (own folder poster, none, numbered poster, none) against the
//     recomputed identifiers and against Series.ImageID, and which files the
//     fake ffmpeg was run for
//  28. the Continue watching card of an episode in a season with no poster of
//     its own carries the series' cover — checks:
//     ContinueWatchingItem.SeasonImageID against the series poster's
//     recomputed identifier and Series.ImageID
//  29. the work a scan does for posters is still bounded by the seasons and
//     series it writes, with a series poster present — checks, for one real
//     season with no poster of its own beside 199 planted numbered posters:
//     which files the fake ffmpeg was run for on the first scan and on a
//     rescan, that nothing is cached under any planted poster's identifier,
//     Series.ImageID, Season.ImageID, and the root's unmatched_file rows
//  30. a scan with no ffmpeg still sees a removed series poster go: the series
//     returns to its episode frame and its seasons lose the cover they
//     borrowed, while another series in the root, whose poster is there,
//     keeps its cover — checks, after a scan with a thumbnailer and the
//     poster's removal: Series.ImageID of both series and Season.ImageID of
//     each one's season after a scan with no thumbnailer
//  31. a scan with no ffmpeg moves a series with no poster off the frame of an
//     episode that has left, onto the stored frame of the one that remains,
//     though another series in the root has a poster the scan cannot compose
//     — checks, after a scan with a thumbnailer and the earliest episode's
//     removal: Series.ImageID of both series after a scan with no
//     thumbnailer, against the remaining episode's frame and not the removed
//     one's
//  32. a scan logs one summary of what it made of a root's posters, and a
//     rescan of the untouched library finds the cover in the cache — checks,
//     for a series with its own poster.jpg and two seasons with none, after
//     each of two scans: the number of records whose msg is
//     posterSummaryMessage, the new one's level, and its library, composed,
//     cached, refused, kept, series and seasons attributes (seasons on the
//     first scan only)
//  33. a root with no poster logs no summary, and a movie root whose film has a
//     poster does, as a series root does (since #109) — checks, for one scan
//     of a postered series root, a series root with none and a movie root with
//     poster.jpg in a film's folder: the libraries the summary records name
//  34. a refused series poster is counted as refused, and gives the series no
//     cover — checks: the summary's level and its library, composed, refused
//     and series attributes
//  35. a series with no poster of its own takes the cover of its first season
//     that has a poster: seasons in ascending number, the specials last, and
//     for each its folder's poster, then the series folder's numbered one —
//     checks, for a poster in Season 1, posters in Season 1 and Season 2, in
//     Season 2 and Season 10 (which sorts first by path), in Season 2 alone,
//     in the specials and season 1, in the specials alone, season01-poster.jpg
//     alone, and season 1's numbered poster beside season 2's folder poster
//     (which sorts first by path): Series.ImageID as listed and as read by id
//     against the winning poster's recomputed identifier and against the
//     ImageID that season's row carries, and not the episode frame. The
//     series' own poster beating every season's is scenario 27's
//  36. a season poster that is refused, as the first one found, leaves the
//     series on its episode frame and does not fall through to a later
//     season's — checks, for a poster that had given the series its cover and
//     is rewritten as something not an image, and for one refused from the
//     first scan: Status.State, and Series.ImageID against the episode's
//     frame and not the later season's cover
//  37. a rescan of an untouched library writes no series row whose image is a
//     season's cover, and the summary counts the series — checks:
//     Series.ImageID and UpdatedAt across the rescan, the rescan's Counts, and
//     the series attribute of the posterSummaryMessage record of each scan
//  38. a removed season poster returns the series to its episode frame —
//     checks: Series.ImageID against the season's cover after the first scan
//     and against the episode's frame after the scan that finds the poster
//     gone
//
// The portrait poster (#86): from the same poster file a scan also composes a
// 480x720 portrait under media.PortraitPosterRecipe, which the season and
// series rows name as PosterID beside the 16:9 cover they name as ImageID.
// TestPortraitPosters:
//  39. a season folder's poster gives the season a cover and a portrait —
//     checks: Season.ImageID against the identifier recomputed under
//     media.PosterRecipe, Season.PosterID against the one recomputed under
//     media.PortraitPosterRecipe, that the two differ, and that a file is
//     cached under each
//  40. the cached portrait is a 480x720 JPEG (real ffmpeg) — checks: that the
//     bytes cached under Season.PosterID decode as a JPEG of 480x720
//  41. a series takes its portrait as it takes its cover — checks, for a
//     series with no poster of its own and a poster in Season 2 only:
//     Series.PosterID as listed and by id against season 2's PosterID and the
//     recomputed identifier; and for a series with its own poster.jpg beside
//     Staffel 01/poster.jpg and a Staffel 02 with none: Series.PosterID and
//     season 2's PosterID against the series poster's portrait, and season
//     1's against its own
//  42. a series or season no poster reaches has no portrait, and removing the
//     poster clears it — checks: Series.PosterID and Season.PosterID for a
//     series with no poster; and, after a scan that finds a season's only
//     poster gone, that season's and its series' PosterID
//  43. an unchanged rescan composes nothing and leaves both pictures —
//     checks: the lines the fake ffmpeg's log gained, and the series' and the
//     season's ImageID and PosterID across the rescan
//  44. the sweep keeps a referenced portrait and removes one whose poster was
//     removed — checks, after the scan that finds one season's poster gone and
//     a further clean scan: that nothing is cached under the removed poster's
//     portrait identifier, and that the other season's portrait is still
//     cached
//  45. a poster the scan attaches to nothing is logged once, and one a series
//     or season looked for is not, used or not — checks, for
//     Dark/Extras/poster.jpg (Extras is no season folder) and
//     Dark/season09-poster.jpg (there is no season 9) beside a used
//     Dark/Staffel 01/poster.jpg, once with Dark/season01-poster.jpg beside it
//     (season 1's folder poster takes precedence over it) and once also with
//     the series' own Dark/poster.jpg and Dark/folder.jpg (which poster.jpg
//     outranks): the INFO records whose msg is unattachedPosterMessage, one
//     per stray file, their library and file attributes, and none naming a
//     looked-for poster
//  46. a poster whose cover is made and whose portrait is refused keeps the
//     cover and has no portrait — checks, for a portrait refused on the first
//     scan and for one refused after the poster changed, where the row had a
//     portrait: Season.ImageID against the recomputed cover identifier,
//     Season.PosterID and Series.PosterID (nil), Series.ImageID, and the WARN
//     record whose msg is posterRefusedMessage, its file and recipe
//     (media.PortraitPosterRecipe), and that no such record names
//     media.PosterRecipe
//  47. a poster whose cover is made and whose portrait could not be judged
//     (ffmpeg killed by a signal) keeps the portrait the row had — checks,
//     after the poster changed: Season.ImageID against the new cover's
//     recomputed identifier, Season.PosterID and Series.PosterID against the
//     first scan's portrait, and the WARN record whose msg is
//     posterUnreadMessage, its file and recipe (media.PortraitPosterRecipe)
//  48. the unattached-poster lines are bounded — checks, for 25 numbered
//     posters (season50 to season74) beside the one real season: the
//     unattachedPosterMessage records, exactly 20, their file attributes in
//     path order (season50 to season69), and one morePostersMessage record,
//     its level, library and more (5) attributes
//
// A season folder the walk skipped (#91): a rescan that cannot read a season's
// folder never lists the poster or the season.nfo in it, so it cannot tell a
// poster that is gone from one it did not see. TestSeasonFolderSkippedByTheWalk,
// each scenario over Dark/Staffel 01 and Dark/Staffel 02, each with a poster
// and an episode, the second also with a season.nfo, scanned once cleanly and
// again with Staffel 02 at mode 000 (skipped as root, who reads it anyway):
//  49. the skipped season keeps its cover and portrait, both stay cached
//     through that scan's sweep, and the readable season is unaffected —
//     checks: the root's unmatched_file rows holding Dark/Staffel 02 with
//     scanner.ReasonSubtreeUnreadable (that the walk did skip it),
//     Status.State, Season.ImageID and Season.PosterID of seasons 1 and 2
//     against the first scan's, and that a file is still cached under each
//  50. the skipped season keeps the description its season.nfo gave it —
//     checks: Season.Description of season 2 against the first scan's
//
// An ffmpeg that cannot compose posters (#87): media.NewThumbnailer proves the
// poster graphs once at startup, and for an ffmpeg that refuses one hands back
// a Thumbnailer that composes none and says so once, there and not per poster.
// TestPosterCompositionUnavailable, over Dark/Staffel 01 with a poster, scanned
// once with the fake ffmpeg of thumbnail_test.go, then, after the poster was
// rewritten so that the cache cannot answer for it, with a Thumbnailer built by
// media.NewThumbnailer, self-checks on, over posterRefusingFFmpeg:
//  51. the season keeps the cover and portrait it has, no poster is composed
//     and no warning is logged about one — checks: Status.State,
//     Season.ImageID and Season.PosterID against the first scan's, that a file
//     is still cached under each, that the refusing fake's log gained no line
//     carrying posterRunMarker during the scan, and that no WARN record's msg
//     mentions a poster (posterRefusedMessage, posterUnreadMessage and the
//     warning for a scan with no thumbnail cache among them)
//
// A film's portrait poster (#109, ADR 0047): in a movie root a scan composes
// the 2:3 portrait alone from <video stem>-poster beside the film, else from
// poster, folder or cover in a folder holding that film alone, and stores it as
// Movie.PosterID; Movie.ImageID stays the film's frame. TestMoviePosters:
//  52. a film's <stem>-poster gives it a portrait and leaves its frame —
//     checks: Movie.PosterID against the identifier recomputed under
//     media.PortraitPosterRecipe, Movie.ImageID against the frame's
//     (derivedImageID), that the two differ, that a file is cached under the
//     portrait, that nothing is cached under the identifier the 16:9 cover
//     recipe would give the poster, and the root's unmatched_file rows
//  53. an unchanged rescan neither composes nor rewrites the film — checks:
//     the lines the fake ffmpeg's log gained, and Movie.PosterID, ImageID and
//     UpdatedAt across the rescan
//  54. removing the poster clears the film's portrait — checks: Movie.PosterID
//     after the first scan and after the scan that finds the poster gone, and
//     Movie.ImageID after it
//  55. a folder's poster.jpg is the portrait of the one film in that folder —
//     checks: Movie.PosterID against the folder poster's recomputed portrait
//     identifier
//  56. a folder's poster.jpg in a folder of two films is neither's, and is
//     logged as attached to nothing — checks: Movie.PosterID of both films,
//     that nothing is cached under the folder poster's portrait identifier,
//     and the INFO records whose msg is unattachedPosterMessage naming that
//     file, by count, library and file
//  57. a <stem>-poster beats a folder poster beside it — checks: Movie.PosterID
//     against the stem poster's recomputed portrait identifier and not the
//     folder poster's, and that nothing is cached under the folder poster's
//  58. a movie root's summary counts the films given a portrait, composed on
//     the first scan and found cached on an unchanged rescan, at one ffmpeg run
//     per poster — checks: the number of posterSummaryMessage records after
//     each scan, the new one's level, library, composed, cached, refused, kept
//     and movies, and which files the fake ffmpeg was run for on each scan
//  59. a refused stem poster leaves the film with no portrait and does not fall
//     back to a folder poster beside it, the poster tried once and for the
//     portrait alone — for a poster refused whole and one whose portrait run
//     alone is refused — checks: Movie.PosterID, which files the fake ffmpeg
//     was run for, that nothing is cached under the folder poster's portrait,
//     and the summary's composed, refused and movies
//  60. a folder poster beside one film and a second video whose name yields no
//     title is neither's and is logged as attached to nothing: every video
//     routed to the folder counts — checks: the films the root indexed,
//     Movie.PosterID of the one film, that nothing is cached under the folder
//     poster's portrait, and the number of unattachedPosterMessage records
//     naming that file
//  61. a folder poster beside one film and a second video whose probe failed
//     opaquely on its first scan, so it has no row yet, is neither's: a video
//     the walk saw counts though the scan could build no title from it (#114)
//     — checks: the films the root indexed, Movie.PosterID of the one film,
//     and that nothing is cached under the folder poster's portrait
//  62. the same folder scanned again once the second video probes: the folder
//     poster is still neither's, and the first film's row is not rewritten,
//     since it never took the poster in the scan its sibling was missing from
//     (#114) — checks: the films the root indexed after each scan,
//     Movie.PosterID of both films after the second, and the first film's
//     PosterID and UpdatedAt across the two scans
//  63. a folder poster beside one film and a second video ffprobe refused with
//     an explanation is the film's: an explained refusal drops the video, so
//     it is not in the folder for this rule (#114, guard: passes before and
//     after the fix) — checks: the films the root indexed, and Movie.PosterID
//     of the one film against the folder poster's recomputed portrait
//
// A film in a series root (#113, amending ADR 0047): a file whose embedded
// kind is Movie (stik 9) is routed as a film in a series root (#601), and
// takes the portrait of the <video name>-poster beside it, at any depth; the
// series' and seasons' own names are read first, and a film there takes no
// folder's poster. TestSeriesRootMoviePosters, with the fake ffprobe printing
// each film's kind and title tags:
//  64. a Movie-tagged film in a season folder takes the <video name>-poster
//     beside it as its portrait and keeps its frame — checks: Movie.PosterID
//     against the poster's recomputed portrait identifier, Movie.ImageID
//     against the frame's (derivedImageID), and the root's unmatched_file rows
//  65. beside the series' own poster and each season folder's, the series and
//     seasons keep their pictures, the film with a <video name>-poster takes
//     it, and a film alone in its season folder with no <video name>-poster
//     takes no folder poster — checks: Series.ImageID and Series.PosterID
//     against Show/poster.jpg's cover and portrait, Season.ImageID and
//     Season.PosterID of seasons 1 and 2 against their folder posters', and
//     Movie.PosterID of both films (the stem poster's portrait, and nil)
//  66. a Movie-tagged Show/Season01.mp4 beside Show/Season01-poster.jpg: the
//     poster stays season 1's and the film has none (guard: passes before and
//     after #113) — checks: Season.ImageID and Season.PosterID of season 1
//     against the numbered poster's cover and portrait, and Movie.PosterID
//     (nil)
//  67. a Movie-tagged film loose at the series root takes the
//     <video name>-poster beside it — checks: Movie.PosterID against the
//     poster's recomputed portrait identifier
//  68. a <video name>-poster no film claims in a series root is logged as
//     attached to nothing rather than reported — checks: the root's
//     unmatched_file rows, the INFO records whose msg is
//     unattachedPosterMessage naming it, by count, level, library and file,
//     and that nothing is cached under its portrait identifier
//  69. an unchanged rescan neither composes the film's poster again nor
//     rewrites the film — checks: Movie.PosterID after the first scan (a
//     precondition), the lines the fake ffmpeg's log gained, and
//     Movie.PosterID, ImageID and UpdatedAt across the rescan
//
// A film's embedded cover (#111, ADR 0047): a film no poster file reaches
// takes the portrait of the cover art its own video carries, the stream the
// probe stored as MediaFile.CoverStreamIndex, composed by
// media.Thumbnailer.ComposeEmbeddedPortrait and cached under an identifier
// derived under media.EmbeddedPortraitRecipe from the video's path, size and
// modification time. The fake ffprobe prints trailingCoverArtStream, the cover
// at stream index 2, for the films that carry one, and the fake ffmpeg logs
// each embedded run (a portrait graph over a -map) with the -map it got.
// TestEmbeddedMoviePortraits, over movie roots:
//  70. a film with an embedded cover in a root holding no poster file at all
//     takes the cover's portrait and keeps its frame — checks:
//     MediaFile.CoverStreamIndex (a precondition), Movie.PosterID against
//     the identifier recomputed under media.EmbeddedPortraitRecipe from the
//     video's stored path, size and modification time, Movie.ImageID against
//     the frame's (derivedImageID), that the two differ, the bytes cached
//     under the portrait, the embedded runs by -map and video (one, 0:2), and
//     the root's unmatched_file rows
//  71. that root's summary counts the embedded cover — checks: the number of
//     posterSummaryMessage records, and the record's level, library, posters
//     (0), embedded (1) and movies (1)
//  72. a <stem>-poster beats the embedded cover — checks: Movie.PosterID
//     against the stem poster's recomputed portrait identifier, the embedded
//     runs (none), and that nothing is cached under the embedded identifier
//  73. a refused stem poster leaves the film with no portrait and the embedded
//     cover unasked — for a poster refused whole and one whose portrait run
//     alone is refused — checks: Movie.PosterID (nil), the embedded runs
//     (none), and that nothing is cached under the embedded identifier
//  74. a folder poster beats the embedded cover of the one film in its folder
//     — checks: Movie.PosterID against the folder poster's recomputed
//     portrait identifier, and the embedded runs (none)
//  75. two films in one folder with a folder poster that is neither's each
//     take their own embedded cover — checks: Movie.PosterID of both against
//     each video's recomputed embedded identifier, that the two differ, and
//     the embedded runs (one per video, each 0:2)
//  76. a film with no embedded cover and no poster has no portrait (guard:
//     passes before and after #111) — checks: MediaFile.CoverStreamIndex
//     (nil, a precondition), Movie.PosterID (nil), and the embedded runs
//     (none)
//  77. an unchanged rescan neither composes the embedded cover again nor
//     rewrites the film — checks: Movie.PosterID after the first scan (a
//     precondition), the lines the fake ffmpeg's log gained on the rescan,
//     and Movie.PosterID, ImageID and UpdatedAt across it
//  78. a film whose video changed gets a new embedded portrait and the old one
//     is swept — checks: Movie.PosterID against the identifier recomputed from
//     the rewritten video's row and against the first scan's, the embedded
//     runs the rescan made (one, 0:2), and the presence of the new and the old
//     portrait in the cache after that rescan
//  79. an embedded cover ffmpeg refuses leaves the film with no portrait,
//     warns naming the video, fails nothing, and is asked again on the next
//     scan — checks: Status.State, Movie.PosterID (nil), Movie.ImageID against
//     the frame's, the WARN records whose file attribute is the video's
//     relative path, the root's unmatched_file rows, the embedded runs each
//     of two scans made (one each), and that nothing is cached under the
//     embedded identifier
//  80. a poster file added beside a film showing its embedded cover takes
//     over, and removing it gives the embedded cover back — checks:
//     Movie.PosterID after each of three scans, and the embedded runs of the
//     scan that finds the poster (none)
//  81. a film whose embedded cover could not be judged keeps the portrait it
//     has — for a scan with no ffmpeg, an embedded run killed by a signal, and
//     a Thumbnailer whose ffmpeg cannot compose posters, each after the video
//     changed so the cache cannot answer — checks: Status.State,
//     Movie.PosterID against the first scan's, and that a file is still cached
//     under it
//  82. a film whose container is not of the MP4 family gets no embedded run
//     though its probe reports a cover (guard: passes before and after #111)
//     — checks: MediaFile.Container and CoverStreamIndex (preconditions),
//     Movie.PosterID (nil), and the embedded runs (none)
//
// TestSeriesRootEmbeddedPortraits, over a series root:
//  83. a Movie-tagged film in a season folder with no <video name>-poster takes
//     its embedded cover, and the season keeps its folder's poster — checks:
//     Movie.PosterID against the recomputed embedded identifier, the embedded
//     runs (one, 0:2), and Season.ImageID and Season.PosterID against the
//     folder poster's cover and portrait
//  84. an episode whose probe reports a cover gets nothing from it (guard:
//     passes before and after #111) — checks: MediaFile.CoverStreamIndex (a
//     precondition), the embedded runs (none), Season.ImageID,
//     Season.PosterID and Series.PosterID (nil), Series.ImageID against the
//     episode's frame, and that nothing is cached under the identifier the
//     embedded recipe would give the episode
//
// A season placed by its episodes' embedded tags alone, in a folder naming
// does not read as a season folder: "1 Season", number first, is no word-form
// season folder, and the bare form is an opt-in (ADR 0020). The season row
// keeps FolderName "", and the poster in the one folder all of its episodes
// sit in is looked for as a season folder's is, ahead of the numbered one. A
// folder that holds episodes of two seasons, or one of two folders a season's
// episodes sit in, lends no poster; scenario 17 is the third bound, a folder
// that is a season folder whose season the tags overrode.
// TestTagPlacedSeasonPosters, with the fake ffprobe printing each episode's
// season_number and episode_sort tags:
//  85. a tag-placed season takes the poster in the one folder its episode
//     sits in, for 1 Season and the padded 01 Season — checks: the series'
//     seasons by Number and FolderName (a precondition), Season.ImageID and
//     Season.PosterID against cover.jpg's recomputed cover and portrait
//     identifiers, the unattachedPosterMessage records naming cover.jpg
//     (none), and the root's unmatched_file rows
//  86. two tag-placed seasons, each in a folder of its own with a cover.jpg,
//     take their own folder's, and the series, with no poster of its own,
//     takes season 1's (ADR 0045) — checks: the seasons by Number and
//     FolderName (a precondition), Season.ImageID of seasons 1 and 2 against
//     their folder posters' identifiers, and Series.ImageID as listed and by
//     id against season 1's
//  87. that folder's poster beats the series folder's numbered poster for the
//     season — checks: Season.ImageID against 1 Season/cover.jpg's
//     identifier, and that nothing is cached under season01-poster.jpg's
//  88. a tag-placed season whose episodes sit in two folders takes neither
//     folder's poster (guard: passes before and after the fix) — checks: the
//     season by Number and FolderName (a precondition), Season.ImageID and
//     Season.PosterID (nil), that nothing is cached under cover.jpg's
//     identifier, and the unattachedPosterMessage records naming it (one)
//  89. a folder holding episodes of two tag-placed seasons lends its poster to
//     neither (guard: passes before and after the fix) — checks: the seasons
//     by Number and FolderName (a precondition), Season.ImageID and
//     Season.PosterID of both (nil), that nothing is cached under cover.jpg's
//     identifier, and the unattachedPosterMessage records naming it (one)
//
// Out of scope:
//   - That a truncated walk, or one that spent its pruned-byte budget, leaves
//     a stored season cover in place. Either walk takes a root far larger than
//     this pass's claim justifies (thumbnail_test.go's scenario 43); that
//     openCovers then returns nil, and that a nil covers keeps the stored
//     value, are pinned in poster_internal_test.go.
//   - A timeout or a cancelled scan during a composition, the other reasons a
//     poster cannot be read that say nothing of its content. Staging one needs
//     a fake that dawdles and a cancellation timed into the poster pass;
//     scenario 11's refused open is the same rule's reachable case, and
//     poster_internal_test.go pins that resolve keeps the stored cover under a
//     cancelled context.
//   - poster.jpg beside poster.png as the two claims on one key in scenario
//     16: a PNG cannot carry a name where the fake ffmpeg reads one (see
//     posterPNG), so the log could not say which file was composed.
//     poster.jpeg and poster.jpg are the same claim on the same key, and
//     poster_internal_test.go pins the order openCovers keeps across
//     extensions.
//   - That a refused poster is logged. The spec asks for a log line but names
//     no message, and asserting on a wording this file would have to invent
//     pins the implementation rather than the behaviour.
//   - Which posters the walk records, as a walkResult field: the rule is
//     poster_internal_test.go's, and what it costs a scan is asserted here
//     through the report and the season rows.
//   - What a cover looks like, and the argv a poster is composed with:
//     internal/media's poster_test.go.
//   - getImage serving a cover: it reads the file by name as it reads a frame,
//     which cacheserve_test.go covers.
//   - PNG winners in the name contests of scenarios 18 and 19: a PNG carries
//     no name the fake's log could show (see posterPNG), and path order
//     already favours cover and folder over poster among JPEGs, so the
//     contests are staged with JPEGs alone; poster_internal_test.go pins the
//     rank with a PNG winner.
//   - A season's own poster that is unstatted, refused or cancelled while the
//     series has a poster: that the season's own file decides and the
//     series' poster is not asked is resolve's rule, tabled in
//     poster_internal_test.go, as scenario 15 pins it for the numbered poster.
//   - A series poster with a truncated walk: staging one is scenario 43's
//     cost again (see the first entry), and that openCovers then returns nil
//     and that series under a nil covers keeps the stored image, else takes
//     the frame, are poster_internal_test.go's.
//   - That a series poster is shown on the billboard, the detail page and the
//     cards: each reads Series.ImageID through the same listing and lookup
//     scenario 19 asserts; the contract and the web client do not change.
//   - The summary's kept count and the warnings for a poster the walk could
//     not stat and for a scan with no cache: poster_internal_test.go's
//     scenarios 9 and 10, which reach them without a scan.
//   - The summary's seasons attribute on a rescan and for a refused poster:
//     whether a season whose row is not rewritten, or whose borrowed poster is
//     refused, counts is not specified.
//   - Whether a season with no poster of its own borrows, through the series,
//     the cover the series took from another season (scenarios 35 to 38): the
//     spec for #86 names the series row's image only, so the season rows are
//     read here for the identifier the series must match, never asserted on
//     for the seasons that have no poster.
//   - For the portrait (scenarios 39 to 45), a poster refused or unreadable as
//     a whole, a changed poster and a scan with no ffmpeg: the spec gives the
//     portrait the cover's rules, and the cover's scenarios 7, 10, 11, 12, 22
//     to 26 pin those rules; they are not restated per picture. Scenarios 46
//     and 47 cover the one case that differs, a portrait that fails beside a
//     cover that was made, through the fake's portrait-only failures.
//   - A portrait kept because its cache write failed, the other way it is not
//     judged: the cover's write goes to the same directory first, so failing
//     the portrait's alone needs a fault in the write path, not a tree. The
//     signal in scenario 47 ends in the same outcome, coverKept, and posterImages.portraitFor's kept arm is tabled in
//     poster_internal_test.go.
//   - Whether an unattached poster is logged again on every scan, and at what
//     level a scan with no ffmpeg logs it: the spec names one record for a
//     scan, not its repetition.
//   - How many ffmpeg runs a first scan makes per poster now that it composes
//     two pictures of each: the earlier scenarios that count runs per poster
//     (checkRuns) are the green step's to adapt.
//   - Scenario 51 with a series' own poster or on a first scan: the season's
//     cover is where keeping is visible across two scans, and the series reads
//     its picture through the same covers pass; what a first scan with such a
//     Thumbnailer leaves is scenario 12's no-ffmpeg rule, not restated.
//   - The startup warning itself, and that ComposePoster runs nothing for such
//     a Thumbnailer: internal/media's poster_test.go.
//   - For a film in a series root (scenarios 64 to 69), a refused, unreadable,
//     changed or removed poster and a scan with no ffmpeg: the film looks its
//     poster up through the same covers.movie a movie root's film does, whose
//     rules scenarios 52 to 59 pin; #113 changes only which files are a
//     film's poster, which poster_internal_test.go's scenario 18 tables at
//     every depth.
//   - For a film's embedded cover (scenarios 70 to 84): a cancelled scan, a
//     timeout and a cache write that fails during the embedded run, the other
//     ways it is not judged. Scenario 81's signal ends in the same outcome as
//     each, the stored portrait kept, as scenario 47's does for a poster's.
//   - The wording of the warning for a refused embedded cover: scenario 79
//     asserts a WARN record naming the video, not its msg, for the reason
//     given above for a refused poster.
//   - The summary's composed, cached and refused counts for an embedded
//     cover: the spec adds embedded beside movies and says nothing of whether
//     the other counts, which count poster files, take it in.
//   - The argv of the embedded run beyond its -map, and what the portrait
//     looks like: internal/media's poster_test.go and poster_internal_test.go.
//   - A truncated walk with an embedded cover: covers.movie keeps stored under
//     a nil covers before it asks anything, which poster_internal_test.go pins.
//   - For a tag-placed season's folder poster (scenarios 85 to 89): an episode
//     loose in the series folder or two folders deep, a folder that is another
//     season's FolderName, and a series keyed by its show rather than a
//     folder. Which folder a season is looked up under is seasonPosterFolders'
//     rule, tabled in poster_internal_test.go; a refused, unreadable, changed
//     or removed poster there goes through the same covers.resolve as a season
//     folder's, whose rules scenarios 7 to 15 pin.
package scanner_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// posterPicture returns a width x height picture whose colour changes across
// both axes, so that an encoder cannot collapse it to a trivial image and two
// sizes of it encode to two sizes of file.
func posterPicture(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{
				R: uint8(x * 255 / max(width-1, 1)),
				G: uint8(y * 255 / max(height-1, 1)),
				B: 90,
				A: 255,
			})
		}
	}
	return img
}

// namedPosterJPEG returns a width x height JPEG, encoded with image/jpeg, that
// carries name where the fake ffmpeg reads a fixture's name.
//
// The fake reads fixtureNameLength bytes at fixtureNameOffset and logs them as
// the file it was handed (scanner_test.go). A bare JPEG has its quantisation
// tables there, bytes that can hold a newline and would split one invocation
// into several log lines. So a comment segment, FF FE, is put straight after
// the start-of-image marker, padded so that its payload reaches the offset with
// the name: a JPEG any decoder still reads, real ffmpeg included, whose
// composition the fake's log names by the poster it was.
func namedPosterJPEG(t *testing.T, name string, width, height int) []byte {
	t.Helper()

	if len(name) > fixtureNameLength {
		t.Fatalf("the poster name %q is %d bytes, and the field holds %d", name, len(name), fixtureNameLength)
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, posterPicture(width, height), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encoding the poster fixture %q: %v", name, err)
	}
	raw := encoded.Bytes()
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xD8 {
		t.Fatalf("image/jpeg wrote no start-of-image marker for %q", name)
	}

	// SOI is two bytes and a segment header four (marker, then a big-endian
	// length that counts itself), so the payload starts at offset 6.
	const payloadStart = 6
	padding := bytes.Repeat([]byte{' '}, fixtureNameOffset-payloadStart)
	named := make([]byte, fixtureNameLength)
	copy(named, name)
	payload := append(padding, named...)

	segment := []byte{0xFF, 0xFE, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(2+len(payload)))
	segment = append(segment, payload...)

	out := append([]byte{}, raw[:2]...)
	out = append(out, segment...)
	return append(out, raw[2:]...)
}

// posterPNG returns a width x height PNG, encoded with image/png. It carries no
// name: a PNG's first chunk must be its header, which leaves nothing to place
// at fixtureNameOffset, so the scenarios using one never read the fake's log.
func posterPNG(t *testing.T, width, height int) []byte {
	t.Helper()

	var encoded bytes.Buffer
	if err := png.Encode(&encoded, posterPicture(width, height)); err != nil {
		t.Fatalf("encoding the PNG poster fixture: %v", err)
	}
	return encoded.Bytes()
}

// posterImageID recomputes the identifier of the cover a scan should compose
// from the poster at relPath under root: library.ImageID under media.PosterRecipe,
// from the poster's path below the root, its size and its modification time as
// lstat reports them now.
//
// Recomputed here for derivedImageID's reason: that the scanner can name a
// cover from what the walk saw, without opening the poster, is what makes a
// rescan of an untouched library free. It derives under testImageIDKey, so it
// matches a Scanner built by scannerFrom with no key of its own.
func posterImageID(t *testing.T, root, libraryID, relPath string) string {
	t.Helper()

	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		t.Fatalf("stating the poster %q: %v", relPath, err)
	}
	id, err := library.ImageID(testImageIDKey, media.PosterRecipe, libraryID, relPath,
		info.Size(), info.ModTime().UnixNano())
	if err != nil {
		t.Fatalf("library.ImageID(%q) = %v, want an identifier", relPath, err)
	}
	return id
}

// seasonNumbered returns the season with the given number of the series in
// seriesFolder under a root, failing the test when the index holds no such
// season.
func seasonNumbered(t *testing.T, db *storage.DB, libraryID, seriesFolder string, number int) library.Season {
	t.Helper()

	series := seriesNamed(t, db, libraryID, seriesFolder)
	for _, season := range seasonsOf(t, db, series.ID) {
		if season.Number == number {
			return season
		}
	}
	t.Fatalf("the series %q holds no season %d", seriesFolder, number)
	return library.Season{}
}

// checkSeasonCover fails the test unless a season names want as its cover.
func checkSeasonCover(t *testing.T, subject string, season library.Season, want string) {
	t.Helper()

	if season.ImageID == nil || *season.ImageID != want {
		t.Errorf("%s.ImageID = %s, want %q — the cover composed from the season's poster, "+
			"named from the poster's path, size and time", subject, show(season.ImageID), want)
	}
}

// checkNoSeasonCover fails the test unless a season names no cover, so that a
// listing borrows a frame for it (ADR 0041).
func checkNoSeasonCover(t *testing.T, subject string, season library.Season, why string) {
	t.Helper()

	if season.ImageID != nil {
		t.Errorf("%s.ImageID = %q, want nil — %s", subject, *season.ImageID, why)
	}
}

// requireSeasonCover fails the test now unless a season names want as its
// cover: the precondition of every scenario about what a later scan does to a
// cover the first one gave.
func requireSeasonCover(t *testing.T, subject string, season library.Season, want string) {
	t.Helper()

	if season.ImageID == nil || *season.ImageID != want {
		t.Fatalf("after the first scan %s.ImageID = %s, want %q — the scan composed no cover from "+
			"the season's poster, so there is nothing for the rest of this scenario to keep, move "+
			"or clear", subject, show(season.ImageID), want)
	}
}

// checkNothingReported fails the test unless a root's report is empty: a
// season's or a series' poster is not a file the household should be told the
// server cannot play.
func checkNothingReported(t *testing.T, db *storage.DB, libraryID string) {
	t.Helper()

	if rows := unmatchedFor(t, db, libraryID); len(rows) != 0 {
		t.Errorf("the root reports %v, want nothing — a season's or a series' poster is read, "+
			"not reported", unmatchedPairs(rows))
	}
}

// requireCompleted fails the test now unless a scan completed.
func requireCompleted(t *testing.T, label string, status scanner.Status) {
	t.Helper()

	if status.State != scanner.StateCompleted {
		t.Fatalf("%s ended %q (%s), want %q — a poster is never a reason to fail a scan",
			label, status.State, status.Error, scanner.StateCompleted)
	}
}

// checkRuns fails the test unless the fake ffmpeg was run for exactly the
// fixtures named in want, a video's frame and a poster's cover alike, in any
// order. got is a slice of the fake's log, which names each run by the
// fixture's own name (see namedPosterJPEG and minimalMP4). A poster that is
// composed is run twice, for its cover and its portrait (ADR 0046), so want
// names it twice; a refused one once, since its portrait is never attempted.
func checkRuns(t *testing.T, label string, got []string, want ...string) {
	t.Helper()

	got = slices.Sorted(slices.Values(got))
	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		t.Errorf("%s ran ffmpeg for %q, want %q — a poster is composed only when a season or "+
			"series the scan writes asks for it, and only when the cache does not hold its cover",
			label, got, want)
	}
}

// checkRunsOnce is checkRuns with each name counted once: for a refused poster,
// which caches nothing, so how many of the series and its seasons ask for it
// again within one scan is left open (see TestSeriesPosters' scenario 23).
func checkRunsOnce(t *testing.T, label string, got []string, want ...string) {
	t.Helper()

	checkRuns(t, label, slices.Compact(slices.Sorted(slices.Values(got))), want...)
}

// posterFile is one image file a scenario places in a series or season folder.
type posterFile struct {
	// relPath is where the file goes below the library root.
	relPath string
	// name is the fixture name the file carries, which the fake ffmpeg logs.
	name string
}

// writePosters writes each file as a 20x30 JPEG carrying its own name, in the
// order given.
func writePosters(t *testing.T, root string, files ...posterFile) {
	t.Helper()

	for _, file := range files {
		writeUnder(t, root, file.relPath, namedPosterJPEG(t, file.name, 20, 30))
	}
}

// seriesImageOf returns the ImageID of the series in seriesFolder under a
// root, as the listing carries it, and fails the test unless the lookup by id
// carries the same: both are what the API serves a series' card from.
func seriesImageOf(t *testing.T, db *storage.DB, libraryID, seriesFolder string) *string {
	t.Helper()

	listed := seriesNamed(t, db, libraryID, seriesFolder)
	got, err := db.Series().Get(t.Context(), listed.ID)
	if err != nil {
		t.Fatalf("reading the series %q back by id: %v", seriesFolder, err)
	}
	if !equal(got.ImageID, listed.ImageID) {
		t.Errorf("Series{%s}.ImageID is %s read by id and %s listed, want one value", seriesFolder,
			show(got.ImageID), show(listed.ImageID))
	}
	return listed.ImageID
}

// checkSeriesImage fails the test unless a series names want as its image.
func checkSeriesImage(t *testing.T, subject string, got *string, want, why string) {
	t.Helper()

	if got == nil || *got != want {
		t.Errorf("%s.ImageID = %s, want %q — %s", subject, show(got), want, why)
	}
}

// requireSeriesCover fails the test now unless a series names want, the cover
// of its own poster, as its image: the precondition of every scenario about
// what a later scan does to the cover the first one gave.
func requireSeriesCover(t *testing.T, subject string, got *string, want string) {
	t.Helper()

	if got == nil || *got != want {
		t.Fatalf("after the first scan %s.ImageID = %s, want %q — the scan composed no cover from "+
			"the series' own poster, so there is nothing for the rest of this scenario to keep, "+
			"move or clear", subject, show(got), want)
	}
}

// TestSeasonPosters covers scenarios 1 to 18. See the file header.
func TestSeasonPosters(t *testing.T) {
	t.Parallel()

	t.Run("a season's own poster and a numbered one become those seasons' covers", func(t *testing.T) {
		// Attributes checked: Status.State; Season.ImageID of seasons 1, 2 and 3
		// against the recomputed identifiers; the bytes cached under each; and
		// the root's unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
			"Dark/Staffel 03/01 - Ende.mp4",
		)
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		writeUnder(t, series, "Dark/season02-poster.jpg", namedPosterJPEG(t, "Dark S2 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		requireCompleted(t, "the scan", status)

		first := posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg")
		second := posterImageID(t, series, roots[0].ID, "Dark/season02-poster.jpg")
		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), first)
		checkSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2), second)
		checkNoSeasonCover(t, "Season{3}", seasonNumbered(t, db, roots[0].ID, "Dark", 3),
			"the season has no poster, and a listing borrows its earliest episode's frame instead")

		for _, id := range []string{first, second} {
			if !cachedFrameExists(t, cacheDir, id) {
				t.Errorf("nothing is cached under %q, the cover a season names — getImage would "+
					"answer 404 for the season's card", id)
				continue
			}
			if got := cachedFrame(t, cacheDir, id); !slices.Equal(got, cannedJPEG) {
				t.Errorf("the cover cached under %q is %d bytes, want the %d ffmpeg printed",
					id, len(got), len(cannedJPEG))
			}
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a season folder's own poster wins over the numbered one beside it", func(t *testing.T) {
		// Attributes checked: Season.ImageID against the folder poster's
		// identifier and not the numbered one's, and the root's unmatched_file
		// rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 own poster", 20, 30))
		writeUnder(t, series, "Dark/season01-poster.jpg", namedPosterJPEG(t, "Dark S1 numbered poster", 24, 36))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		own := posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg")
		numbered := posterImageID(t, series, roots[0].ID, "Dark/season01-poster.jpg")
		season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		if season.ImageID != nil && *season.ImageID == numbered {
			t.Errorf("Season{1}.ImageID = %q, the numbered poster's cover — the poster in the "+
				"season's own folder is the more specific of the two and wins (ADR 0043)", numbered)
		}
		checkSeasonCover(t, "Season{1}", season, own)
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("the specials' posters and a PNG work like a JPEG", func(t *testing.T) {
		// Attributes checked: Season.ImageID of season 0 of two series, one
		// with season-specials-poster.png and one with season00-poster.jpg, and
		// of season 1 with a poster.png; and the bytes cached under each.
		t.Parallel()

		// "Staffel 00" is the folder naming reads as season 0; "Specials" is a
		// word it declines (internal/naming's season.go), so it would give the
		// poster no season to land on.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 00/01 - Weihnachten.mp4",
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Babylon Berlin/Staffel 00/01 - Silvester.mp4",
			"Babylon Berlin/Staffel 01/01 - Anfang.mp4",
		)
		writeUnder(t, series, "Dark/season-specials-poster.png", posterPNG(t, 20, 30))
		writeUnder(t, series, "Dark/Staffel 01/poster.png", posterPNG(t, 30, 45))
		writeUnder(t, series, "Babylon Berlin/season00-poster.jpg", namedPosterJPEG(t, "Babylon S0 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		want := map[string]string{
			"Dark/season-specials-poster.png":    posterImageID(t, series, roots[0].ID, "Dark/season-specials-poster.png"),
			"Dark/Staffel 01/poster.png":         posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.png"),
			"Babylon Berlin/season00-poster.jpg": posterImageID(t, series, roots[0].ID, "Babylon Berlin/season00-poster.jpg"),
		}
		checkSeasonCover(t, "Dark Season{0}", seasonNumbered(t, db, roots[0].ID, "Dark", 0),
			want["Dark/season-specials-poster.png"])
		checkSeasonCover(t, "Dark Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			want["Dark/Staffel 01/poster.png"])
		checkSeasonCover(t, "Babylon Berlin Season{0}", seasonNumbered(t, db, roots[0].ID, "Babylon Berlin", 0),
			want["Babylon Berlin/season00-poster.jpg"])
		checkNoSeasonCover(t, "Babylon Berlin Season{1}", seasonNumbered(t, db, roots[0].ID, "Babylon Berlin", 1),
			"season00-poster.jpg is the specials' poster, not season 1's")

		for _, poster := range slices.Sorted(maps.Keys(want)) {
			id := want[poster]
			if !cachedFrameExists(t, cacheDir, id) {
				t.Errorf("nothing is cached under %q, the cover composed from %s", id, poster)
				continue
			}
			if got := cachedFrame(t, cacheDir, id); !slices.Equal(got, cannedJPEG) {
				t.Errorf("the cover of %s is %d bytes, want the %d ffmpeg printed", poster, len(got), len(cannedJPEG))
			}
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("the names are matched without regard to case", func(t *testing.T) {
		// Attributes checked: Season.ImageID of the season with Poster.JPG and of
		// the season with Season02-Poster.Jpeg, and the root's unmatched_file
		// rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writeUnder(t, series, "Dark/Staffel 01/Poster.JPG", namedPosterJPEG(t, "Dark S1 upper poster", 20, 30))
		writeUnder(t, series, "Dark/Season02-Poster.Jpeg", namedPosterJPEG(t, "Dark S2 mixed poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/Poster.JPG"))
		checkSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2),
			posterImageID(t, series, roots[0].ID, "Dark/Season02-Poster.Jpeg"))
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("every image file that is not a season's, a series' or a film's poster is still reported", func(t *testing.T) {
		// Attributes checked: every unmatched_file row of the series root and of
		// the movie root by Path and Reason, Counts.Unmatched, and that the
		// dot-named poster is in neither report.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, "Casablanca.mp4")
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		// filmPosters are the movie root's images read rather than reported
		// since #109 (ADR 0047): a folder's poster, folder or cover, and a
		// <stem>-poster, whether or not a film is there to take them.
		filmPosters := []string{
			"Sammlung/Staffel 01/poster.jpg",
			"Sammlung/Staffel 01/folder.jpg",
			"Sammlung/season01-poster.jpg",
			"Sammlung/cover.jpg",
			"Casablanca (1942)/poster.jpg",
			"Casablanca (1942)/folder.jpg",
			"Casablanca-poster.jpg",
		}
		filmImages := []string{
			"poster.jpg",                    // a folder poster's name at the root
			"Casablanca (1942)/fanart.jpg",  // other artwork
			"Casablanca-poster.gif",         // an extension a poster never has
			"Casablanca (1942)/-poster.jpg", // an empty stem
		}
		// seasonPosters are every file read rather than reported: a season's
		// and, since #86, the series' own, under all three names.
		seasonPosters := []string{
			"Dark/Staffel 01/poster.jpg",
			"Dark/Staffel 02/cover.jpg",
			"Dark/season02-poster.jpg",
			"Dark/poster.jpg",
			"Dark/folder.jpg",
		}
		// seriesFilmPosters are the series root's images read rather than
		// reported since #113: a <video name>-poster is a film's poster at
		// any depth of a series root, whether or not a film is there to take
		// it, so one nothing claims is logged, not reported — a numbered
		// season's name where no season's poster can be among them.
		seriesFilmPosters := []string{
			"Dark/Nobody-poster.jpg",              // beside no video
			"Dark/Staffel 01/Dark-poster.jpg",     // in a season folder
			"Nobody-poster.jpg",                   // at the root
			"Dark/Staffel 01/season01-poster.jpg", // a numbered name inside a season folder
			"season01-poster.jpg",                 // a numbered name at the root
			"Dark/season-poster.jpg",              // no number
			"Dark/season12345-poster.jpg",         // five digits
		}
		seriesImages := []string{
			"Dark/fanart.jpg",                   // other artwork
			"Dark/banner.jpg",                   // other artwork
			"Dark/landscape.jpg",                // other artwork
			"Dark/poster.webp",                  // an extension a poster never has
			"Dark/Staffel 01/fanart.jpg",        // other artwork in a season folder
			"Dark/Staffel 01/Extras/poster.jpg", // three folders deep
			"Dark/Staffel 01/Extras/cover.jpg",  // three folders deep
			"poster.jpg",                        // at the root
			"folder.jpg",                        // at the root
			"Dark/season01-poster.gif",          // an extension a poster never has
			"Dark/season01-cover.jpg",           // a numbered name with cover
			"Dark/-poster.jpg",                  // an empty stem
		}
		for _, relPath := range append(slices.Clone(filmPosters), filmImages...) {
			writeUnder(t, films, relPath, namedPosterJPEG(t, relPath, 20, 30))
		}
		for _, relPath := range slices.Concat(seasonPosters, seriesFilmPosters, seriesImages) {
			writeUnder(t, series, relPath, namedPosterJPEG(t, relPath, 20, 30))
		}
		// A client's resource fork, dropped in silence as every dot-named file is.
		writeUnder(t, series, "Dark/Staffel 01/._poster.jpg", []byte("\x00\x05\x16\x07"))
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		requireCompleted(t, "the scan", status)

		reported := func(paths []string) []string {
			lines := make([]string, 0, len(paths))
			for _, path := range paths {
				lines = append(lines, fmt.Sprintf("%s: %s", path, scanner.ReasonUnplayableExtension))
			}
			slices.Sort(lines)
			return lines
		}
		if got, want := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)), reported(filmImages); !slices.Equal(got, want) {
			t.Errorf("the movie root reports %v, want %v — exactly the images that are not a film's "+
				"poster: %v are read rather than reported (#109)", got, want, filmPosters)
		}
		if got, want := unmatchedPairs(unmatchedFor(t, db, roots[1].ID)), reported(seriesImages); !slices.Equal(got, want) {
			t.Errorf("the series root reports %v, want %v — exactly the images that are not a "+
				"season's, the series' or a film's poster: %v and, since #113, %v are read rather "+
				"than reported, and a dot-named file is dropped in silence", got, want, seasonPosters,
				seriesFilmPosters)
		}
		if want := len(filmImages) + len(seriesImages); status.Counts == nil || status.Counts.Unmatched != want {
			t.Errorf("Counts = %+v, want Unmatched %d", status.Counts, want)
		}
	})

	t.Run("a rescan of an untouched library composes no cover again and rewrites no season", func(t *testing.T) {
		// Attributes checked: the lines the fake ffmpeg's log gained; every
		// cache file's name, size and modification time; each season row by
		// sameSeasonRow and its ImageID; and the rescan's Counts.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		writeUnder(t, series, "Dark/season02-poster.jpg", namedPosterJPEG(t, "Dark S2 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg"))
		requireSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2),
			posterImageID(t, series, roots[0].ID, "Dark/season02-poster.jpg"))

		firstExtractions := ffmpeg.extractions(t)
		cachedBefore := statCache(t, cacheDir)
		seasonsBefore := seasonsOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)

		// Timestamps are stored to the second; see thumbnail_test.go's rescan
		// scenario.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		requireCompleted(t, "the rescan", status)

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged poster derives the "+
				"identifier it derived last time, and its cover is found with one stat", gained)
		}
		cachedAfter := statCache(t, cacheDir)
		if !maps.EqualFunc(cachedBefore, cachedAfter, func(before, after cachedFile) bool {
			return before.size == after.size && before.modTime.Equal(after.modTime)
		}) {
			t.Errorf("the cache went from %v to %v across a rescan of an untouched library, want "+
				"every file left as it was", cachedBefore, cachedAfter)
		}
		seasonsAfter := seasonsOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)
		if len(seasonsAfter) != len(seasonsBefore) {
			t.Fatalf("Dark holds %d seasons after the rescan, want %d", len(seasonsAfter), len(seasonsBefore))
		}
		for i := range seasonsBefore {
			if !sameSeasonRow(seasonsAfter[i], seasonsBefore[i]) || !equal(seasonsAfter[i].ImageID, seasonsBefore[i].ImageID) {
				t.Errorf("Season{%d} went from %+v to %+v across a rescan of an untouched library, "+
					"want the row unwritten", seasonsBefore[i].Number, seasonsBefore[i], seasonsAfter[i])
			}
		}
		checkCounts(t, status.Counts, counts{seen: 2})
	})

	t.Run("a poster whose size or time changed gets a new cover and the season moves to it", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// change alters the poster at path on disk.
			change func(t *testing.T, path string)
		}{
			{
				name: "rewritten at another size",
				change: func(t *testing.T, path string) {
					writeFile(t, path, namedPosterJPEG(t, "Dark S1 poster", 40, 60))
				},
			},
			{
				name: "touched, its bytes the same",
				change: func(t *testing.T, path string) {
					later := time.Now().Add(time.Hour).Truncate(time.Second)
					if err := os.Chtimes(path, later, later); err != nil {
						t.Fatalf("moving the poster's modification time: %v", err)
					}
				},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Season.ImageID against the first scan's and
				// against the recomputed identifier, which poster ffmpeg was run
				// for on the rescan, the bytes cached under the new identifier,
				// and that nothing is cached under the old one after the rescan.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				const posterPath = "Dark/Staffel 01/poster.jpg"
				poster := writeUnder(t, series, posterPath, namedPosterJPEG(t, "Dark S1 poster", 20, 30))
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
				before := posterImageID(t, series, roots[0].ID, posterPath)
				requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), before)
				firstExtractions := ffmpeg.extractions(t)

				tc.change(t, poster)
				after := posterImageID(t, series, roots[0].ID, posterPath)
				if after == before {
					t.Fatalf("the changed poster still derives %q; the change staged nothing", before)
				}

				requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

				if gained := extractionsAfter(t, ffmpeg, firstExtractions); !slices.Equal(gained, []string{"Dark S1 poster", "Dark S1 poster"}) {
					t.Errorf("the rescan ran ffmpeg for %v, want twice, cover and portrait, for the changed poster alone", gained)
				}
				checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), after)
				if !cachedFrameExists(t, cacheDir, after) {
					t.Fatalf("nothing is cached under %q, the changed poster's cover", after)
				}
				if got := cachedFrame(t, cacheDir, after); !slices.Equal(got, cannedJPEG) {
					t.Errorf("the new cover is %d bytes, want the %d ffmpeg printed", len(got), len(cannedJPEG))
				}
				// The rescan is itself a clean scan of every root, so its sweep
				// already runs: no season names the old cover and this scan did
				// not produce it.
				if cachedFrameExists(t, cacheDir, before) {
					t.Errorf("the cache still holds %q, the cover of the poster as it was — no season "+
						"names it any more, and a clean scan sweeps what nothing refers to", before)
				}
			})
		}
	})

	t.Run("a removed poster takes its cover with it and a later clean scan sweeps it", func(t *testing.T) {
		// Attributes checked: Season.ImageID of both seasons after the scan that
		// finds one poster gone, and whether each cover is cached after a
		// further clean scan of every root.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		writeUnder(t, series, "Dark/season02-poster.jpg", namedPosterJPEG(t, "Dark S2 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		gone := posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg")
		kept := posterImageID(t, series, roots[0].ID, "Dark/season02-poster.jpg")
		requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), gone)
		requireSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2), kept)

		removeUnder(t, series, "Dark/Staffel 01/poster.jpg")
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

		checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			"its poster is gone, and a cover nobody can see the source of any more is not the season's")
		checkSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2), kept)

		requireCompleted(t, "the later clean scan", runScan(t, s, scanner.Request{}))

		if cachedFrameExists(t, cacheDir, gone) {
			t.Errorf("the cache still holds %q, the cover of a poster that is gone and that no "+
				"season names — a clean scan of every root sweeps what nothing refers to", gone)
		}
		if !cachedFrameExists(t, cacheDir, kept) {
			t.Errorf("the sweep took %q, a cover season 2 still names — the season's card would "+
				"answer 404 until the next scan composed it again", kept)
		}
	})

	t.Run("a poster no season claims is never composed and never reported", func(t *testing.T) {
		// Attributes checked: which files the fake ffmpeg was run for, that
		// nothing is cached under either poster's identifier, the ImageID of
		// every season, and the root's unmatched_file rows.
		t.Parallel()

		// Composed on demand, when a season the scan writes asks for its poster
		// (ADR 0043): a poster for a season the series does not have is a file
		// anyone who can write to the share could plant by the thousand, and
		// composing it anyway would cost an ffmpeg run per file per scan.
		// Extras holds no episode, so no season is ever written with that
		// folder's name.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		strays := []string{"Dark/season09-poster.jpg", "Dark/Extras/poster.jpg"}
		writeUnder(t, series, strays[0], namedPosterJPEG(t, "Dark S9 poster", 20, 30))
		writeUnder(t, series, strays[1], namedPosterJPEG(t, "Dark Extras poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkRuns(t, "the scan", ffmpeg.extractedNames(t), "01 - Geheimnisse.mp4")
		seasons := seasonsOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)
		for _, relPath := range strays {
			id := posterImageID(t, series, roots[0].ID, relPath)
			if cachedFrameExists(t, cacheDir, id) {
				t.Errorf("something is cached under %q, the cover of %s — no season asked for it", id, relPath)
			}
			for _, season := range seasons {
				if season.ImageID != nil && *season.ImageID == id {
					t.Errorf("Season{%d}.ImageID = %q, the cover of %s — a poster for a season the "+
						"series does not have is no other season's", season.Number, id, relPath)
				}
			}
		}
		checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			"neither poster is season 1's")
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a poster refused for its content leaves the season with no cover", func(t *testing.T) {
		t.Parallel()

		// refusedPoster is the fixture name the fake ffmpeg refuses: the poster
		// rewritten as something that is not an image at all.
		const refusedPoster = "Dark S1 not an image"
		tests := []struct {
			// name is the subtest's title.
			name string
			// spoil replaces the poster at path with one that yields no cover.
			spoil func(t *testing.T, ffmpeg *fakeFFmpeg, path string)
			// wantRuns are the posters ffmpeg must be run for on the rescan.
			wantRuns []string
		}{
			{
				// A video named poster.jpg: real ffmpeg's still-image allow list
				// refuses it (internal/media's poster_test.go, scenario 10), and
				// the fake is told to refuse it by name.
				name: "a file that is not an image",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, path string) {
					writeFile(t, path, minimalMP4(t, refusedPoster, defaultFiller))
					ffmpeg.refuses(t, refusedPoster)
				},
				wantRuns: []string{refusedPoster},
			},
			{
				// Grown in place past the cap: sparse, so cheap, and refused
				// before ffmpeg is forked.
				name: "a file larger than media.MaxPosterBytes",
				spoil: func(t *testing.T, _ *fakeFFmpeg, path string) {
					if err := os.Truncate(path, media.MaxPosterBytes+1); err != nil {
						t.Fatalf("growing the poster past the cap: %v", err)
					}
				},
				wantRuns: nil,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Status.State, Season.ImageID, which posters
				// ffmpeg was run for on the rescan, that nothing is cached under
				// the refused poster's identifier, and the root's unmatched_file
				// rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				const posterPath = "Dark/Staffel 01/poster.jpg"
				poster := writeUnder(t, series, posterPath, namedPosterJPEG(t, "Dark S1 poster", 20, 30))
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
				requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
					posterImageID(t, series, roots[0].ID, posterPath))
				firstExtractions := ffmpeg.extractions(t)

				tc.spoil(t, ffmpeg, poster)
				refused := posterImageID(t, series, roots[0].ID, posterPath)

				requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

				if gained := extractionsAfter(t, ffmpeg, firstExtractions); !slices.Equal(gained, tc.wantRuns) {
					t.Errorf("the rescan ran ffmpeg for %v, want %v", gained, tc.wantRuns)
				}
				checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
					"the poster there now yields no cover, and the old cover pictures a poster "+
						"that is gone")
				if cachedFrameExists(t, cacheDir, refused) {
					t.Errorf("something is cached under %q, the identifier of a poster that yielded "+
						"no cover", refused)
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}
	})

	t.Run("a poster that cannot be read keeps the cover the season has", func(t *testing.T) {
		// Attributes checked: Status.State, Season.ImageID against the first
		// scan's, that the earlier cover is still cached, and that nothing is
		// cached under the unreadable poster's identifier.
		t.Parallel()
		skipAsRoot(t)

		// A refused open says nothing about the poster: the file may be the
		// same picture behind a permission a NAS reset. Clearing the cover on
		// it would flicker the season's card with every such hiccup.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		const posterPath = "Dark/Staffel 01/poster.jpg"
		poster := writeUnder(t, series, posterPath, namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		before := posterImageID(t, series, roots[0].ID, posterPath)
		requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), before)

		// Rewritten as well as locked, so its identifier moves and the cache
		// cannot answer for it: the open has to be attempted.
		writeFile(t, poster, namedPosterJPEG(t, "Dark S1 poster", 40, 60))
		if err := os.Chmod(poster, 0o000); err != nil {
			t.Fatalf("making the poster unreadable: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(poster, 0o644); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("restoring the poster's mode: %v", err)
			}
		})
		unreadable := posterImageID(t, series, roots[0].ID, posterPath)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), before)
		if !cachedFrameExists(t, cacheDir, before) {
			t.Errorf("the cache lost %q, the cover the season still names", before)
		}
		if cachedFrameExists(t, cacheDir, unreadable) {
			t.Errorf("something is cached under %q, the identifier of a poster nobody could read", unreadable)
		}
	})

	t.Run("a scan with no ffmpeg composes nothing and reports no poster", func(t *testing.T) {
		// Attributes checked: Status.State, Season.ImageID, the root's
		// unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan", runScan(t, newScanner(t, db, newFFprobe(t)), scanner.Request{}))

		checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			"with no ffmpeg there is no cover, and an identifier naming a file nobody wrote is a "+
				"card with a broken picture")
		// Which files are posters is the walk's decision, made whether or not
		// anything can compose them.
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a scan with no ffmpeg keeps the cover a season has", func(t *testing.T) {
		// Attributes checked: Status.State, and Season.ImageID across a scan
		// with a thumbnailer and one without.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the first scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))
		cover := posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg")
		requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)

		requireCompleted(t, "the scan with no ffmpeg", runScan(t, newScanner(t, db, probe), scanner.Request{}))

		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)
	})

	t.Run("the Continue watching card of a postered season carries the composed cover", func(t *testing.T) {
		// Attributes checked: ContinueWatchingItem.SeasonImageID against the
		// recomputed identifier, and that the bytes cached under it decode as a
		// JPEG of 640x360.
		t.Parallel()

		if _, err := exec.LookPath("ffmpeg"); err != nil {
			t.Skip("skipping: ffmpeg is not on PATH")
		}
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: storagetest.DiscardLogger()})
		if err != nil {
			t.Fatalf("media.NewThumbnailer() = %v, want a Thumbnailer: ffmpeg was found on PATH a moment ago", err)
		}

		// The fake ffprobe still places the episode; the real ffmpeg cannot
		// decode its fixture into a frame, so the episode has no picture and the
		// season's card shows its own cover or nothing — which is what makes the
		// assertion below about the poster rather than a borrowed frame.
		db := openIndex(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 200, 300))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := scannerFrom(t, scanner.Options{
			DB:           db,
			Prober:       newFFprobe(t).prober(t),
			Extensions:   indexedExtensions,
			Logger:       storagetest.DiscardLogger(),
			Thumbnailer:  thumbnailer,
			ThumbnailDir: cacheDir,
		})

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		cover := posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg")
		episodes := episodesOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)
		if len(episodes) != 1 {
			t.Fatalf("Dark holds %d episodes, want 1", len(episodes))
		}
		recordProgress(t, db, library.ItemEpisode, episodes[0].ID)

		items, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, storage.NoLimit)
		if err != nil {
			t.Fatalf("listing continue-watching: %v", err)
		}
		var card *library.ContinueWatchingItem
		for i := range items {
			if items[i].ItemID == episodes[0].ID {
				card = &items[i]
			}
		}
		if card == nil {
			t.Fatalf("Continue watching lists %d items and none for the episode in progress", len(items))
		}
		if card.SeasonImageID == nil || *card.SeasonImageID != cover {
			t.Fatalf("ContinueWatchingItem.SeasonImageID = %s, want %q — the cover composed from the "+
				"season's poster", show(card.SeasonImageID), cover)
		}

		raw, err := os.ReadFile(filepath.Join(cacheDir, cover+".jpg"))
		if err != nil {
			t.Fatalf("reading the cached cover: %v", err)
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("jpeg.Decode(the cached cover) = %v, want a JPEG", err)
		}
		if got := img.Bounds().Size(); got != image.Pt(640, 360) {
			t.Errorf("the cached cover is %v, want 640x360 — the shape of every card (ADR 0036)", got)
		}
	})

	t.Run("the work a scan does for posters is bounded by the seasons it writes", func(t *testing.T) {
		t.Parallel()

		t.Run("199 planted numbered posters beside one real season", func(t *testing.T) {
			// Attributes checked: which files the fake ffmpeg was run for on the
			// first scan and on the rescan, that nothing is cached under any
			// planted poster's identifier, Season.ImageID, and the root's
			// unmatched_file rows.
			t.Parallel()

			// Every planted file is a valid JPEG carrying its own name, so a
			// composition of any one of them would show in the log by that name.
			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 20, 30))
			var planted []string
			for number := 2; number <= 200; number++ {
				relPath := fmt.Sprintf("Dark/season%04d-poster.jpg", number)
				writeUnder(t, series, relPath, namedPosterJPEG(t, relPath, 20, 30))
				planted = append(planted, relPath)
			}
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))

			checkRuns(t, "the first scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4",
				"Dark S1 poster", "Dark S1 poster")
			checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
				posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg"))
			for _, relPath := range planted {
				if id := posterImageID(t, series, roots[0].ID, relPath); cachedFrameExists(t, cacheDir, id) {
					t.Errorf("something is cached under %q, the cover of %s — the series has no such "+
						"season to ask for it", id, relPath)
				}
			}
			checkNothingReported(t, db, roots[0].ID)
			firstExtractions := ffmpeg.extractions(t)

			requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

			checkRuns(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions))
		})

		t.Run("a refused poster is tried once a scan", func(t *testing.T) {
			// Attributes checked: which files the fake ffmpeg was run for on each
			// of two scans, and Season.ImageID after each.
			t.Parallel()

			// A refusal caches nothing, so every scan asks again; what is bounded
			// is that it asks once, for the one season the poster is for.
			const refusedPoster = "Dark S1 not an image"
			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writeUnder(t, series, "Dark/Staffel 01/poster.jpg", minimalMP4(t, refusedPoster, defaultFiller))
			ffmpeg.refuses(t, refusedPoster)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))

			checkRuns(t, "the first scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4", refusedPoster)
			checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
				"its poster is not a picture ffmpeg will compose")
			firstExtractions := ffmpeg.extractions(t)

			requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

			checkRuns(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions), refusedPoster)
			checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
				"its poster is still not a picture ffmpeg will compose")
		})
	})

	t.Run("a refused season folder poster does not fall back to the numbered one", func(t *testing.T) {
		// Attributes checked: Season.ImageID, which files the fake ffmpeg was
		// run for, that nothing is cached under the numbered poster's
		// identifier, and the root's unmatched_file rows.
		t.Parallel()

		// What the household put in the season's own folder decides (ADR 0043),
		// also when it cannot be composed.
		const refusedPoster = "Dark S1 refused poster"
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", minimalMP4(t, refusedPoster, defaultFiller))
		writeUnder(t, series, "Dark/season01-poster.jpg", namedPosterJPEG(t, "Dark S1 numbered poster", 20, 30))
		ffmpeg.refuses(t, refusedPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			"the poster in the season's own folder was refused, and the numbered one does not stand in for it")
		checkRuns(t, "the scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4", refusedPoster)
		if numbered := posterImageID(t, series, roots[0].ID, "Dark/season01-poster.jpg"); cachedFrameExists(t, cacheDir, numbered) {
			t.Errorf("something is cached under %q, the numbered poster's cover — nothing asks for it "+
				"while the season folder holds a poster", numbered)
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("of two files claiming one season's poster the first in path order wins", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// winner is the path that sorts first, and its fixture name.
			winner, winnerName string
			// loser is the path that sorts after it, and its fixture name.
			loser, loserName string
		}{
			{
				// "poster.jpe" sorts before "poster.jpg".
				name:       "poster.jpeg beside poster.jpg in the season folder",
				winner:     "Dark/Staffel 01/poster.jpeg",
				winnerName: "Dark S1 poster.jpeg",
				loser:      "Dark/Staffel 01/poster.jpg",
				loserName:  "Dark S1 poster.jpg",
			},
			{
				// "season0" sorts before "season1".
				name:       "season01-poster.jpg beside season1-poster.jpg",
				winner:     "Dark/season01-poster.jpg",
				winnerName: "Dark season01-poster.jpg",
				loser:      "Dark/season1-poster.jpg",
				loserName:  "Dark season1-poster.jpg",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Season.ImageID after each of two scans,
				// which files the fake ffmpeg was run for on each, that nothing
				// is cached under the other file's identifier, and the root's
				// unmatched_file rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				// The loser is written first, so a choice by creation or
				// directory order rather than path order would pick it.
				writeUnder(t, series, tc.loser, namedPosterJPEG(t, tc.loserName, 24, 36))
				writeUnder(t, series, tc.winner, namedPosterJPEG(t, tc.winnerName, 20, 30))
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)
				winner := posterImageID(t, series, roots[0].ID, tc.winner)
				loser := posterImageID(t, series, roots[0].ID, tc.loser)

				requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))

				checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), winner)
				checkRuns(t, "the first scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4",
					tc.winnerName, tc.winnerName)
				firstExtractions := ffmpeg.extractions(t)

				requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

				checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), winner)
				checkRuns(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions))
				if cachedFrameExists(t, cacheDir, loser) {
					t.Errorf("something is cached under %q, the cover of %s — the other file holds the "+
						"season's claim", loser, tc.loser)
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}
	})

	t.Run("a season placed by its episode's tags alone takes the numbered poster", func(t *testing.T) {
		// Attributes checked: the series' seasons by Number and FolderName,
		// Season.ImageID, which files the fake ffmpeg was run for, that nothing
		// is cached under the folder poster's identifier, and the root's
		// unmatched_file rows.
		t.Parallel()

		// The episode sits in Season 01 but its tags place it in season 2, which
		// then has no folder (embeddedtags_test.go's scenario 8): only the
		// numbered poster can reach it, and the poster in Season 01 is no
		// season's, since no season is written with that folder.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Season 01/05 - Pilot.mp4")
		probe.printsDocumentFor(t, "05 - Pilot.mp4",
			tagged(`{"title":"Geheimnisse","season_number":"2","episode_sort":"3"}`))
		writeUnder(t, series, "Dark/season02-poster.jpg", namedPosterJPEG(t, "Dark S2 numbered poster", 20, 30))
		writeUnder(t, series, "Dark/Season 01/poster.jpg", namedPosterJPEG(t, "Dark Season 01 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		seasons := seasonsOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)
		if len(seasons) != 1 || seasons[0].Number != 2 || seasons[0].FolderName != "" {
			t.Fatalf("seasons = %+v, want season 2 alone, with no folder — the staging this "+
				"scenario is about", seasons)
		}
		checkSeasonCover(t, "Season{2}", seasons[0],
			posterImageID(t, series, roots[0].ID, "Dark/season02-poster.jpg"))
		checkRuns(t, "the scan", ffmpeg.extractions(t), "05 - Pilot.mp4",
			"Dark S2 numbered poster", "Dark S2 numbered poster")
		if folder := posterImageID(t, series, roots[0].ID, "Dark/Season 01/poster.jpg"); cachedFrameExists(t, cacheDir, folder) {
			t.Errorf("something is cached under %q, the cover of Season 01's poster — no season is "+
				"written with that folder", folder)
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a season folder's folder or cover image is its cover and poster beats folder beats cover", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// winner is the file that must become the season's cover.
			winner posterFile
			// losers are the other files claiming the same season, written
			// before the winner. Each sorts before it by path, so a choice by
			// path order alone would pick one of them.
			losers []posterFile
		}{
			{
				name:   "folder.jpg alone",
				winner: posterFile{"Dark/Staffel 01/folder.jpg", "Dark S1 folder"},
			},
			{
				name:   "cover.jpg alone",
				winner: posterFile{"Dark/Staffel 01/cover.jpg", "Dark S1 cover"},
			},
			{
				name:   "poster.jpg beside folder.jpg and cover.jpg",
				winner: posterFile{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
				losers: []posterFile{
					{"Dark/Staffel 01/cover.jpg", "Dark S1 cover"},
					{"Dark/Staffel 01/folder.jpg", "Dark S1 folder"},
				},
			},
			{
				name:   "folder.jpg beside cover.jpg",
				winner: posterFile{"Dark/Staffel 01/folder.jpg", "Dark S1 folder"},
				losers: []posterFile{{"Dark/Staffel 01/cover.jpg", "Dark S1 cover"}},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Season.ImageID, which files the fake ffmpeg
				// was run for, that nothing is cached under a loser's identifier,
				// and the root's unmatched_file rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				writePosters(t, series, tc.losers...)
				writePosters(t, series, tc.winner)
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

				requireCompleted(t, "the scan",
					runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

				checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
					posterImageID(t, series, roots[0].ID, tc.winner.relPath))
				checkRuns(t, "the scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4",
					tc.winner.name, tc.winner.name)
				for _, loser := range tc.losers {
					if id := posterImageID(t, series, roots[0].ID, loser.relPath); cachedFrameExists(t, cacheDir, id) {
						t.Errorf("something is cached under %q, the cover of %s — %s ranks above it",
							id, loser.relPath, tc.winner.relPath)
					}
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}
	})
}

// TestSeriesPosters covers scenarios 19 to 31. See the file header.
func TestSeriesPosters(t *testing.T) {
	t.Parallel()

	// seriesPoster is the series' own poster in every scenario below but 19,
	// and the fixture name the fake ffmpeg logs for it.
	seriesPoster := posterFile{"Dark/poster.jpg", "Dark series poster"}

	t.Run("a series' own poster, folder or cover image becomes the series' image", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// winner is the file that must become the series' image.
			winner posterFile
			// losers are the other files claiming the series, written before
			// the winner. Each sorts before it by path.
			losers []posterFile
		}{
			{
				name:   "poster.jpg alone",
				winner: posterFile{"Dark/poster.jpg", "Dark series poster"},
			},
			{
				name:   "folder.jpg alone",
				winner: posterFile{"Dark/folder.jpg", "Dark series folder"},
			},
			{
				name:   "cover.jpg alone",
				winner: posterFile{"Dark/cover.jpg", "Dark series cover"},
			},
			{
				name:   "poster.jpg beside folder.jpg and cover.jpg",
				winner: posterFile{"Dark/poster.jpg", "Dark series poster"},
				losers: []posterFile{
					{"Dark/cover.jpg", "Dark series cover"},
					{"Dark/folder.jpg", "Dark series folder"},
				},
			},
			{
				name:   "folder.jpg beside cover.jpg",
				winner: posterFile{"Dark/folder.jpg", "Dark series folder"},
				losers: []posterFile{{"Dark/cover.jpg", "Dark series cover"}},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Series.ImageID as listed and by id against
				// the recomputed identifier, the bytes cached under it, which
				// files the fake ffmpeg was run for, that nothing is cached
				// under a loser's identifier, and the root's unmatched_file rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				writePosters(t, series, tc.losers...)
				writePosters(t, series, tc.winner)
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

				requireCompleted(t, "the scan",
					runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

				cover := posterImageID(t, series, roots[0].ID, tc.winner.relPath)
				checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
					"the cover composed from the series' own poster, not a frame borrowed from an episode")
				if cachedFrameExists(t, cacheDir, cover) {
					if got := cachedFrame(t, cacheDir, cover); !slices.Equal(got, cannedJPEG) {
						t.Errorf("the series' cover is %d bytes, want the %d ffmpeg printed", len(got), len(cannedJPEG))
					}
				} else {
					t.Errorf("nothing is cached under %q, the cover the series names — getImage would "+
						"answer 404 for the series' card", cover)
				}
				// Once, though the series and its season both ask for it.
				checkRuns(t, "the scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4",
					tc.winner.name, tc.winner.name)
				for _, loser := range tc.losers {
					if id := posterImageID(t, series, roots[0].ID, loser.relPath); cachedFrameExists(t, cacheDir, id) {
						t.Errorf("something is cached under %q, the cover of %s — %s ranks above it",
							id, loser.relPath, tc.winner.relPath)
					}
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}
	})

	t.Run("a rescan of an untouched library composes the series' cover no more and writes no row", func(t *testing.T) {
		// Attributes checked: the lines the fake ffmpeg's log gained, the series
		// row's ImageID and UpdatedAt, each season row by sameSeasonRow and its
		// ImageID, and the rescan's Counts.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writePosters(t, series, seriesPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover)

		firstExtractions := ffmpeg.extractions(t)
		seriesBefore := seriesNamed(t, db, roots[0].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, seriesBefore.ID)

		// Timestamps are stored to the second; see scenario 6.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		requireCompleted(t, "the rescan", status)

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged series poster's cover "+
				"is found with one stat", gained)
		}
		seriesAfter := seriesNamed(t, db, roots[0].ID, "Dark")
		if !equal(seriesAfter.ImageID, seriesBefore.ImageID) || !seriesAfter.UpdatedAt.Equal(seriesBefore.UpdatedAt) {
			t.Errorf("Series{Dark} went from ImageID %s, UpdatedAt %v to ImageID %s, UpdatedAt %v across "+
				"a rescan of an untouched library, want the row unwritten", show(seriesBefore.ImageID),
				seriesBefore.UpdatedAt, show(seriesAfter.ImageID), seriesAfter.UpdatedAt)
		}
		seasonsAfter := seasonsOf(t, db, seriesAfter.ID)
		if len(seasonsAfter) != len(seasonsBefore) {
			t.Fatalf("Dark holds %d seasons after the rescan, want %d", len(seasonsAfter), len(seasonsBefore))
		}
		for i := range seasonsBefore {
			if !sameSeasonRow(seasonsAfter[i], seasonsBefore[i]) || !equal(seasonsAfter[i].ImageID, seasonsBefore[i].ImageID) {
				t.Errorf("Season{%d} went from %+v to %+v across a rescan of an untouched library, "+
					"want the row unwritten", seasonsBefore[i].Number, seasonsBefore[i], seasonsAfter[i])
			}
		}
		checkCounts(t, status.Counts, counts{seen: 2})
	})

	t.Run("a series with no poster carries its earliest episode's frame", func(t *testing.T) {
		// Attributes checked: Series.ImageID against the earliest episode's
		// frame identifier, and Season.ImageID of both seasons.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
			derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
			"with no poster of its own the series borrows its earliest episode's frame, as before #86")
		for _, number := range []int{1, 2} {
			checkNoSeasonCover(t, fmt.Sprintf("Season{%d}", number), seasonNumbered(t, db, roots[0].ID, "Dark", number),
				"neither the season nor the series has a poster")
		}
	})

	t.Run("a removed series poster returns the series to the episode frame", func(t *testing.T) {
		// Attributes checked: Series.ImageID and Season.ImageID of both seasons
		// after the scan that finds the poster gone, and whether the cover and
		// the episode frame are cached after a further clean scan.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writePosters(t, series, seriesPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover)
		requireSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)

		removeUnder(t, series, seriesPoster.relPath)
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

		frame := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), frame,
			"its poster is gone, so the series borrows its earliest episode's frame again")
		for _, number := range []int{1, 2} {
			checkNoSeasonCover(t, fmt.Sprintf("Season{%d}", number), seasonNumbered(t, db, roots[0].ID, "Dark", number),
				"the series' poster it borrowed is gone")
		}

		requireCompleted(t, "the later clean scan", runScan(t, s, scanner.Request{}))

		if cachedFrameExists(t, cacheDir, cover) {
			t.Errorf("the cache still holds %q, the cover of a series poster that is gone and that "+
				"nothing names — a clean scan of every root sweeps what nothing refers to", cover)
		}
		if !cachedFrameExists(t, cacheDir, frame) {
			t.Errorf("the sweep took %q, the frame the series names again", frame)
		}
	})

	t.Run("a series poster refused for its content gives the series the episode frame", func(t *testing.T) {
		t.Parallel()

		// refusedPoster is the fixture name the fake ffmpeg refuses: the poster
		// rewritten as something that is not an image at all.
		const refusedPoster = "Dark series not an image"
		tests := []struct {
			// name is the subtest's title.
			name string
			// spoil replaces the poster at path with one that yields no cover.
			spoil func(t *testing.T, ffmpeg *fakeFFmpeg, path string)
			// wantRuns are the posters ffmpeg must be run for on the rescan,
			// each counted once.
			wantRuns []string
		}{
			{
				name: "a file that is not an image",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, path string) {
					writeFile(t, path, minimalMP4(t, refusedPoster, defaultFiller))
					ffmpeg.refuses(t, refusedPoster)
				},
				wantRuns: []string{refusedPoster},
			},
			{
				name: "a file larger than media.MaxPosterBytes",
				spoil: func(t *testing.T, _ *fakeFFmpeg, path string) {
					if err := os.Truncate(path, media.MaxPosterBytes+1); err != nil {
						t.Fatalf("growing the poster past the cap: %v", err)
					}
				},
				wantRuns: nil,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Status.State, Series.ImageID against the
				// episode's frame, Season.ImageID, which posters ffmpeg was run
				// for on the rescan, that nothing is cached under the refused
				// poster's identifier, and the root's unmatched_file rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				writePosters(t, series, seriesPoster)
				poster := filepath.Join(series, filepath.FromSlash(seriesPoster.relPath))
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
				requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
					posterImageID(t, series, roots[0].ID, seriesPoster.relPath))
				firstExtractions := ffmpeg.extractions(t)

				tc.spoil(t, ffmpeg, poster)
				refused := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)

				requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

				checkRunsOnce(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions), tc.wantRuns...)
				checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
					derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
					"the poster there now yields no cover, so the series borrows its episode's frame, "+
						"neither nothing nor the cover of a poster that is gone")
				checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
					"the series' poster it would borrow yields no cover")
				if cachedFrameExists(t, cacheDir, refused) {
					t.Errorf("something is cached under %q, the identifier of a poster that yielded "+
						"no cover", refused)
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}

		t.Run("refused from the first scan", func(t *testing.T) {
			// Attributes checked: Status.State, Series.ImageID against the
			// episode's frame, Season.ImageID, which files ffmpeg was run for,
			// and the root's unmatched_file rows.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writeUnder(t, series, seriesPoster.relPath, minimalMP4(t, refusedPoster, defaultFiller))
			ffmpeg.refuses(t, refusedPoster)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

			requireCompleted(t, "the scan",
				runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

			checkRunsOnce(t, "the scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4", refusedPoster)
			checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
				derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
				"its poster yields no cover, so the series borrows its episode's frame")
			checkNoSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
				"the series' poster it would borrow yields no cover")
			checkNothingReported(t, db, roots[0].ID)
		})
	})

	t.Run("a series poster that cannot be read keeps the cover the series and its seasons have", func(t *testing.T) {
		// Attributes checked: Status.State, Series.ImageID and Season.ImageID
		// against the first scan's cover, that the cover is still cached, and
		// that nothing is cached under the unreadable poster's identifier.
		t.Parallel()
		skipAsRoot(t)

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, seriesPoster)
		poster := filepath.Join(series, filepath.FromSlash(seriesPoster.relPath))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		before := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), before)

		// Rewritten as well as locked, so its identifier moves and the cache
		// cannot answer for it: the open has to be attempted.
		writeFile(t, poster, namedPosterJPEG(t, seriesPoster.name, 40, 60))
		if err := os.Chmod(poster, 0o000); err != nil {
			t.Fatalf("making the poster unreadable: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(poster, 0o644); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("restoring the poster's mode: %v", err)
			}
		})
		unreadable := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), before,
			"a poster that could not be read says nothing about what it holds, so the stored cover stays")
		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), before)
		if !cachedFrameExists(t, cacheDir, before) {
			t.Errorf("the cache lost %q, the cover the series still names", before)
		}
		if cachedFrameExists(t, cacheDir, unreadable) {
			t.Errorf("something is cached under %q, the identifier of a poster nobody could read", unreadable)
		}
	})

	t.Run("a scan with no ffmpeg reports no series poster and gives the series no image", func(t *testing.T) {
		// Attributes checked: Status.State, Series.ImageID, and the root's
		// unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, seriesPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan", runScan(t, newScanner(t, db, newFFprobe(t)), scanner.Request{}))

		if got := seriesImageOf(t, db, roots[0].ID, "Dark"); got != nil {
			t.Errorf("Series{Dark}.ImageID = %q, want nil — with no ffmpeg there is neither a frame "+
				"nor a cover, and an identifier naming a file nobody wrote is a broken card", *got)
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a scan with no ffmpeg keeps the cover the series has", func(t *testing.T) {
		// Attributes checked: Status.State, Series.ImageID and Season.ImageID
		// across a scan with a thumbnailer and one without.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, seriesPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the first scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))
		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover)

		requireCompleted(t, "the scan with no ffmpeg", runScan(t, newScanner(t, db, probe), scanner.Request{}))

		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
			"the poster is still there and a scan that cannot compose keeps the cover it has")
		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)
	})

	t.Run("a series poster whose size or time changed gets a new cover", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// change alters the poster at path on disk.
			change func(t *testing.T, path string)
		}{
			{
				name: "rewritten at another size",
				change: func(t *testing.T, path string) {
					writeFile(t, path, namedPosterJPEG(t, seriesPoster.name, 40, 60))
				},
			},
			{
				name: "touched, its bytes the same",
				change: func(t *testing.T, path string) {
					later := time.Now().Add(time.Hour).Truncate(time.Second)
					if err := os.Chtimes(path, later, later); err != nil {
						t.Fatalf("moving the poster's modification time: %v", err)
					}
				},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Series.ImageID and Season.ImageID of both
				// seasons against the recomputed identifier, which poster ffmpeg
				// was run for on the rescan, and that nothing is cached under
				// the old identifier after it.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t,
					"Dark/Staffel 01/01 - Geheimnisse.mp4",
					"Dark/Staffel 02/01 - Anfang.mp4",
				)
				writePosters(t, series, seriesPoster)
				poster := filepath.Join(series, filepath.FromSlash(seriesPoster.relPath))
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
				before := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
				requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), before)
				firstExtractions := ffmpeg.extractions(t)

				tc.change(t, poster)
				after := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
				if after == before {
					t.Fatalf("the changed poster still derives %q; the change staged nothing", before)
				}

				requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

				if gained := extractionsAfter(t, ffmpeg, firstExtractions); !slices.Equal(gained, []string{seriesPoster.name, seriesPoster.name}) {
					t.Errorf("the rescan ran ffmpeg for %v, want twice, cover and portrait, for the changed poster alone, "+
						"however many seasons share it", gained)
				}
				checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), after,
					"the changed poster derives a new identifier, and the series moves to its cover")
				for _, number := range []int{1, 2} {
					checkSeasonCover(t, fmt.Sprintf("Season{%d}", number),
						seasonNumbered(t, db, roots[0].ID, "Dark", number), after)
				}
				if cachedFrameExists(t, cacheDir, before) {
					t.Errorf("the cache still holds %q, the cover of the series poster as it was — "+
						"nothing names it any more, and a clean scan sweeps it", before)
				}
			})
		}
	})

	t.Run("a season with no poster of its own takes the series' cover, after its own posters", func(t *testing.T) {
		// Attributes checked: Season.ImageID of seasons 1 to 4 against the
		// recomputed identifiers and against Series.ImageID, and which files
		// the fake ffmpeg was run for.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
			"Dark/Staffel 03/01 - Ende.mp4",
			"Dark/Staffel 04/01 - Zyklus.mp4",
		)
		writePosters(t, series,
			seriesPoster,
			posterFile{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
			posterFile{"Dark/season03-poster.jpg", "Dark S3 numbered poster"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
			"the cover composed from the series' own poster")
		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			posterImageID(t, series, roots[0].ID, "Dark/Staffel 01/poster.jpg"))
		checkSeasonCover(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2), cover)
		checkSeasonCover(t, "Season{3}", seasonNumbered(t, db, roots[0].ID, "Dark", 3),
			posterImageID(t, series, roots[0].ID, "Dark/season03-poster.jpg"))
		checkSeasonCover(t, "Season{4}", seasonNumbered(t, db, roots[0].ID, "Dark", 4), cover)
		checkRuns(t, "the scan", ffmpeg.extractions(t),
			"01 - Geheimnisse.mp4", "01 - Anfang.mp4", "01 - Ende.mp4", "01 - Zyklus.mp4",
			seriesPoster.name, seriesPoster.name, "Dark S1 poster", "Dark S1 poster",
			"Dark S3 numbered poster", "Dark S3 numbered poster")
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("the Continue watching card of a season with no poster carries the series' cover", func(t *testing.T) {
		// Attributes checked: ContinueWatchingItem.SeasonImageID against the
		// series poster's recomputed identifier and Series.ImageID.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, seriesPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		episodes := episodesOf(t, db, seriesNamed(t, db, roots[0].ID, "Dark").ID)
		if len(episodes) != 1 {
			t.Fatalf("Dark holds %d episodes, want 1", len(episodes))
		}
		recordProgress(t, db, library.ItemEpisode, episodes[0].ID)

		items, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, storage.NoLimit)
		if err != nil {
			t.Fatalf("listing continue-watching: %v", err)
		}
		var card *library.ContinueWatchingItem
		for i := range items {
			if items[i].ItemID == episodes[0].ID {
				card = &items[i]
			}
		}
		if card == nil {
			t.Fatalf("Continue watching lists %d items and none for the episode in progress", len(items))
		}
		if card.SeasonImageID == nil || *card.SeasonImageID != cover {
			t.Errorf("ContinueWatchingItem.SeasonImageID = %s, want %q — the series' cover, which a "+
				"season with no poster of its own borrows before an episode's frame",
				show(card.SeasonImageID), cover)
		}
		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
			"the card and the series name one cover")
	})

	t.Run("the work a scan does for posters is bounded with a series poster present", func(t *testing.T) {
		// Attributes checked: which files the fake ffmpeg was run for on the
		// first scan and on the rescan, that nothing is cached under any
		// planted poster's identifier, Series.ImageID, Season.ImageID, and the
		// root's unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, seriesPoster)
		var planted []string
		for number := 2; number <= 200; number++ {
			relPath := fmt.Sprintf("Dark/season%04d-poster.jpg", number)
			writeUnder(t, series, relPath, namedPosterJPEG(t, relPath, 20, 30))
			planted = append(planted, relPath)
		}
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))

		checkRuns(t, "the first scan", ffmpeg.extractions(t), "01 - Geheimnisse.mp4",
			seriesPoster.name, seriesPoster.name)
		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
			"the cover composed from the series' own poster")
		checkSeasonCover(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)
		for _, relPath := range planted {
			if id := posterImageID(t, series, roots[0].ID, relPath); cachedFrameExists(t, cacheDir, id) {
				t.Errorf("something is cached under %q, the cover of %s — the series has no such "+
					"season to ask for it", id, relPath)
			}
		}
		checkNothingReported(t, db, roots[0].ID)
		firstExtractions := ffmpeg.extractions(t)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		checkRuns(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions))
	})

	t.Run("a scan with no ffmpeg still returns a series whose poster was removed to its frame", func(t *testing.T) {
		// Attributes checked: Series.ImageID of both series and Season.ImageID
		// of each one's season after a scan with no thumbnailer.
		t.Parallel()

		// Babylon Berlin's poster keeps the root from being one with no
		// poster at all, whose covers is empty however the scan is equipped:
		// the scan with no ffmpeg knows its posters and cannot compose them.
		otherPoster := posterFile{"Babylon Berlin/poster.jpg", "Babylon series poster"}
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Babylon Berlin/Staffel 01/01 - Moka Efti.mp4",
		)
		writePosters(t, series, seriesPoster, otherPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the first scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))
		cover := posterImageID(t, series, roots[0].ID, seriesPoster.relPath)
		otherCover := posterImageID(t, series, roots[0].ID, otherPoster.relPath)
		requireSeriesCover(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover)
		requireSeasonCover(t, "Season{Dark 1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1), cover)
		requireSeriesCover(t, "Series{Babylon Berlin}", seriesImageOf(t, db, roots[0].ID, "Babylon Berlin"), otherCover)

		removeUnder(t, series, seriesPoster.relPath)
		requireCompleted(t, "the scan with no ffmpeg", runScan(t, newScanner(t, db, probe), scanner.Request{}))

		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
			derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
			"the walk was whole, so the poster is known gone, and a scan that cannot compose "+
				"still knows a cover whose poster has gone is not the series'")
		checkNoSeasonCover(t, "Season{Dark 1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1),
			"the series' poster it borrowed is gone")
		checkSeriesImage(t, "Series{Babylon Berlin}", seriesImageOf(t, db, roots[0].ID, "Babylon Berlin"),
			otherCover, "its poster is still there and a scan that cannot compose keeps the cover it has")
		checkSeasonCover(t, "Season{Babylon Berlin 1}", seasonNumbered(t, db, roots[0].ID, "Babylon Berlin", 1),
			otherCover)
	})

	t.Run("a scan with no ffmpeg moves a series off the frame of an episode that has left", func(t *testing.T) {
		// Attributes checked: Series.ImageID of both series after a scan with
		// no thumbnailer, against the remaining episode's frame and not the
		// removed one's.
		t.Parallel()

		// Frames need ffmpeg, so a first scan with one stages them; Babylon
		// Berlin's poster makes the root one whose posters the scan with no
		// ffmpeg knows and cannot compose, as in scenario 30.
		otherPoster := posterFile{"Babylon Berlin/poster.jpg", "Babylon series poster"}
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const (
			leaving   = "Dark/Staffel 01/01 - Geheimnisse.mp4"
			remaining = "Dark/Staffel 01/02 - Luegen.mp4"
		)
		series := writeTree(t, leaving, remaining, "Babylon Berlin/Staffel 01/01 - Moka Efti.mp4")
		writePosters(t, series, otherPoster)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the first scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))
		leavingFrame := derivedImageID(t, db, roots[0].ID, leaving)
		remainingFrame := derivedImageID(t, db, roots[0].ID, remaining)
		otherCover := posterImageID(t, series, roots[0].ID, otherPoster.relPath)
		if got := seriesImageOf(t, db, roots[0].ID, "Dark"); got == nil || *got != leavingFrame {
			t.Fatalf("after the first scan Series{Dark}.ImageID = %s, want %q, its earliest episode's "+
				"frame — there is nothing for the rest of this scenario to move", show(got), leavingFrame)
		}
		requireSeriesCover(t, "Series{Babylon Berlin}", seriesImageOf(t, db, roots[0].ID, "Babylon Berlin"), otherCover)

		removeUnder(t, series, leaving)
		requireCompleted(t, "the scan with no ffmpeg", runScan(t, newScanner(t, db, probe), scanner.Request{}))

		got := seriesImageOf(t, db, roots[0].ID, "Dark")
		checkSeriesImage(t, "Series{Dark}", got, remainingFrame,
			"the frame the remaining episode still carries, which seriesImage picks once the "+
				"episode the series borrowed from has left")
		if got != nil && *got == leavingFrame {
			t.Errorf("Series{Dark}.ImageID = %q, the frame of an episode that has left — no episode "+
				"names it any more, and a server without ffmpeg would show it for as long as it lacks one",
				leavingFrame)
		}
		checkSeriesImage(t, "Series{Babylon Berlin}", seriesImageOf(t, db, roots[0].ID, "Babylon Berlin"),
			otherCover, "its poster is still there and a scan that cannot compose keeps the cover it has")
	})
}

// seasonCoverWhy is the reason checkSeriesImage gives when a series with no
// poster of its own does not carry the cover of its first postered season.
const seasonCoverWhy = "with no poster of its own the series takes the cover of its first season " +
	"that has a poster, ahead of an episode's frame"

// checkSeriesOnSeasonCover fails the test unless the series in seriesFolder
// names, as its image, the cover of the season poster at posterPath, and
// unless the season numbered number names that same cover: the series takes
// the identifier the season row carries, not one of its own making.
func checkSeriesOnSeasonCover(t *testing.T, db *storage.DB, root, libraryID, seriesFolder string, number int, posterPath string) {
	t.Helper()

	want := posterImageID(t, root, libraryID, posterPath)
	season := seasonNumbered(t, db, libraryID, seriesFolder, number)
	checkSeasonCover(t, fmt.Sprintf("Season{%d}", number), season, want)
	got := seriesImageOf(t, db, libraryID, seriesFolder)
	checkSeriesImage(t, "Series{"+seriesFolder+"}", got, want, seasonCoverWhy+" — here "+posterPath)
	if season.ImageID != nil && !equal(got, season.ImageID) {
		t.Errorf("Series{%s}.ImageID = %s and Season{%d}.ImageID = %q, want one identifier — the "+
			"series names the season's own cover", seriesFolder, show(got), number, *season.ImageID)
	}
}

// requireSeriesOnSeasonCover is checkSeriesOnSeasonCover as the precondition of
// a scenario about what a later scan does to the cover the first one gave: it
// stops the test when the first scan left the series anywhere else.
func requireSeriesOnSeasonCover(t *testing.T, db *storage.DB, root, libraryID, seriesFolder, posterPath string) string {
	t.Helper()

	want := posterImageID(t, root, libraryID, posterPath)
	if got := seriesImageOf(t, db, libraryID, seriesFolder); got == nil || *got != want {
		t.Fatalf("after the first scan Series{%s}.ImageID = %s, want %q, the cover of %s — %s; "+
			"there is nothing for the rest of this scenario to keep, move or clear",
			seriesFolder, show(got), want, posterPath, seasonCoverWhy)
	}
	return want
}

// TestSeriesSeasonPosters covers scenarios 35 to 38. See the file header.
func TestSeriesSeasonPosters(t *testing.T) {
	t.Parallel()

	t.Run("a series with no poster of its own takes its first postered season's cover", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// episodes are the video files below the root, one a season.
			episodes []string
			// posters are the season posters, written in the order given.
			posters []posterFile
			// winner is the poster whose cover the series must take, and
			// season the number of the season it is for.
			winner string
			season int
		}{
			{
				name:     "a poster in Season 1",
				episodes: []string{"Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4"},
				posters:  []posterFile{{"Dark/Season 1/poster.jpg", "Dark S1 poster"}},
				winner:   "Dark/Season 1/poster.jpg",
				season:   1,
			},
			{
				name:     "posters in Season 1 and Season 2",
				episodes: []string{"Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4"},
				// Season 2's is written first, so a choice by creation order
				// would pick it.
				posters: []posterFile{
					{"Dark/Season 2/poster.jpg", "Dark S2 poster"},
					{"Dark/Season 1/poster.jpg", "Dark S1 poster"},
				},
				winner: "Dark/Season 1/poster.jpg",
				season: 1,
			},
			{
				// "Season 10" sorts before "Season 2" by path, so only the
				// season number picks season 2.
				name:     "posters in Season 2 and Season 10",
				episodes: []string{"Dark/Season 2/01 - Anfang.mp4", "Dark/Season 10/01 - Zyklus.mp4"},
				posters: []posterFile{
					{"Dark/Season 10/poster.jpg", "Dark S10 poster"},
					{"Dark/Season 2/poster.jpg", "Dark S2 poster"},
				},
				winner: "Dark/Season 2/poster.jpg",
				season: 2,
			},
			{
				name:     "a poster in Season 2 alone",
				episodes: []string{"Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4"},
				posters:  []posterFile{{"Dark/Season 2/poster.jpg", "Dark S2 poster"}},
				winner:   "Dark/Season 2/poster.jpg",
				season:   2,
			},
			{
				// Staffel 00 is season 0 (see scenario 3), first by number and
				// by path alike: only the specials-last rule passes it over.
				name:     "posters in the specials and season 1",
				episodes: []string{"Dark/Staffel 00/01 - Weihnachten.mp4", "Dark/Staffel 01/01 - Geheimnisse.mp4"},
				posters: []posterFile{
					{"Dark/Staffel 00/poster.jpg", "Dark S0 poster"},
					{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
				},
				winner: "Dark/Staffel 01/poster.jpg",
				season: 1,
			},
			{
				name:     "a poster in the specials alone",
				episodes: []string{"Dark/Staffel 00/01 - Weihnachten.mp4", "Dark/Staffel 01/01 - Geheimnisse.mp4"},
				posters:  []posterFile{{"Dark/Staffel 00/poster.jpg", "Dark S0 poster"}},
				winner:   "Dark/Staffel 00/poster.jpg",
				season:   0,
			},
			{
				name:     "season01-poster.jpg in the series folder alone",
				episodes: []string{"Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4"},
				posters:  []posterFile{{"Dark/season01-poster.jpg", "Dark S1 numbered poster"}},
				winner:   "Dark/season01-poster.jpg",
				season:   1,
			},
			{
				// "Dark/Season 2/poster.jpg" sorts before
				// "Dark/season01-poster.jpg" by path, and a folder poster before
				// a numbered one by kind: only season-by-season order picks
				// season 1's numbered poster.
				name:     "season 1's numbered poster beside season 2's folder poster",
				episodes: []string{"Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4"},
				posters: []posterFile{
					{"Dark/Season 2/poster.jpg", "Dark S2 poster"},
					{"Dark/season01-poster.jpg", "Dark S1 numbered poster"},
				},
				winner: "Dark/season01-poster.jpg",
				season: 1,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Series.ImageID as listed and by id against
				// the winning poster's recomputed identifier and the winning
				// season's ImageID, and not the earliest episode's frame.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, tc.episodes...)
				writePosters(t, series, tc.posters...)
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

				requireCompleted(t, "the scan",
					runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

				checkSeriesOnSeasonCover(t, db, series, roots[0].ID, "Dark", tc.season, tc.winner)
			})
		}
	})

	t.Run("a refused first season poster leaves the series on its episode frame", func(t *testing.T) {
		t.Parallel()

		// refusedPoster is the fixture name the fake ffmpeg refuses.
		const refusedPoster = "Dark S1 not an image"
		const (
			firstEpisode = "Dark/Season 1/01 - Geheimnisse.mp4"
			firstPoster  = "Dark/Season 1/poster.jpg"
			laterPoster  = "Dark/Season 2/poster.jpg"
		)

		t.Run("replacing a poster that had given the series its cover", func(t *testing.T) {
			// Attributes checked: Status.State, Series.ImageID after the first
			// scan against season 1's cover, and after the rescan against the
			// episode's frame and not season 2's cover.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, firstEpisode, "Dark/Season 2/01 - Anfang.mp4")
			writePosters(t, series,
				posterFile{firstPoster, "Dark S1 poster"},
				posterFile{laterPoster, "Dark S2 poster"},
			)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
			requireSeriesOnSeasonCover(t, db, series, roots[0].ID, "Dark", firstPoster)

			writeFile(t, filepath.Join(series, filepath.FromSlash(firstPoster)),
				minimalMP4(t, refusedPoster, defaultFiller))
			ffmpeg.refuses(t, refusedPoster)

			requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

			got := seriesImageOf(t, db, roots[0].ID, "Dark")
			checkSeriesImage(t, "Series{Dark}", got, derivedImageID(t, db, roots[0].ID, firstEpisode),
				"the first season poster found decides, and it yields no cover")
			if later := posterImageID(t, series, roots[0].ID, laterPoster); got != nil && *got == later {
				t.Errorf("Series{Dark}.ImageID = %q, season 2's cover — a refused first poster does not "+
					"fall through to a later season's", later)
			}
		})

		t.Run("refused from the first scan", func(t *testing.T) {
			// Attributes checked: Status.State, and Series.ImageID against the
			// episode's frame and not season 2's cover.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, firstEpisode, "Dark/Season 2/01 - Anfang.mp4")
			writeUnder(t, series, firstPoster, minimalMP4(t, refusedPoster, defaultFiller))
			writePosters(t, series, posterFile{laterPoster, "Dark S2 poster"})
			ffmpeg.refuses(t, refusedPoster)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

			requireCompleted(t, "the scan",
				runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

			got := seriesImageOf(t, db, roots[0].ID, "Dark")
			checkSeriesImage(t, "Series{Dark}", got, derivedImageID(t, db, roots[0].ID, firstEpisode),
				"the first season poster found decides, and it yields no cover")
			if later := posterImageID(t, series, roots[0].ID, laterPoster); got != nil && *got == later {
				t.Errorf("Series{Dark}.ImageID = %q, season 2's cover — a refused first poster does not "+
					"fall through to a later season's", later)
			}
		})
	})

	t.Run("a rescan of an untouched library leaves a series on a season's cover unwritten", func(t *testing.T) {
		// Attributes checked: Series.ImageID and UpdatedAt across the rescan,
		// the rescan's Counts, and the series attribute of each scan's
		// posterSummaryMessage record.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const poster = "Dark/Season 1/poster.jpg"
		series := writeTree(t, "Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4")
		writePosters(t, series, posterFile{poster, "Dark S1 poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		requireSeriesOnSeasonCover(t, db, series, roots[0].ID, "Dark", poster)
		seriesBefore := seriesNamed(t, db, roots[0].ID, "Dark")

		// Timestamps are stored to the second; see scenario 6.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		requireCompleted(t, "the rescan", status)

		seriesAfter := seriesNamed(t, db, roots[0].ID, "Dark")
		if !equal(seriesAfter.ImageID, seriesBefore.ImageID) || !seriesAfter.UpdatedAt.Equal(seriesBefore.UpdatedAt) {
			t.Errorf("Series{Dark} went from ImageID %s, UpdatedAt %v to ImageID %s, UpdatedAt %v across "+
				"a rescan of an untouched library, want the row unwritten", show(seriesBefore.ImageID),
				seriesBefore.UpdatedAt, show(seriesAfter.ImageID), seriesAfter.UpdatedAt)
		}
		checkCounts(t, status.Counts, counts{seen: 2})

		summaries := posterSummaries(t, recorder)
		if len(summaries) != 2 {
			t.Fatalf("the two scans logged %d %q records, want 2 — one each:\n%s", len(summaries),
				posterSummaryMessage, recorder.written())
		}
		checkPosterSummary(t, "the first scan", summaries[0], "Serien", map[string]int{"series": 1})
		checkPosterSummary(t, "the rescan", summaries[1], "Serien", map[string]int{"series": 1})
	})

	t.Run("a removed season poster returns the series to its episode frame", func(t *testing.T) {
		// Attributes checked: Series.ImageID against season 1's cover after the
		// first scan, and against the episode's frame after the scan that finds
		// the poster gone.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const (
			episode = "Dark/Season 1/01 - Geheimnisse.mp4"
			poster  = "Dark/Season 1/poster.jpg"
		)
		series := writeTree(t, episode, "Dark/Season 2/01 - Anfang.mp4")
		writePosters(t, series, posterFile{poster, "Dark S1 poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		requireSeriesOnSeasonCover(t, db, series, roots[0].ID, "Dark", poster)

		removeUnder(t, series, poster)
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

		checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"),
			derivedImageID(t, db, roots[0].ID, episode),
			"its season's poster is gone and no other season has one, so the series borrows its "+
				"earliest episode's frame again")
	})
}

// posterSummaryMessage is the msg of the one INFO record a scan logs for a
// root whose walk saw posters: what the pass made of them.
const posterSummaryMessage = "resolved posters"

// posterSummaries returns every record recorder holds whose msg is
// posterSummaryMessage, at any level, decoded into maps in the order they were
// written. A map rather than logRecord, whose fields name none of the counts.
func posterSummaries(t *testing.T, recorder *logRecorder) []map[string]any {
	t.Helper()

	var found []map[string]any
	for line := range strings.Lines(recorder.written()) {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		if fields["msg"] == posterSummaryMessage {
			found = append(found, fields)
		}
	}
	return found
}

// checkPosterSummary fails the test unless summary is an INFO record naming
// wantLibrary whose integer attributes hold each value in want. An attribute
// want does not name is not looked at.
func checkPosterSummary(t *testing.T, label string, summary map[string]any, wantLibrary string, want map[string]int) {
	t.Helper()

	if summary["level"] != "INFO" {
		t.Errorf("%s: the %q record is at level %v, want INFO — %v", label, posterSummaryMessage,
			summary["level"], summary)
	}
	if summary["library"] != wantLibrary {
		t.Errorf("%s: the %q record names library %v, want %q — %v", label, posterSummaryMessage,
			summary["library"], wantLibrary, summary)
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		// encoding/json decodes every JSON number into a float64.
		got, ok := summary[key].(float64)
		if !ok || got != float64(want[key]) {
			t.Errorf("%s: the %q record has %s=%v, want %d — %v", label, posterSummaryMessage, key,
				summary[key], want[key], summary)
		}
	}
}

// TestPosterSummary covers scenarios 32 to 34. See the file header.
func TestPosterSummary(t *testing.T) {
	t.Parallel()

	// seriesPoster is the series' own poster in every scenario below.
	seriesPoster := posterFile{"Dark/poster.jpg", "Dark series poster"}

	t.Run("a scan logs one summary of a root's posters, and a rescan finds the cover cached", func(t *testing.T) {
		// Attributes checked, after each of two scans: the number of summary
		// records, and the new one's level, library, composed, cached,
		// refused, kept and series, and seasons after the first.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfang.mp4",
		)
		writePosters(t, series, seriesPoster)
		seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		summaries := posterSummaries(t, recorder)
		if len(summaries) != 1 {
			t.Fatalf("the first scan logged %d %q records, want 1 — one line for the root says what "+
				"became of its posters:\n%s", len(summaries), posterSummaryMessage, recorder.written())
		}
		// Both seasons have no poster of their own and fall back to the series'.
		checkPosterSummary(t, "the first scan", summaries[0], "Serien", map[string]int{
			"composed": 1, "cached": 0, "refused": 0, "kept": 0, "series": 1, "seasons": 2,
		})

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))
		summaries = posterSummaries(t, recorder)
		if len(summaries) != 2 {
			t.Fatalf("the two scans logged %d %q records, want 2 — one each:\n%s", len(summaries),
				posterSummaryMessage, recorder.written())
		}
		checkPosterSummary(t, "the rescan", summaries[1], "Serien", map[string]int{
			"composed": 0, "cached": 1, "refused": 0, "kept": 0, "series": 1,
		})
	})

	t.Run("a root with no poster logs no summary, and a postered movie root logs one", func(t *testing.T) {
		// Attributes checked: the libraries the summary records name.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		postered := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, postered, seriesPoster)
		bare := writeTree(t, "Babylon Berlin/Staffel 01/01 - Moka Efti.mp4")
		films := writeTree(t, "Casablanca (1942)/Casablanca.mp4")
		writePosters(t, films, posterFile{"Casablanca (1942)/poster.jpg", "Casablanca poster"})
		seedRoots(t, db,
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: postered},
			library.Library{Name: "Archiv", Type: library.TypeSeries, Path: bare},
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		)
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		summaries := posterSummaries(t, recorder)
		var named []string
		for _, summary := range summaries {
			name, _ := summary["library"].(string)
			named = append(named, name)
		}
		slices.Sort(named)
		if want := []string{"Filme", "Serien"}; !slices.Equal(named, want) {
			t.Errorf("the scan logged %q records naming %q, want one each naming %q — a root with no "+
				"poster has nothing to summarise, and a movie root's film posters are read since #109",
				posterSummaryMessage, named, want)
		}
	})

	t.Run("a refused series poster is counted as refused", func(t *testing.T) {
		// Attributes checked: the summary's level, library, composed, refused
		// and series.
		t.Parallel()

		// refusedPoster is the fixture name the fake ffmpeg refuses.
		const refusedPoster = "Dark series not an image"
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, seriesPoster.relPath, minimalMP4(t, refusedPoster, defaultFiller))
		ffmpeg.refuses(t, refusedPoster)
		seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		summaries := posterSummaries(t, recorder)
		if len(summaries) != 1 {
			t.Fatalf("the scan logged %d %q records, want 1:\n%s", len(summaries), posterSummaryMessage,
				recorder.written())
		}
		checkPosterSummary(t, "the scan", summaries[0], "Serien", map[string]int{
			"composed": 0, "refused": 1, "series": 0,
		})
	})
}

// unattachedPosterMessage is the msg of the INFO record a scan logs for a
// poster it found and could attach to no indexed series, season or film (#86,
// #109).
const unattachedPosterMessage = "a poster matched no indexed title"

// portraitImageID recomputes the identifier of the portrait a scan should
// compose from the poster at relPath under root: posterImageID's derivation
// under media.PortraitPosterRecipe, so a cover and a portrait of one poster
// differ only by recipe.
func portraitImageID(t *testing.T, root, libraryID, relPath string) string {
	t.Helper()

	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		t.Fatalf("stating the poster %q: %v", relPath, err)
	}
	id, err := library.ImageID(testImageIDKey, media.PortraitPosterRecipe, libraryID, relPath,
		info.Size(), info.ModTime().UnixNano())
	if err != nil {
		t.Fatalf("library.ImageID(%q) = %v, want an identifier", relPath, err)
	}
	return id
}

// seriesPosterOf returns the PosterID of the series in seriesFolder under a
// root, as the listing carries it, and fails the test unless the lookup by id
// carries the same.
func seriesPosterOf(t *testing.T, db *storage.DB, libraryID, seriesFolder string) *string {
	t.Helper()

	listed := seriesNamed(t, db, libraryID, seriesFolder)
	got, err := db.Series().Get(t.Context(), listed.ID)
	if err != nil {
		t.Fatalf("reading the series %q back by id: %v", seriesFolder, err)
	}
	if !equal(got.PosterID, listed.PosterID) {
		t.Errorf("Series{%s}.PosterID is %s read by id and %s listed, want one value", seriesFolder,
			show(got.PosterID), show(listed.PosterID))
	}
	return listed.PosterID
}

// checkPosterID fails the test unless got names want, a portrait's identifier.
func checkPosterID(t *testing.T, subject string, got *string, want, why string) {
	t.Helper()

	if got == nil || *got != want {
		t.Errorf("%s.PosterID = %s, want %q — %s", subject, show(got), want, why)
	}
}

// checkNoPosterID fails the test unless got is nil.
func checkNoPosterID(t *testing.T, subject string, got *string, why string) {
	t.Helper()

	if got != nil {
		t.Errorf("%s.PosterID = %q, want nil — %s", subject, *got, why)
	}
}

// morePostersMessage is the msg of the one INFO record a scan logs for a root
// with more unattached posters than it names, counting the rest (#86).
const morePostersMessage = "more posters matched no indexed title"

// posterRefusedMessage is the msg of the WARN record logged for a poster one
// of whose pictures ffmpeg refused for its content; its recipe attribute says
// which picture.
const posterRefusedMessage = "a poster could not be composed into a cover"

// posterUnreadMessage is the msg of the WARN record logged for a poster one of
// whose pictures could not be composed for a reason that says nothing about
// the file; its recipe attribute says which picture.
const posterUnreadMessage = "a poster could not be read"

// recordsWithMessage returns every record recorder holds whose msg is msg,
// decoded into maps in the order they were written.
func recordsWithMessage(t *testing.T, recorder *logRecorder, msg string) []map[string]any {
	t.Helper()

	var found []map[string]any
	for line := range strings.Lines(recorder.written()) {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		if fields["msg"] == msg {
			found = append(found, fields)
		}
	}
	return found
}

// unattachedPosterRecords returns every record recorder holds whose msg is
// unattachedPosterMessage, decoded into maps in the order they were written.
func unattachedPosterRecords(t *testing.T, recorder *logRecorder) []map[string]any {
	t.Helper()

	return recordsWithMessage(t, recorder, unattachedPosterMessage)
}

// checkPictureWarning fails the test unless recorder holds exactly one WARN
// record whose msg is msg for the poster at file under recipe, naming library
// Serien, and none for that poster under any other recipe: a warning for one
// picture of a poster says which.
func checkPictureWarning(t *testing.T, recorder *logRecorder, msg, file, recipe string) {
	t.Helper()

	matching := 0
	for _, record := range recordsWithMessage(t, recorder, msg) {
		if record["file"] != file {
			continue
		}
		if record["recipe"] != recipe {
			t.Errorf("a %q record for %q carries recipe %v, want only %q — the picture that failed is "+
				"the only one warned about: %v", msg, file, record["recipe"], recipe, record)
			continue
		}
		matching++
		if record["level"] != "WARN" || record["library"] != "Serien" {
			t.Errorf("the %q record for %q is at level %v naming library %v, want WARN and %q: %v", msg, file,
				record["level"], record["library"], "Serien", record)
		}
	}
	if matching != 1 {
		t.Errorf("the scan logged %d %q records for %q under recipe %q, want 1:\n%s", matching, msg, file,
			recipe, recorder.written())
	}
}

// TestPortraitPosters covers scenarios 39 to 48. See the file header.
func TestPortraitPosters(t *testing.T) {
	t.Parallel()

	t.Run("a season folder's poster gives the season a cover and a portrait", func(t *testing.T) {
		// Attributes checked: Season.ImageID and Season.PosterID against their
		// recomputed identifiers, that they differ, and that a file is cached
		// under each.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const poster = "Dark/Staffel 01/poster.jpg"
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, posterFile{poster, "Dark S1 poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		cover := posterImageID(t, series, roots[0].ID, poster)
		portrait := portraitImageID(t, series, roots[0].ID, poster)
		checkSeasonCover(t, "Season{1}", season, cover)
		checkPosterID(t, "Season{1}", season.PosterID, portrait,
			"the portrait composed from the season's poster, named from its path, size and time under "+
				"media.PortraitPosterRecipe")
		if season.ImageID != nil && season.PosterID != nil && *season.ImageID == *season.PosterID {
			t.Errorf("Season{1}.ImageID and PosterID are both %q, want two pictures: a 16:9 cover and a "+
				"2:3 portrait of one poster are two files", *season.PosterID)
		}
		for _, id := range []string{cover, portrait} {
			if !cachedFrameExists(t, cacheDir, id) {
				t.Errorf("nothing is cached under %q, a picture the season names — getImage would answer "+
					"404 for its card", id)
			}
		}
	})

	t.Run("the cached portrait is a 480x720 JPEG", func(t *testing.T) {
		// Attributes checked: that the bytes cached under Season.PosterID decode
		// as a JPEG, and its bounds.
		t.Parallel()

		if _, err := exec.LookPath("ffmpeg"); err != nil {
			t.Skip("skipping: ffmpeg is not on PATH")
		}
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: storagetest.DiscardLogger()})
		if err != nil {
			t.Fatalf("media.NewThumbnailer() = %v, want a Thumbnailer: ffmpeg was found on PATH a moment ago", err)
		}

		db := openIndex(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Staffel 01/poster.jpg", namedPosterJPEG(t, "Dark S1 poster", 200, 300))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := scannerFrom(t, scanner.Options{
			DB:           db,
			Prober:       newFFprobe(t).prober(t),
			Extensions:   indexedExtensions,
			Logger:       storagetest.DiscardLogger(),
			Thumbnailer:  thumbnailer,
			ThumbnailDir: cacheDir,
		})

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		if season.PosterID == nil {
			t.Fatal("Season{1}.PosterID = nil, want the portrait composed from its poster")
		}
		raw, err := os.ReadFile(filepath.Join(cacheDir, *season.PosterID+".jpg"))
		if err != nil {
			t.Fatalf("reading the cached portrait: %v", err)
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("jpeg.Decode(the cached portrait) = %v, want a JPEG", err)
		}
		if got := img.Bounds().Size(); got != image.Pt(480, 720) {
			t.Errorf("the cached portrait is %v, want 480x720 — the shape of a portrait series card", got)
		}
	})

	t.Run("a series takes its portrait as it takes its cover", func(t *testing.T) {
		t.Parallel()

		t.Run("with no poster of its own, its first postered season's", func(t *testing.T) {
			// Attributes checked: Series.PosterID as listed and by id against
			// season 2's PosterID and the recomputed identifier.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			const poster = "Dark/Season 2/poster.jpg"
			series := writeTree(t, "Dark/Season 1/01 - Geheimnisse.mp4", "Dark/Season 2/01 - Anfang.mp4")
			writePosters(t, series, posterFile{poster, "Dark S2 poster"})
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

			requireCompleted(t, "the scan",
				runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

			want := portraitImageID(t, series, roots[0].ID, poster)
			checkPosterID(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2).PosterID, want,
				"the portrait composed from the season's own poster")
			checkPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"), want,
				"with no poster of its own the series takes the portrait of its first season that has a "+
					"poster, in the order it takes that season's cover (ADR 0045)")
		})

		t.Run("its own poster wins and is the fallback of a season with none", func(t *testing.T) {
			// Attributes checked: Series.PosterID, and Season.PosterID of seasons
			// 1 and 2, against the recomputed identifiers.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			const (
				seriesPoster = "Dark/poster.jpg"
				seasonPoster = "Dark/Staffel 01/poster.jpg"
			)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4", "Dark/Staffel 02/01 - Anfang.mp4")
			writePosters(t, series,
				posterFile{seriesPoster, "Dark series poster"},
				posterFile{seasonPoster, "Dark S1 poster"},
			)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

			requireCompleted(t, "the scan",
				runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

			own := portraitImageID(t, series, roots[0].ID, seriesPoster)
			checkPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"), own,
				"the series' own poster wins over any season's, as for its cover")
			checkPosterID(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID,
				portraitImageID(t, series, roots[0].ID, seasonPoster),
				"the season's own poster decides its portrait")
			checkPosterID(t, "Season{2}", seasonNumbered(t, db, roots[0].ID, "Dark", 2).PosterID, own,
				"a season with no poster of its own takes the series' portrait, as it takes its cover")
		})
	})

	t.Run("a series or season no poster reaches has no portrait, and removing the poster clears it", func(t *testing.T) {
		t.Parallel()

		t.Run("no poster at all", func(t *testing.T) {
			// Attributes checked: Series.PosterID and Season.PosterID.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

			requireCompleted(t, "the scan",
				runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

			checkNoPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"),
				"no poster reaches it, and a portrait card falls back to the cover rather than a frame")
			checkNoPosterID(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID,
				"no poster reaches it")
		})

		t.Run("the season's only poster removed", func(t *testing.T) {
			// Attributes checked: Season.PosterID and Series.PosterID after the
			// first scan and after the scan that finds the poster gone.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			const poster = "Dark/Staffel 01/poster.jpg"
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writePosters(t, series, posterFile{poster, "Dark S1 poster"})
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
			portrait := portraitImageID(t, series, roots[0].ID, poster)
			if got := seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID; got == nil || *got != portrait {
				t.Fatalf("after the first scan Season{1}.PosterID = %s, want %q — there is nothing for "+
					"the rest of this scenario to clear", show(got), portrait)
			}

			removeUnder(t, series, poster)
			requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

			checkNoPosterID(t, "Season{1}", seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID,
				"its poster is gone, and a portrait of a poster nobody can see any more is not the season's")
			checkNoPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"),
				"the season poster it took its portrait from is gone and nothing else reaches it")
		})
	})

	t.Run("an unchanged rescan composes nothing and leaves both pictures", func(t *testing.T) {
		// Attributes checked: the lines the fake ffmpeg's log gained, and the
		// series' and season's ImageID and PosterID across the rescan.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const poster = "Dark/Staffel 01/poster.jpg"
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, posterFile{poster, "Dark S1 poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		portrait := portraitImageID(t, series, roots[0].ID, poster)
		seasonBefore := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		seriesBefore := seriesNamed(t, db, roots[0].ID, "Dark")
		if seasonBefore.PosterID == nil || *seasonBefore.PosterID != portrait {
			t.Fatalf("after the first scan Season{1}.PosterID = %s, want %q — there is nothing for the "+
				"rescan to leave alone", show(seasonBefore.PosterID), portrait)
		}
		firstExtractions := ffmpeg.extractions(t)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged poster's cover and portrait "+
				"are both found in the cache with one stat each", gained)
		}
		seasonAfter := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		seriesAfter := seriesNamed(t, db, roots[0].ID, "Dark")
		for _, pair := range []struct {
			// subject names the row and the picture.
			subject string
			// before and after are its values around the rescan.
			before, after *string
		}{
			{"Season{1}.ImageID", seasonBefore.ImageID, seasonAfter.ImageID},
			{"Season{1}.PosterID", seasonBefore.PosterID, seasonAfter.PosterID},
			{"Series{Dark}.ImageID", seriesBefore.ImageID, seriesAfter.ImageID},
			{"Series{Dark}.PosterID", seriesBefore.PosterID, seriesAfter.PosterID},
		} {
			if !equal(pair.after, pair.before) {
				t.Errorf("%s went from %s to %s across a rescan of an untouched library, want it unchanged",
					pair.subject, show(pair.before), show(pair.after))
			}
		}
	})

	t.Run("the sweep keeps a referenced portrait and removes one whose poster was removed", func(t *testing.T) {
		// Attributes checked: whether each season's portrait is cached after
		// the scan that finds one poster gone and a further clean scan.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const (
			gonePoster = "Dark/Staffel 01/poster.jpg"
			keptPoster = "Dark/Staffel 02/poster.jpg"
		)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4", "Dark/Staffel 02/01 - Anfang.mp4")
		writePosters(t, series,
			posterFile{gonePoster, "Dark S1 poster"},
			posterFile{keptPoster, "Dark S2 poster"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		gone := portraitImageID(t, series, roots[0].ID, gonePoster)
		kept := portraitImageID(t, series, roots[0].ID, keptPoster)
		for _, id := range []string{gone, kept} {
			if !cachedFrameExists(t, cacheDir, id) {
				t.Fatalf("after the first scan nothing is cached under %q, a portrait — there is nothing "+
					"for the sweep to keep or remove", id)
			}
		}

		removeUnder(t, series, gonePoster)
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))
		requireCompleted(t, "the later clean scan", runScan(t, s, scanner.Request{}))

		if cachedFrameExists(t, cacheDir, gone) {
			t.Errorf("the cache still holds %q, the portrait of a poster that is gone and that no row "+
				"names — a clean scan of every root sweeps what nothing refers to", gone)
		}
		if !cachedFrameExists(t, cacheDir, kept) {
			t.Errorf("the sweep took %q, a portrait season 2 still names — its portrait card would answer "+
				"404 until the next scan composed it again", kept)
		}
	})

	t.Run("a poster the scan attaches to nothing is logged once, a looked-for one not", func(t *testing.T) {
		t.Parallel()

		// strays are the posters no series or season of the tree looks for,
		// in every case: Extras is no season folder, and Dark has no season 9.
		strays := []posterFile{
			{"Dark/Extras/poster.jpg", "Dark Extras poster"},
			{"Dark/season09-poster.jpg", "Dark S9 poster"},
		}
		tests := []struct {
			// name is the subtest's title.
			name string
			// lookedFor are the posters beside the strays that season 1 or the
			// series looks for, whether or not it takes them.
			lookedFor []posterFile
		}{
			{
				name: "a numbered poster season 1's folder poster takes precedence over",
				lookedFor: []posterFile{
					{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
					{"Dark/season01-poster.jpg", "Dark S1 numbered poster"},
				},
			},
			{
				// folder.jpg loses to poster.jpg for the one key both claim, so
				// it is not even among the posters the root holds.
				name: "the series' own poster, and a folder.jpg it outranks, beside the season's",
				lookedFor: []posterFile{
					{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
					{"Dark/season01-poster.jpg", "Dark S1 numbered poster"},
					{"Dark/poster.jpg", "Dark series poster"},
					{"Dark/folder.jpg", "Dark series folder image"},
				},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the records whose msg is
				// unattachedPosterMessage, their level, library and file
				// attributes, one per stray file, and none naming a looked-for
				// poster.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
				writePosters(t, series, append(slices.Clone(tc.lookedFor), strays...)...)
				seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

				records := unattachedPosterRecords(t, recorder)
				byFile := map[string]int{}
				for _, record := range records {
					file, _ := record["file"].(string)
					byFile[file]++
					if record["level"] != "INFO" {
						t.Errorf("the %q record for %q is at level %v, want INFO — a stray poster is worth "+
							"seeing, not a fault", unattachedPosterMessage, file, record["level"])
					}
					if record["library"] != "Serien" {
						t.Errorf("the %q record for %q names library %v, want %q", unattachedPosterMessage, file,
							record["library"], "Serien")
					}
				}
				for _, stray := range strays {
					if byFile[stray.relPath] != 1 {
						t.Errorf("the scan logged %d %q records for %q, want exactly 1 — a poster the household "+
							"put where no series or season picks it up is otherwise silent:\n%s",
							byFile[stray.relPath], unattachedPosterMessage, stray.relPath, recorder.written())
					}
				}
				for _, file := range tc.lookedFor {
					if byFile[file.relPath] != 0 {
						t.Errorf("the scan logged %d %q records for %q, want none — the series or season 1 "+
							"looked for it, and a nearer or higher-ranked poster taking precedence is not a "+
							"poster that matched nothing", byFile[file.relPath], unattachedPosterMessage,
							file.relPath)
					}
				}
				if len(records) != len(strays) {
					t.Errorf("the scan logged %d %q records, want %d, one per stray poster", len(records),
						unattachedPosterMessage, len(strays))
				}
			})
		}
	})

	t.Run("a portrait refused beside a cover that was made costs the row its portrait only", func(t *testing.T) {
		t.Parallel()

		const poster = "Dark/Staffel 01/poster.jpg"
		// posterName is the fixture name the fake refuses the portrait of.
		const posterName = "Dark S1 poster"

		t.Run("refused on the first scan", func(t *testing.T) {
			// Attributes checked: Season.ImageID against the recomputed cover,
			// Season.PosterID and Series.PosterID (nil), Series.ImageID, and the
			// posterRefusedMessage record's level, library, file and recipe.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writePosters(t, series, posterFile{poster, posterName})
			ffmpeg.refusesPortrait(t, posterName)
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

			cover := posterImageID(t, series, roots[0].ID, poster)
			season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
			checkSeasonCover(t, "Season{1}", season, cover)
			checkNoPosterID(t, "Season{1}", season.PosterID,
				"its portrait was refused, and a portrait the row never had is none")
			checkSeriesImage(t, "Series{Dark}", seriesImageOf(t, db, roots[0].ID, "Dark"), cover,
				"the series takes its first postered season's cover, which was made")
			checkNoPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"),
				"the poster it takes its cover from has no portrait")
			if !cachedFrameExists(t, cacheDir, cover) {
				t.Errorf("nothing is cached under %q, the cover the season names", cover)
			}
			checkPictureWarning(t, recorder, posterRefusedMessage, poster, media.PortraitPosterRecipe)
		})

		t.Run("refused after the poster changed, where the row had a portrait", func(t *testing.T) {
			// Attributes checked: Season.ImageID against the new cover,
			// Season.PosterID and Series.PosterID (nil), and the
			// posterRefusedMessage record's level, library, file and recipe.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
			writePosters(t, series, posterFile{poster, posterName})
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
			first := portraitImageID(t, series, roots[0].ID, poster)
			if got := seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID; got == nil || *got != first {
				t.Fatalf("after the first scan Season{1}.PosterID = %s, want %q — there is no portrait for "+
					"the refusal to clear", show(got), first)
			}

			// Another size, so another fingerprint: both pictures are asked for
			// again, and the cache cannot answer for the portrait.
			writeUnder(t, series, poster, namedPosterJPEG(t, posterName, 40, 60))
			ffmpeg.refusesPortrait(t, posterName)
			requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

			season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
			checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, poster))
			checkNoPosterID(t, "Season{1}", season.PosterID,
				"the poster's portrait was refused for its content, and the old portrait is of a file that "+
					"is no longer there")
			checkNoPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"),
				"the poster it takes its pictures from now has no portrait")
			checkPictureWarning(t, recorder, posterRefusedMessage, poster, media.PortraitPosterRecipe)
		})
	})

	t.Run("a portrait that could not be judged beside a cover that was made keeps the row's portrait", func(t *testing.T) {
		// Attributes checked: Season.ImageID against the new cover,
		// Season.PosterID and Series.PosterID against the first scan's
		// portrait, and the posterUnreadMessage record's level, library, file
		// and recipe.
		t.Parallel()

		const (
			poster     = "Dark/Staffel 01/poster.jpg"
			posterName = "Dark S1 poster"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, posterFile{poster, posterName})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		first := portraitImageID(t, series, roots[0].ID, poster)
		if got := seasonNumbered(t, db, roots[0].ID, "Dark", 1).PosterID; got == nil || *got != first {
			t.Fatalf("after the first scan Season{1}.PosterID = %s, want %q — there is no portrait for the "+
				"rescan to keep", show(got), first)
		}

		// A changed poster, so the portrait is composed again rather than found
		// in the cache, and ffmpeg dies of a signal composing it.
		writeUnder(t, series, poster, namedPosterJPEG(t, posterName, 40, 60))
		ffmpeg.killedComposingPortrait(t, posterName)
		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		season := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, poster))
		checkPosterID(t, "Season{1}", season.PosterID, first,
			"a portrait that could not be judged this scan keeps what the row held, on the cover's own "+
				"rule for a poster that could not be read")
		checkPosterID(t, "Series{Dark}", seriesPosterOf(t, db, roots[0].ID, "Dark"), first,
			"the series takes the season poster's pictures, and keeps its portrait on the same rule")
		checkPictureWarning(t, recorder, posterUnreadMessage, poster, media.PortraitPosterRecipe)
	})

	t.Run("the unattached-poster lines are bounded", func(t *testing.T) {
		// Attributes checked: the unattachedPosterMessage records, their count
		// and file attributes in order; and the morePostersMessage records,
		// their count, level, library and more attribute.
		t.Parallel()

		// planted is 25 numbered posters for seasons Dark does not have, in
		// path order: two digits each, so path order is numeric order.
		var planted []posterFile
		for number := 50; number < 75; number++ {
			planted = append(planted, posterFile{
				relPath: fmt.Sprintf("Dark/season%d-poster.jpg", number),
				name:    fmt.Sprintf("Dark S%d poster", number),
			})
		}
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		writePosters(t, series, planted...)
		seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		var named []string
		for _, record := range unattachedPosterRecords(t, recorder) {
			file, _ := record["file"].(string)
			named = append(named, file)
		}
		var want []string
		for _, file := range planted[:20] {
			want = append(want, file.relPath)
		}
		if !slices.Equal(named, want) {
			t.Errorf("the scan named %q in %q records, want the first 20 in path order, %q — a poster is a "+
				"file anyone can plant by the thousand, and each line names one", named,
				unattachedPosterMessage, want)
		}

		more := recordsWithMessage(t, recorder, morePostersMessage)
		if len(more) != 1 {
			t.Fatalf("the scan logged %d %q records, want 1 counting the rest:\n%s", len(more),
				morePostersMessage, recorder.written())
		}
		if more[0]["level"] != "INFO" || more[0]["library"] != "Serien" {
			t.Errorf("the %q record is at level %v naming library %v, want INFO and %q: %v",
				morePostersMessage, more[0]["level"], more[0]["library"], "Serien", more[0])
		}
		// encoding/json decodes every JSON number into a float64.
		if got, ok := more[0]["more"].(float64); !ok || got != 5 {
			t.Errorf("the %q record has more=%v, want 5, the posters not named: %v", morePostersMessage,
				more[0]["more"], more[0])
		}
	})
}

// skippedSeasonFolder is the season folder scenarios 49 and 50 make unreadable
// between their two scans.
const skippedSeasonFolder = "Dark/Staffel 02"

// skippedSeasonRescan is what scenarios 49 and 50 read back: the cache
// directory, and each season's row after the clean first scan and after the
// rescan that skipped skippedSeasonFolder.
type skippedSeasonRescan struct {
	// cacheDir is the thumbnail cache both scans wrote to and the rescan swept.
	cacheDir string
	// before holds seasons 1 and 2 by number as the first scan left them.
	before map[int]library.Season
	// after holds seasons 1 and 2 by number as the rescan left them.
	after map[int]library.Season
}

// scanWithSkippedSeason stages Dark/Staffel 01 and skippedSeasonFolder, each
// with a poster and an episode and the second also with a season.nfo, scans
// them cleanly, makes skippedSeasonFolder unreadable and scans again, and
// returns both scans' season rows. It fails the test now unless the first scan
// gave both seasons a cover, a portrait and season 2 its description, and
// unless the rescan completed and reported skippedSeasonFolder as unreadable:
// without those there is nothing for the scenarios to keep, or no skip.
func scanWithSkippedSeason(t *testing.T) skippedSeasonRescan {
	t.Helper()

	db := openIndex(t)
	probe := newFFprobe(t)
	ffmpeg := newFFmpeg(t)
	cacheDir := newCacheDir(t)
	series := writeTree(t,
		"Dark/Staffel 01/01 - Geheimnisse.mp4",
		skippedSeasonFolder+"/01 - Anfang.mp4",
	)
	writePosters(t, series,
		posterFile{"Dark/Staffel 01/poster.jpg", "Dark S1 poster"},
		posterFile{skippedSeasonFolder + "/poster.jpg", "Dark S2 poster"},
	)
	writeUnder(t, series, skippedSeasonFolder+"/season.nfo", nfo("season", "Der zweite Zyklus."))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
	s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

	requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
	rescan := skippedSeasonRescan{cacheDir: cacheDir, before: map[int]library.Season{}, after: map[int]library.Season{}}
	for number, poster := range map[int]string{1: "Dark/Staffel 01/poster.jpg", 2: skippedSeasonFolder + "/poster.jpg"} {
		season := seasonNumbered(t, db, roots[0].ID, "Dark", number)
		subject := fmt.Sprintf("Season{%d}", number)
		requireSeasonCover(t, subject, season, posterImageID(t, series, roots[0].ID, poster))
		if want := portraitImageID(t, series, roots[0].ID, poster); season.PosterID == nil || *season.PosterID != want {
			t.Fatalf("after the first scan %s.PosterID = %s, want %q — there is no portrait to keep",
				subject, show(season.PosterID), want)
		}
		rescan.before[number] = season
	}
	if want := new("Der zweite Zyklus."); !equal(rescan.before[2].Description, want) {
		t.Fatalf("after the first scan Season{2}.Description = %s, want %s — there is no description to keep",
			show(rescan.before[2].Description), show(want))
	}

	// Mode 000 refuses the open itself, so the walk skips the whole folder on
	// every platform rather than retaining the files in it.
	folder := filepath.Join(series, filepath.FromSlash(skippedSeasonFolder))
	if err := os.Chmod(folder, 0o000); err != nil {
		t.Fatalf("making %s unreadable: %v", skippedSeasonFolder, err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(folder, 0o755); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("restoring the mode of %s so it can be removed: %v", skippedSeasonFolder, err)
		}
	})

	requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))
	skipped := fmt.Sprintf("%s: %s", skippedSeasonFolder, scanner.ReasonSubtreeUnreadable)
	if reported := unmatchedPairs(unmatchedFor(t, db, roots[0].ID)); !slices.Contains(reported, skipped) {
		t.Fatalf("the rescan reported %q, want it to hold %q — the walk did not skip the folder, so "+
			"this scenario stages nothing", reported, skipped)
	}
	for number := range rescan.before {
		rescan.after[number] = seasonNumbered(t, db, roots[0].ID, "Dark", number)
	}
	return rescan
}

// TestSeasonFolderSkippedByTheWalk covers scenarios 49 and 50. See the file
// header.
func TestSeasonFolderSkippedByTheWalk(t *testing.T) {
	t.Parallel()

	t.Run("the skipped season keeps its cover and portrait, and both stay cached", func(t *testing.T) {
		// Attributes checked: Season.ImageID and Season.PosterID of seasons 1 and
		// 2 against the first scan's, and that a file is cached under each after
		// the rescan's sweep.
		t.Parallel()
		skipAsRoot(t)

		rescan := scanWithSkippedSeason(t)

		for _, number := range []int{1, 2} {
			before, after := rescan.before[number], rescan.after[number]
			why := "the season's folder was readable and its poster unchanged"
			if number == 2 {
				why = "the walk could not read the season's folder, so it never saw the poster there, " +
					"and a poster not seen is not a poster that is gone (#91)"
			}
			if !equal(after.ImageID, before.ImageID) {
				t.Errorf("Season{%d}.ImageID = %s after the rescan, want %s, the first scan's — %s",
					number, show(after.ImageID), show(before.ImageID), why)
			}
			if !equal(after.PosterID, before.PosterID) {
				t.Errorf("Season{%d}.PosterID = %s after the rescan, want %s, the first scan's — %s",
					number, show(after.PosterID), show(before.PosterID), why)
			}
			for _, id := range []*string{before.ImageID, before.PosterID} {
				if !cachedFrameExists(t, rescan.cacheDir, *id) {
					t.Errorf("the rescan's sweep took %q, a picture of Season{%d}'s poster — its card would "+
						"answer 404 until a later clean scan composed it again", *id, number)
				}
			}
		}
	})

	t.Run("the skipped season keeps the description its season.nfo gave it", func(t *testing.T) {
		// Attributes checked: Season.Description of season 2 against the first
		// scan's.
		t.Parallel()
		skipAsRoot(t)

		rescan := scanWithSkippedSeason(t)

		if before, after := rescan.before[2], rescan.after[2]; !equal(after.Description, before.Description) {
			t.Errorf("Season{2}.Description = %s after the rescan, want %s, the first scan's — the walk "+
				"could not read the season's folder, so it never saw the season.nfo there (#91)",
				show(after.Description), show(before.Description))
		}
	})
}

// posterRunMarker is the -format_whitelist every poster composition carries,
// the cover's and the portrait's alike, and no frame extraction does: what
// scenario 51 reads posterRefusingFFmpeg's log for.
const posterRunMarker = "jpeg_pipe,png_pipe"

// posterRefusingFFmpeg is a shell script standing in for an ffmpeg built
// without the box blur the cover's filter graph needs, together with the log
// it appends every invocation to.
//
// It passes media.NewThumbnailer's frame argv and descriptor checks, which a
// clean exit satisfies, and refuses any argv carrying boxblur the way such a
// build does: one line on standard error and exit status 1.
type posterRefusingFFmpeg struct {
	// binary is the script, for media.ThumbnailOptions{Binary: ...}.
	binary string
	// invocationsPath is the file the script appends one line to per run, its
	// argv joined by spaces. It does not exist until the first run.
	invocationsPath string
}

// newPosterRefusingFFmpeg writes posterRefusingFFmpeg's script into the
// test's own temporary directory.
func newPosterRefusingFFmpeg(t *testing.T) posterRefusingFFmpeg {
	t.Helper()

	dir := t.TempDir()
	fake := posterRefusingFFmpeg{
		binary:          filepath.Join(dir, "ffmpeg"),
		invocationsPath: filepath.Join(dir, "invocations.log"),
	}
	script := "#!/bin/sh\n" +
		fmt.Sprintf("printf '%%s\\n' \"$*\" >> '%s'\n", fake.invocationsPath) +
		"for arg in \"$@\"; do\n" +
		"\tcase \"$arg\" in\n" +
		"\t*boxblur*)\n" +
		"\t\tprintf '%s\\n' 'No such filter: boxblur' >&2\n" +
		"\t\texit 1\n" +
		"\t\t;;\n" +
		"\tesac\n" +
		"done\n" +
		"exit 0\n"
	fakeexec.WriteScript(t, fake.binary, []byte(script))
	return fake
}

// invocations returns one line per run of the fake so far, in order, and nil
// when it never ran.
func (f posterRefusingFFmpeg) invocations(t *testing.T) []string {
	t.Helper()

	raw, err := os.ReadFile(f.invocationsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the poster-refusing ffmpeg's log: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// TestPosterCompositionUnavailable covers scenario 51. See the file header.
func TestPosterCompositionUnavailable(t *testing.T) {
	t.Parallel()

	t.Run("a scan whose ffmpeg cannot compose posters keeps the season's pictures and warns of no poster", func(t *testing.T) {
		// Attributes checked: Status.State; Season.ImageID and
		// Season.PosterID against the first scan's; that a file is cached
		// under each after the rescan; the lines the refusing fake's log
		// gained during the rescan; and the msg of every WARN record the
		// rescan logged.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		cacheDir := newCacheDir(t)
		const posterPath = "Dark/Staffel 01/poster.jpg"
		series := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		poster := writeUnder(t, series, posterPath, namedPosterJPEG(t, "Dark S1 poster", 20, 30))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the first scan",
			runScan(t, thumbnailingScanner(t, db, probe, newFFmpeg(t), cacheDir), scanner.Request{}))
		before := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		requireSeasonCover(t, "Season{1}", before, posterImageID(t, series, roots[0].ID, posterPath))
		if want := portraitImageID(t, series, roots[0].ID, posterPath); before.PosterID == nil || *before.PosterID != want {
			t.Fatalf("after the first scan Season{1}.PosterID = %s, want %q — there is no portrait to keep",
				show(before.PosterID), want)
		}

		// Rewritten so that both identifiers move and the cache cannot answer
		// for the poster: an unchanged one would be found cached and never
		// asked of ffmpeg, and the rescan would pass on any build.
		writeFile(t, poster, namedPosterJPEG(t, "Dark S1 poster", 40, 60))

		ffmpeg := newPosterRefusingFFmpeg(t)
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
			Binary: ffmpeg.binary,
			Logger: storagetest.DiscardLogger(),
		})
		if err != nil {
			t.Fatalf("media.NewThumbnailer() over an ffmpeg that cannot compose posters = %v, want a "+
				"Thumbnailer: it still grabs frames", err)
		}
		constructed := len(ffmpeg.invocations(t))
		s, recorder := recordingScannerFrom(t, scanner.Options{
			DB:           db,
			Prober:       probe.prober(t),
			Extensions:   indexedExtensions,
			Thumbnailer:  thumbnailer,
			ThumbnailDir: cacheDir,
		})

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		after := seasonNumbered(t, db, roots[0].ID, "Dark", 1)
		why := "this ffmpeg cannot compose any poster, which says nothing about this one, so the season " +
			"keeps what it has as it does with no ffmpeg at all"
		if !equal(after.ImageID, before.ImageID) {
			t.Errorf("Season{1}.ImageID = %s after the rescan, want %s, the first scan's — %s",
				show(after.ImageID), show(before.ImageID), why)
		}
		if !equal(after.PosterID, before.PosterID) {
			t.Errorf("Season{1}.PosterID = %s after the rescan, want %s, the first scan's — %s",
				show(after.PosterID), show(before.PosterID), why)
		}
		for _, id := range []*string{before.ImageID, before.PosterID} {
			if !cachedFrameExists(t, cacheDir, *id) {
				t.Errorf("the rescan's sweep took %q, a picture Season{1} still names — its card would "+
					"answer 404", *id)
			}
		}
		for _, line := range ffmpeg.invocations(t)[constructed:] {
			if strings.Contains(line, posterRunMarker) {
				t.Errorf("the rescan ran ffmpeg as %q, a poster composition, want none — the Thumbnailer "+
					"found at startup that this ffmpeg cannot compose one", line)
			}
		}
		for _, record := range recorder.warnings(t) {
			if strings.Contains(record.Message, "poster") {
				t.Errorf("the rescan warned %q, want no poster warning — the startup warning said it once, "+
					"and a line per poster per scan is what #87 removes: %s", record.Message, record.Raw)
			}
		}
	})
}

// requireMoviePortrait fails the test now unless a film names want as its
// portrait: the precondition of every scenario about what a later scan does to
// the portrait the first one gave.
func requireMoviePortrait(t *testing.T, subject string, got *string, want string) {
	t.Helper()

	if got == nil || *got != want {
		t.Fatalf("after the first scan %s.PosterID = %s, want %q — the scan composed no portrait from the "+
			"film's poster, so there is nothing for the rest of this scenario to keep or clear",
			subject, show(got), want)
	}
}

// TestMoviePosters covers scenarios 52 to 60. See the file header.
func TestMoviePosters(t *testing.T) {
	t.Parallel()

	// film is the video every scenario but two indexes, and stemPoster the
	// <stem>-poster beside it.
	const (
		film       = "Film (2001)/Film (2001).mp4"
		stemPoster = "Film (2001)/Film (2001)-poster.jpg"
	)

	t.Run("a film's stem poster gives it a portrait and leaves its frame", func(t *testing.T) {
		// Attributes checked: Movie.PosterID and Movie.ImageID against their
		// recomputed identifiers, that they differ, that the portrait is cached
		// and no 16:9 cover is, and the root's unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		writePosters(t, films, posterFile{stemPoster, "Film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		movie := movieNamed(t, db, roots[0].ID, "Film")
		portrait := portraitImageID(t, films, roots[0].ID, stemPoster)
		checkPosterID(t, "Movie{Film}", movie.PosterID, portrait,
			"the portrait composed from <video name>-poster beside the film, named from the poster's path, "+
				"size and time under media.PortraitPosterRecipe")
		checkImageID(t, "Movie{Film}", movie.ImageID, derivedImageID(t, db, roots[0].ID, film))
		if movie.ImageID != nil && movie.PosterID != nil && *movie.ImageID == *movie.PosterID {
			t.Errorf("Movie{Film}.ImageID and PosterID are both %q, want the frame and the portrait: the "+
				"poster never stands in for the frame (ADR 0047)", *movie.PosterID)
		}
		if !cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("nothing is cached under %q, the portrait the film names — getImage would answer 404 "+
				"for its card", portrait)
		}
		if cover := posterImageID(t, films, roots[0].ID, stemPoster); cachedFrameExists(t, cacheDir, cover) {
			t.Errorf("a 16:9 cover is cached under %q, want none — a film's poster is composed into the "+
				"portrait alone (ADR 0047)", cover)
		}
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("an unchanged rescan neither composes nor rewrites the film", func(t *testing.T) {
		// Attributes checked: the lines the fake ffmpeg's log gained, and
		// Movie.PosterID, ImageID and UpdatedAt across the rescan.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		writePosters(t, films, posterFile{stemPoster, "Film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		before := movieNamed(t, db, roots[0].ID, "Film")
		requireMoviePortrait(t, "Movie{Film}", before.PosterID, portraitImageID(t, films, roots[0].ID, stemPoster))
		firstExtractions := ffmpeg.extractions(t)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged poster's portrait is found in "+
				"the cache with one stat", gained)
		}
		after := movieNamed(t, db, roots[0].ID, "Film")
		if !equal(after.PosterID, before.PosterID) {
			t.Errorf("Movie{Film}.PosterID went from %s to %s across a rescan of an untouched library, want it "+
				"unchanged", show(before.PosterID), show(after.PosterID))
		}
		if !equal(after.ImageID, before.ImageID) {
			t.Errorf("Movie{Film}.ImageID went from %s to %s across a rescan of an untouched library, want it "+
				"unchanged", show(before.ImageID), show(after.ImageID))
		}
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("Movie{Film}.UpdatedAt moved from %v to %v across a rescan of an untouched library, want "+
				"it unchanged — a film whose row would not change is not written", before.UpdatedAt, after.UpdatedAt)
		}
	})

	t.Run("removing the poster clears the film's portrait", func(t *testing.T) {
		// Attributes checked: Movie.PosterID after the first scan and after the
		// scan that finds the poster gone, and Movie.ImageID after it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		writePosters(t, films, posterFile{stemPoster, "Film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		requireMoviePortrait(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			portraitImageID(t, films, roots[0].ID, stemPoster))

		removeUnder(t, films, stemPoster)
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

		movie := movieNamed(t, db, roots[0].ID, "Film")
		checkNoPosterID(t, "Movie{Film}", movie.PosterID,
			"its poster is gone, and a portrait of a poster nobody can see any more is not the film's")
		checkImageID(t, "Movie{Film}", movie.ImageID, derivedImageID(t, db, roots[0].ID, film))
	})

	t.Run("a folder's poster is the portrait of the one film in that folder", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the folder poster's
		// recomputed portrait identifier.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const folderPoster = "Film (2001)/poster.jpg"
		films := writeTree(t, film)
		writePosters(t, films, posterFile{folderPoster, "Film folder poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			portraitImageID(t, films, roots[0].ID, folderPoster),
			"the film is alone in its folder, so the folder's poster.jpg is its poster")
	})

	t.Run("a folder's poster in a folder of two films is neither's and is logged as attached to nothing", func(t *testing.T) {
		// Attributes checked: Movie.PosterID of both films, that nothing is
		// cached under the folder poster's portrait, and the
		// unattachedPosterMessage records naming it, by count, level, library
		// and file.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const folderPoster = "Pair/poster.jpg"
		films := writeTree(t, "Pair/Alpha.mp4", "Pair/Beta.mp4")
		writePosters(t, films, posterFile{folderPoster, "Pair folder poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		for _, title := range []string{"Alpha", "Beta"} {
			checkNoPosterID(t, "Movie{"+title+"}", movieNamed(t, db, roots[0].ID, title).PosterID,
				"the folder holds two films, so its poster is neither's")
		}
		if portrait := portraitImageID(t, films, roots[0].ID, folderPoster); cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("a portrait is cached under %q, the poster no film may use — it was composed though "+
				"nothing asked for it", portrait)
		}
		matching := 0
		for _, record := range unattachedPosterRecords(t, recorder) {
			if record["file"] != folderPoster {
				continue
			}
			matching++
			if record["level"] != "INFO" || record["library"] != "Filme" {
				t.Errorf("the %q record for %q is at level %v naming library %v, want INFO and %q: %v",
					unattachedPosterMessage, folderPoster, record["level"], record["library"], "Filme", record)
			}
		}
		if matching != 1 {
			t.Errorf("the scan logged %d %q records for %q, want 1 — a poster no film looked for is "+
				"otherwise silent:\n%s", matching, unattachedPosterMessage, folderPoster, recorder.written())
		}
	})

	t.Run("a stem poster beats a folder poster beside it", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the stem poster's
		// recomputed portrait identifier and not the folder poster's, and that
		// nothing is cached under the folder poster's.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const folderPoster = "Film (2001)/poster.jpg"
		films := writeTree(t, film)
		writePosters(t, films,
			posterFile{stemPoster, "Film stem poster"},
			posterFile{folderPoster, "Film folder poster"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		movie := movieNamed(t, db, roots[0].ID, "Film")
		folderPortrait := portraitImageID(t, films, roots[0].ID, folderPoster)
		checkPosterID(t, "Movie{Film}", movie.PosterID, portraitImageID(t, films, roots[0].ID, stemPoster),
			"<video name>-poster is nearer the film than the folder's poster.jpg, and the nearest decides")
		if movie.PosterID != nil && *movie.PosterID == folderPortrait {
			t.Errorf("Movie{Film}.PosterID is %q, the folder poster's portrait, want the stem poster's", folderPortrait)
		}
		if cachedFrameExists(t, cacheDir, folderPortrait) {
			t.Errorf("a portrait is cached under %q, the folder poster the stem poster outranks — it was "+
				"composed though the nearer file decided", folderPortrait)
		}
	})

	t.Run("a movie root's summary counts its portraits, composed once and then found cached", func(t *testing.T) {
		// Attributes checked, after each of two scans: the number of summary
		// records, the new one's level, library, composed, cached, refused,
		// kept and movies, and the files the fake ffmpeg was run for.
		t.Parallel()

		// stemName is the fixture name the stem poster carries, which the
		// fake ffmpeg logs.
		const stemName = "Film stem poster"
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		writePosters(t, films, posterFile{stemPoster, stemName})
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		summaries := posterSummaries(t, recorder)
		if len(summaries) != 1 {
			t.Fatalf("the first scan logged %d %q records, want 1:\n%s", len(summaries),
				posterSummaryMessage, recorder.written())
		}
		checkPosterSummary(t, "the first scan", summaries[0], "Filme", map[string]int{
			"composed": 1, "cached": 0, "refused": 0, "kept": 0, "movies": 1,
		})
		// One run for the film's frame and one for the poster's portrait: no
		// 16:9 cover is composed of a film's poster (ADR 0047).
		checkRuns(t, "the first scan", ffmpeg.extractions(t), "Film (2001).mp4", stemName)
		firstExtractions := ffmpeg.extractions(t)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))
		summaries = posterSummaries(t, recorder)
		if len(summaries) != 2 {
			t.Fatalf("the two scans logged %d %q records, want 2 — one each:\n%s", len(summaries),
				posterSummaryMessage, recorder.written())
		}
		checkPosterSummary(t, "the rescan", summaries[1], "Filme", map[string]int{
			"composed": 0, "cached": 1, "refused": 0, "kept": 0, "movies": 1,
		})
		checkRuns(t, "the rescan", extractionsAfter(t, ffmpeg, firstExtractions))
	})

	t.Run("a refused stem poster leaves the film with no portrait and the folder poster unasked", func(t *testing.T) {
		// stemName is the fixture name the refused stem poster carries.
		const stemName = "Film stem poster refused"
		// folderPoster is the valid poster beside it that must not stand in.
		const folderPoster = "Film (2001)/poster.jpg"

		tests := []struct {
			// name is the subtest's title.
			name string
			// spoil writes the stem poster at path under root and makes the
			// fake ffmpeg refuse it.
			spoil func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string)
		}{
			{
				name: "a stem poster that is not an image",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string) {
					writeUnder(t, root, path, minimalMP4(t, stemName, defaultFiller))
					ffmpeg.refuses(t, stemName)
				},
			},
			{
				// Refused on the portrait's run alone: had the scan composed a
				// 16:9 cover first, as it does for a season's poster, the fake
				// would log the poster twice.
				name: "a stem poster whose portrait alone is refused",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string) {
					writeUnder(t, root, path, namedPosterJPEG(t, stemName, 20, 30))
					ffmpeg.refusesPortrait(t, stemName)
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Movie.PosterID, the files the fake ffmpeg
				// was run for, that nothing is cached under the folder poster's
				// portrait, and the summary's composed, refused and movies.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				films := writeTree(t, film)
				tc.spoil(t, ffmpeg, films, stemPoster)
				writePosters(t, films, posterFile{folderPoster, "Film folder poster"})
				roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
				s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

				checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
					"its own poster was refused, and the folder's poster does not stand in for it")
				checkRuns(t, "the scan", ffmpeg.extractions(t), "Film (2001).mp4", stemName)
				if portrait := portraitImageID(t, films, roots[0].ID, folderPoster); cachedFrameExists(t, cacheDir, portrait) {
					t.Errorf("a portrait is cached under %q, the folder poster's — the refused stem poster "+
						"decided, so nothing asks for it", portrait)
				}
				summaries := posterSummaries(t, recorder)
				if len(summaries) != 1 {
					t.Fatalf("the scan logged %d %q records, want 1:\n%s", len(summaries),
						posterSummaryMessage, recorder.written())
				}
				checkPosterSummary(t, "the scan", summaries[0], "Filme", map[string]int{
					"composed": 0, "refused": 1, "movies": 0,
				})
			})
		}
	})

	t.Run("a folder poster beside a film and a video with no title is neither's", func(t *testing.T) {
		// Attributes checked: the films the root indexed, Movie.PosterID of
		// the one film, that nothing is cached under the folder poster's
		// portrait, and the unattachedPosterMessage records naming it.
		t.Parallel()

		// untitled is a video whose name yields no title and which carries no
		// title tag: reported, never a film, yet still in the folder.
		const (
			untitled     = "Film (2001)/- -.mp4"
			folderPoster = "Film (2001)/poster.jpg"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film, untitled)
		writePosters(t, films, posterFile{folderPoster, "Film folder poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
			t.Fatalf("the root indexed %d films, want 1 — %q must yield no title for this scenario to "+
				"stage a folder whose second video is no film: %v", len(movies), untitled, movies)
		}
		checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			"its folder holds a second video the household put there as a film, so the folder's poster "+
				"is not known to be this one's")
		if portrait := portraitImageID(t, films, roots[0].ID, folderPoster); cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("a portrait is cached under %q, the poster no film may use — it was composed though "+
				"nothing asked for it", portrait)
		}
		matching := 0
		for _, record := range unattachedPosterRecords(t, recorder) {
			if record["file"] == folderPoster {
				matching++
			}
		}
		if matching != 1 {
			t.Errorf("the scan logged %d %q records for %q, want 1 — no film looked for it:\n%s",
				matching, unattachedPosterMessage, folderPoster, recorder.written())
		}
	})

	// The folder the three #114 scenarios below share: two videos and a
	// folder poster, Alpha always probing and Beta's probe the variable. The
	// fake ffprobe refuses by base name, betaName.
	const (
		collectionAlpha  = "Collection/Alpha.mp4"
		collectionBeta   = "Collection/Beta.mp4"
		betaName         = "Beta.mp4"
		collectionPoster = "Collection/poster.jpg"
	)

	t.Run("a folder poster beside a film and a video whose probe failed opaquely is neither's", func(t *testing.T) {
		// Attributes checked: the films the root indexed, Movie.PosterID of
		// the one film, and that nothing is cached under the folder poster's
		// portrait.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, collectionAlpha, collectionBeta)
		writePosters(t, films, posterFile{collectionPoster, "Collection folder poster"})
		// A refusal with no explanation keeps the file (keepFile): the walk saw
		// it and it stays present, but with no row yet it becomes no title.
		probe.refusesOpaquely(t, betaName)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
			t.Fatalf("the root indexed %d films, want 1 — %q must stay untitled this scan for the scenario "+
				"to stage a folder whose second video is missing from the films: %v", len(movies), collectionBeta, movies)
		}
		checkNoPosterID(t, "Movie{Alpha}", movieNamed(t, db, roots[0].ID, "Alpha").PosterID,
			"its folder still holds Beta.mp4, a video the walk saw and only this scan's probe could not "+
				"read, so the folder's poster is not known to be this film's")
		if portrait := portraitImageID(t, films, roots[0].ID, collectionPoster); cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("a portrait is cached under %q, the poster no film may use — it was composed though "+
				"nothing should have asked for it", portrait)
		}
	})

	t.Run("a film keeps no folder poster and its row once a sibling whose probe failed is indexed", func(t *testing.T) {
		// Attributes checked: the films the root indexed after each scan,
		// Movie.PosterID of Alpha and Beta after the second scan, and Alpha's
		// PosterID and UpdatedAt across the two scans.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, collectionAlpha, collectionBeta)
		writePosters(t, films, posterFile{collectionPoster, "Collection folder poster"})
		probe.refusesOpaquely(t, betaName)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
			t.Fatalf("the first scan indexed %d films, want 1 — Beta.mp4's refused probe must keep it "+
				"untitled: %v", len(movies), movies)
		}
		before := movieNamed(t, db, roots[0].ID, "Alpha")

		probe.accepts(t, betaName)
		// Timestamps are stored to the second; see thumbnail_test.go's rescan
		// scenario.
		time.Sleep(1100 * time.Millisecond)
		requireCompleted(t, "the second scan", runScan(t, s, scanner.Request{}))

		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 2 {
			t.Fatalf("the second scan indexed %d films, want 2 — Beta.mp4 probes this time: %v",
				len(movies), movies)
		}
		after := movieNamed(t, db, roots[0].ID, "Alpha")
		for _, movie := range []struct {
			// title is the film's title, for the failure message.
			title string
			// posterID is its PosterID after the second scan.
			posterID *string
		}{
			{"Alpha", after.PosterID},
			{"Beta", movieNamed(t, db, roots[0].ID, "Beta").PosterID},
		} {
			checkNoPosterID(t, "Movie{"+movie.title+"}", movie.posterID,
				"the folder holds two films, so its poster is neither's")
		}
		if !equal(after.PosterID, before.PosterID) {
			t.Errorf("Movie{Alpha}.PosterID went from %s to %s once Beta.mp4 was indexed, want it unchanged — "+
				"the folder poster was never Alpha's, not even in the scan Beta's probe failed in",
				show(before.PosterID), show(after.PosterID))
		}
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("Movie{Alpha}.UpdatedAt moved from %v to %v once Beta.mp4 was indexed, want it unchanged — "+
				"a film whose row would not change is not written, and a sibling probing again changes "+
				"nothing about Alpha", before.UpdatedAt, after.UpdatedAt)
		}
	})

	t.Run("a folder poster beside a film and a video ffprobe refused with an explanation is the film's", func(t *testing.T) {
		// Attributes checked: the films the root indexed, and Movie.PosterID
		// of the one film against the folder poster's recomputed portrait.
		//
		// A guard rather than a reproduction: it passes before #114's fix as
		// after it. An explained refusal drops the file (dropFile), so it is
		// not present for this scan and the folder holds one film.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, collectionAlpha, collectionBeta)
		writePosters(t, films, posterFile{collectionPoster, "Collection folder poster"})
		probe.refuses(t, betaName, "Invalid data found when processing input")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		if movies := moviesUnder(t, db, roots[0].ID); len(movies) != 1 {
			t.Fatalf("the root indexed %d films, want 1 — %q must be refused for this scenario to stage "+
				"a folder whose second video is not a title: %v", len(movies), collectionBeta, movies)
		}
		checkPosterID(t, "Movie{Alpha}", movieNamed(t, db, roots[0].ID, "Alpha").PosterID,
			portraitImageID(t, films, roots[0].ID, collectionPoster),
			"ffprobe explained why Beta.mp4 is no video, so it is not present and Alpha is the folder's one film")
	})
}

// movieKindTags is the probe document for a file tagged with stik 9, Movie,
// and the title title: a film wherever it sits, a series root included (#601).
func movieKindTags(title string) string {
	return tagged(fmt.Sprintf(`{"media_type":"9","title":%q}`, title))
}

// TestSeriesRootMoviePosters covers scenarios 64 to 69. See the file header.
func TestSeriesRootMoviePosters(t *testing.T) {
	t.Parallel()

	// Every scenario but two indexes seasonFilm, a Movie-tagged file in a
	// season folder of the series Show, beside seasonEpisode, a real episode
	// of season 1, so the series and the season exist; seasonFilmPoster is the
	// <video name>-poster beside the film.
	const (
		seasonEpisode    = "Show/Season 01/01 - Pilot.mp4"
		seasonFilm       = "Show/Season 01/Film.mp4"
		seasonFilmPoster = "Show/Season 01/Film-poster.jpg"
		seasonFilmTitle  = "Ein Film"
	)

	t.Run("a Movie-tagged film in a season folder takes its <video name>-poster and keeps its frame", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the stem poster's
		// recomputed portrait identifier, Movie.ImageID against the frame's,
		// and the root's unmatched_file rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, seasonFilm)
		probe.printsDocumentFor(t, "Film.mp4", movieKindTags(seasonFilmTitle))
		writePosters(t, series, posterFile{seasonFilmPoster, "Show film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		movie := movieNamed(t, db, roots[0].ID, seasonFilmTitle)
		checkPosterID(t, "Movie{Ein Film}", movie.PosterID, portraitImageID(t, series, roots[0].ID, seasonFilmPoster),
			"a film in a series root takes the <video name>-poster beside it, as a movie root's film does (#113)")
		checkImageID(t, "Movie{Ein Film}", movie.ImageID, derivedImageID(t, db, roots[0].ID, seasonFilm))
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("the series and its seasons keep their posters, and a film takes no folder's poster", func(t *testing.T) {
		// Attributes checked: Series.ImageID and Series.PosterID, Season.ImageID
		// and Season.PosterID of seasons 1 and 2, each against its own
		// poster's recomputed cover and portrait, and Movie.PosterID of both
		// films.
		t.Parallel()

		const (
			seriesPoster  = "Show/poster.jpg"
			season1Poster = "Show/Season 01/poster.jpg"
			season2Poster = "Show/Season 02/poster.jpg"
			// shortFilm is alone among the films of its season folder and has
			// no <video name>-poster: in a movie root it would take the
			// folder's poster.jpg.
			shortFilm      = "Show/Season 02/Kurzfilm.mp4"
			shortFilmTitle = "Ein Kurzfilm"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, seasonFilm, "Show/Season 02/01 - Weiter.mp4", shortFilm)
		probe.printsDocumentFor(t, "Film.mp4", movieKindTags(seasonFilmTitle))
		probe.printsDocumentFor(t, "Kurzfilm.mp4", movieKindTags(shortFilmTitle))
		writePosters(t, series,
			posterFile{seriesPoster, "Show series poster"},
			posterFile{season1Poster, "Show S1 poster"},
			posterFile{season2Poster, "Show S2 poster"},
			posterFile{seasonFilmPoster, "Show film stem poster"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkSeriesImage(t, "Series{Show}", seriesImageOf(t, db, roots[0].ID, "Show"),
			posterImageID(t, series, roots[0].ID, seriesPoster), "the series' own poster stays the series'")
		checkPosterID(t, "Series{Show}", seriesPosterOf(t, db, roots[0].ID, "Show"),
			portraitImageID(t, series, roots[0].ID, seriesPoster), "the series' own poster stays the series'")
		for _, season := range []struct {
			// number is the season's number.
			number int
			// poster is the season folder's own poster.
			poster string
		}{{1, season1Poster}, {2, season2Poster}} {
			subject := fmt.Sprintf("Season{%d}", season.number)
			row := seasonNumbered(t, db, roots[0].ID, "Show", season.number)
			checkSeasonCover(t, subject, row, posterImageID(t, series, roots[0].ID, season.poster))
			checkPosterID(t, subject, row.PosterID, portraitImageID(t, series, roots[0].ID, season.poster),
				"a season folder's poster stays the season's, a film beside it or not")
		}
		checkPosterID(t, "Movie{Ein Film}", movieNamed(t, db, roots[0].ID, seasonFilmTitle).PosterID,
			portraitImageID(t, series, roots[0].ID, seasonFilmPoster),
			"its <video name>-poster is the film's, and the season folder's poster.jpg is the season's (#113)")
		checkNoPosterID(t, "Movie{Ein Kurzfilm}", movieNamed(t, db, roots[0].ID, shortFilmTitle).PosterID,
			"a film in a series root takes no folder's poster: Season 02/poster.jpg is season 2's (#113)")
	})

	t.Run("a Movie-tagged Season01.mp4 does not take season 1's numbered poster", func(t *testing.T) {
		// Attributes checked: Season.ImageID and Season.PosterID of season 1
		// against the numbered poster's recomputed cover and portrait, and
		// Movie.PosterID.
		//
		// A guard rather than a reproduction: it passes before #113 as after
		// it. The series' and seasons' names are read first.
		t.Parallel()

		const (
			numberedFilm   = "Show/Season01.mp4"
			numberedPoster = "Show/Season01-poster.jpg"
			numberedTitle  = "Staffelfilm"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, numberedFilm)
		probe.printsDocumentFor(t, "Season01.mp4", movieKindTags(numberedTitle))
		writePosters(t, series, posterFile{numberedPoster, "Show S1 numbered poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		season := seasonNumbered(t, db, roots[0].ID, "Show", 1)
		checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, numberedPoster))
		checkPosterID(t, "Season{1}", season.PosterID, portraitImageID(t, series, roots[0].ID, numberedPoster),
			"Season01-poster.jpg in the series folder is season 1's numbered poster")
		checkNoPosterID(t, "Movie{Staffelfilm}", movieNamed(t, db, roots[0].ID, numberedTitle).PosterID,
			"Season01-poster.jpg is season 1's, read before any film's <video name>-poster (#113)")
	})

	t.Run("a Movie-tagged film loose at the series root takes its <video name>-poster", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the stem poster's
		// recomputed portrait identifier.
		t.Parallel()

		const (
			looseFilm   = "Film.mp4"
			loosePoster = "Film-poster.jpg"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, looseFilm)
		probe.printsDocumentFor(t, "Film.mp4", movieKindTags(seasonFilmTitle))
		writePosters(t, series, posterFile{loosePoster, "Loose film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		checkPosterID(t, "Movie{Ein Film}", movieNamed(t, db, roots[0].ID, seasonFilmTitle).PosterID,
			portraitImageID(t, series, roots[0].ID, loosePoster),
			"a <video name>-poster at the series root is the film's beside it (#113)")
	})

	t.Run("a <video name>-poster no film claims is logged as attached to nothing, not reported", func(t *testing.T) {
		// Attributes checked: the root's unmatched_file rows, the
		// unattachedPosterMessage records naming the poster, by count, level,
		// library and file, and that nothing is cached under its portrait.
		t.Parallel()

		const strayPoster = "Show/Nobody-poster.jpg"
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode)
		writePosters(t, series, posterFile{strayPoster, "Show stray stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		checkNothingReported(t, db, roots[0].ID)
		matching := 0
		for _, record := range unattachedPosterRecords(t, recorder) {
			if record["file"] != strayPoster {
				continue
			}
			matching++
			if record["level"] != "INFO" || record["library"] != "Serien" {
				t.Errorf("the %q record for %q is at level %v naming library %v, want INFO and %q: %v",
					unattachedPosterMessage, strayPoster, record["level"], record["library"], "Serien", record)
			}
		}
		if matching != 1 {
			t.Errorf("the scan logged %d %q records for %q, want 1 — a film's poster in a series root that no "+
				"film looked for is logged, not reported (#113):\n%s", matching, unattachedPosterMessage,
				strayPoster, recorder.written())
		}
		if portrait := portraitImageID(t, series, roots[0].ID, strayPoster); cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("a portrait is cached under %q, the poster no film looked for — it was composed though "+
				"nothing asked for it", portrait)
		}
	})

	t.Run("an unchanged rescan neither composes the film's poster again nor rewrites the film", func(t *testing.T) {
		// Attributes checked: Movie.PosterID after the first scan, the lines
		// the fake ffmpeg's log gained on the rescan, and Movie.PosterID,
		// ImageID and UpdatedAt across it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, seasonFilm)
		probe.printsDocumentFor(t, "Film.mp4", movieKindTags(seasonFilmTitle))
		writePosters(t, series, posterFile{seasonFilmPoster, "Show film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		before := movieNamed(t, db, roots[0].ID, seasonFilmTitle)
		requireMoviePortrait(t, "Movie{Ein Film}", before.PosterID,
			portraitImageID(t, series, roots[0].ID, seasonFilmPoster))
		firstExtractions := ffmpeg.extractions(t)

		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged poster's portrait is found in "+
				"the cache with one stat", gained)
		}
		after := movieNamed(t, db, roots[0].ID, seasonFilmTitle)
		if !equal(after.PosterID, before.PosterID) {
			t.Errorf("Movie{Ein Film}.PosterID went from %s to %s across a rescan of an untouched library, want "+
				"it unchanged", show(before.PosterID), show(after.PosterID))
		}
		if !equal(after.ImageID, before.ImageID) {
			t.Errorf("Movie{Ein Film}.ImageID went from %s to %s across a rescan of an untouched library, want "+
				"it unchanged", show(before.ImageID), show(after.ImageID))
		}
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("Movie{Ein Film}.UpdatedAt moved from %v to %v across a rescan of an untouched library, "+
				"want it unchanged — a film whose row would not change is not written", before.UpdatedAt,
				after.UpdatedAt)
		}
	})
}

// filmCoverDocument is the probe document of a playable MP4 that carries an
// embedded cover: trailingCoverArtStream, at stream index 2 behind the feature
// and its sound (#111).
func filmCoverDocument() string {
	return probeJSON(mp4Format(defaultDuration), h264Stream, aacStream, trailingCoverArtStream)
}

// movieKindTagsWithCover is movieKindTags for a file that also carries an
// embedded cover, trailingCoverArtStream: a film in a series root with cover
// art of its own (#113, #111).
func movieKindTagsWithCover(title string) string {
	return probeJSON(taggedMP4Format(fmt.Sprintf(`{"media_type":"9","title":%q}`, title)),
		h264Stream, aacStream, trailingCoverArtStream)
}

// embeddedPortraitID recomputes the identifier of the portrait a scan should
// compose from the cover embedded in the video at relPath (#111):
// library.ImageID under media.EmbeddedPortraitRecipe, from the video's path
// below the root and the size and modification time its media_file row holds,
// as derivedImageID derives the frame's. It derives under testImageIDKey.
func embeddedPortraitID(t *testing.T, db *storage.DB, libraryID, relPath string) string {
	t.Helper()

	file := mediaFileAt(t, db, libraryID, relPath)
	id, err := library.ImageID(testImageIDKey, media.EmbeddedPortraitRecipe, libraryID, relPath,
		file.SizeBytes, file.ModTime.UnixNano())
	if err != nil {
		t.Fatalf("library.ImageID(%q) = %v, want an identifier", relPath, err)
	}
	return id
}

// requireCoverStream fails the test now unless the index holds a cover stream
// for the video at relPath, and returns the -map operand an embedded run of it
// must carry, "0:<MediaFile.CoverStreamIndex>". Without one the fixture does
// not stage the cover the scenario is about.
func requireCoverStream(t *testing.T, db *storage.DB, libraryID, relPath string) string {
	t.Helper()

	file := mediaFileAt(t, db, libraryID, relPath)
	if file.CoverStreamIndex == nil {
		t.Fatalf("MediaFile{%s}.CoverStreamIndex is nil, want the cover the probe document carries — there "+
			"is no embedded cover for the rest of this scenario to compose", relPath)
	}
	return fmt.Sprintf("0:%d", *file.CoverStreamIndex)
}

// checkEmbeddedRuns fails the test unless the fake ffmpeg ran exactly the
// embedded-portrait compositions in want, in any order. got is
// fakeFFmpeg.embeddedRuns or a slice of it.
func checkEmbeddedRuns(t *testing.T, label string, got []embeddedRun, want ...embeddedRun) {
	t.Helper()

	render := func(runs []embeddedRun) []string {
		out := make([]string, 0, len(runs))
		for _, run := range runs {
			out = append(out, run.mapped+" of "+run.name)
		}
		slices.Sort(out)
		return out
	}
	if gotRuns, wantRuns := render(got), render(want); !slices.Equal(gotRuns, wantRuns) {
		t.Errorf("%s composed embedded covers %q, want %q — a film's own cover is composed only when no "+
			"poster file reaches it and the cache does not hold its portrait, from the stream the probe "+
			"stored", label, gotRuns, wantRuns)
	}
}

// embeddedRunsAfter returns the embedded-portrait compositions the fake ran
// since a scenario took earlier, as extractionsAfter does for every run.
func embeddedRunsAfter(t *testing.T, fake *fakeFFmpeg, earlier []embeddedRun) []embeddedRun {
	t.Helper()

	all := fake.embeddedRuns(t)
	if len(all) < len(earlier) {
		t.Fatalf("the fake ffmpeg's embedded-portrait log went from %d lines to %d; it only ever grows",
			len(earlier), len(all))
	}
	return all[len(earlier):]
}

// warningsNaming returns every WARN record recorder holds whose file
// attribute is file, decoded into maps in the order they were written.
func warningsNaming(t *testing.T, recorder *logRecorder, file string) []map[string]any {
	t.Helper()

	var found []map[string]any
	for line := range strings.Lines(recorder.written()) {
		fields := map[string]any{}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		if fields["level"] == "WARN" && fields["file"] == file {
			found = append(found, fields)
		}
	}
	return found
}

// requireEmbeddedPortrait fails the test now unless a film names want, its
// embedded cover's portrait: the precondition of every scenario about what a
// later scan does to the portrait the first one gave.
func requireEmbeddedPortrait(t *testing.T, subject string, got *string, want string) {
	t.Helper()

	if got == nil || *got != want {
		t.Fatalf("after the first scan %s.PosterID = %s, want %q — the scan composed no portrait from the "+
			"film's embedded cover, so there is nothing for the rest of this scenario to keep, move or clear",
			subject, show(got), want)
	}
}

// TestEmbeddedMoviePortraits covers scenarios 70 to 82. See the file header.
func TestEmbeddedMoviePortraits(t *testing.T) {
	t.Parallel()

	// film is the video every scenario but two indexes, filmName its base
	// name, which the fakes key on, and stemPoster and folderPoster the two
	// poster files a scenario may put beside it.
	const (
		film         = "Film (2001)/Film (2001).mp4"
		filmName     = "Film (2001).mp4"
		stemPoster   = "Film (2001)/Film (2001)-poster.jpg"
		folderPoster = "Film (2001)/poster.jpg"
	)

	t.Run("a film with an embedded cover in a root with no poster file takes the cover's portrait", func(t *testing.T) {
		// Attributes checked: MediaFile.CoverStreamIndex (a precondition),
		// Movie.PosterID against the recomputed embedded identifier,
		// Movie.ImageID against the frame's, that they differ, the bytes cached
		// under the portrait, the embedded runs, and the root's unmatched_file
		// rows.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		mapped := requireCoverStream(t, db, roots[0].ID, film)
		movie := movieNamed(t, db, roots[0].ID, "Film")
		portrait := embeddedPortraitID(t, db, roots[0].ID, film)
		checkPosterID(t, "Movie{Film}", movie.PosterID, portrait,
			"no poster file reaches the film, so its own embedded cover is its portrait, named from the video's "+
				"path, size and time under media.EmbeddedPortraitRecipe (#111)")
		checkImageID(t, "Movie{Film}", movie.ImageID, derivedImageID(t, db, roots[0].ID, film))
		if movie.ImageID != nil && movie.PosterID != nil && *movie.ImageID == *movie.PosterID {
			t.Errorf("Movie{Film}.ImageID and PosterID are both %q, want the frame and the portrait: the "+
				"embedded cover never stands in for the frame (ADR 0047)", *movie.PosterID)
		}
		if !cachedFrameExists(t, cacheDir, portrait) {
			t.Errorf("nothing is cached under %q, the portrait the film should name — getImage would answer "+
				"404 for its card", portrait)
		} else if got := cachedFrame(t, cacheDir, portrait); !bytes.Equal(got, cannedJPEG) {
			t.Errorf("the bytes cached under %q are %q, want the JPEG ffmpeg wrote, %q", portrait, got, cannedJPEG)
		}
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t), embeddedRun{mapped: mapped, name: filmName})
		checkNothingReported(t, db, roots[0].ID)
	})

	t.Run("a root whose only portrait is an embedded cover logs a summary counting it", func(t *testing.T) {
		// Attributes checked: the number of summary records, and the record's
		// level, library, posters, embedded and movies.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

		summaries := posterSummaries(t, recorder)
		if len(summaries) != 1 {
			t.Fatalf("the scan logged %d %q records, want 1 — a root with no poster file still says what "+
				"became of the embedded cover it used:\n%s", len(summaries), posterSummaryMessage, recorder.written())
		}
		checkPosterSummary(t, "the scan", summaries[0], "Filme", map[string]int{
			"posters": 0, "embedded": 1, "movies": 1,
		})
	})

	t.Run("a stem poster beats the embedded cover", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the stem poster's
		// recomputed portrait identifier, the embedded runs, and that nothing
		// is cached under the embedded identifier.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		writePosters(t, films, posterFile{stemPoster, "Film stem poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		requireCoverStream(t, db, roots[0].ID, film)
		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			portraitImageID(t, films, roots[0].ID, stemPoster),
			"a poster file the household put beside the film outranks the cover inside it")
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
		if embedded := embeddedPortraitID(t, db, roots[0].ID, film); cachedFrameExists(t, cacheDir, embedded) {
			t.Errorf("a portrait is cached under %q, the embedded cover's — it was composed though the stem "+
				"poster decided", embedded)
		}
	})

	t.Run("a refused stem poster leaves the film with no portrait and the embedded cover unasked", func(t *testing.T) {
		// stemName is the fixture name the refused stem poster carries.
		const stemName = "Film stem poster refused"

		tests := []struct {
			// name is the subtest's title.
			name string
			// spoil writes the stem poster at path under root and makes the
			// fake ffmpeg refuse it.
			spoil func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string)
		}{
			{
				name: "a stem poster that is not an image",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string) {
					writeUnder(t, root, path, minimalMP4(t, stemName, defaultFiller))
					ffmpeg.refuses(t, stemName)
				},
			},
			{
				name: "a stem poster whose portrait alone is refused",
				spoil: func(t *testing.T, ffmpeg *fakeFFmpeg, root, path string) {
					writeUnder(t, root, path, namedPosterJPEG(t, stemName, 20, 30))
					ffmpeg.refusesPortrait(t, stemName)
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Movie.PosterID, the embedded runs, and
				// that nothing is cached under the embedded identifier.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				films := writeTree(t, film)
				probe.printsDocumentFor(t, filmName, filmCoverDocument())
				tc.spoil(t, ffmpeg, films, stemPoster)
				roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

				requireCompleted(t, "the scan",
					runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

				requireCoverStream(t, db, roots[0].ID, film)
				checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
					"a poster file that is there decides even when it is refused, and the embedded cover does "+
						"not stand in for it")
				checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
				if embedded := embeddedPortraitID(t, db, roots[0].ID, film); cachedFrameExists(t, cacheDir, embedded) {
					t.Errorf("a portrait is cached under %q, the embedded cover's — the refused stem poster "+
						"decided, so nothing asks for it", embedded)
				}
			})
		}
	})

	t.Run("a folder poster beats the embedded cover of the one film in its folder", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the folder poster's
		// recomputed portrait identifier, and the embedded runs.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		writePosters(t, films, posterFile{folderPoster, "Film folder poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		requireCoverStream(t, db, roots[0].ID, film)
		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			portraitImageID(t, films, roots[0].ID, folderPoster),
			"the film is alone in its folder, so the folder's poster.jpg is its poster, ahead of its own cover")
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
	})

	t.Run("two films sharing a folder poster that is neither's each take their own embedded cover", func(t *testing.T) {
		// Attributes checked: Movie.PosterID of both films against each
		// video's recomputed embedded identifier, that they differ, and the
		// embedded runs.
		t.Parallel()

		const (
			alpha     = "Pair/Alpha.mp4"
			beta      = "Pair/Beta.mp4"
			pairCover = "Pair/poster.jpg"
		)
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, alpha, beta)
		probe.printsDocumentFor(t, "Alpha.mp4", filmCoverDocument())
		probe.printsDocumentFor(t, "Beta.mp4", filmCoverDocument())
		writePosters(t, films, posterFile{pairCover, "Pair folder poster"})
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		var want []embeddedRun
		ids := map[string]string{}
		for _, member := range []struct {
			// title is the film's title, relPath its video.
			title, relPath string
		}{{"Alpha", alpha}, {"Beta", beta}} {
			want = append(want, embeddedRun{mapped: requireCoverStream(t, db, roots[0].ID, member.relPath),
				name: filepath.Base(member.relPath)})
			ids[member.title] = embeddedPortraitID(t, db, roots[0].ID, member.relPath)
			checkPosterID(t, "Movie{"+member.title+"}", movieNamed(t, db, roots[0].ID, member.title).PosterID,
				ids[member.title], "the folder holds two films, so its poster is neither's, and each falls back "+
					"to the cover in its own video")
		}
		if ids["Alpha"] == ids["Beta"] {
			t.Errorf("both films' embedded portraits are %q, want one each — the identifier is derived from "+
				"each video's own path", ids["Alpha"])
		}
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t), want...)
	})

	t.Run("a film with no embedded cover and no poster has no portrait", func(t *testing.T) {
		// Attributes checked: MediaFile.CoverStreamIndex (a precondition),
		// Movie.PosterID, and the embedded runs.
		//
		// A guard rather than a reproduction: it passes before #111 as after
		// it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		if cover := mediaFileAt(t, db, roots[0].ID, film).CoverStreamIndex; cover != nil {
			t.Fatalf("MediaFile{%s}.CoverStreamIndex = %d, want nil — the default document carries no cover",
				film, *cover)
		}
		checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			"neither a poster file nor an embedded cover reaches the film")
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
	})

	t.Run("an unchanged rescan neither composes the embedded cover again nor rewrites the film", func(t *testing.T) {
		// Attributes checked: Movie.PosterID after the first scan, the lines
		// the fake ffmpeg's log gained on the rescan, and Movie.PosterID,
		// ImageID and UpdatedAt across it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		before := movieNamed(t, db, roots[0].ID, "Film")
		requireEmbeddedPortrait(t, "Movie{Film}", before.PosterID, embeddedPortraitID(t, db, roots[0].ID, film))
		firstExtractions := ffmpeg.extractions(t)

		// Timestamps are stored to the second; see thumbnail_test.go's rescan
		// scenario.
		time.Sleep(1100 * time.Millisecond)
		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want never — an unchanged video's embedded portrait is "+
				"found in the cache with one stat", gained)
		}
		after := movieNamed(t, db, roots[0].ID, "Film")
		if !equal(after.PosterID, before.PosterID) {
			t.Errorf("Movie{Film}.PosterID went from %s to %s across a rescan of an untouched library, want it "+
				"unchanged", show(before.PosterID), show(after.PosterID))
		}
		if !equal(after.ImageID, before.ImageID) {
			t.Errorf("Movie{Film}.ImageID went from %s to %s across a rescan of an untouched library, want it "+
				"unchanged", show(before.ImageID), show(after.ImageID))
		}
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("Movie{Film}.UpdatedAt moved from %v to %v across a rescan of an untouched library, want "+
				"it unchanged — a film whose row would not change is not written", before.UpdatedAt, after.UpdatedAt)
		}
	})

	t.Run("a film whose video changed gets a new embedded portrait and the old one is swept", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the identifier recomputed
		// from the rewritten video's row and against the first scan's, the
		// embedded runs the rescan made, and the presence of the new and the
		// old portrait in the cache after the rescan.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		old := embeddedPortraitID(t, db, roots[0].ID, film)
		requireEmbeddedPortrait(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID, old)
		firstRuns := ffmpeg.embeddedRuns(t)

		// Another size, and with it another time: a re-encode, which the
		// rescan re-probes, and whose document still carries the cover.
		writeMedia(t, films, film, 4*defaultFiller)
		requireCompleted(t, "the rescan", runScan(t, s, scanner.Request{}))

		mapped := requireCoverStream(t, db, roots[0].ID, film)
		current := embeddedPortraitID(t, db, roots[0].ID, film)
		if current == old {
			t.Fatalf("the rewritten video derives %q, the first scan's identifier — the rewrite changed neither "+
				"its size nor its time, so this scenario stages no change", old)
		}
		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID, current,
			"the video changed, so its cover is composed again under the identifier its new size and time give")
		checkEmbeddedRuns(t, "the rescan", embeddedRunsAfter(t, ffmpeg, firstRuns),
			embeddedRun{mapped: mapped, name: filmName})
		if !cachedFrameExists(t, cacheDir, current) {
			t.Errorf("nothing is cached under %q, the portrait the film now names", current)
		}
		if cachedFrameExists(t, cacheDir, old) {
			t.Errorf("the portrait of the video as it was, %q, is still cached after a clean scan of every root, "+
				"want it swept — nothing names it any more", old)
		}
	})

	t.Run("an embedded cover ffmpeg refuses leaves no portrait, warns, and is asked again next scan", func(t *testing.T) {
		// Attributes checked: Status.State, Movie.PosterID, Movie.ImageID
		// against the frame's, the WARN records naming the video, the root's
		// unmatched_file rows, the embedded runs of each of two scans, and that
		// nothing is cached under the embedded identifier.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		ffmpeg.refusesEmbedded(t, filmName)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))

		mapped := requireCoverStream(t, db, roots[0].ID, film)
		movie := movieNamed(t, db, roots[0].ID, "Film")
		checkNoPosterID(t, "Movie{Film}", movie.PosterID,
			"ffmpeg refused the cover, which is a fact about the file, so the film has no portrait")
		checkImageID(t, "Movie{Film}", movie.ImageID, derivedImageID(t, db, roots[0].ID, film))
		firstRuns := ffmpeg.embeddedRuns(t)
		checkEmbeddedRuns(t, "the first scan", firstRuns, embeddedRun{mapped: mapped, name: filmName})
		if warnings := warningsNaming(t, recorder, film); len(warnings) == 0 {
			t.Errorf("the scan logged no WARN record whose file is %q, want one — a refused cover is otherwise "+
				"silent, and the relative path is what says which film:\n%s", film, recorder.written())
		}
		checkNothingReported(t, db, roots[0].ID)

		requireCompleted(t, "the second scan", runScan(t, s, scanner.Request{}))

		checkEmbeddedRuns(t, "the second scan", embeddedRunsAfter(t, ffmpeg, firstRuns),
			embeddedRun{mapped: mapped, name: filmName})
		checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			"ffmpeg refuses the cover still")
		if embedded := embeddedPortraitID(t, db, roots[0].ID, film); cachedFrameExists(t, cacheDir, embedded) {
			t.Errorf("a file is cached under %q, the refused cover's portrait — a refusal caches nothing", embedded)
		}
	})

	t.Run("a poster file added beside a film takes over from its embedded cover, and removing it gives it back", func(t *testing.T) {
		// Attributes checked: Movie.PosterID after each of three scans, and the
		// embedded runs of the scan that finds the poster.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName, filmCoverDocument())
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		requireCompleted(t, "the first scan", runScan(t, s, scanner.Request{}))
		embedded := embeddedPortraitID(t, db, roots[0].ID, film)
		requireEmbeddedPortrait(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID, embedded)
		firstRuns := ffmpeg.embeddedRuns(t)

		writePosters(t, films, posterFile{stemPoster, "Film stem poster"})
		requireCompleted(t, "the scan that finds the poster", runScan(t, s, scanner.Request{}))

		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			portraitImageID(t, films, roots[0].ID, stemPoster),
			"a poster file now stands beside the film, and it outranks the cover inside the video")
		checkEmbeddedRuns(t, "the scan that finds the poster", embeddedRunsAfter(t, ffmpeg, firstRuns))

		removeUnder(t, films, stemPoster)
		requireCompleted(t, "the scan that finds the poster gone", runScan(t, s, scanner.Request{}))

		checkPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID, embedded,
			"the poster file is gone, so the film falls back to its own embedded cover again")
	})

	t.Run("a film whose embedded cover could not be judged keeps the portrait it has", func(t *testing.T) {
		tests := []struct {
			// name is the subtest's title.
			name string
			// rescanner returns the Scanner of the scan that cannot judge the
			// cover, staging whatever makes it so on ffmpeg, the fake the first
			// scan composed with.
			rescanner func(t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeFFmpeg, cacheDir string) *scanner.Scanner
		}{
			{
				name: "a scan with no ffmpeg",
				rescanner: func(t *testing.T, db *storage.DB, probe *fakeFFprobe, _ *fakeFFmpeg, _ string) *scanner.Scanner {
					return newScanner(t, db, probe)
				},
			},
			{
				name: "an embedded run killed by a signal",
				rescanner: func(t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeFFmpeg, cacheDir string) *scanner.Scanner {
					ffmpeg.killedComposingEmbedded(t, filmName)
					return thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)
				},
			},
			{
				name: "an ffmpeg that cannot compose posters",
				rescanner: func(t *testing.T, db *storage.DB, probe *fakeFFprobe, _ *fakeFFmpeg, cacheDir string) *scanner.Scanner {
					refusing := newPosterRefusingFFmpeg(t)
					thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
						Binary: refusing.binary,
						Logger: storagetest.DiscardLogger(),
					})
					if err != nil {
						t.Fatalf("media.NewThumbnailer() over an ffmpeg that cannot compose posters = %v, want a "+
							"Thumbnailer: it still grabs frames", err)
					}
					return scannerFrom(t, scanner.Options{
						DB:           db,
						Prober:       probe.prober(t),
						Extensions:   indexedExtensions,
						Logger:       storagetest.DiscardLogger(),
						Thumbnailer:  thumbnailer,
						ThumbnailDir: cacheDir,
					})
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Status.State, Movie.PosterID against the
				// first scan's, and that a file is still cached under it.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				films := writeTree(t, film)
				probe.printsDocumentFor(t, filmName, filmCoverDocument())
				roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

				requireCompleted(t, "the first scan",
					runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))
				before := movieNamed(t, db, roots[0].ID, "Film").PosterID
				requireEmbeddedPortrait(t, "Movie{Film}", before, embeddedPortraitID(t, db, roots[0].ID, film))

				// Rewritten so that the embedded identifier moves and the cache
				// cannot answer for it: an unchanged video would be found cached
				// and the rescan would pass whatever it did on a miss.
				writeMedia(t, films, film, 4*defaultFiller)
				requireCompleted(t, "the rescan",
					runScan(t, tc.rescanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

				after := movieNamed(t, db, roots[0].ID, "Film").PosterID
				if !equal(after, before) {
					t.Errorf("Movie{Film}.PosterID = %s after the rescan, want %s, the first scan's — the cover "+
						"could not be judged this scan, which says nothing about it, so the film keeps what it has",
						show(after), show(before))
				}
				if !cachedFrameExists(t, cacheDir, *before) {
					t.Errorf("the rescan's sweep took %q, the portrait the film still names — its card would "+
						"answer 404", *before)
				}
			})
		}
	})

	t.Run("a film whose container is not of the MP4 family gets no embedded run", func(t *testing.T) {
		// Attributes checked: MediaFile.Container and CoverStreamIndex
		// (preconditions), Movie.PosterID, and the embedded runs.
		//
		// A guard rather than a reproduction: it passes before #111 as after
		// it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, film)
		probe.printsDocumentFor(t, filmName,
			probeJSON(matroskaFormat(defaultDuration), h264Stream, aacStream, trailingCoverArtStream))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		requireCoverStream(t, db, roots[0].ID, film)
		if container := mediaFileAt(t, db, roots[0].ID, film).Container; media.ExtractableContainer(container) {
			t.Fatalf("MediaFile{%s}.Container = %s, which media.ExtractableContainer admits — the Matroska "+
				"document must give the film a container outside the MP4 family for this scenario", film,
				show(container))
		}
		checkNoPosterID(t, "Movie{Film}", movieNamed(t, db, roots[0].ID, "Film").PosterID,
			"ffmpeg is never asked to demux a container outside the MP4 family, so there is no cover to compose")
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
	})
}

// TestSeriesRootEmbeddedPortraits covers scenarios 83 and 84. See the file
// header.
func TestSeriesRootEmbeddedPortraits(t *testing.T) {
	t.Parallel()

	// seasonEpisode is a real episode of season 1 of the series Show, so the
	// series and the season exist; seasonFilm a Movie-tagged file beside it.
	const (
		seasonEpisode   = "Show/Season 01/01 - Pilot.mp4"
		seasonFilm      = "Show/Season 01/Film.mp4"
		seasonFilmTitle = "Ein Film"
	)

	t.Run("a Movie-tagged film with no <video name>-poster takes its embedded cover beside a season poster", func(t *testing.T) {
		// Attributes checked: Movie.PosterID against the recomputed embedded
		// identifier, the embedded runs, and Season.ImageID and Season.PosterID
		// against the folder poster's cover and portrait.
		t.Parallel()

		const seasonPoster = "Show/Season 01/poster.jpg"
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode, seasonFilm)
		probe.printsDocumentFor(t, "Film.mp4", movieKindTagsWithCover(seasonFilmTitle))
		writePosters(t, series, posterFile{seasonPoster, "Show S1 poster"})
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		mapped := requireCoverStream(t, db, roots[0].ID, seasonFilm)
		checkPosterID(t, "Movie{Ein Film}", movieNamed(t, db, roots[0].ID, seasonFilmTitle).PosterID,
			embeddedPortraitID(t, db, roots[0].ID, seasonFilm),
			"a film in a series root takes no folder's poster, so with no <video name>-poster its own embedded "+
				"cover is its portrait (#113, #111)")
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t), embeddedRun{mapped: mapped, name: "Film.mp4"})
		season := seasonNumbered(t, db, roots[0].ID, "Show", 1)
		checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, seasonPoster))
		checkPosterID(t, "Season{1}", season.PosterID, portraitImageID(t, series, roots[0].ID, seasonPoster),
			"the season folder's poster stays the season's, whatever cover the film beside it carries")
	})

	t.Run("an episode whose probe reports a cover gets nothing from it", func(t *testing.T) {
		// Attributes checked: MediaFile.CoverStreamIndex (a precondition), the
		// embedded runs, Season.ImageID, Season.PosterID and Series.PosterID,
		// Series.ImageID against the episode's frame, and that nothing is
		// cached under the embedded identifier.
		//
		// A guard rather than a reproduction: it passes before #111 as after
		// it.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		series := writeTree(t, seasonEpisode)
		probe.printsDocumentFor(t, "01 - Pilot.mp4", filmCoverDocument())
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		requireCoverStream(t, db, roots[0].ID, seasonEpisode)
		checkEmbeddedRuns(t, "the scan", ffmpeg.embeddedRuns(t))
		season := seasonNumbered(t, db, roots[0].ID, "Show", 1)
		checkNoSeasonCover(t, "Season{1}", season, "no poster file reaches the season, and an episode's "+
			"embedded cover is not one")
		checkNoPosterID(t, "Season{1}", season.PosterID, "an episode's embedded cover is no season's portrait")
		checkNoPosterID(t, "Series{Show}", seriesPosterOf(t, db, roots[0].ID, "Show"),
			"an episode's embedded cover is no series' portrait")
		checkSeriesImage(t, "Series{Show}", seriesImageOf(t, db, roots[0].ID, "Show"),
			derivedImageID(t, db, roots[0].ID, seasonEpisode), "a series with no poster carries its earliest "+
				"episode's frame, whatever cover that episode embeds")
		if embedded := embeddedPortraitID(t, db, roots[0].ID, seasonEpisode); cachedFrameExists(t, cacheDir, embedded) {
			t.Errorf("a portrait is cached under %q, the episode's embedded cover's — an episode's cover is "+
				"never composed", embedded)
		}
	})
}

// unattachedRecordsFor counts the records recorder holds whose msg is
// unattachedPosterMessage and whose file attribute is file.
func unattachedRecordsFor(t *testing.T, recorder *logRecorder, file string) int {
	t.Helper()

	count := 0
	for _, record := range unattachedPosterRecords(t, recorder) {
		if record["file"] == file {
			count++
		}
	}
	return count
}

// requireFolderlessSeasons fails the test now unless the series in
// seriesFolder holds exactly the seasons numbered in want, ascending, each
// with no folder: the staging of every scenario of TestTagPlacedSeasonPosters,
// where the episodes' tags alone place them.
func requireFolderlessSeasons(t *testing.T, db *storage.DB, libraryID, seriesFolder string, want ...int) []library.Season {
	t.Helper()

	seasons := seasonsOf(t, db, seriesNamed(t, db, libraryID, seriesFolder).ID)
	got := make([]int, 0, len(seasons))
	folderless := true
	for _, season := range seasons {
		got = append(got, season.Number)
		folderless = folderless && season.FolderName == ""
	}
	if !slices.Equal(got, want) || !folderless {
		t.Fatalf("seasons = %+v, want seasons %v, each with no folder — the staging this scenario is "+
			"about, a season only its episodes' tags place", seasons, want)
	}
	return seasons
}

// TestTagPlacedSeasonPosters covers scenarios 85 to 89. See the file header.
func TestTagPlacedSeasonPosters(t *testing.T) {
	t.Parallel()

	t.Run("a tag-placed season takes the poster in the one folder its episode sits in", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's title.
			name string
			// folder is the folder below Community the episode and its
			// cover.jpg sit in, one naming does not read as a season folder.
			folder string
		}{
			{name: "1 Season, the number first", folder: "1 Season"},
			{name: "01 Season, the number padded", folder: "01 Season"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the series' seasons by Number and
				// FolderName (a precondition), Season.ImageID and
				// Season.PosterID against cover.jpg's recomputed identifiers,
				// the unattachedPosterMessage records naming cover.jpg, and the
				// root's unmatched_file rows.
				t.Parallel()

				db := openIndex(t)
				probe := newFFprobe(t)
				ffmpeg := newFFmpeg(t)
				cacheDir := newCacheDir(t)
				poster := "Community/" + tc.folder + "/cover.jpg"
				series := writeTree(t, "Community/"+tc.folder+"/01 - Pilot.mp4")
				probe.printsDocumentFor(t, "01 - Pilot.mp4",
					tagged(`{"title":"Pilot","season_number":"1","episode_sort":"1"}`))
				writePosters(t, series, posterFile{poster, "Community S1 cover"})
				roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
				s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

				requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

				season := requireFolderlessSeasons(t, db, roots[0].ID, "Community", 1)[0]
				checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, poster))
				checkPosterID(t, "Season{1}", season.PosterID, portraitImageID(t, series, roots[0].ID, poster),
					"the portrait of the poster in the one folder every episode of the season sits in")
				if n := unattachedRecordsFor(t, recorder, poster); n != 0 {
					t.Errorf("the scan logged %d %q records for %q, want none — season 1 looks for the poster "+
						"in the folder its episode sits in", n, unattachedPosterMessage, poster)
				}
				checkNothingReported(t, db, roots[0].ID)
			})
		}
	})

	t.Run("two tag-placed seasons take their own folder's poster and the series the first", func(t *testing.T) {
		// Attributes checked: the seasons by Number and FolderName (a
		// precondition), Season.ImageID of seasons 1 and 2 against their
		// folder posters' identifiers, and Series.ImageID as listed and by id.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const (
			first  = "Community/1 Season/cover.jpg"
			second = "Community/2 Season/cover.jpg"
		)
		series := writeTree(t, "Community/1 Season/01 - Pilot.mp4", "Community/2 Season/01 - Anthropology.mp4")
		probe.printsDocumentFor(t, "01 - Pilot.mp4",
			tagged(`{"title":"Pilot","season_number":"1","episode_sort":"1"}`))
		probe.printsDocumentFor(t, "01 - Anthropology.mp4",
			tagged(`{"title":"Anthropology 101","season_number":"2","episode_sort":"1"}`))
		writePosters(t, series,
			posterFile{first, "Community S1 cover"},
			posterFile{second, "Community S2 cover"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		seasons := requireFolderlessSeasons(t, db, roots[0].ID, "Community", 1, 2)
		firstCover := posterImageID(t, series, roots[0].ID, first)
		checkSeasonCover(t, "Season{1}", seasons[0], firstCover)
		checkSeasonCover(t, "Season{2}", seasons[1], posterImageID(t, series, roots[0].ID, second))
		checkSeriesImage(t, "Series{Community}", seriesImageOf(t, db, roots[0].ID, "Community"), firstCover,
			"with no poster of its own the series takes the cover of its first season that has a poster "+
				"(ADR 0045), and season 1's is in the folder its episode sits in")
	})

	t.Run("that folder's poster beats the numbered one beside it", func(t *testing.T) {
		// Attributes checked: Season.ImageID against the folder poster's
		// identifier, and that nothing is cached under the numbered poster's.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const (
			own      = "Community/1 Season/cover.jpg"
			numbered = "Community/season01-poster.jpg"
		)
		series := writeTree(t, "Community/1 Season/01 - Pilot.mp4")
		probe.printsDocumentFor(t, "01 - Pilot.mp4",
			tagged(`{"title":"Pilot","season_number":"1","episode_sort":"1"}`))
		writePosters(t, series,
			posterFile{numbered, "Community S1 numbered poster"},
			posterFile{own, "Community S1 cover"},
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		requireCompleted(t, "the scan",
			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{}))

		season := requireFolderlessSeasons(t, db, roots[0].ID, "Community", 1)[0]
		checkSeasonCover(t, "Season{1}", season, posterImageID(t, series, roots[0].ID, own))
		if id := posterImageID(t, series, roots[0].ID, numbered); cachedFrameExists(t, cacheDir, id) {
			t.Errorf("something is cached under %q, the numbered poster's cover — the poster in the folder "+
				"the season's episodes sit in is the nearer and is asked first (ADR 0043)", id)
		}
	})

	tests := []struct {
		// name is the subtest's title.
		name string
		// episodes maps each episode's path below the root to the season and
		// episode its tags carry.
		episodes map[string][2]int
		// poster is the cover.jpg no season may take.
		poster string
		// seasons are the season numbers the scan must index.
		seasons []int
		// why is what the failure says of the poster.
		why string
	}{
		{
			name: "a tag-placed season whose episodes sit in two folders takes neither folder's poster",
			episodes: map[string][2]int{
				"Community/A/01 - Pilot.mp4":       {1, 1},
				"Community/B/02 - Spanish 101.mp4": {1, 2},
			},
			poster:  "Community/A/cover.jpg",
			seasons: []int{1},
			why:     "the season's episodes sit in two folders, so neither folder is the season's",
		},
		{
			name: "a folder holding episodes of two tag-placed seasons lends its poster to neither",
			episodes: map[string][2]int{
				"Community/Mixed/01 - Pilot.mp4":        {1, 1},
				"Community/Mixed/02 - Anthropology.mp4": {2, 1},
			},
			poster:  "Community/Mixed/cover.jpg",
			seasons: []int{1, 2},
			why:     "the folder holds episodes of two seasons, so it is neither's",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the seasons by Number and FolderName (a
			// precondition), Season.ImageID and Season.PosterID of each (nil),
			// that nothing is cached under the poster's cover identifier, and
			// the unattachedPosterMessage records naming it (one).
			//
			// A guard rather than a reproduction: it passes before the fix as
			// after it.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			paths := slices.Sorted(maps.Keys(tc.episodes))
			series := writeTree(t, paths...)
			for _, relPath := range paths {
				placed := tc.episodes[relPath]
				probe.printsDocumentFor(t, path.Base(relPath), tagged(fmt.Sprintf(
					`{"title":"Folge","season_number":"%d","episode_sort":"%d"}`, placed[0], placed[1])))
			}
			writePosters(t, series, posterFile{tc.poster, "Community stray cover"})
			roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
			s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

			requireCompleted(t, "the scan", runScan(t, s, scanner.Request{}))

			for _, season := range requireFolderlessSeasons(t, db, roots[0].ID, "Community", tc.seasons...) {
				subject := fmt.Sprintf("Season{%d}", season.Number)
				checkNoSeasonCover(t, subject, season, tc.why)
				checkNoPosterID(t, subject, season.PosterID, tc.why)
			}
			if id := posterImageID(t, series, roots[0].ID, tc.poster); cachedFrameExists(t, cacheDir, id) {
				t.Errorf("something is cached under %q, the cover of %s — %s", id, tc.poster, tc.why)
			}
			if n := unattachedRecordsFor(t, recorder, tc.poster); n != 1 {
				t.Errorf("the scan logged %d %q records for %q, want 1 — no season looks for it:\n%s", n,
					unattachedPosterMessage, tc.poster, recorder.written())
			}
		})
	}
}
