package library

import (
	"slices"
	"time"
)

// indexedContainers are the two containers the index carries, named the way
// MediaFile.Container and the contract's container field name them: bare,
// lower-case, and in the order a message that lists them reads.
//
// ffprobe cannot tell the two apart — one demuxer covers the whole MP4 family —
// so a file's own extension supplies the name, which makes this the allowlist
// that keeps a filename fragment out of a served field. It is also the list
// internal/media.ExtractableContainer answers from, and the list
// internal/config checks scan.extensions against at startup, so that an
// operator who widens that setting to something ffprobe still accepts, such as
// .mov or .3gp, is refused loudly instead of getting files that scan, probe
// and stream but never get a thumbnail (#199).
//
// It is declared here, and read only through IndexedContainer and
// IndexedContainers, because those two packages must agree on it and must not
// import each other: config has no other reason to depend on a package that
// shells out to ffprobe. Each used to keep its own copy of this pair for that
// reason, moved together by convention rather than by the compiler. This
// package imports nothing internal, so both can ask it instead (#1464).
var indexedContainers = []string{"mp4", "m4v"}

// IndexedContainer reports whether name is one of the containers the index
// carries: exactly "mp4" or "m4v".
//
// The comparison is exact. A caller holding an extension strips the leading
// dot and decides about case before asking — internal/media lower-cases a
// filename's extension, internal/config has already refused an upper-case
// setting — so "MP4" and ".mp4" are both false here rather than quietly
// normalised on a caller's behalf.
func IndexedContainer(name string) bool {
	return slices.Contains(indexedContainers, name)
}

// IndexedContainers returns the names IndexedContainer accepts, mp4 before
// m4v, for a caller that has to list them — config.Validate's message about
// scan.extensions is the one that does.
//
// Each call returns a new slice, so nothing a caller does to the result can
// change the rule for anyone else.
func IndexedContainers() []string {
	return slices.Clone(indexedContainers)
}

