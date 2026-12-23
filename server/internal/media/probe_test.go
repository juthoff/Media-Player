// Tests for internal/media.Probe: the document ffprobe prints, turned into an
// Info and a playability verdict, and every way the run itself can fail.
//
// The documents here are canned rather than produced by a real ffprobe, which is
// what makes a codec this machine cannot encode — HEVC, FairPlay-encrypted
// audio, a fourth video track — as ordinary a scenario as any other. Their shape
// is taken from a real ffprobe 9 run, including the two details a naive decoder
// gets wrong: every numeric field of the format block arrives as a JSON string,
// while a stream's width and height arrive as JSON numbers.
//
// Package media_test: see media_test.go, which also holds the fake ffprobe and
// the helpers used below.
//
// Scenarios:
//  1. a document becomes an Info — checks: every Info field, over a table
//     covering the playable case, HEVC, an .m4v extension, an absent bitrate,
//     absent and half-present dimensions, a duration that only the video track
//     reports, ffprobe's "N/A", a stream naming both its pixel format and its
//     sample depth, one naming only the format, one whose format is empty and
//     whose depth is unavailable, one reporting a depth of zero, and a file
//     whose only picture track is cover art carrying a format of its own
//  2. a file that will not direct-play comes back with a reason rather than an
//     error — checks: Info.Playable, Info.PlayabilityReason and Info.Container
//     for an unsupported container, video codec and audio codec, for a missing
//     video or audio track, for an encrypted track, for a codec ffprobe could
//     not name, and for the precedence between two faults at once
//  3. the track a verdict is rendered on is the one a player would use, and the
//     index recorded for it is that same track's — checks: the selected codec,
//     the dimensions and Info.VideoStreamIndex when cover art precedes the
//     feature, when cover art is detectable only by its codec, when a file
//     carries nothing but cover art, when there are two video tracks, when the
//     default video track is not the first one in the file, when artwork is
//     flagged with still_image alone — with and without a feature behind it —
//     when the selected track's codec is one ffprobe could not name, and when
//     the playable audio track is second but marked default
//  4. a file ffprobe refuses becomes a ProbeError that names no path, and Info
//     comes back as the zero value rather than half-read — checks: ExitCode,
//     Code and Message, that Error() does not contain the directory the file
//     lives in, while the diagnostics that do name it reach the log; and that
//     a refusal whose body is truncated or past the size cap is still a
//     ProbeError rather than an output fault
//  5. output that is not a document ffprobe could have printed is reported —
//     checks: the error for a non-zero exit with no error object, for stdout
//     that is not JSON, and for stdout past the size cap, which must return
//     rather than deadlock on a pipe nobody is draining
//  6. a probe is bounded in time and follows its caller — checks: that a fake
//     outliving Options.Timeout unwraps to context.DeadlineExceeded and that a
//     context cancelled beforehand unwraps to context.Canceled
//  7. Probe refuses a path it cannot vouch for — checks: the error for a
//     relative library root, for a stored path that climbs out of its root, is
//     absolute or is empty, for a missing file, for an unreadable file and for
//     a directory; that ffprobe was never run for any path it refused; that
//     the directory case unwraps to ErrNotRegularFile; and that neither
//     filesystem error names the file, which is the property an *fs.PathError
//     would break. And the other direction, which is what makes that escape
//     sentinel worth anything: that an intermediate directory which is merely
//     absent, unreadable, or named after the very phrase os.Root's own refusal
//     renders as still unwraps to its own filesystem sentinel and never to
//     ErrNotRegularFile — checks there, per entry: that sentinel, that the
//     error does not unwrap to ErrNotRegularFile, that its text names neither
//     the root, the staged directory nor the file, and that ffprobe was never
//     started. An intermediate directory component replaced by a symlink out
//     of the root is probe_unix_test.go's TestProbeEntryKind, alongside the
//     other entry-kind substitutions, and one that is a symlink back inside
//     the root is that file's own scenario 11 — staging a symlink needs a
//     build-tagged file; see that file's own header for why
//  8. ffprobe is invoked the way the package documents — checks: the recorded
//     argv in full, including the three decode-bound flags #206 added and the
//     fixed /dev/fd/3 descriptor reference #95 put in place of the root and the
//     name joined as its last element; that -max_alloc admits at least as
//     many bytes as -max_pixels lets through pixels; and that ffprobe was
//     started with no environment of its own — cmd.Env = []string{} is what
//     keeps MEDIAPLAYER_STREAMING_SIGNING_KEY out of a process parsing bytes
//     nobody here wrote (#197)
//  9. format.tags become the nine descriptive Tag fields (#598) — checks: every
//     Info field, over a table covering a fully tagged file, an absent and an
//     empty tags object, keys in capitals, a lowercase key beside a capitalised
//     one, malformed dates and numbers, a tag that is not a string, the
//     synopsis → description → comment fallback including a synopsis that is
//     blank once cleaned, a title carrying newlines and control and bidi
//     characters, a season of zero, and that a tag never reaches the verdict
//  10. every audio and subtitle stream is listed, each audio track with a
//     verdict of its own (#604, ADR 0019) — checks: every Info field, over a
//     table covering a single AAC track, a default AAC track beside an AC-3 and
//     an encrypted one, a default AC-3 track ahead of an AAC one, three subtitle
//     tracks with their default and forced flags and the bitmap one's
//     unsupported reason (#607), a hearing-impaired track beside a forced
//     one (#630), a captions track and one carrying both flags, each marked
//     hearing-impaired (#632), an eia_608 closed-caption track with no flag
//     set, marked hearing-impaired by its codec (#633) and convertible
//     (#636), every language tag in its canonical code (eng as en, deu as de,
//     #623), a language key in capitals, a region subtag
//     kept and upper-cased (pt-br as pt-BR) and a script subtag kept (#625), a
//     tag with private use, the undetermined language, a language that is no
//     code or no string, a title carrying newlines and control and bidi
//     characters or nothing at all, a channel count of zero, a track with no
//     index, tracks out of index order, cover art and data tracks, and a file
//     with no sound
//  11. the embedded cover is the first attached JPEG or PNG picture, recorded
//     by its own absolute index beside the feature's (#111) — checks:
//     Info.CoverStreamIndex, Info.VideoStreamIndex and Info.Playable over a
//     table covering an MJPEG cover after the feature and one ahead of it, a
//     PNG cover, two covers of which the second is marked default, no cover
//     at all, an MJPEG still flagged only with still_image, a PNG flagged with
//     nothing, an attached picture of another codec (bmp), an attached picture
//     whose index ffprobe omitted, a file whose only picture track is its
//     cover, and a cover in a container that does not play
//
// Out of scope:
//   - The box walk behind Info.Faststart, which faststart_test.go drives with
//     bytes. Every scenario here uses a file that is plainly not MP4, so
//     Faststart is nil throughout and does not obscure the field under test.
//   - What stands where the name points — a named pipe, a symbolic link, a
//     device node — which probe_unix_test.go covers, because staging any of them
//     needs syscalls that do not exist on every GOOS.
//   - Real ffprobe, which integration_test.go covers.
package media_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// The stream and format blocks the tables below are assembled from. Each names
// the one thing its scenarios vary; everything else matches h264Stream,
// aacStream and mp4Format in media_test.go.
const (
	// hevcStream is the other codec direct play covers.
	hevcStream = `{"index":0,"codec_type":"video","codec_name":"hevc","codec_tag_string":"hvc1",` +
		`"width":3840,"height":2160,"duration":"1.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// mpeg4Stream is a codec Safari will not decode.
	mpeg4Stream = `{"index":0,"codec_type":"video","codec_name":"mpeg4","codec_tag_string":"mp4v",` +
		`"width":320,"height":240,"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// ac3Stream is the audio codec a European release most often carries.
	ac3Stream = `{"index":1,"codec_type":"audio","codec_name":"ac3","codec_tag_string":"ac-3",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// unnamedVideoStream is what ffprobe prints for a track it cannot identify.
	unnamedVideoStream = `{"index":0,"codec_type":"video","codec_name":"none","codec_tag_string":"    ",` +
		`"width":320,"height":240,"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// drmVideoStream is a FairPlay-protected picture track, which is what an
	// iTunes purchase sitting in the library looks like.
	drmVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"drmi",` +
		`"width":1920,"height":1080,"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// drmAudioStream is the Common Encryption equivalent on the sound track.
	drmAudioStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"enca",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// coverArtStream is artwork the muxer flagged as such.
	coverArtStream = `{"index":0,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"jpeg",` +
		`"width":600,"height":600,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// pngArtStream is artwork the muxer flagged as nothing at all, which is why
	// the still-image codecs are a test of their own.
	pngArtStream = `{"index":0,"codec_type":"video","codec_name":"png","codec_tag_string":"png ",` +
		`"width":600,"height":600,"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// secondVideoStream is the decorative extra angle a release sometimes
	// carries. It is not default, so it must lose to the feature.
	secondVideoStream = `{"index":2,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":64,"height":64,"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// stillImageStream is artwork the muxer flagged with still_image and not
	// with attached_pic, carrying a codec name that is not a still-image codec
	// at all — the third of isCoverArt's three tests, and the only one nothing
	// else in this file reaches. coverArtStream carries attached_pic and
	// pngArtStream is caught by its codec name, so a build that dropped the
	// still_image clause would leave both of those green.
	//
	// Not a hypothetical shape: a muxer writing a single-frame H.264 track for
	// a poster is what produces it, and it is the one an -map rule keyed on
	// "not an attached picture" reads as the feature while this package reads
	// it as artwork. Issue #207's second failure shape.
	stillImageStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":600,"height":600,"disposition":{"default":0,"attached_pic":0,"still_image":1}}`
	// undefaultedFirstVideoStream is an ordinary picture track at index 0 with
	// the default flag cleared, for the one document that carries a second
	// video track the muxer marked default instead.
	undefaultedFirstVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000",` +
		`"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// defaultLastVideoStream is a second picture track at index 2, marked
	// default, declaring a frame nothing else in this file declares.
	//
	// It is the shape #207 is about: file order says the track at index 0, the
	// default flag says this one, and the two rules that used to decide which
	// stream got decoded read one each. The geometry is distinct so that a row
	// naming the wrong stream is visible in Width and Height as well as in the
	// index.
	defaultLastVideoStream = `{"index":2,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":1920,"height":1080,"duration":"1.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// featureAfterArtStream is an ordinary feature track listed after a picture
	// track, at the absolute index ffprobe would really give it.
	//
	// It exists because h264Stream declares index 0 and so does every artwork
	// fixture above it: a document assembled from those two says "the feature
	// is at index 0" whichever track was selected, so no assertion on
	// Info.VideoStreamIndex written against them could fail. This one makes the
	// two answers different numbers.
	featureAfterArtStream = `{"index":1,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// trailingAACStream is the sound track of a file whose picture tracks
	// already occupy indices 0 and 1.
	trailingAACStream = `{"index":2,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"duration":"1.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// undefaultedAC3Stream is a second-language track that a viewer never selects.
	undefaultedAC3Stream = `{"index":1,"codec_type":"audio","codec_name":"ac3","codec_tag_string":"ac-3",` +
		`"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// defaultAACStream is the track a player would actually pick, listed second.
	defaultAACStream = `{"index":2,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// dimensionlessVideoStream reports no frame size, which some malformed files
	// do.
	dimensionlessVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"duration":"1.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// halfDimensionedVideoStream reports a width and no height, which describes
	// no frame at all.
	halfDimensionedVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":0,"disposition":{"default":1,"attached_pic":0,"still_image":0}}`

	// The four streams that say something about what a decoded frame would
	// cost, which is what #205's byte-aware decode budget is scaled by. They
	// carry pix_fmt and bits_per_raw_sample in the shape a real ffprobe prints
	// them: the format as a bare name, the depth as text like every other
	// numeric field, and either of them absent, empty or "N/A" whenever the
	// codec did not report it.

	// deepVideoStream names both halves: a ten-bit 4:2:0 storage format and the
	// source depth to match, which is what an HDR rip in this library is.
	deepVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":3840,"height":2160,"duration":"1.000000","pix_fmt":"yuv420p10le",` +
		`"bits_per_raw_sample":"10","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// pixFmtOnlyVideoStream names a format and no depth at all, which is the
	// common case rather than the exception: many codecs never populate
	// bits_per_raw_sample, and the two fields are recorded independently for
	// exactly that reason.
	pixFmtOnlyVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000","pix_fmt":"yuv420p",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// unreportedFormatVideoStream is ffprobe's two ways of declining the
	// question at once: an empty pix_fmt and a depth of "N/A".
	unreportedFormatVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000","pix_fmt":"","bits_per_raw_sample":"N/A",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// zeroDepthVideoStream reports a depth of zero, which is a number and still
	// not an answer — no sample is nought bits wide.
	zeroDepthVideoStream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000","pix_fmt":"yuv420p",` +
		`"bits_per_raw_sample":"0","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// formattedCoverArtStream is artwork that names a pixel format of its own,
	// which is what every real JPEG cover does. It is the track selection's
	// business rather than the format's: a file whose only picture is artwork
	// has no video stream, so nothing about the artwork may reach an Info.
	formattedCoverArtStream = `{"index":0,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"jpeg",` +
		`"width":600,"height":600,"pix_fmt":"yuvj420p","bits_per_raw_sample":"8",` +
		`"disposition":{"default":0,"attached_pic":1,"still_image":0}}`

	// mkvFormat is a Matroska file, whatever its name says.
	mkvFormat = `{"format_name":"matroska,webm","duration":"1.000000","bit_rate":"222536"}`
	// bitrateLessFormat is a container that reports no overall bitrate.
	bitrateLessFormat = `{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"1.000000"}`
	// durationLessFormat reports no runtime, leaving only the video track's.
	durationLessFormat = `{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","bit_rate":"222536"}`
	// unavailableFormat is what ffprobe prints when it could not work a value
	// out. It is text where a number belongs, and must not fail a probe.
	unavailableFormat = `{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"N/A","bit_rate":"N/A"}`
)

// The picture tracks scenario 11 tells an embedded cover apart by (#111). Each
// sits behind h264Stream and aacStream at the index ffmpeg's mp4 muxer gives an
// attached picture — after every other track — unless its name says otherwise,
// so the cover's index and the feature's are always different numbers.
const (
	// trailingCoverArtStream is an iTunes-style JPEG cover, flagged as an
	// attached picture, at index 2.
	trailingCoverArtStream = `{"index":2,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"pix_fmt":"yuvj420p",` +
		`"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// trailingPNGCoverStream is the same cover as a PNG.
	trailingPNGCoverStream = `{"index":2,"codec_type":"video","codec_name":"png","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// defaultSecondCoverStream is a second attached picture at index 3 that the
	// muxer marked default — the flag selectStream would prefer, and the one
	// the first-in-stream-order rule has to ignore.
	defaultSecondCoverStream = `{"index":3,"codec_type":"video","codec_name":"png","codec_tag_string":"[0][0][0][0]",` +
		`"width":300,"height":450,"disposition":{"default":1,"attached_pic":1,"still_image":0}}`
	// stillMJPEGStream is a JPEG still flagged with still_image and not with
	// attached_pic: artwork to isCoverArt, but not a cover the muxer attached.
	stillMJPEGStream = `{"index":2,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":0,"still_image":1}}`
	// trailingPNGArtStream is a PNG flagged with nothing at all, which isCoverArt
	// still reads as artwork by its codec.
	trailingPNGArtStream = `{"index":2,"codec_type":"video","codec_name":"png","codec_tag_string":"png ",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// bmpCoverStream is an attached picture in a codec a poster is not cut from.
	bmpCoverStream = `{"index":2,"codec_type":"video","codec_name":"bmp","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// indexlessCoverStream is a JPEG attached picture whose document names no
	// index, the shape probeStream.Index carries forward as nil.
	indexlessCoverStream = `{"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
)

// probeCanned runs one canned document against a file of the given name whose
// bytes are plainly not MP4, so that Faststart stays nil and the scenario is
// about the document alone.
func probeCanned(t *testing.T, name, document string) (media.Info, error) {
	t.Helper()

	fake := newFake(t, fakeOptions{stdout: document})
	root, rel := mediaFile(t, name, notMP4)
	return fake.prober.Probe(t.Context(), root, rel)
}

// TestProbeInfo covers what a document becomes. See scenario 1 in the file
// header.
func TestProbeInfo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		file     string
		document string
		want     media.Info
	}{
		{
			name:     "an ordinary H.264 and AAC film is playable and fully described",
			file:     "Der Schuh des Manitu.mp4",
			document: minimalMP4JSON,
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "HEVC is playable, because the library was encoded for Apple devices",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, hevcStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("hevc"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(3840), Height: new(2160),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "the extension is what separates an m4v from an mp4, because one demuxer serves both",
			file:     "Manitu.m4v",
			document: minimalMP4JSON,
			want: media.Info{
				Container: new("m4v"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a container that reports no bitrate says nothing rather than guessing",
			file:     "Manitu.mp4",
			document: probeJSON(bitrateLessFormat, h264Stream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a runtime only the video track reports is still a runtime",
			file:     "Manitu.mp4",
			document: probeJSON(durationLessFormat, h264Stream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "ffprobe's N/A is not a number and does not fail the probe",
			file:     "Manitu.mp4",
			document: probeJSON(unavailableFormat, dimensionlessVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), VideoStreamIndex: new(0), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a track that reports no frame size leaves both dimensions unset",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, dimensionlessVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), VideoStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a width with no height describes no frame, so neither is recorded",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, halfDimensionedVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), VideoStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// What a frame costs to decode, which is a different question from how
			// large it is and needs both fields to answer. The extraction gate
			// scales its pixel budget by them (#205), so a document that carries
			// them and a row that does not is the whole failure mode.
			name:     "a stream naming its pixel format and its depth records both",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, deepVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(3840), Height: new(2160),
				PixFmt: new("yuv420p10le"), BitsPerRawSample: new(int64(10)),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The two are not paired the way Width and Height are, and this row is
			// what says so. Requiring both would drop the pixel format on the
			// commonest file there is — one whose codec never reported a depth —
			// and leave the gate with nothing to scale by for most of the library.
			name:     "a pixel format with no depth beside it is still recorded",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, pixFmtOnlyVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				PixFmt: new("yuv420p"), VideoStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// ffprobe's non-answers, which must arrive as nil rather than as an
			// empty string and a zero. The gate reads a nil format as "assume the
			// baseline"; a format of "" would go through the family table and come
			// back unrecognized, which is the same verdict by accident rather than
			// by decision.
			name:     "an empty pixel format and an unavailable depth are not answers",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, unreportedFormatVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// A number that is not a depth, read the way parseInt reads every
			// other non-positive figure ffprobe prints: as nothing recorded. The
			// format beside it survives, because the two are independent.
			name:     "a depth of zero is a number and still not a depth",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, zeroDepthVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				PixFmt: new("yuv420p"), VideoStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The artwork's format is not the file's. A file whose only picture
			// track is cover art has no video stream at all, so the pixel format
			// follows the geometry and the codec into nothing — recording the
			// poster's yuvj420p would hand the decode gate a fact about a 600x600
			// still and let it speak for a feature nobody probed.
			//
			// The stream index goes with them, left at nil by omission below and
			// asserted as nil by checkInfo. It is the field a caller decides
			// whether to extract at all from: recording the artwork's index here
			// would put back exactly the decode #207 removed, this time with the
			// probe's own blessing rather than ffmpeg's guess.
			name:     "cover art's own pixel format is not the file's",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, formattedCoverArtStream, aacStream),
			want: media.Info{
				Container: new("mp4"), AudioCodec: new("aac"),
				// The artwork is still the file's cover (#111): that index names
				// the picture a poster is cut from, never a stream to decode.
				CoverStreamIndex: new(0),
				DurationSeconds:  new(1.0), BitrateBps: new(int64(222536)),
				PlayabilityReason: new("no video stream"),
				AudioTracks:       []media.AudioTrack{aacTrack(1)},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every field of the returned Info.
			t.Parallel()

			got, err := probeCanned(t, tc.file, tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			checkInfo(t, got, tc.want)
		})
	}
}

// taggedMP4JSON is minimalMP4JSON with tags, a JSON object, added to its
// format block — the place ffprobe's -show_format prints a file's metadata.
func taggedMP4JSON(tags string) string {
	return probeJSON(`{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"1.000000",`+
		`"bit_rate":"222536","tags":`+tags+`}`, h264Stream, aacStream)
}

// TestProbeTags covers the descriptive tags. See scenario 9 in the file header.
func TestProbeTags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		document string
		// want holds only the Tag fields; the rest of the expected Info is the
		// playable minimal MP4 every row shares.
		want media.Info
	}{
		{
			// The shape a real ffprobe prints for an iTunes-style episode, every
			// value a string, including the numbers.
			name: "a fully tagged file reports all nine fields",
			document: taggedMP4JSON(`{"major_brand":"M4V ","title":"Pilot","date":"2008-01-20T08:00:00Z",` +
				`"genre":"Drama","synopsis":"A chemistry teacher.","show":"Breaking Bad",` +
				`"season_number":"1","episode_sort":"1","episode_id":"S01E01","media_type":"10"}`),
			want: media.Info{
				TagTitle: new("Pilot"), TagYear: new(2008), TagGenre: new("Drama"),
				TagDescription: new("A chemistry teacher."), TagShow: new("Breaking Bad"),
				TagSeason: new(1), TagEpisode: new(1), TagEpisodeID: new("S01E01"), TagMediaKind: new(10),
			},
		},
		{
			name:     "an empty tags object reports nothing",
			document: taggedMP4JSON(`{}`),
		},
		{
			// major_brand is always there and is still not descriptive metadata.
			name:     "tags that describe only the container report nothing",
			document: taggedMP4JSON(`{"major_brand":"isom","minor_version":"512","encoder":"Lavf61.7.100"}`),
		},
		{
			name:     "keys in capitals are the same tags",
			document: taggedMP4JSON(`{"TITLE":"Manitu","DATE":"2001","GENRE":"Comedy"}`),
			want:     media.Info{TagTitle: new("Manitu"), TagYear: new(2001), TagGenre: new("Comedy")},
		},
		{
			name:     "the lowercase key wins over a capitalised one",
			document: taggedMP4JSON(`{"TITLE":"upper","title":"lower"}`),
			want:     media.Info{TagTitle: new("lower")},
		},
		{
			// Each one a value a tagger really writes, and none of them worth
			// failing the probe over: the fields are nullable exactly so that a
			// file with nothing usable to say says nothing.
			name: "malformed dates and numbers are absent rather than errors",
			document: taggedMP4JSON(`{"title":"Manitu","date":"N/A","season_number":"-1",` +
				`"episode_sort":"0","media_type":"256"}`),
			want: media.Info{TagTitle: new("Manitu")},
		},
		{
			name:     "an undelimited date and a season past four digits are absent",
			document: taggedMP4JSON(`{"date":"20010719","season_number":"10000","episode_sort":"abc"}`),
		},
		{
			name:     "a year before film is absent",
			document: taggedMP4JSON(`{"date":"1700"}`),
		},
		{
			// ffprobe prints strings, but a number here must cost one tag rather
			// than the whole document: decoding into map[string]string would
			// have failed the unmarshal and the probe with it.
			name:     "a tag that is not a string is absent and the rest survive",
			document: taggedMP4JSON(`{"title":42,"genre":"Comedy"}`),
			want:     media.Info{TagGenre: new("Comedy")},
		},
		{
			name:     "synopsis is the first choice for the description",
			document: taggedMP4JSON(`{"synopsis":"long","description":"short","comment":"note"}`),
			want:     media.Info{TagDescription: new("long")},
		},
		{
			name:     "description is the second",
			document: taggedMP4JSON(`{"description":"short","comment":"note"}`),
			want:     media.Info{TagDescription: new("short")},
		},
		{
			name:     "comment is the last",
			document: taggedMP4JSON(`{"comment":"note"}`),
			want:     media.Info{TagDescription: new("note")},
		},
		{
			// The fallback runs on what would be stored, so a synopsis made of
			// nothing but whitespace and controls does not shadow a real one.
			name:     "a synopsis that is blank once cleaned falls through",
			document: taggedMP4JSON(`{"synopsis":" \u202e\n ","description":"short"}`),
			want:     media.Info{TagDescription: new("short")},
		},
		{
			// A description keeps its line breaks the way a sidecar plot does.
			name:     "a description keeps its newlines",
			document: taggedMP4JSON(`{"synopsis":"first\nsecond"}`),
			want:     media.Info{TagDescription: new("first\nsecond")},
		},
		{
			name:     "a title with newlines, controls and a bidi override is one clean line",
			document: taggedMP4JSON(`{"title":" Der Schuh\n\u0007des \u202eManitu "}`),
			want:     media.Info{TagTitle: new("Der Schuh des Manitu")},
		},
		{
			// Season 0 is where specials live, so it is a season number, not a
			// missing one.
			name:     "a season of zero is kept",
			document: taggedMP4JSON(`{"show":"Doctor Who","season_number":"0","episode_sort":"3"}`),
			want:     media.Info{TagShow: new("Doctor Who"), TagSeason: new(0), TagEpisode: new(3)},
		},
		{
			// stik is a byte, and its meaning is the indexing sub-issues' to
			// decide; the probe records any value that fits.
			name:     "a media kind other than movie or episode is still recorded",
			document: taggedMP4JSON(`{"media_type":"0"}`),
			want:     media.Info{TagMediaKind: new(0)},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every field of the returned Info — the shared
			// playable fields as well, so a tag cannot leak into the verdict.
			t.Parallel()

			want := tc.want
			want.Container, want.VideoCodec, want.AudioCodec = new("mp4"), new("h264"), new("aac")
			want.DurationSeconds, want.Width, want.Height = new(1.0), new(320), new(240)
			want.VideoStreamIndex, want.BitrateBps, want.Playable = new(0), new(int64(222536)), true
			want.AudioTracks = []media.AudioTrack{aacTrack(1)}

			got, err := probeCanned(t, "Manitu.mp4", tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			checkInfo(t, got, want)
		})
	}
}

// TestProbeVerdict covers the files that are indexed but will not play. See
// scenario 2 in the file header.
func TestProbeVerdict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		file          string
		document      string
		wantContainer string
		wantReason    string
	}{
		{
			name:          "a Matroska file behind an mp4 name is named for what it is",
			file:          "Manitu.mp4",
			document:      probeJSON(mkvFormat, h264Stream, aacStream),
			wantContainer: "matroska,webm",
			wantReason:    "unsupported container: matroska,webm",
		},
		{
			name:          "a video codec Safari will not decode",
			file:          "Manitu.mp4",
			document:      probeJSON(mp4Format, mpeg4Stream, aacStream),
			wantContainer: "mp4",
			wantReason:    "unsupported video codec: mpeg4",
		},
		{
			name:          "an audio codec Safari will not decode",
			file:          "Manitu.mp4",
			document:      probeJSON(mp4Format, h264Stream, ac3Stream),
			wantContainer: "mp4",
			wantReason:    "unsupported audio codec: ac3",
		},
		{
			name:          "a file with no picture at all",
			file:          "Manitu.mp4",
			document:      probeJSON(mp4Format, aacStream),
			wantContainer: "mp4",
			wantReason:    "no video stream",
		},
		{
			name:          "a file with no sound at all",
			file:          "Manitu.mp4",
			document:      probeJSON(mp4Format, h264Stream),
			wantContainer: "mp4",
			wantReason:    "no audio stream",
		},
		{
			name:          "a FairPlay-protected picture track, which no re-encode would fix",
			file:          "Manitu.m4v",
			document:      probeJSON(mp4Format, drmVideoStream, aacStream),
			wantContainer: "m4v",
			wantReason:    "encrypted or DRM-protected video track",
		},
		{
			name:          "an encrypted sound track",
			file:          "Manitu.m4v",
			document:      probeJSON(mp4Format, h264Stream, drmAudioStream),
			wantContainer: "m4v",
			wantReason:    "encrypted or DRM-protected audio track",
		},
		{
			name:          "a codec ffprobe could not name is reported as unknown, not as encrypted",
			file:          "Manitu.mp4",
			document:      probeJSON(mp4Format, unnamedVideoStream, aacStream),
			wantContainer: "mp4",
			wantReason:    "unsupported video codec: unknown",
		},
		{
			name:          "two faults at once report the outer one, so the reason does not depend on the ffprobe build",
			file:          "Manitu.mp4",
			document:      probeJSON(mkvFormat, mpeg4Stream, ac3Stream),
			wantContainer: "matroska,webm",
			wantReason:    "unsupported container: matroska,webm",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.Playable, Info.PlayabilityReason and
			// Info.Container. An unplayable file is still indexed, so this is a
			// verdict rather than an error.
			t.Parallel()

			got, err := probeCanned(t, tc.file, tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a verdict rather than an error: an unplayable "+
					"file is still indexed, with a reason", err)
			}
			if got.Playable {
				t.Error("Info.Playable = true, want false")
			}
			if got.PlayabilityReason == nil || *got.PlayabilityReason != tc.wantReason {
				t.Errorf("Info.PlayabilityReason = %s, want %q", show(got.PlayabilityReason), tc.wantReason)
			}
			if !equal(got.Container, &tc.wantContainer) {
				t.Errorf("Info.Container = %s, want %q", show(got.Container), tc.wantContainer)
			}
		})
	}
}

// TestProbeStreamSelection covers which track a verdict is rendered on. See
// scenario 3 in the file header.
func TestProbeStreamSelection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		document string
		want     media.Info
	}{
		{
			name:     "cover art listed first does not become the feature",
			document: probeJSON(mp4Format, coverArtStream, h264Stream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0), CoverStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "artwork the muxer flagged as nothing is still recognised by its codec",
			document: probeJSON(mp4Format, pngArtStream, h264Stream, aacStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a file whose only picture is artwork has no video stream",
			document: probeJSON(mp4Format, coverArtStream, aacStream),
			want: media.Info{
				Container: new("mp4"), AudioCodec: new("aac"), DurationSeconds: new(1.0),
				BitrateBps: new(int64(222536)), CoverStreamIndex: new(0),
				Playable: false, PlayabilityReason: new("no video stream"),
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a second video track is decoration and does not displace the default one",
			document: probeJSON(mp4Format, h264Stream, aacStream, secondVideoStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The disagreement #207 closes, stated at the probe. File order
			// names the track at index 0; the default flag names the one at
			// index 2. Everything downstream — the geometry the decode budget is
			// answered against, the pixel format it is scaled by, and the -map
			// the extraction is built from — has to come from the same one of
			// those two, and this row is where "the same one" is fixed as the
			// default.
			//
			// The geometry is asserted beside the index deliberately. They are
			// read off the same probeStream in the same block, so a build that
			// took the index from one track and the size from another would fail
			// here rather than three layers down, where the only symptom is a
			// thumbnail of the wrong picture.
			name:     "the default track wins over the first one, and its own absolute index is recorded",
			document: probeJSON(mp4Format, undefaultedFirstVideoStream, aacStream, defaultLastVideoStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(1920), Height: new(1080),
				VideoStreamIndex: new(2),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The still_image clause of isCoverArt, which nothing else reaches:
			// coverArtStream announces itself with attached_pic and pngArtStream
			// with a still-image codec name, so a build that dropped this clause
			// keeps both of those green. Here the flag is the only evidence — the
			// codec is h264 and attached_pic is clear — and the file is therefore
			// one whose only picture track is artwork.
			//
			// This is #207's second failure shape stated as a probe result. An
			// -map rule keyed on "the first video stream that is not an attached
			// picture" reads this track as the feature; this package reads it as
			// artwork and reports no video stream at all, which is what makes the
			// two disagree about a file both of them can open.
			name:     "a still-image track flagged only with still_image is artwork, not the feature",
			document: probeJSON(mp4Format, stillImageStream, aacStream),
			want: media.Info{
				Container: new("mp4"), AudioCodec: new("aac"), DurationSeconds: new(1.0),
				BitrateBps: new(int64(222536)),
				Playable:   false, PlayabilityReason: new("no video stream"),
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The same artwork with a real feature behind it, which is the case
			// that can be wrong quietly rather than loudly. The file plays, so
			// nothing about the verdict says which track was chosen — only the
			// geometry and the index do, and they have to name the same one.
			//
			// The indices are what make this scenario falsifiable: the still
			// image is stream 0 and the feature is stream 1, so a selection that
			// took the artwork would record 0 here and hand thumbnailArgs a -map
			// pointing at a 600x600 poster.
			name:     "a still image ahead of the feature loses, and the feature's own index is recorded",
			document: probeJSON(mp4Format, stillImageStream, featureAfterArtStream, trailingAACStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(1),
				BitrateBps:       new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(2)},
			},
		},
		{
			// Flagged artwork, at an index the feature does not share. The row
			// above this table's own coverArtStream scenarios cannot say this:
			// every fixture there declares index 0, so "the feature's index" and
			// "the artwork's index" are the same number and no assertion on
			// either could fail.
			name:     "cover art at index 0 does not lend its index to the feature at index 1",
			document: probeJSON(mp4Format, coverArtStream, featureAfterArtStream, trailingAACStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(1), CoverStreamIndex: new(0),
				BitrateBps: new(int64(222536)), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(2)},
			},
		},
		{
			// A codec ffprobe could not name is still a stream, and this is the
			// one row where VideoStreamIndex and VideoCodec disagree about
			// whether there is one. reportedCodec turns "none" into nil; the
			// selection did pick a track, so an index is recorded for it.
			//
			// Which is the useful answer rather than an accident: a caller with
			// a nil codec and a nil index knows there is nothing to decode,
			// while a nil codec beside an index knows there is a track ffprobe
			// could not identify — and ffmpeg may well identify it. Info's own
			// field comment says the two are nil together, and this row is the
			// exception to that sentence.
			name:     "a track whose codec ffprobe could not name still has an index",
			document: probeJSON(mp4Format, unnamedVideoStream, aacStream),
			want: media.Info{
				Container: new("mp4"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)),
				Playable:         false, PlayabilityReason: new("unsupported video codec: unknown"),
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a second-language AC-3 track cannot condemn a film whose default track is AAC",
			document: probeJSON(mp4Format, h264Stream, undefaultedAC3Stream, defaultAACStream),
			want: media.Info{
				Container: new("mp4"), VideoCodec: new("h264"), AudioCodec: new("aac"),
				DurationSeconds: new(1.0), Width: new(320), Height: new(240),
				VideoStreamIndex: new(0),
				BitrateBps:       new(int64(222536)), Playable: true,
				// The AC-3 track is still listed, with its own reason; it only
				// does not decide the file.
				AudioTracks: []media.AudioTrack{
					{Index: 1, Codec: new("ac3"), PlayabilityReason: new("unsupported audio codec: ac3")},
					aacTrack(2),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every field of the returned Info, because which
			// track was chosen shows up in the codec and in the dimensions alike.
			t.Parallel()

			got, err := probeCanned(t, "Manitu.mp4", tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			checkInfo(t, got, tc.want)
		})
	}
}

// TestProbeCoverStream covers which stream is recorded as the file's embedded
// cover. See scenario 11 in the file header.
func TestProbeCoverStream(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		document string
		// wantCover is Info.CoverStreamIndex: the picture a poster is cut from.
		wantCover *int
		// wantVideo is Info.VideoStreamIndex, which the cover never displaces.
		wantVideo *int
		// wantPlayable is Info.Playable, which the cover never decides.
		wantPlayable bool
	}{
		{
			name:      "a JPEG cover after the feature is recorded by its own index",
			document:  probeJSON(mp4Format, h264Stream, aacStream, trailingCoverArtStream),
			wantCover: new(2), wantVideo: new(0), wantPlayable: true,
		},
		{
			// The order an older muxer wrote, and the one where a rule that took
			// "the first video stream" for either answer would get both wrong.
			name:      "a JPEG cover ahead of the feature is recorded at index 0 and the feature at 1",
			document:  probeJSON(mp4Format, coverArtStream, featureAfterArtStream, trailingAACStream),
			wantCover: new(0), wantVideo: new(1), wantPlayable: true,
		},
		{
			name:      "a PNG cover is recorded by its index",
			document:  probeJSON(mp4Format, h264Stream, aacStream, trailingPNGCoverStream),
			wantCover: new(2), wantVideo: new(0), wantPlayable: true,
		},
		{
			// First in stream order, not selectStream's default-first rule: the
			// default flag says which track to play, and nothing plays a cover.
			name: "of two covers the first in stream order is recorded, though the second is marked default",
			document: probeJSON(mp4Format, h264Stream, aacStream, trailingCoverArtStream,
				defaultSecondCoverStream),
			wantCover: new(2), wantVideo: new(0), wantPlayable: true,
		},
		{
			name:      "a file with no attached picture records no cover",
			document:  minimalMP4JSON,
			wantCover: nil, wantVideo: new(0), wantPlayable: true,
		},
		{
			// still_image is a frame count, not a statement that the muxer
			// attached the picture as the file's artwork.
			name:      "a JPEG still flagged only with still_image is not a cover",
			document:  probeJSON(mp4Format, h264Stream, aacStream, stillMJPEGStream),
			wantCover: nil, wantVideo: new(0), wantPlayable: true,
		},
		{
			name:      "a PNG flagged with nothing is not a cover, though it is artwork",
			document:  probeJSON(mp4Format, h264Stream, aacStream, trailingPNGArtStream),
			wantCover: nil, wantVideo: new(0), wantPlayable: true,
		},
		{
			name:      "an attached picture in a codec other than JPEG or PNG is not a cover",
			document:  probeJSON(mp4Format, h264Stream, aacStream, bmpCoverStream),
			wantCover: nil, wantVideo: new(0), wantPlayable: true,
		},
		{
			// The same refusal VideoStreamIndex makes: a stream with no number
			// is one no -map can name, so it is never guessed at.
			name:      "an attached picture whose index ffprobe omitted is not a cover",
			document:  probeJSON(mp4Format, h264Stream, aacStream, indexlessCoverStream),
			wantCover: nil, wantVideo: new(0), wantPlayable: true,
		},
		{
			// The audio file with a poster in it: no feature to decode, and still
			// a picture to show.
			name:      "a file whose only picture track is its cover records the cover and no video stream",
			document:  probeJSON(mp4Format, coverArtStream, aacStream),
			wantCover: new(0), wantVideo: nil, wantPlayable: false,
		},
		{
			name:      "a cover is recorded in a container that does not play",
			document:  probeJSON(mkvFormat, h264Stream, aacStream, trailingCoverArtStream),
			wantCover: new(2), wantVideo: new(0), wantPlayable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Info.CoverStreamIndex, Info.VideoStreamIndex
			// and Info.Playable.
			t.Parallel()

			got, err := probeCanned(t, "Manitu.mp4", tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			if !equal(got.CoverStreamIndex, tc.wantCover) {
				t.Errorf("Info.CoverStreamIndex = %s, want %s", show(got.CoverStreamIndex), show(tc.wantCover))
			}
			if !equal(got.VideoStreamIndex, tc.wantVideo) {
				t.Errorf("Info.VideoStreamIndex = %s, want %s — recording a cover must not move the "+
					"feature's index", show(got.VideoStreamIndex), show(tc.wantVideo))
			}
			if got.Playable != tc.wantPlayable {
				t.Errorf("Info.Playable = %t (%s), want %t — a cover has no say in the verdict",
					got.Playable, show(got.PlayabilityReason), tc.wantPlayable)
			}
		})
	}
}

// The stream blocks scenario 10 lists tracks from. They carry what
// -show_streams prints for a track and the earlier fixtures leave out: the
// channel count, the forced flag and the stream's own language and title tags.
const (
	// engAACStream is the default English stereo track a viewer hears.
	engAACStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"channels":2,"disposition":{"default":1,"forced":0,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng","title":"Stereo"}}`
	// deuAC3Stream is the German 5.1 track a European release adds beside it.
	deuAC3Stream = `{"index":2,"codec_type":"audio","codec_name":"ac3","codec_tag_string":"ac-3",` +
		`"channels":6,"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"deu"}}`
	// encaCommentaryStream is an encrypted extra track, which plays no more on
	// its own than an encrypted default track would.
	encaCommentaryStream = `{"index":3,"codec_type":"audio","codec_name":"aac","codec_tag_string":"enca",` +
		`"channels":2,"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng","title":"Commentary"}}`
	// undefaultedAACStream is an AAC track behind a default one that will not
	// play — the case where any-AAC-plays would disagree with ADR 0019.
	undefaultedAACStream = `{"index":2,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"channels":2,"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0}}`
	// engSubtitleStream is the default text subtitle an MP4 carries.
	engSubtitleStream = `{"index":4,"codec_type":"subtitle","codec_name":"mov_text","codec_tag_string":"tx3g",` +
		`"disposition":{"default":1,"forced":0,"attached_pic":0,"still_image":0},"tags":{"language":"eng"}}`
	// forcedSubtitleStream carries only the foreign-language lines, which is
	// what the forced flag marks.
	forcedSubtitleStream = `{"index":5,"codec_type":"subtitle","codec_name":"mov_text","codec_tag_string":"tx3g",` +
		`"disposition":{"default":0,"forced":1,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"deu","title":"Forced"}}`
	// sdhSubtitleStream is an English track for deaf and hard-of-hearing
	// viewers, which ffprobe reports through the hearing_impaired disposition
	// (#630). It is not forced, so a flag read into the wrong field shows.
	sdhSubtitleStream = `{"index":7,"codec_type":"subtitle","codec_name":"subrip","codec_tag_string":"[0][0][0][0]",` +
		`"disposition":{"default":0,"forced":0,"hearing_impaired":1,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng","title":"SDH"}}`
	// ccSubtitleStream is a closed-caption track flagged captions alone. No
	// fixture scenario 20 of integration_test.go muxes reports that shape — an
	// MP4 track muxed with either flag reports both — so this canned row is the
	// one place the captions half of the mapping is exercised on its own (#632).
	ccSubtitleStream = `{"index":8,"codec_type":"subtitle","codec_name":"mov_text","codec_tag_string":"tx3g",` +
		`"disposition":{"default":0,"forced":0,"hearing_impaired":0,"captions":1,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng","title":"CC"}}`
	// sdhCaptionsSubtitleStream carries both flags at once, the shape scenario
	// 20 of integration_test.go finds ffprobe reporting for an MP4 track muxed
	// with either one. It pins that the pair yields one HearingImpaired (#632).
	sdhCaptionsSubtitleStream = `{"index":9,"codec_type":"subtitle","codec_name":"subrip","codec_tag_string":"[0][0][0][0]",` +
		`"disposition":{"default":0,"forced":0,"hearing_impaired":1,"captions":1,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng"}}`
	// eia608SubtitleStream is an iTunes-style closed-caption track: CEA-608 data
	// in a c608 sample entry, with every disposition flag zero, which is the shape
	// scenario 21 of integration_test.go finds a real mux reporting (#633).
	eia608SubtitleStream = `{"index":10,"codec_type":"subtitle","codec_name":"eia_608","codec_tag_string":"c608",` +
		`"disposition":{"default":0,"forced":0,"hearing_impaired":0,"captions":0,"attached_pic":0,"still_image":0},` +
		`"tags":{"language":"eng"}}`
	// pgsSubtitleStream is a Blu-ray bitmap subtitle. It is listed like any
	// other, carrying the UnsupportedReason that says no WebVTT can be made of
	// it (#607); the file's own verdict is untouched.
	pgsSubtitleStream = `{"index":6,"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","codec_tag_string":"[0][0][0][0]",` +
		`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0},"tags":{"language":"fra"}}`
	// indexlessAudioStream names no index, so nothing downstream could address it.
	indexlessAudioStream = `{"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0}}`
	// dataStream is a timecode-style data track carrying a language tag of its
	// own, which still does not make it something to listen to.
	dataStream = `{"index":3,"codec_type":"data","codec_name":"bin_data","codec_tag_string":"text",` +
		`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0},"tags":{"language":"eng"}}`
)

// taggedAACStream is a default AAC track at index 1 with fields, a run of
// JSON members each followed by a comma, spliced in ahead of its disposition.
// It is what the tag-cleaning rows of scenario 10 vary.
func taggedAACStream(fields string) string {
	return `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` + fields +
		`"disposition":{"default":1,"forced":0,"attached_pic":0,"still_image":0}}`
}

// subtitleAt is a plain untagged mov_text track at the given index, for the
// rows that are about which tracks are listed rather than what each says.
func subtitleAt(index string) string {
	return `{"index":` + index + `,"codec_type":"subtitle","codec_name":"mov_text","codec_tag_string":"tx3g",` +
		`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0}}`
}

// TestProbeTracks covers the audio and subtitle track lists. See scenario 10 in
// the file header.
func TestProbeTracks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		document string
		// want holds the audio half of the verdict and the track lists; the
		// h264Stream picture fields every row shares are filled in below.
		want media.Info
	}{
		{
			name:     "a file with one AAC track lists that track and no subtitles",
			document: minimalMP4JSON,
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// Each extra track keeps the reason it would have had as the file's
			// only one, in the same words.
			name:     "every audio track carries its own verdict while the default one decides the file",
			document: probeJSON(mp4Format, h264Stream, engAACStream, deuAC3Stream, encaCommentaryStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{
					{
						Index: 1, Codec: new("aac"), Language: new("en"), Title: new("Stereo"),
						Default: true, Channels: new(2), Playable: true,
					},
					{
						Index: 2, Codec: new("ac3"), Language: new("de"), Channels: new(6),
						PlayabilityReason: new("unsupported audio codec: ac3"),
					},
					{
						Index: 3, Codec: new("aac"), Language: new("en"), Title: new("Commentary"),
						Channels: new(2), PlayabilityReason: new("encrypted or DRM-protected audio track"),
					},
				},
			},
		},
		{
			// ADR 0019 rejected letting any AAC track make a file playable: the
			// player would start on the default track and play no sound.
			name:     "a playable track behind a default one that is not does not make the file playable",
			document: probeJSON(mp4Format, h264Stream, ac3Stream, undefaultedAACStream),
			want: media.Info{
				AudioCodec: new("ac3"), PlayabilityReason: new("unsupported audio codec: ac3"),
				AudioTracks: []media.AudioTrack{
					{
						Index: 1, Codec: new("ac3"), Default: true,
						PlayabilityReason: new("unsupported audio codec: ac3"),
					},
					{Index: 2, Codec: new("aac"), Channels: new(2), Playable: true},
				},
			},
		},
		{
			name: "every subtitle track is listed in file order with its flags, and none touches the verdict",
			document: probeJSON(mp4Format, h264Stream, aacStream,
				engSubtitleStream, forcedSubtitleStream, pgsSubtitleStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 4, Codec: new("mov_text"), Language: new("en"), Default: true},
					{Index: 5, Codec: new("mov_text"), Language: new("de"), Title: new("Forced"), Forced: true},
					{Index: 6, Codec: new("hdmv_pgs_subtitle"), Language: new("fr"),
						UnsupportedReason: new("unsupported subtitle codec: hdmv_pgs_subtitle")},
				},
			},
		},
		{
			// The forced track beside it carries no hearing_impaired key at all,
			// which reads as false rather than inheriting anything.
			name: "a subtitle track with the hearing_impaired disposition is marked hearing-impaired",
			document: probeJSON(mp4Format, h264Stream, aacStream,
				forcedSubtitleStream, sdhSubtitleStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 5, Codec: new("mov_text"), Language: new("de"), Title: new("Forced"), Forced: true},
					{Index: 7, Codec: new("subrip"), Language: new("en"), Title: new("SDH"), HearingImpaired: true},
				},
			},
		},
		{
			// Closed captions count as hearing-impaired, as a cc sidecar does in
			// the scanner. No file ffmpeg muxes reports captions alone (scenario
			// 20 of integration_test.go), so this row is the only test of that half.
			name: "a subtitle track with the captions disposition is marked hearing-impaired",
			document: probeJSON(mp4Format, h264Stream, aacStream,
				forcedSubtitleStream, ccSubtitleStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 5, Codec: new("mov_text"), Language: new("de"), Title: new("Forced"), Forced: true},
					{Index: 8, Codec: new("mov_text"), Language: new("en"), Title: new("CC"), HearingImpaired: true},
				},
			},
		},
		{
			name:     "a subtitle track with both hearing_impaired and captions is marked hearing-impaired once",
			document: probeJSON(mp4Format, h264Stream, aacStream, sdhCaptionsSubtitleStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 9, Codec: new("subrip"), Language: new("en"), HearingImpaired: true},
				},
			},
		},
		{
			// CEA-608 captions describe sounds and speakers by nature, and iTunes
			// muxes them with no disposition, so the codec alone has to say so.
			// ffmpeg's cc_dec turns them into WebVTT (#636), so the track carries
			// no UnsupportedReason. The mov_text track beside it carries neither
			// flag either and is the control: it stays unmarked, so the codec is
			// the only cause here.
			name:     "an eia_608 closed-caption track with no disposition is marked hearing-impaired and convertible",
			document: probeJSON(mp4Format, h264Stream, aacStream, engSubtitleStream, eia608SubtitleStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 4, Codec: new("mov_text"), Language: new("en"), Default: true},
					{Index: 10, Codec: new("eia_608"), Language: new("en"), HearingImpaired: true},
				},
			},
		},
		{
			name:     "a language key in capitals is the same tag, and the code is canonical",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"LANGUAGE":"ENG"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{{
					Index: 1, Codec: new("aac"), Language: new("en"), Default: true, Playable: true,
				}},
			},
		},
		{
			// Matroska's LanguageIETF carries a full BCP 47 tag; the region is the
			// difference between two dubs, so it is kept, in the same canonical
			// casing a sidecar's Film.pt-br.srt gets (#625).
			name:     "a region subtag is kept and cased canonically",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"language":"pt-br"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{{
					Index: 1, Codec: new("aac"), Language: new("pt-BR"), Default: true, Playable: true,
				}},
			},
		},
		{
			name:     "a script subtag is kept",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"language":"zh-Hant"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{{
					Index: 1, Codec: new("aac"), Language: new("zh-Hant"), Default: true, Playable: true,
				}},
			},
		},
		{
			name:     "a tag with private use is no language",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"language":"en-US-x-foo"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// und is what ffmpeg's mp4 muxer writes for a track nobody labelled,
			// so it says no more than an absent tag does.
			name:     "the undetermined language is no language",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"language":"und"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// A language is shown to the household as a label, so only something
			// shaped like a language code gets that far.
			name:     "a language that is not a language code is absent",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"language":"english!!"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name: "a language that is not a string is absent and the title beside it survives",
			document: probeJSON(mp4Format, h264Stream,
				taggedAACStream(`"tags":{"language":7,"title":"Stereo"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{{
					Index: 1, Codec: new("aac"), Title: new("Stereo"), Default: true, Playable: true,
				}},
			},
		},
		{
			name: "a title with newlines, controls and a bidi override is one clean line",
			document: probeJSON(mp4Format, h264Stream,
				taggedAACStream(`"tags":{"title":" Director's\n\u0007Cut \u202e"},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{{
					Index: 1, Codec: new("aac"), Title: new("Director's Cut"), Default: true, Playable: true,
				}},
			},
		},
		{
			name:     "a title that is blank once cleaned is absent",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"tags":{"title":" \n\u202e "},`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a channel count of zero is not a channel count",
			document: probeJSON(mp4Format, h264Stream, taggedAACStream(`"channels":0,`)),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The index is the only handle #605 and #607 have on a track, so a
			// track without one cannot be listed. It is still a stream, though,
			// and the verdict is rendered on the default track regardless.
			name: "a track with no index is left out of the lists",
			document: probeJSON(mp4Format, h264Stream, aacStream, indexlessAudioStream,
				`{"codec_type":"subtitle","codec_name":"mov_text","disposition":{"default":0,"forced":0}}`),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			// The edge Info.AudioTracks' doc names: selection does not need an
			// index, listing does, so the verdict here is rendered on an AC-3
			// track the list cannot show.
			name: "a default track with no index still decides the file but is not listed",
			document: probeJSON(mp4Format, h264Stream, undefaultedAACStream,
				`{"codec_type":"audio","codec_name":"ac3","codec_tag_string":"ac-3",`+
					`"disposition":{"default":1,"forced":0}}`),
			want: media.Info{
				AudioCodec: new("ac3"), PlayabilityReason: new("unsupported audio codec: ac3"),
				AudioTracks: []media.AudioTrack{{Index: 2, Codec: new("aac"), Channels: new(2), Playable: true}},
			},
		},
		{
			// File order, not index order: ffprobe's own order is the one the
			// player's track menu will follow.
			name:     "tracks keep the order ffprobe printed them in",
			document: probeJSON(mp4Format, h264Stream, aacStream, subtitleAt("5"), subtitleAt("3")),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true,
				AudioTracks: []media.AudioTrack{aacTrack(1)},
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 5, Codec: new("mov_text")},
					{Index: 3, Codec: new("mov_text")},
				},
			},
		},
		{
			name:     "cover art and data tracks are neither audio nor subtitles",
			document: probeJSON(mp4Format, coverArtStream, h264Stream, aacStream, dataStream),
			want: media.Info{
				AudioCodec: new("aac"), Playable: true, CoverStreamIndex: new(0),
				AudioTracks: []media.AudioTrack{aacTrack(1)},
			},
		},
		{
			name:     "a file with no sound lists no audio tracks and keeps its reason",
			document: probeJSON(mp4Format, h264Stream, engSubtitleStream),
			want: media.Info{
				PlayabilityReason: new("no audio stream"),
				SubtitleTracks: []media.SubtitleTrack{
					{Index: 4, Codec: new("mov_text"), Language: new("en"), Default: true},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every field of the returned Info, the track
			// lists field by field and position by position.
			t.Parallel()

			want := tc.want
			want.Container, want.VideoCodec, want.VideoStreamIndex = new("mp4"), new("h264"), new(0)
			want.DurationSeconds, want.Width, want.Height = new(1.0), new(320), new(240)
			want.BitrateBps = new(int64(222536))

			got, err := probeCanned(t, "Manitu.mp4", tc.document)
			if err != nil {
				t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
			}
			checkInfo(t, got, want)
		})
	}
}

// TestProbeRejectedFile covers a file ffprobe will not read. See scenario 4 in
// the file header.
func TestProbeRejectedFile(t *testing.T) {
	t.Parallel()

	t.Run("the reason names the fault and never the file", func(t *testing.T) {
		// Attributes checked: ProbeError.ExitCode, .Code and .Message; that
		// Error() contains neither the directory nor the file name; that the
		// diagnostics which do name the file reached the log instead; and that
		// the returned Info is the zero value.
		t.Parallel()

		logger, logged := recordingLogger()
		root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
		// Real ffprobe glues the absolute path to the front of every stderr line.
		// Staging that here is the whole point: it is the string that must not
		// come back out.
		fake := newFake(t, fakeOptions{
			stdout: `{"error":{"code":-1094995529,"string":"Invalid data found when processing input"}}`,
			stderr: filepath.Join(root, rel) + ": Invalid data found when processing input\n",
			exit:   1,
			logger: logger,
		})

		info, err := fake.prober.Probe(t.Context(), root, rel)

		var probeErr *media.ProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("Probe() = %v, want a *media.ProbeError", err)
		}
		if probeErr.ExitCode != 1 {
			t.Errorf("ProbeError.ExitCode = %d, want 1", probeErr.ExitCode)
		}
		if probeErr.Code != -1094995529 {
			t.Errorf("ProbeError.Code = %d, want -1094995529", probeErr.Code)
		}
		if want := "Invalid data found when processing input"; probeErr.Message != want {
			t.Errorf("ProbeError.Message = %q, want %q", probeErr.Message, want)
		}

		// The scanner turns this error into an unmatched_file row and the contract
		// serves that row's reason to clients, so a path here would publish the
		// mount layout.
		if strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "Manitu") {
			t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the file name",
				err.Error(), root)
		}
		if got := logged(); !strings.Contains(got, "Invalid data found") {
			t.Errorf("the log recorded %q, want ffprobe's diagnostics: they are dropped from the "+
				"error precisely so that they have to be logged", got)
		}
		checkInfo(t, info, media.Info{})
	})

	t.Run("a refusal with nothing to say still says which status it exited with", func(t *testing.T) {
		// Attributes checked: that the error is a *ProbeError, its Message, the
		// string Error() renders without one, and that Info is the zero value.
		t.Parallel()

		// ffprobe really does print an empty object rather than nothing when it
		// fails before it has anything to report.
		fake := newFake(t, fakeOptions{stdout: "{\n\n}\n", exit: 1})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		got, err := fake.prober.Probe(t.Context(), root, rel)

		var probeErr *media.ProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("Probe() = %v, want a *media.ProbeError", err)
		}
		if probeErr.Message != "" {
			t.Errorf("ProbeError.Message = %q, want it empty", probeErr.Message)
		}
		if want := "ffprobe exited with status 1"; err.Error() != want {
			t.Errorf("Probe() error = %q, want %q", err.Error(), want)
		}
		checkInfo(t, got, media.Info{})
	})

	t.Run("a refusal whose output is unusable is still a refusal", func(t *testing.T) {
		t.Parallel()

		// The precedence output() documents, and it is not cosmetic. A
		// ProbeError is a fact about one file, which the scanner drops and
		// records; ErrMalformedOutput says the ffprobe on this machine is not
		// the one this package was written against, which the scanner answers by
		// abandoning the whole root without removing anything. Reading the body
		// before the exit status would hand a file the choice between those two,
		// and one crafted file could then end a library's scan.
		//
		// #206 is what makes both shapes below live rather than theoretical.
		// Bounding the probe's decode means ffprobe can now refuse a file part
		// of the way through a document it had already begun printing, so a
		// non-zero status and a body nobody can parse arrive together.
		tests := []struct {
			name string
			opts fakeOptions
		}{
			{
				name: "a document cut off partway through",
				opts: fakeOptions{stdout: `{"error":{"code":-22,"string":"Invalid`, exit: 1},
			},
			{
				name: "output past the size cap",
				// Five mebibytes against a four-mebibyte cap, as in
				// TestProbeUnusableOutput — the difference here is the status.
				opts: fakeOptions{bulkKiB: 5 * 1024, exit: 1},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ProbeError.ExitCode, .Code and .Message,
				// that the error unwraps to neither ErrMalformedOutput nor
				// ErrOutputTooLarge, and that the returned Info is the zero
				// value — this is precisely the shape #206 made a live
				// refusal, so nothing half-read from the cut-off document
				// should reach a caller alongside it.
				t.Parallel()

				fake := newFake(t, tc.opts)
				root, rel := mediaFile(t, "Manitu.mp4", notMP4)
				got, err := fake.prober.Probe(t.Context(), root, rel)

				var probeErr *media.ProbeError
				if !errors.As(err, &probeErr) {
					t.Fatalf("Probe() = %v, want a *media.ProbeError: ffprobe exited non-zero, "+
						"so it refused this file — what it managed to print on the way out "+
						"does not turn that into a verdict on the binary", err)
				}
				if probeErr.ExitCode != 1 {
					t.Errorf("ProbeError.ExitCode = %d, want 1", probeErr.ExitCode)
				}
				// A body that will not parse must yield nothing, not half of
				// itself: the first case above carries a code and a message that
				// a decoder reading as far as it could would pick up.
				if probeErr.Code != 0 {
					t.Errorf("ProbeError.Code = %d, want 0 — it comes from a document that could "+
						"not be read, so there was no error object to take it from", probeErr.Code)
				}
				if probeErr.Message != "" {
					t.Errorf("ProbeError.Message = %q, want it empty for the same reason", probeErr.Message)
				}

				if errors.Is(err, media.ErrMalformedOutput) {
					t.Errorf("Probe() = %v, want it not to unwrap to ErrMalformedOutput: the "+
						"scanner abandons a root on that one, and this is a fact about a file", err)
				}
				if errors.Is(err, media.ErrOutputTooLarge) {
					t.Errorf("Probe() = %v, want it not to unwrap to ErrOutputTooLarge: a rejected "+
						"file should report that it was rejected, not that its error output was long", err)
				}
				checkInfo(t, got, media.Info{})
			})
		}
	})
}

