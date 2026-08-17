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
//  1. a document becomes an Info — checks: all ten Info fields, over a table
//     covering the playable case, HEVC, an .m4v extension, an absent bitrate,
//     absent and half-present dimensions, a duration that only the video track
//     reports, and ffprobe's "N/A"
//  2. a file that will not direct-play comes back with a reason rather than an
//     error — checks: Info.Playable, Info.PlayabilityReason and Info.Container
//     for an unsupported container, video codec and audio codec, for a missing
//     video or audio track, for an encrypted track, for a codec ffprobe could
//     not name, and for the precedence between two faults at once
//  3. the track a verdict is rendered on is the one a player would use — checks:
//     the selected codec and the dimensions when cover art precedes the feature,
//     when cover art is detectable only by its codec, when a file carries
//     nothing but cover art, when there are two video tracks, and when the
//     playable audio track is second but marked default
//  4. a file ffprobe refuses becomes a ProbeError that names no path — checks:
//     ExitCode, Code and Message, and that neither Error() nor any Info field
//     contains the directory the file lives in, while the diagnostics that do
//     name it reach the log
//  5. output that is not a document ffprobe could have printed is reported —
//     checks: the error for a non-zero exit with no error object, for stdout
//     that is not JSON, and for stdout past the size cap, which must return
//     rather than deadlock on a pipe nobody is draining
//  6. a probe is bounded in time and follows its caller — checks: that a fake
//     outliving Options.Timeout unwraps to context.DeadlineExceeded and that a
//     context cancelled beforehand unwraps to context.Canceled
//  7. Probe refuses a path it cannot vouch for — checks: the error for a
//     relative library root, for a stored path that climbs out of its root, is
//     absolute or is empty, for a missing file, for an unreadable file and for a
//     directory; that ffprobe was never run for any path it refused; that the
//     directory case unwraps to ErrNotRegularFile; and that neither filesystem
//     error names the file, which is the property an *fs.PathError would break
//  8. ffprobe is invoked the way the package documents — checks: the recorded
//     argv in full, including the root and the name joined as its last element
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
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "HEVC is playable, because the library was encoded for Apple devices",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, hevcStream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("hevc"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(3840), Height: ptr(2160),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "the extension is what separates an m4v from an mp4, because one demuxer serves both",
			file:     "Manitu.m4v",
			document: minimalMP4JSON,
			want: media.Info{
				Container: ptr("m4v"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "a container that reports no bitrate says nothing rather than guessing",
			file:     "Manitu.mp4",
			document: probeJSON(bitrateLessFormat, h264Stream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				Playable: true,
			},
		},
		{
			name:     "a runtime only the video track reports is still a runtime",
			file:     "Manitu.mp4",
			document: probeJSON(durationLessFormat, h264Stream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "ffprobe's N/A is not a number and does not fail the probe",
			file:     "Manitu.mp4",
			document: probeJSON(unavailableFormat, dimensionlessVideoStream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Playable: true,
			},
		},
		{
			name:     "a track that reports no frame size leaves both dimensions unset",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, dimensionlessVideoStream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "a width with no height describes no frame, so neither is recorded",
			file:     "Manitu.mp4",
			document: probeJSON(mp4Format, halfDimensionedVideoStream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), BitrateBps: ptr(int64(222536)), Playable: true,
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
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "artwork the muxer flagged as nothing is still recognised by its codec",
			document: probeJSON(mp4Format, pngArtStream, h264Stream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "a file whose only picture is artwork has no video stream",
			document: probeJSON(mp4Format, coverArtStream, aacStream),
			want: media.Info{
				Container: ptr("mp4"), AudioCodec: ptr("aac"), DurationSeconds: ptr(1.0),
				BitrateBps: ptr(int64(222536)),
				Playable:   false, PlayabilityReason: ptr("no video stream"),
			},
		},
		{
			name:     "a second video track is decoration and does not displace the default one",
			document: probeJSON(mp4Format, h264Stream, aacStream, secondVideoStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
			},
		},
		{
			name:     "a second-language AC-3 track cannot condemn a film whose default track is AAC",
			document: probeJSON(mp4Format, h264Stream, undefaultedAC3Stream, defaultAACStream),
			want: media.Info{
				Container: ptr("mp4"), VideoCodec: ptr("h264"), AudioCodec: ptr("aac"),
				DurationSeconds: ptr(1.0), Width: ptr(320), Height: ptr(240),
				BitrateBps: ptr(int64(222536)), Playable: true,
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

// TestProbeRejectedFile covers a file ffprobe will not read. See scenario 4 in
// the file header.
func TestProbeRejectedFile(t *testing.T) {
	t.Parallel()

	t.Run("the reason names the fault and never the file", func(t *testing.T) {
		// Attributes checked: ProbeError.ExitCode, .Code and .Message; that
		// Error() contains neither the directory nor the file name; and that the
		// diagnostics which do name the file reached the log instead.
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

		_, err := fake.prober.Probe(t.Context(), root, rel)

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
	})

	t.Run("a refusal with nothing to say still says which status it exited with", func(t *testing.T) {
		// Attributes checked: that the error is a *ProbeError, its Message, and
		// the string Error() renders without one.
		t.Parallel()

		// ffprobe really does print an empty object rather than nothing when it
		// fails before it has anything to report.
		fake := newFake(t, fakeOptions{stdout: "{\n\n}\n", exit: 1})
		root, rel := mediaFile(t, "Manitu.mp4", notMP4)
		_, err := fake.prober.Probe(t.Context(), root, rel)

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
		var probeErr *media.ProbeError
		if errors.As(err, &probeErr) {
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
		var probeErr *media.ProbeError
		if errors.As(err, &probeErr) {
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
}

// TestProbeArguments covers how ffprobe is invoked. See scenario 8 in the file
// header.
func TestProbeArguments(t *testing.T) {
	// Attributes checked: the recorded argv in full and in order.
	t.Parallel()

	fake := newFake(t, fakeOptions{stdout: minimalMP4JSON})
	root, rel := mediaFile(t, "Manitu.mp4", notMP4)
	if _, err := fake.prober.Probe(t.Context(), root, rel); err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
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
		// Second line of defence behind the absolute-root requirement: the root
		// and the name reach ffprobe joined, and an absolute root joined with a
		// local name can neither begin with a dash nor read as a protocol prefix.
		"--", filepath.Join(root, rel),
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
}
