// Tests for Thumbnailer.ComposePoster under the memory ceiling the shipped
// server runs every ffmpeg child beneath (#86).
//
// Package media_test: ComposePoster is reached the way cmd/mediaserver reaches
// it, through a Thumbnailer built with MemoryLimit: media.ExtractMemoryLimit,
// against the real ffmpeg. The ceiling is enforced on linux only; elsewhere
// these runs prove no more than poster_test.go's do.
//
// Scenarios:
//
//  1. a poster of a size a media manager writes is composed under
//     ExtractMemoryLimit — checks, per poster: that ComposePoster returns no
//     error and that the cover decodes as a 640x360 JPEG.
//
// Out of scope:
//
//   - What the cover looks like, the argv and the refusals: poster_test.go
//     and poster_internal_test.go.
//   - The trampoline itself: memorylimit_test.go.
package media_test

import (
	"bytes"
	"image/jpeg"
	"os"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// addonChild is the identity the add-on runs every ffmpeg child as, uids
// 2001–2004 with gid 2001 (deploy/addon/options-to-config.jq), when this
// process is root and so able to switch to it, and nil otherwise.
func addonChild() *media.Identity {
	if os.Getuid() != 0 {
		return nil
	}
	return &media.Identity{UID: 2001, GID: 2001, UIDCount: 4}
}

// TestIntegrationComposePosterUnderMemoryLimit covers scenario 1 in the file
// header.
func TestIntegrationComposePosterUnderMemoryLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// rel is the poster's name inside the root.
		rel string
		// data builds the poster's bytes.
		data func(t *testing.T) []byte
	}{
		{
			name: "a 2x3 PNG",
			rel:  "poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(2, 3)) },
		},
		{
			name: "a 680x1000 JPEG",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(680, 1000)) },
		},
		{
			name: "a 1000x1500 JPEG",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(1000, 1500)) },
		},
		{
			name: "a 2000x3000 JPEG",
			rel:  "folder.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(2000, 3000)) },
		},
		{
			name: "a 2000x3000 PNG",
			rel:  "cover.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(2000, 3000)) },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ComposePoster's error, and the decoded cover's
			// width and height.
			t.Parallel()

			requireTools(t)
			logger, log := recordingLogger()
			thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
				Logger: logger, MemoryLimit: media.ExtractMemoryLimit, RunAs: addonChild(),
			})
			if err != nil {
				t.Fatalf("NewThumbnailer(MemoryLimit: ExtractMemoryLimit) = %v, want a Thumbnailer", err)
			}
			root, rel := mediaFile(t, tc.rel, tc.data(t))

			cover, err := thumbnailer.ComposePoster(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("ComposePoster() = %v, want a cover under ExtractMemoryLimit (%d MiB): the shipped "+
					"server composes every poster beneath it; ffmpeg reported: %s",
					err, media.ExtractMemoryLimit>>20, log())
			}
			img, err := jpeg.Decode(bytes.NewReader(cover))
			if err != nil {
				t.Fatalf("jpeg.Decode(cover) = %v, want a JPEG", err)
			}
			if got := img.Bounds(); got.Dx() != 640 || got.Dy() != 360 {
				t.Errorf("cover is %dx%d, want 640x360", got.Dx(), got.Dy())
			}
		})
	}
}