// TestProbeUnusableOutput covers output that is not a document. See scenario 5
// in the file header.
func TestProbeUnusableOutput(t *testing.T) {
	t.Parallel()

	t.Run("stdout that is not JSON is reported as a decoding failure", func(t *testing.T) {
		// Attributes checked: that an error came back, that it is not a
		// ProbeError, and that it names what it could not do.
		t.Parallel()

		fake := newFake(t, fakeOptions{stdout: "ffprobe version 9.0.1\nnot a document at all\n"})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(t.Context(), root, rel)
		if err == nil {
			t.Fatal("Probe() = nil, want an error: a clean exit with no document is not a probe")
		}
		if !errors.Is(err, media.ErrMalformedOutput) {
			t.Errorf("Probe() = %v, want it to unwrap to ErrMalformedOutput: ffprobe exited "+
				"cleanly, so this says the binary is not the one this package expects rather "+
				"than anything about the file", err)
		}
		if _, ok := errors.AsType[*media.ProbeError](err); ok {
			t.Errorf("Probe() = %v, want a decoding error rather than a ProbeError: ffprobe "+
				"exited cleanly, so it did not refuse the file", err)
		}
	})

	t.Run("an ffprobe killed by a signal is not a verdict on the file", func(t *testing.T) {
		// Attributes checked: that the error unwraps to ErrProbeInterrupted and
		// is not a ProbeError. The OOM killer on a Pi is the real case, and
		// recording it against the title would blame a film for the machine.
		t.Parallel()

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, killWithSignal: true})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(t.Context(), root, rel)
		if !errors.Is(err, media.ErrProbeInterrupted) {
			t.Errorf("Probe() = %v, want it to unwrap to ErrProbeInterrupted", err)
		}
		if _, ok := errors.AsType[*media.ProbeError](err); ok {
			t.Errorf("Probe() = %v, want no ProbeError: a signal says nothing about the file", err)
		}
	})

	t.Run("output past the cap is rejected rather than deadlocking the pipe", func(t *testing.T) {
		// Attributes checked: that the error unwraps to ErrOutputTooLarge, and
		// implicitly that the call returned at all — a capped writer that failed
		// its Write would stop the copy goroutine and leave the child blocked on a
		// full pipe until WaitDelay expired.
		t.Parallel()

		// Five mebibytes against a four-mebibyte cap.
		fake := newFake(t, fakeOptions{bulkKiB: 5 * 1024})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(t.Context(), root, rel)
		if !errors.Is(err, media.ErrOutputTooLarge) {
			t.Errorf("Probe() = %v, want it to unwrap to ErrOutputTooLarge", err)
		}
	})
}

