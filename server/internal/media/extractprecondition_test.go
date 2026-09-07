// Tests for the two questions asked before ffmpeg is ever forked:
// ExtractableContainer, which a caller asks itself, and the stream index
// Extract refuses on its own account.
//
// Both exist for the same reason and it is worth stating once: a thumbnail that
// fails leaves nothing behind, so a caller decides a picture is missing by not
// finding a cached file — and retries the whole extraction on the next scan, and
// every scan after it, for ever. A file that can never yield a frame therefore
// has to be refused before it costs a process, not after.
//
// Package media_test: ExtractableContainer and Extract are both exported, and
// asserting from outside is what proves internal/scanner can ask the question
// the way it does.
//
// Scenarios:
//  36. ExtractableContainer answers only for the two containers the index
//     carries — checks: its verdict for "mp4", for "m4v", for the demuxer name a
//     non-MP4 file reports, for the "unknown" this package substitutes when it
//     cannot name one, for an empty string, for a name differing only in case,
//     and for nil. Nil is false deliberately: a row nobody has probed has said
//     nothing about what is in the file
//  37. Extract refuses a stream index no -map could resolve — checks: the error
//     for a negative index, that no ExtractError came back with it, and that
//     ffmpeg was never started
//
// The numbering continues probeedges_test.go's, because the package's scenarios
// are one list however many files they live in.
//
// Out of scope:
//   - DecodableGeometry, ExtractableContainer's counterpart, which
//     thumbnail_test.go's scenarios 22 and 23 already cover in full.
//   - An index that names a stream the file does not carry, which is ffmpeg's
//     refusal to report and reaches this package as an ordinary *ExtractError —
//     thumbnail_test.go's scenario 15.
package media_test

import (
	"errors"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// TestExtractableContainer covers scenario 36 in the file header.
func TestExtractableContainer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		container *string
		want      bool
	}{
		{
			name:      "mp4, the container most of the library is in",
			container: ptr("mp4"),
			want:      true,
		},
		{
			name:      "m4v, the other one the index carries",
			container: ptr("m4v"),
			want:      true,
		},
		{
			// Info.Container holds ffprobe's demuxer name verbatim for anything
			// outside the MP4 family, comma list and all. thumbnailArgs'
			// -format_whitelist would refuse it, so asking first is what saves
			// the process.
			name:      "a Matroska behind whatever name it was given",
			container: ptr("matroska,webm"),
			want:      false,
		},
		{
			// What containerFromExtension substitutes for an MP4-family file
			// whose extension is neither of the two. It plays and it streams;
			// it just has no name this package will extract on.
			name:      "the unknown this package substitutes when it cannot name one",
			container: ptr("unknown"),
			want:      false,
		},
		{
			name:      "an empty name",
			container: ptr(""),
			want:      false,
		},
		{
			// The comparison is exact rather than case-folded: Info.Container
			// is produced by containerFromExtension, which lowercases, so a
			// capitalised value can only come from a row this package did not
			// write.
			name:      "a name differing from an indexed one only in case",
			container: ptr("MP4"),
			want:      false,
		},
		{
			// The asymmetry with DecodableGeometry, and it is deliberate: a
			// container is the file's own claim about what it is, so a row that
			// has made none has failed the question rather than said nothing
			// about it.
			name:      "a row nobody has probed yet",
			container: nil,
			want:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the verdict ExtractableContainer returns.
			t.Parallel()

			if got := media.ExtractableContainer(tc.container); got != tc.want {
				t.Errorf("ExtractableContainer(%s) = %t, want %t", show(tc.container), got, tc.want)
			}
		})
	}
}

// TestExtractRefusesANegativeStreamIndex covers scenario 37 in the file header.
func TestExtractRefusesANegativeStreamIndex(t *testing.T) {
	// Attributes checked: the error's text, that it is not an *ExtractError, and
	// the argv the fake recorded — nil, because ffmpeg must never have started.
	//
	// A negative index is what a corrupt or legacy row carries, and -map cannot
	// resolve one for any file. Refusing it here is what stops a scan retrying
	// the same impossible argv once per file per scan for ever.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, "Der Schuh des Manitu.mp4", notMP4)

	_, err := fake.thumbnailer.Extract(t.Context(), root, rel, defaultRuntime, -1)

	if err == nil {
		t.Fatal("Extract() = nil, want a refusal: no -map argument resolves a negative stream index")
	}
	if want := "media: a non-negative video stream index is required"; err.Error() != want {
		t.Errorf("Extract() = %q, want %q", err.Error(), want)
	}
	// Not an *ExtractError: nothing ran, so nothing refused the file. A caller
	// that read this as ffmpeg's verdict would blame the title for a bad row.
	var extractErr *media.ExtractError
	if errors.As(err, &extractErr) {
		t.Errorf("Extract() = %v, want an error that is not an *ExtractError — ffmpeg never ran, "+
			"so there is no exit status to report", err)
	}
	if argv := fake.arguments(t); argv != nil {
		t.Errorf("ffmpeg ran with %v, want it never to have started", argv)
	}
}
