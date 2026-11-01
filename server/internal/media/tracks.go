package media

import "strings"

// undeterminedLanguage is ISO 639-2's code for "undetermined", which ffmpeg's
// mp4 muxer writes on every track nobody gave a language.
const undeterminedLanguage = "und"

// AudioTrack is one audio stream of a file, as the probe found it, with the
// direct-play verdict that stream would earn on its own.
//
// Language and Title come out of the file, so they are as writable by anyone on
// the share as a filename is: both are cleaned, and neither ever reaches a
// PlayabilityReason.
type AudioTrack struct {
	// Index is ffprobe's absolute stream number, the one -map addresses the
	// track by. A stream ffprobe printed without one is not listed at all.
	Index int
	// Codec is the track's codec, such as aac or ac3. Nil where ffprobe named
	// none.
	Codec *string
	// Language is the track's language tag, lowercased: an ISO 639 code of two
	// or three letters. Nil when the tag is absent, undetermined, or not shaped
	// like a code.
	Language *string
	// Title is the track's title tag on one line, such as "Commentary", cut to
	// maxTagLineRunes. Nil when absent or blank once cleaned.
	Title *string
	// Default is whether the muxer marked this the track to play. The file's
	// own verdict is rendered on the first track so marked, or on the first
	// audio track where none is — so more than one listed track can be
	// Default, and none need be.
	Default bool
	// Forced is the muxer's forced flag. It means little on an audio track and
	// is recorded for symmetry with SubtitleTrack.
	Forced bool
	// Channels is the channel count: 2 for stereo, 6 for 5.1. Nil when ffprobe
	// reported none.
	Channels *int
	// Playable is whether this track passes the audio rules on its own —
	// Info.Playable's audio tier, nothing more. The container and video rules
	// are the file's, so an AAC track in a Matroska file is still true here.
	Playable bool
	// PlayabilityReason says why not, in the same words Info.PlayabilityReason
	// would use if this were the file's only track. Nil when it plays.
	PlayabilityReason *string
}

// SubtitleTrack is one subtitle stream of a file, as the probe found it.
//
// It carries no verdict: whether a subtitle codec can be converted to WebVTT is
// decided where the conversion lives (#607), and a subtitle never affects
// whether the file plays. Language and Title are cleaned as AudioTrack's are.
type SubtitleTrack struct {
	// Index is ffprobe's absolute stream number, as for AudioTrack.
	Index int
	// Codec is the track's codec, such as mov_text or hdmv_pgs_subtitle. Nil
	// where ffprobe named none.
	Codec *string
	// Language is the track's language tag, read as AudioTrack.Language is.
	Language *string
	// Title is the track's title tag, read as AudioTrack.Title is.
	Title *string
	// Default is whether the muxer marked this the subtitle to show.
	Default bool
	// Forced marks a track to show even with subtitles off, which is how a
	// release carries only the lines spoken in another language.
	Forced bool
}

// audioTracks lists every indexed audio stream in streams, in ffprobe's order,
// each with its own verdict. Nil when there are none.
func audioTracks(streams []probeStream) []AudioTrack {
	var tracks []AudioTrack
	for i := range streams {
		s := &streams[i]
		if s.CodecType != "audio" || s.Index == nil {
			continue
		}
		track := AudioTrack{
			Index:    *s.Index,
			Codec:    reportedCodec(s),
			Language: trackLanguage(s),
			Title:    nonBlank(cleanTagLine(tagText(s, "title"))),
			Default:  s.Disposition.Default == 1,
			Forced:   s.Disposition.Forced == 1,
		}
		// probeStream.Channels is a plain int, so an absent field arrives as zero.
		if s.Channels > 0 {
			channels := s.Channels
			track.Channels = &channels
		}
		track.Playable, track.PlayabilityReason = audioVerdict(s)
		tracks = append(tracks, track)
	}
	return tracks
}

// subtitleTracks lists every indexed subtitle stream in streams, in ffprobe's
// order. Nil when there are none.
func subtitleTracks(streams []probeStream) []SubtitleTrack {
	var tracks []SubtitleTrack
	for i := range streams {
		s := &streams[i]
		if s.CodecType != "subtitle" || s.Index == nil {
			continue
		}
		tracks = append(tracks, SubtitleTrack{
			Index:    *s.Index,
			Codec:    reportedCodec(s),
			Language: trackLanguage(s),
			Title:    nonBlank(cleanTagLine(tagText(s, "title"))),
			Default:  s.Disposition.Default == 1,
			Forced:   s.Disposition.Forced == 1,
		})
	}
	return tracks
}

// tagText is the stream's tag named key, or "" when it is absent or not text.
func tagText(s *probeStream, key string) string {
	value, _ := tagValue(s.Tags, key)
	return value
}

// trackLanguage reads a stream's language tag as a lowercase ISO 639 code, or
// nil.
//
// Only two or three ASCII letters pass, and not undeterminedLanguage, which
// says no more than an absent tag. A client shows this as a label beside the
// track, so a tag that is not shaped like a code is dropped rather than
// cleaned into something a viewer would read as one.
func trackLanguage(s *probeStream) *string {
	code := strings.ToLower(strings.TrimSpace(tagText(s, "language")))
	if len(code) < 2 || len(code) > 3 || code == undeterminedLanguage {
		return nil
	}
	for i := range len(code) {
		if code[i] < 'a' || code[i] > 'z' {
			return nil
		}
	}
	return &code
}