// TestProbeDeadline covers the bounds on one probe. See scenario 6 in the file
// header.
func TestProbeDeadline(t *testing.T) {
	t.Parallel()

	t.Run("a probe that outlives its timeout is abandoned", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.DeadlineExceeded,
		// which is what tells a caller its own cancellation apart from this one.
		t.Parallel()

		fake := newFake(t, fakeOptions{
			stdout:       minimalMP4JSON,
			sleepSeconds: 1,
			timeout:      50 * time.Millisecond,
		})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(t.Context(), root, rel)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Probe() = %v, want it to unwrap to context.DeadlineExceeded", err)
		}
	})

	t.Run("a caller cancelled before the call never starts ffprobe", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled rather
		// than to the deadline, so a shutdown is not reported as a slow mount.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(ctx, root, rel)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Probe() = %v, want it to unwrap to context.Canceled", err)
		}
	})

	t.Run("a caller cancelled while ffprobe runs kills it and reports cancellation", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled and NOT
		// to the deadline. The scenario above short-circuits inside exec.Start
		// without forking, so it never reaches the path that has to tell a
		// shutdown from a timeout — this one does.
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, sleepSeconds: 1})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)

		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		_, err := fake.prober.Probe(ctx, root, rel)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Probe() = %v, want it to unwrap to context.Canceled", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Probe() = %v, want cancellation reported as cancellation, not as a timeout", err)
		}
	})
}

