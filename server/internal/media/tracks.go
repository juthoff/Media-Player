package media

import (
	"slices"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// AudioTrack is one audio stream of a file, as the probe found it, with the
// direct-play verdict that stream would earn on its own.
//
// Language and Title come out of the file, so they are as writable by anyone on
// the share as a filename is: Language is held to naming.LanguageCode, which
// canonicalizes it or refuses it, Title is cleaned to one line, and neither ever
// reaches a PlayabilityReason.
type AudioTrack struct {
	// Index is ffprobe's absolute stream number, the one -map addresses the
	// track by. A stream ffprobe printed without one is not listed at all.
	Index int
	// Codec is the track's codec, such as aac or ac3. Nil where ffprobe named
	// none.
	Codec *string
	// Language is the track's language tag in naming.LanguageCode's canonical
	// form, the BCP 47 primary subtag with any script and region kept: de for a
	// tag of de, deu or ger, pt-BR for pt-br (#625). Nil when the tag is
	// absent, undetermined, zxx, or not shaped like one.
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
// Its one verdict is UnsupportedReason, which says whether the WebVTT
// conversion (#607) can turn the track into text; a subtitle never affects
// whether the file plays. Language and Title are read as AudioTrack's are.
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
	// HearingImpaired is whether the muxer marked the track as written for deaf
	// and hard-of-hearing viewers — sounds and speakers described, the SDH of a
	// disc release — through ffprobe's hearing_impaired or captions
	// disposition. Closed captions count, as a cc sidecar does in the scanner,
	// and in an MP4 written by ffmpeg the two cannot be told apart anyway:
	// whichever one its mp4 muxer is given, ffprobe reports both (#632). A
	// CEA-608 track (eia_608, an iTunes c608) is marked by its codec alone,
	// whatever its dispositions, because it arrives with none (#633).
	HearingImpaired bool
	// UnsupportedReason is WebVTTUnsupportedReason's answer for Codec: nil for
	// a track the conversion handles, otherwise why it cannot — a bitmap codec
	// that would need OCR, or one this package does not know.
	UnsupportedReason *string
}

// convertibleSubtitleCodecs are the codecs the WebVTT conversion handles, by
// ffprobe's names: the text formats and closedCaptionCodec, every one of which
// ffmpeg decodes to ASS dialogue the webvtt encoder consumes (ADR 0019, and
// for closed captions ADR 0028 — cc_dec does it, and scenario 22 of
// integration_test.go proves a real c608 track comes out as timed cues). The
// bitmap codecs — hdmv_pgs_subtitle, dvd_subtitle, dvb_subtitle — are not
// listed because they cannot become text without OCR, and an unknown name is
// treated like them
// rather than tried: a conversion that fails every scan costs a process and a
// warning per track for ever, which is what the verdict exists to avoid.
var convertibleSubtitleCodecs = []string{"mov_text", "subrip", "webvtt", "ass", "ssa", closedCaptionCodec}

// closedCaptionCodec is ffprobe's name for CEA-608 closed captions, which an
// iTunes-style file carries as a c608 track. ffmpeg's decoder for it reads
// CEA-708 too, but whether a c708 track is reported under this name is not
// something any scenario pins.
const closedCaptionCodec = "eia_608"

// isClosedCaptionCodec reports whether codec, as ffprobe names it, is closed
// captions. Such a track describes sounds and speakers by its nature, and a
// real c608 track comes back from ffprobe with no disposition flag set
// (scenario 21 of integration_test.go, #633), so the codec has to be what
// marks it hearing-impaired.
func isClosedCaptionCodec(codec string) bool {
	return codec == closedCaptionCodec
}

// WebVTTUnsupportedReason reports why a subtitle track with the given codec
// cannot be converted to WebVTT, or nil when it can.
//
// The reason reads like Info.PlayabilityReason's vocabulary — "unsupported
// subtitle codec: hdmv_pgs_subtitle" — because it is stored beside it and may
// one day be served the same way. A nil codec is a track ffprobe could not
// name, reported as unknownCodec the way a reason string would.
//
// Exported because two callers decide from it: the probe records it on the
// track, and the scanner's conversion pass asks it again rather than trusting
// a stored column that a row from before the column existed would leave NULL,
// and that a build which has since widened convertibleSubtitleCodecs would
// find stale (#676).
func WebVTTUnsupportedReason(codec *string) *string {
	name := unknownCodec
	if codec != nil {
		name = *codec
	}
	if slices.Contains(convertibleSubtitleCodecs, name) {
		return nil
	}
	reason := "unsupported subtitle codec: " + name
	return &reason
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
// order. Nil when there are none. Either the hearing_impaired or the captions
// disposition sets HearingImpaired, as does a closed-caption codec;
// SubtitleTrack.HearingImpaired says why.
func subtitleTracks(streams []probeStream) []SubtitleTrack {
	var tracks []SubtitleTrack
	for i := range streams {
		s := &streams[i]
		if s.CodecType != "subtitle" || s.Index == nil {
			continue
		}
		track := SubtitleTrack{
			Index:    *s.Index,
			Codec:    reportedCodec(s),
			Language: trackLanguage(s),
			Title:    nonBlank(cleanTagLine(tagText(s, "title"))),
			Default:  s.Disposition.Default == 1,
			Forced:   s.Disposition.Forced == 1,
			HearingImpaired: s.Disposition.HearingImpaired == 1 || s.Disposition.Captions == 1 ||
				isClosedCaptionCodec(s.CodecName),
		}
		track.UnsupportedReason = WebVTTUnsupportedReason(track.Codec)
		tracks = append(tracks, track)
	}
	return tracks
}

// tagText is the stream's tag named key, or "" when it is absent or not text.
func tagText(s *probeStream, key string) string {
	value, _ := tagValue(s.Tags, key)
	return value
}

// trackLanguage reads a stream's language tag as a canonical language code, or
// nil, by naming.LanguageCode's rule — the same one a sidecar subtitle's
// filename is held to, so an embedded and a sidecar track in the same language
// carry the same label. The und ffmpeg's mp4 muxer writes on every track
// nobody gave a language is refused there.
func trackLanguage(s *probeStream) *string {
	code, ok := naming.LanguageCode(tagText(s, "language"))
	if !ok {
		return nil
	}
	return &code
}
