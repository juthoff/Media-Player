package library

// AudioTrack is one audio stream of an indexed file, as its last probe found
// it, with the direct-play verdict that stream would earn on its own.
//
// It mirrors internal/media.AudioTrack field for field rather than reusing it,
// because this package depends on nothing else internal; the scanner copies one
// into the other.
type AudioTrack struct {
	// Index is ffprobe's absolute stream number. Together with the file it is
	// the track's key, so a re-probe that finds the same stream updates the
	// same row.
	Index int
	// Codec is the track's codec, such as aac or ac3. Nil where none was named.
	Codec *string
	// Language is the track's lowercased ISO 639 code. Nil when the file gives
	// none worth showing.
	Language *string
	// Title is the track's title tag, such as "Commentary". Nil when absent.
	Title *string
	// Default is whether the muxer marked this the track to play.
	Default bool
	// Forced is the muxer's forced flag.
	Forced bool
	// Channels is the channel count. Nil when the probe reported none.
	Channels *int
	// Playable is whether this track passes the audio rules on its own. The
	// file's own Playable is unaffected by it (ADR 0019).
	Playable bool
	// PlayabilityReason says why not. Nil when it plays.
	PlayabilityReason *string
}

// SubtitleTrack is one subtitle stream of an indexed file, as its last probe
// found it.
type SubtitleTrack struct {
	// Index is ffprobe's absolute stream number, keyed as AudioTrack.Index is.
	Index int
	// Codec is the track's codec, such as mov_text or hdmv_pgs_subtitle. Nil
	// where none was named.
	Codec *string
	// Language is the track's language code, as AudioTrack.Language.
	Language *string
	// Title is the track's title tag, as AudioTrack.Title.
	Title *string
	// Default is whether the muxer marked this the subtitle to show.
	Default bool
	// Forced marks a track to show even with subtitles off.
	Forced bool
	// WebVTTName is the name of the track's converted WebVTT file in the
	// server's subtitle cache, once one exists (#607). A file write never sets
	// it; it is read back from the index only.
	WebVTTName *string
}