// escapeRefusal is the message os.Root's own unexported errPathEscapes renders
// as, and which openInRoot recognises an escaped path component by.
//
// Spelled out here rather than reached for, because this file is package
// media_test and the constant that holds it is unexported — the same reason
// TestProbeArguments pins its pixel and allocation ceilings as literals. Naming
// it twice is the point in any case: a build that matched the phrase more
// loosely than internal/media does would be caught by the row below that uses
// this as a directory's name, and that row can only be written by something
// that knows the phrase.
const escapeRefusal = "path escapes from parent"

// TestProbePath covers the paths Probe refuses. See scenario 7 in the file
// header.
func TestProbePath(t *testing.T) {
	t.Parallel()

	t.Run("a relative library root is refused before ffprobe is run", func(t *testing.T) {
		// Attributes checked: the error, and that the fake recorded no argv. The
		// absolute-root requirement is what makes an argument beginning with a
		// dash impossible, so it has to be enforced before the exec, not after.
		t.Parallel()

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
		_, err := fake.prober.Probe(t.Context(), filepath.Join("library", "Filme"), "Manitu.mp4")
		if err == nil {
			t.Fatal("Probe() = nil, want an error for a relative library root")
		}
		if args := fake.arguments(t); args != nil {
			t.Errorf("ffprobe ran with %v, want it never to have been started", args)
		}
	})

	t.Run("a stored path that leaves its root is refused before ffprobe is run", func(t *testing.T) {
		t.Parallel()

		// The scanner's walk cannot produce any of these, but the value has been
		// through a database since then. A corrupt row has to become a refusal
		// rather than a syscall — and, above all, must never reach a child process
		// as the name of a file outside the library.
		root := t.TempDir()

		tests := []struct {
			name    string
			relPath string
		}{
			{
				name:    "a path climbing out of the root",
				relPath: "../Manitu.mp4",
			},
			{
				name:    "a path that is absolute rather than relative",
				relPath: filepath.Join(root, "Manitu.mp4"),
			},
			{
				name:    "no path at all, which names the root itself",
				relPath: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error, and that the fake recorded no argv.
				t.Parallel()

				fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
				_, err := fake.prober.Probe(t.Context(), root, tc.relPath)
				if err == nil {
					t.Fatal("Probe() = nil, want an error for a path outside the library root")
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffprobe ran with %v, want it never to have been started — a name "+
						"the root does not contain must not reach a child process", args)
				}
			})
		}
	})

	t.Run("a stored path with a trailing separator or a non-escaping .. still names the file it points at", func(t *testing.T) {
		// Attributes checked: that the probe runs to completion rather than
		// misreporting ErrNotRegularFile. Both shapes pass filepath.IsLocal
		// uncleaned and would otherwise reach os.Root as a multi-component path,
		// resolving the file as if it needed to contain something and failing
		// with the same ENOTDIR a real intermediate substitution produces
		// (issue #327) — a misattribution for a row nothing happened to.
		t.Parallel()

		root := t.TempDir()
		writeFile(t, filepath.Join(root, "Manitu.mp4"), notMP4)

		tests := []struct {
			name    string
			relPath string
		}{
			{name: "a trailing separator", relPath: "Manitu.mp4/"},
			{name: "an internal .. that never climbs out", relPath: "Manitu.mp4/../Manitu.mp4"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the probe succeeds and that ffprobe ran.
				t.Parallel()

				fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
				_, err := fake.prober.Probe(t.Context(), root, tc.relPath)
				if err != nil {
					t.Fatalf("Probe() = %v, want a probe that ran to completion — Clean should have "+
						"reduced this to the plain file name before it ever reached os.Root", err)
				}
				if args := fake.arguments(t); args == nil {
					t.Error("ffprobe never ran, want it started for a file the root does contain")
				}
			})
		}
	})

	t.Run("a file that is not there is reported as such, without naming it", func(t *testing.T) {
		// Attributes checked: that the error unwraps to fs.ErrNotExist rather than
		// surfacing as an opaque non-zero exit, and that its text contains
		// neither the directory nor the file name. An *fs.PathError renders the
		// absolute path, and this error reaches an unmatched_file row the
		// contract serves — so the unwrapping that drops the path is the point.
		t.Parallel()

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
		dir := t.TempDir()
		_, err := fake.prober.Probe(t.Context(), dir, "gone/Manitu.mp4")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("Probe() = %v, want it to unwrap to fs.ErrNotExist", err)
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "Manitu") {
			t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the "+
				"file name", err.Error(), dir)
		}
	})

	t.Run("a file that cannot be read is reported without naming it either", func(t *testing.T) {
		// Attributes checked: the same two properties for the permission branch,
		// which is the one a file dropped onto the share with mode 000 reaches.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can open a file with no read bit")
		}

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "Manitu.mp4"), notMP4, 0o000); err != nil {
			t.Fatalf("staging an unreadable file: %v", err)
		}

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
		_, err := fake.prober.Probe(t.Context(), dir, "Manitu.mp4")
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("Probe() = %v, want it to unwrap to fs.ErrPermission", err)
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "Manitu") {
			t.Errorf("Probe() error = %q, want it to disclose neither the directory %q nor the "+
				"file name", err.Error(), dir)
		}
	})

	t.Run("a directory is not a file to probe", func(t *testing.T) {
		// Attributes checked: that the error unwraps to ErrNotRegularFile, which
		// is what the scanner maps to ReasonNotRegularFile, and that ffprobe was
		// not asked to make sense of a directory.
		t.Parallel()

		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "Staffel 01"), 0o755); err != nil {
			t.Fatalf("staging a directory: %v", err)
		}

		fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
		_, err := fake.prober.Probe(t.Context(), root, "Staffel 01")
		if !errors.Is(err, media.ErrNotRegularFile) {
			t.Fatalf("Probe() = %v, want it to unwrap to ErrNotRegularFile", err)
		}
		if args := fake.arguments(t); args != nil {
			t.Errorf("ffprobe ran with %v, want it never to have been started", args)
		}
	})

	t.Run("a failure on the way to the file is not reported as an escape", func(t *testing.T) {
		t.Parallel()

		// The other half of issue #96, and the half that would fail quietly.
		// openInRoot recognises os.Root's escape refusal by comparing the
		// wrapped error's own message against one exact phrase, and the risk
		// that carries is not that an escape goes unnoticed — TestProbeEntryKind
		// turns red for that — but that an ordinary filesystem failure is
		// announced as a substitution somebody with write access made.
		//
		// Which is the worse of the two to be wrong about, because the scanner
		// says different things about them to the household: a permission the
		// mount does not grant reads as "the file could not be read", while
		// ErrNotRegularFile reads as an entry on the share having changed under
		// the scan. Every row below is a mount misbehaving, and none of them is
		// that.
		tests := []struct {
			name string
			// stage builds whatever the row needs beneath the root it is given.
			// The file itself is never staged: what each row varies is the
			// component above it.
			stage func(t *testing.T, root string)
			// relPath is the stored name, whose first component is the one the
			// row is about.
			relPath string
			// want is the sentinel the error must still unwrap to.
			want error
			// unprivileged marks a row root would defeat by ignoring the
			// permission bits and reading the directory anyway.
			unprivileged bool
			// directory is the component the row stages, whose name must not
			// come back in the error either.
			directory string
		}{
			{
				name:      "an intermediate directory that is not there at all",
				stage:     func(*testing.T, string) {},
				relPath:   "Staffel 01/Manitu.mp4",
				want:      fs.ErrNotExist,
				directory: "Staffel 01",
			},
			{
				name: "an intermediate directory the mount will not let this process read",
				stage: func(t *testing.T, root string) {
					dir := filepath.Join(root, "Staffel 01")
					if err := os.Mkdir(dir, 0o000); err != nil {
						t.Fatalf("staging an unreadable directory: %v", err)
					}
					// Put the bits back before the temporary directory is
					// removed: RemoveAll cannot descend into a directory it may
					// not open, and the failure would be reported against the
					// test rather than against this line.
					t.Cleanup(func() {
						if err := os.Chmod(dir, 0o755); err != nil {
							t.Errorf("restoring the staged directory's permissions: %v", err)
						}
					})
				},
				relPath:      "Staffel 01/Manitu.mp4",
				want:         fs.ErrPermission,
				unprivileged: true,
				directory:    "Staffel 01",
			},
			{
				// The row that separates escapesRoot's actual test from the
				// tempting simplification. It compares the wrapped error's own
				// message; an *fs.PathError renders its path as well, so a match
				// against the rendered error would read this directory's name as
				// os.Root's refusal and report a file that is simply not there
				// as a substituted link. The name is not a fanciful one to find:
				// the share is writable by every machine on it, so what a
				// directory is called is whoever got there first's to decide.
				name: "an intermediate directory named after the phrase the refusal renders as",
				stage: func(t *testing.T, root string) {
					if err := os.Mkdir(filepath.Join(root, escapeRefusal), 0o755); err != nil {
						t.Fatalf("staging a directory named after os.Root's own refusal: %v", err)
					}
				},
				relPath:   escapeRefusal + "/Manitu.mp4",
				want:      fs.ErrNotExist,
				directory: escapeRefusal,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the error unwraps to the filesystem
				// sentinel the row names, that it does not unwrap to
				// ErrNotRegularFile, that its text names neither the root, the
				// staged directory nor the file, and that ffprobe was never
				// started.
				t.Parallel()

				if tc.unprivileged && os.Geteuid() == 0 {
					t.Skip("skipping: running as root, which reads a directory carrying no permission bits")
				}

				root := t.TempDir()
				tc.stage(t, root)

				fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
				_, err := fake.prober.Probe(t.Context(), root, tc.relPath)
				if !errors.Is(err, tc.want) {
					t.Fatalf("Probe() = %v, want it to unwrap to %v", err, tc.want)
				}
				if errors.Is(err, media.ErrNotRegularFile) {
					t.Errorf("Probe() = %v, want it not to unwrap to ErrNotRegularFile: os.Root "+
						"refused no escape here, and reporting a mount that is missing or "+
						"unreadable as a substitution tells the household somebody rewrote its "+
						"library", err)
				}
				for _, disclosed := range []string{root, tc.directory, "Manitu"} {
					if strings.Contains(err.Error(), disclosed) {
						t.Errorf("Probe() error = %q, want it to disclose neither the root %q, the "+
							"directory %q nor the file name", err.Error(), root, tc.directory)
					}
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffprobe ran with %v, want it never to have been started", args)
				}
			})
		}
	})
}

