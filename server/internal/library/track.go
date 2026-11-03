package library

import "time"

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
	// Language is the track's language in naming.LanguageCode's canonical form:
	// the BCP 47 primary subtag, de whether the file said de, deu or ger, with
	// any script and region kept and cased as BCP 47 writes them, pt-BR for
	// pt-br (#625). Nil when the file gives none worth showing.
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
	// HearingImpaired is whether the muxer marked the track as written for deaf
	// and hard-of-hearing viewers, with sounds and speakers described (#630).
	// Rows written before the column existed read false until their file is
	// probed again: when it changes, or on a full scan, which re-probes every
	// file.
	HearingImpaired bool
	// UnsupportedReason says why the track has no WebVTT — a bitmap codec, or
	// one the conversion does not know, which the probe decides and writes
	// with the rest of the row; or a conversion ffmpeg refused, which the
	// conversion records and which holds until the file changes — in the
	// vocabulary of MediaFile.PlayabilityReason. Nil for a track the
	// conversion handles or has not tried yet (#607).
	UnsupportedReason *string
	// WebVTTName is the name of the track's converted WebVTT file in the
	// server's subtitle cache, once one exists (#607). A file write never sets
	// it; it is read back from the index only. The conversion writes it through
	// its own call, and a re-probe clears it when the file's size or
	// modification time has moved, since the cached file was converted from
	// the file as it was.
	WebVTTName *string
}

// SidecarSubtitle is one subtitle file found beside an indexed file — the
// Casablanca.en.srt next to Casablanca.mp4 — as the last scan that examined it
// found it (#606).
//
// A type of its own rather than a SubtitleTrack with a path, because it has no
// stream index to be keyed by and is written by the scanner's discovery pass
// rather than by a probe of the file it belongs to: a re-probe replaces the
// file's SubtitleTracks wholesale and must never touch these.
type SidecarSubtitle struct {
	// MediaFileID is the file the subtitle belongs to. Together with
	// RelativePath it is the row's key.
	MediaFileID string
	// RelativePath is the subtitle file's own path below the library root,
	// slash-separated, the same shape as MediaFile.RelativePath.
	RelativePath string
	// Codec is the subtitle format the extension names, in ffprobe's codec
	// names so it reads like SubtitleTrack.Codec: subrip, webvtt or ass.
	Codec string
	// Language is the language the filename's suffix gives, the en of
	// Casablanca.en.srt, in AudioTrack.Language's canonical form: the ger of
	// Casablanca.ger.srt is stored as de, and the pt-br of Casablanca.pt-br.srt
	// as pt-BR, its region kept (#625). Nil for a file whose name carries none.
	Language *string
	// Forced is whether the filename marks the subtitle as forced — only the
	// lines a viewer needs whatever their language choice, a sign or a foreign
	// passage — as Casablanca.en.forced.srt does. It means what
	// SubtitleTrack.Forced means for an embedded track.
	Forced bool
	// HearingImpaired is whether the filename marks the subtitle as written
	// for deaf and hard-of-hearing viewers, with sounds and speakers described:
	// the sdh of Casablanca.en.sdh.srt or the cc of Casablanca.en.cc.srt. It
	// means what SubtitleTrack.HearingImpaired means for an embedded track.
	HearingImpaired bool
	// SizeBytes is the file's length when it was last examined.
	SizeBytes int64
	// ModTime is the file's modification time when it was last examined. With
	// SizeBytes it is the fingerprint a rescan compares, as MediaFile's pair is.
	ModTime time.Time
	// UnsupportedReason says why the sidecar has no WebVTT: a conversion
	// ffmpeg refused, recorded by the conversion and cleared with the
	// fingerprint when the file changes (#607), or when a full scan relabels
	// it (#625). Nil for one the conversion
	// handles or has not tried yet; a sidecar's codec is text by construction,
	// so no probe verdict reaches this field.
	UnsupportedReason *string
	// WebVTTName is the name of the converted WebVTT file in the server's
	// subtitle cache, once one exists (#607). A write never sets it; the
	// conversion records it, and a scan clears it with a changed fingerprint
	// or a full scan's relabel (#625).
	WebVTTName *string
	// CreatedAt is when the subtitle was first recorded.
	CreatedAt time.Time
	// UpdatedAt is when the row last changed.
	UpdatedAt time.Time
}

// TrackConversion is the conversion's result for one embedded subtitle track,
// for handing the index a root's results in one batch: the cached file's name
// when the track converted, or why it did not.
type TrackConversion struct {
	// MediaFileID is the file the track belongs to.
	MediaFileID string
	// StreamIndex is the track's ffprobe stream number, SubtitleTrack.Index.
	StreamIndex int
	// WebVTTName is the cached file's name, as library.SubtitleID minted it.
	// Nil when the conversion failed.
	WebVTTName *string
	// UnsupportedReason says why the conversion failed, for
	// SubtitleTrack.UnsupportedReason. Nil when it succeeded.
	UnsupportedReason *string
}
