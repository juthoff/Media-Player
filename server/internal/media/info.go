package media

// Info is what one probe learned about one file.
//
// The scalar fields mirror the probe-derived half of library.MediaFile one for
// one, including the pointers, so the scanner copies them across by assignment
// rather than by conversion. A scalar added here has to be added there too;
// nothing in the compiler will say so. AudioTracks and SubtitleTracks are the
// exception: they mirror library.AudioTrack and library.SubtitleTrack, which
// the scanner copies element by element and storage keeps in tables of their
// own (#605). A track field added here has to be added there too.
//
// Nil means "the file reports nothing", not "not probed yet" — that distinction
// belongs to library.MediaFile.ProbedAt, which is the scanner's clock and
// deliberately absent from this type. After a Probe that returns no error,
// Container is the one pointer guaranteed non-nil.
type Info struct {
	// Container is the file format. For the MP4 family it is the file's own
	// extension, mp4 or m4v; for anything else it is what ffprobe called the
	// format, and Playable is false.
	Container *string
	// VideoCodec is the codec of the selected video stream, normally h264 or
	// hevc. Nil when the file carries no video stream, or carries only cover
	// art.
	VideoCodec *string
	// AudioCodec is the codec of the selected audio stream, normally aac. Nil
	// when the file carries no audio stream.
	AudioCodec *string
	// DurationSeconds is the runtime the container reports, falling back to the
	// video stream's own duration. Nil when neither reports a positive number.
	DurationSeconds *float64
	// Width is the frame width in pixels, as coded. A file rotated by a display
	// matrix still reports its coded orientation; nothing here reads the matrix.
	Width *int
	// Height is the frame height in pixels, as coded. It is set exactly when
	// Width is.
	Height *int
	// PixFmt is the storage pixel format the selected video stream decodes
	// into, such as yuv420p. Nil when the file carries no video stream, or
	// ffprobe named none for it. Unlike Width and Height it is not paired
	// with BitsPerRawSample: a pix_fmt alone already says something about
	// decode cost, and requiring both would silently drop it on the common
	// case where only depth is unreported.
	//
	// It is carried for what it costs rather than for what it looks like:
	// with BitsPerRawSample it is what DecodableGeometry scales a decode
	// budget by, so that a frame is bounded in bytes and not only in pixels.
	// Nothing serves it to a client.
	PixFmt *string
	// BitsPerRawSample is the source sample depth the container reports, in
	// bits per component. Nil far more often than PixFmt is — many codecs
	// never populate the field, so nil means "not reported," not "eight-bit."
	//
	// It can also disagree with PixFmt, which is not a fault in either: this
	// is the precision the source had, and PixFmt is the width libavcodec
	// stores it at. Where both are present the name wins, because the name is
	// what gets allocated.
	BitsPerRawSample *int64
	// VideoStreamIndex is ffprobe's absolute index for the selected video
	// stream — the same number thumbnailArgs now maps by, so that the stream
	// DecodableGeometry bounds is always the stream ffmpeg decodes.
	//
	// Nil when selectStream found no eligible video stream at all, cover art
	// included — a narrower condition than either VideoCodec or Width/Height
	// being nil. VideoCodec goes nil on a selected stream whose codec ffprobe
	// could not name, and Width/Height go nil on a selected stream whose
	// header simply did not state a size; this field stays set in both cases,
	// because there is still a stream to map to even though there is nothing
	// to bound it against, or nothing to call it, yet. It is also nil, this
	// time regardless of what else the stream reported, on the one document
	// ffprobe could produce that names no index for it at all — probeStream.Index
	// carries that absence forward rather than defaulting to a stream number.
	VideoStreamIndex *int
	// CoverStreamIndex is ffprobe's absolute index for the cover art the file
	// carries: the first stream, in stream order, that is a video stream with
	// the attached_pic disposition, a JPEG or PNG picture (coverPictureCodecs)
	// and a stated index. That is how an MP4 or M4V covr atom reads, and it is
	// the number the extraction of that picture maps by (#111, ADR 0047).
	//
	// Nil when no stream is all of that. Narrower than isCoverArt on purpose:
	// that test keeps anything that might be artwork from being taken for the
	// feature, while this one names a picture to decode, so a stream flagged
	// only still_image, an unflagged PNG track and an attached picture in a
	// format the poster path does not decode are not it. Independent of
	// VideoStreamIndex and of Playable: a file whose only video stream is its
	// cover has this set and that nil.
	CoverStreamIndex *int
	// BitrateBps is the overall bitrate the container reports. Nil when it
	// reports none: this is not synthesised from size and duration, because the
	// contract makes the field nullable precisely so that a file with nothing to
	// say can say nothing.
	BitrateBps *int64
	// Faststart records whether the moov atom precedes the media data, which
	// decides whether playback can begin before the whole file is reachable. It
	// is recorded only — the mount is read-only and the file is never rewritten.
	// Nil for a non-MP4 file, and for an MP4 whose layout could not be read.
	Faststart *bool
	// Playable is whether this file can be direct-played. False is the safe
	// direction, so it stays false for every file this package could not fully
	// vouch for.
	Playable bool
	// PlayabilityReason says why, when Playable is false, in words a human can
	// act on. Nil when the file plays.
	//
	// The reason is persisted and served to clients, so it names only codec and
	// format identifiers drawn from ffprobe's own tables — never a filename and
	// never a value copied out of the file itself.
	PlayabilityReason *string

	// AudioTracks is every audio stream ffprobe printed an index for, in its
	// order, each with the verdict it would earn on its own. Playable and
	// PlayabilityReason above stay the selected track's alone — the default
	// one, or the first where none is marked (ADR 0019) — so an AAC track
	// behind an AC-3 default does not make the file playable. Nil when there
	// are none.
	//
	// The selected track is normally in this list, but not always: selection
	// does not require an index, so a document whose default audio stream has
	// none renders the file's verdict on a track listed nowhere. Real ffprobe
	// always prints an index; the file verdict is left as it was rather than
	// changed for a document only a hand could write.
	AudioTracks []AudioTrack
	// SubtitleTracks is every subtitle stream ffprobe printed an index for, in
	// its order. Nil when there are none. A subtitle never affects Playable.
	SubtitleTracks []SubtitleTrack

	// The descriptive tags the file carries about itself, read from ffprobe's
	// format.tags (#598). Each is nil when the file has no such tag or one
	// that does not survive cleaning or parsing; a probe never fails over one.
	// This package only records them; internal/scanner puts the title, year,
	// description, show, season and episode ahead of the .nfo sidecar and the
	// path when it indexes (#599, ADR 0021). They are as writable by anyone on
	// the share as a filename is, so text is cleaned the way a sidecar plot is
	// — the one-line fields further cut to maxTagLineRunes — and none of it
	// ever reaches PlayabilityReason.

	// TagTitle is the ©nam atom, ffprobe's title: a movie's or an episode's
	// title, on one line.
	TagTitle *string
	// TagYear is the year the ©day atom, ffprobe's date, starts with. The atom
	// may be a bare year or a full timestamp; anything outside naming's year
	// range is nil.
	TagYear *int
	// TagGenre is the ©gen atom, on one line.
	TagGenre *string
	// TagDescription is the first of ldes, desc and ©cmt — ffprobe's synopsis,
	// description and comment — that is not blank once cleaned. It keeps its
	// line breaks, like a sidecar plot.
	TagDescription *string
	// TagShow is the tvsh atom: the series an episode belongs to, on one line.
	TagShow *string
	// TagSeason is the tvsn atom, ffprobe's season_number. Zero is kept,
	// because season 0 is where specials live.
	TagSeason *int
	// TagEpisode is the tves atom, ffprobe's episode_sort. Zero is nil, because
	// taggers write it to mean unset and no episode is numbered zero.
	TagEpisode *int
	// TagEpisodeID is the tven atom, a free-form episode identifier, on one line.
	TagEpisodeID *string
	// TagMediaKind is the stik atom, ffprobe's media_type: 9 for a movie, 10 for
	// a TV show, and other values for other kinds. Any value that fits the
	// atom's single byte is recorded, unfiltered.
	TagMediaKind *int
}