// TestProbeArguments covers how ffprobe is invoked. See scenario 8 in the file
// header.
func TestProbeArguments(t *testing.T) {
	// Attributes checked: the recorded argv in full and in order, and that
	// ffprobe was started with no environment of its own.
	t.Parallel()

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	if _, err := fake.prober.Probe(t.Context(), root, rel); err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}

	// The security property #197 exists to pin: cmd.Env = []string{} is what
	// keeps MEDIAPLAYER_STREAMING_SIGNING_KEY, and everything else in this
	// process's own environment, out of a child that parses bytes nobody here
	// wrote. See TestExtractArguments' identical check for thumbnailArgs'
	// counterpart.
	if got := fake.environment(t); len(got) != 0 {
		t.Errorf("ffprobe ran with a non-empty environment %v, want none — anything here would "+
			"be handed to a process parsing untrusted bytes, the stream-signing key included", got)
	}

	want := []string{
		"-v", "error",
		"-print_format", "json",
		// Without this the reason for a refusal exists only on stderr, glued to
		// the absolute path.
		"-show_error",
		"-show_format",
		"-show_streams",
		// A crafted dref box can name an external URL as a track's source.
		"-protocol_whitelist", "file",
		// The same pixel/alloc pair thumbnailArgs carries, at the same values:
		// #206. Literal decimal here rather than the unexported
		// maxDecodePixels/maxDecodeAlloc this file cannot reach from outside
		// the package — 8847360 is 4096x2160, 100663296 is 96 MiB. -max_streams
		// has no extraction-side counterpart to borrow a value from; 64 is
		// maxProbeStreams, chosen against real content rather than derived —
		// see its own comment.
		"-max_pixels", "8847360",
		"-max_alloc", "100663296",
		"-max_streams", "64",
		// Not the file's own path any more (#95). ffprobe is handed the fixed
		// reference to the descriptor this package already opened and verified —
		// cmd.ExtraFiles places it at file descriptor 3 in the child, and
		// /dev/fd/3 is the name the kernel resolves straight back to that open
		// file description — so nothing about the root, the name or anything a
		// rename does to either can reach this argument at all. Literal here
		// rather than the unexported probeDescriptorPath, for the reason the
		// pixel/alloc pair above is literal: this file is package media_test and
		// cannot reach an unexported constant, and pinning the string is the
		// point in any case.
		//
		// The -- is what would stop a path beginning with a dash from being read
		// as an option, and it now guards a string this package wrote itself. It
		// is pinned anyway, on probeArgs' own reasoning: the day this operand is
		// a real path again, -- is what makes that change safe rather than a
		// silent regression.
		"--", "/dev/fd/3",
	}
	got := fake.arguments(t)
	if len(got) != len(want) {
		t.Fatalf("ffprobe ran with %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("argv[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	// probeArgs has no -i and no output side for any flag to drift past, so
	// unlike TestExtractArguments there is no positional loop here — the exact
	// comparison above is already the only positional guarantee this argv
	// needs. What it does not guard is the two pixel/alloc numbers drifting
	// apart from each other. decodeBound and bytesPerPackedPixel come from
	// thumbnail_test.go, same package, and the check below is that relation —
	// borrowed rather than re-derived: bytesPerPackedPixel is documented there
	// as the widest format the extraction's own -format_whitelist admits, and
	// probeArgs carries no format whitelist at all, so this is a floor for the
	// probe side rather than its own widest case.
	pixels, alloc := decodeBound(t, got, "-max_pixels"), decodeBound(t, got, "-max_alloc")
	if alloc/bytesPerPackedPixel < pixels {
		t.Errorf("-max_alloc is %d and -max_pixels is %d, want a ceiling of at least %d — see "+
			"TestExtractArguments, which pins the same relationship for thumbnailArgs",
			alloc, pixels, pixels*bytesPerPackedPixel)
	}
}