// MediaFile is one file on the mount, as the index knows it: where it lives,
// what the last walk saw of it, and what ffprobe found inside it.
//
// The location and stat fields come from the walk; everything below them comes
// from the probe, which also stamps ProbedAt. Every probe-derived field is a
// pointer: nil means "not probed, or probed and the file reports nothing", and
// ProbedAt is what distinguishes those two.
//
// The schema keeps the two separable — a row with a location and no probe is
// legal — though the scanner does not currently write one: it probes a new or
// changed file before writing its row at all, so a file it could not inspect has
// no row rather than a half-filled one. A migration may clear ProbedAt on rows
// that were probed, to have the next scan probe them again for a column it
// added, as 0024 does for every film's file: such a row keeps what the last
// probe found until the next one replaces it.
type MediaFile struct {
	// ID is the opaque identifier movie and episode rows reference. It is
	// minted once per (LibraryID, RelativePath) and survives a re-probe.
	ID string
	// LibraryID is the root this file was found under.
	LibraryID string
	// RelativePath is the path below that root, cleaned, always relative and
	// never escaping it. Together with LibraryID it is the file's natural key.
	RelativePath string
	// SizeBytes is the size the last walk saw.
	SizeBytes int64
	// ModTime is the modification time the last walk saw.
	//
	// Size and modification time are used as a pair to decide whether a file
	// needs re-probing. Neither alone is trustworthy over SMB: a NAS copy can
	// preserve one, and mtime granularity is coarse enough that two edits
	// within the same second are indistinguishable.
	ModTime time.Time
	// Container is the file format, mp4 or m4v.
	Container *string
	// VideoCodec is the video codec, normally h264 or hevc.
	VideoCodec *string
	// AudioCodec is the audio codec, normally aac.
	AudioCodec *string
	// DurationSeconds is the runtime as probed.
	DurationSeconds *float64
	// Width is the frame width in pixels.
	Width *int
	// Height is the frame height in pixels.
	Height *int
	// PixFmt is the storage pixel format the last probe's selected video
	// stream decoded into, such as yuv420p. Nil when the file carries no
	// video stream, or the probe reported none.
	//
	// It is held for what a frame of it costs rather than for anything a
	// client is shown: with BitsPerRawSample it is what lets the thumbnail
	// pass size a decode from the row alone, before an ffmpeg is forked.
	// Nothing serves either field.
	PixFmt *string
	// BitsPerRawSample is the source sample depth the last probe reported, in
	// bits per component. Nil far more often than PixFmt is — many codecs
	// never populate it, so nil means "not reported" rather than eight-bit,
	// and it can disagree with PixFmt without either being wrong.
	BitsPerRawSample *int64
	// VideoStreamIndex is ffprobe's absolute index for the last probe's
	// selected video stream — the same number the thumbnail pass maps by, so
	// that the stream the decode-byte budget bounds is always the stream
	// ffmpeg decodes. Nil when the probe found no eligible video stream, cover
	// art included — not the same condition as VideoCodec being nil, which
	// also happens for a selected stream whose codec ffprobe could not name —
	// and nil on the rare document that named no index for its selected stream
	// at all, since there is then no number to map by even though a stream
	// was chosen.
	VideoStreamIndex *int
	// CoverStreamIndex is ffprobe's absolute index for the cover art the file
	// carries, as the last probe found it: the first video stream with the
	// attached_pic disposition whose picture is a JPEG or a PNG, which is how
	// an MP4's covr atom reads. It is the number the scan maps by when it
	// takes that picture as a film's portrait (#111, ADR 0047). Nil when the
	// file carries no such stream, and on a row not probed since the column
	// was added. Independent of VideoStreamIndex, which never names cover art.
	CoverStreamIndex *int
	// BitrateBps is the overall bitrate, when the file reports one.
	BitrateBps *int64
	// Faststart records whether the moov atom precedes the media data, which
	// decides whether playback can begin before the whole file is reachable.
	// It is recorded only: the mount is read-only, so the file is never
	// rewritten to fix it. Nil when the probe could not locate the atom.
	Faststart *bool
	// Playable is whether this file can be played directly, without
	// transcoding. It is false until a probe says otherwise, so a file that has
	// only been walked is not offered to a client.
	Playable bool
	// PlayabilityReason says why, when Playable is false. Nothing is dropped
	// silently: an unplayable file always carries a reason a human can act on.
	// Nil when the file plays.
	PlayabilityReason *string
	// TagTitle is the title the file's own metadata gives it (the ©nam atom),
	// as the last probe read it. It and the eight Tag fields below are what
	// the file says about itself; each is nil when the file carries no such
	// tag or none worth keeping. See internal/media.Info for how each is read.
	TagTitle *string
	// TagYear is the year the file's date tag starts with.
	TagYear *int
	// TagGenre is the file's genre tag.
	TagGenre *string
	// TagDescription is the file's synopsis tag, or failing that its
	// description tag, or failing that its comment tag — the first in that
	// fixed order that is not blank, whatever order the file stores them in.
	// Unlike the other text tags it keeps its line breaks.
	TagDescription *string
	// TagShow is the series the file's metadata says it belongs to.
	TagShow *string
	// TagSeason is the file's season-number tag. Zero is a season: specials.
	TagSeason *int
	// TagEpisode is the file's episode-number tag. Never zero, unlike
	// TagSeason: taggers write zero to mean unset, so it is stored as nil.
	TagEpisode *int
	// TagEpisodeID is the file's free-form episode identifier tag.
	TagEpisodeID *string
	// TagMediaKind is the file's stik value: 9 for a movie, 10 for a TV show.
	// Any other value from 0 to 255 is stored as read, not filtered to those
	// two, so a consumer has to decide for itself what the rest mean.
	TagMediaKind *int
	// AudioTracks is every audio stream the last probe listed, in stream
	// order, when TracksProbed is set. Nil when there are none — and nil on
	// any row whose tracks were not loaded, which only TracksProbed tells
	// apart.
	AudioTracks []AudioTrack
	// SubtitleTracks is every subtitle stream the last probe listed, in stream
	// order, read and written as AudioTracks is.
	SubtitleTracks []SubtitleTrack
	// TracksProbed says AudioTracks and SubtitleTracks are a probe's complete
	// set rather than lists nobody filled. A write replaces the stored tracks
	// only when it is set, so a row read without them — through
	// MediaFileRepo.Get or ListByLibrary — can be written back without
	// retiring every track the file has. The scanner sets it on every row it
	// builds from a probe; MediaFileRepo.GetWithTracks sets it on what it
	// returns.
	TracksProbed bool
	// ProbedAt is when ffprobe last inspected this file. Nil means never, or
	// that a migration asked for the file to be probed again (0024).
	ProbedAt *time.Time
	// CreatedAt is when the file first entered the index.
	CreatedAt time.Time
	// UpdatedAt is when its stat fields or probe results last changed.
	UpdatedAt time.Time
	// DeletedAt is nil for a file the last scan found, and set to the instant
	// a scan stopped finding it otherwise — not to when the file was actually
	// removed from the mount, which nothing here can observe, only that a
	// walk stopped seeing the path. Cleared the moment a later scan finds the
	// same (LibraryID, RelativePath) again: the row is reused rather than
	// replaced, so its ID and CreatedAt survive the round trip and whatever
	// progress named the title stays joinable. See storage's
	// media_file.deleted_at and MediaFileRepo.ReapTombstoned for how long a
	// row may stay tombstoned before it is finally removed, and for the two
	// cases it goes sooner: MediaFileRepo.ReapTombstonedIDs, for an episode
	// slot a present file claims, and MediaFileRepo.ReapOldestTombstonedToFit,
	// for a root over the scanner's index ceiling.
	DeletedAt *time.Time
}
