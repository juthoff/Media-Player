package media

import (
	"slices"
	"strings"
)

// mp4FamilyFormat is the entry this package looks for in ffprobe's format_name.
// One demuxer covers the whole MP4 family, so the name it reports is the list
// "mov,mp4,m4a,3gp,3g2,mj2" — the same string for a .mov and a .m4v alike.
const mp4FamilyFormat = "mp4"

// unknownCodec stands in wherever ffprobe reports no codec, or reports the
// literal "none" it prints for a track it could not identify. It keeps a reason
// readable without pretending to know more than the probe did. Its container
// counterpart is unknownContainer, which says the same thing one level up.
const unknownCodec = "unknown"

// supportedVideoCodecs are the two the library is encoded in. HEVC is here even
// though only Apple clients decode it: ADR 0005 records that this library was
// encoded for Apple devices in the first place, and refusing it in the index
// would hide files that play perfectly on every device in the household.
var supportedVideoCodecs = []string{"h264", "hevc"}

// supportedAudioCodec is the only one direct play covers.
const supportedAudioCodec = "aac"

// coverArtCodecs are the still-image codecs that appear as a video stream when a
// file carries artwork. Real .m4v files from iTunes do this, and picking such a
// stream as the feature would report a 600x600 poster as the film.
var coverArtCodecs = []string{"mjpeg", "png", "bmp", "gif", "webp", "tiff"}

// encryptedCodecTags are the container tags a protected track carries: drmi and
// drms are FairPlay video and audio, encv and enca the ISO Common Encryption
// equivalents. An iTunes purchase sitting in the library is exactly the file
// this catches, and it is worth its own reason because nothing about it can be
// fixed by re-encoding.
var encryptedCodecTags = []string{"drmi", "drms", "encv", "enca"}

// isMP4Family reports whether ffprobe's format_name names the MP4 demuxer.
//
// The name is a comma-separated list, so this splits it rather than matching a
// substring: "mp4" as a member is the fact being tested, and a substring match
// would be a different, weaker test that happens to agree today.
func isMP4Family(formatName string) bool {
	for name := range strings.SplitSeq(formatName, ",") {
		if name == mp4FamilyFormat {
			return true
		}
	}
	return false
}

// isCoverArt reports whether a video stream is artwork rather than the feature.
//
// Three tests rather than one because the muxers disagree: attached_pic is the
// documented flag, some writers set still_image instead, and some set neither on
// a track that is plainly a PNG. A file whose only "video" is cover art
// therefore reads as having no video stream at all, which is the honest answer.
func isCoverArt(s *probeStream) bool {
	return s.Disposition.AttachedPic == 1 ||
		s.Disposition.StillImage == 1 ||
		slices.Contains(coverArtCodecs, s.CodecName)
}

// coverPictureCodecs are the codecs of an attached picture this package will
// decode into a portrait: the ones the poster path's decoder allow list
// admits, and split from that list (stillImageDecoders) so the two cannot
// drift apart. Narrower than coverArtCodecs, which only has to recognise
// artwork, not read it.
var coverPictureCodecs = strings.Split(stillImageDecoders, ",")

// coverStreamIndex returns ffprobe's absolute index of the cover art among
// streams, for Info.CoverStreamIndex: the first video stream, in stream
// order, flagged attached_pic whose codec is one of coverPictureCodecs and
// whose index ffprobe stated. Nil when there is none.
//
// A stream that is all of that but for its index is passed over rather than
// ending the search: without a number there is nothing to map by, and a later
// picture that has one is still the file's cover.
func coverStreamIndex(streams []probeStream) *int {
	for i := range streams {
		s := &streams[i]
		if s.CodecType == "video" && s.Disposition.AttachedPic == 1 &&
			s.Index != nil && slices.Contains(coverPictureCodecs, s.CodecName) {
			index := *s.Index
			return &index
		}
	}
	return nil
}

// isEncrypted reports whether a track announces itself as protected.
//
// Only the container tag is consulted. A codec_name of "none" is deliberately
// not treated as encryption: ffprobe prints it for anything it cannot identify,
// and calling an unrecognised codec DRM would put a claim in front of the
// household that this package cannot support.
func isEncrypted(s *probeStream) bool {
	return slices.Contains(encryptedCodecTags, s.CodecTagString)
}

// selectStream picks the track a player would use: the first one of the wanted
// kind that passes the filter, preferring one the muxer marked default.
//
// A file with several video streams is not a fault — the second is usually a
// commentary angle or a logo — so this picks rather than refuses. Several audio
// streams are ordinary in this library, and picking the default one is what
// stops a German AC-3 second track from condemning a file whose English AAC
// track plays fine. That second track is still listed, with its own verdict, by
// audioTracks; this picks only the one the file's verdict is rendered on.
func selectStream(streams []probeStream, codecType string, exclude func(*probeStream) bool) *probeStream {
	var first *probeStream
	for i := range streams {
		s := &streams[i]
		if s.CodecType != codecType || (exclude != nil && exclude(s)) {
			continue
		}
		if s.Disposition.Default == 1 {
			return s
		}
		if first == nil {
			first = s
		}
	}
	return first
}

// namedCodec reports the codec ffprobe identified, and false where it did not.
//
// ffprobe has two ways of saying it does not know — an absent field and the
// literal "none" — and neither is a codec. Both callers below turn that into
// their own kind of nothing, so that a file cannot be indexed as carrying a
// codec called "none" while its reason calls the same track unknown.
func namedCodec(s *probeStream) (string, bool) {
	if s == nil || s.CodecName == "" || s.CodecName == "none" {
		return "", false
	}
	return s.CodecName, true
}

// reportedCodec is the codec for an Info field: nil where ffprobe named none.
func reportedCodec(s *probeStream) *string {
	name, ok := namedCodec(s)
	if !ok {
		return nil
	}
	return &name
}

// reportedPixFmt is the pix_fmt for an Info field: nil where ffprobe named
// none, on the same reading of "named none" reportedCodec applies to a codec.
//
// Only the empty string, though, where reportedCodec also has the literal
// "none" to refuse. ffprobe omits pix_fmt entirely for a stream whose format
// it could not name rather than printing a placeholder, so there is no second
// spelling to catch. A name that does arrive and means nothing to this
// package is deliberately passed through rather than dropped: bytesPerPixel
// is what reads it as unknown, and that is a permissive answer rather than a
// refusal.
func reportedPixFmt(s *probeStream) *string {
	if s == nil || s.PixFmt == "" {
		return nil
	}
	name := s.PixFmt
	return &name
}

// codecName renders a stream's codec for a reason string.
func codecName(s *probeStream) string {
	name, ok := namedCodec(s)
	if !ok {
		return unknownCodec
	}
	return name
}

// verdict decides whether a file can be direct-played, and says why not.
//
// The rules are checked in a fixed order because a file can fail several at
// once, and the winning reason is persisted in media_file.playability_reason and
// served in the 409 that getStreamUrl returns. An emergent order would mean the
// same file reporting different reasons on different ffprobe builds. The order
// is outermost-first — the container before the tracks inside it, and video
// before audio, because a viewer notices a missing picture first.
//
// The reasons are effectively API text. Changing one leaves rows written by an
// earlier scan saying something else until the library is rescanned, so they are
// kept here, together, and treated as stable.
func verdict(isMP4 bool, container string, video, audio *probeStream) (bool, *string) {
	// INVARIANT: the case order is the reason precedence, and it is persisted.
	// An eighth rule belongs inside its own tier, never at the top. The audio
	// tier is audioVerdict, last because it was always last.
	switch {
	case !isMP4:
		return unplayable("unsupported container: " + container)

	case video == nil:
		return unplayable("no video stream")
	case isEncrypted(video):
		return unplayable("encrypted or DRM-protected video track")
	case !slices.Contains(supportedVideoCodecs, video.CodecName):
		return unplayable("unsupported video codec: " + codecName(video))
	}
	return audioVerdict(audio)
}

// audioVerdict is the audio tier of verdict, on its own so that every audio
// track can be judged in the same words the file is (ADR 0019). A nil stream
// is the file with no audio at all; a listed track is never nil.
func audioVerdict(audio *probeStream) (bool, *string) {
	switch {
	case audio == nil:
		return unplayable("no audio stream")
	case isEncrypted(audio):
		return unplayable("encrypted or DRM-protected audio track")
	case audio.CodecName != supportedAudioCodec:
		return unplayable("unsupported audio codec: " + codecName(audio))
	}
	return true, nil
}

// unplayable is the verdict for a rule that failed: not playable, for reason.
func unplayable(reason string) (bool, *string) {
	return false, &reason
}
