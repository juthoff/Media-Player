// Tests for internal/media's Thumbnailer.ComposePoster, PosterRecipe,
// MaxPosterBytes and ErrPosterTooLarge: a season's poster file, read from the
// library and composed by ffmpeg into one 640x360 JPEG cover (ADR 0043, #75).
//
// Two harnesses, the two the rest of this package already uses. The fake
// ffmpeg of media_test.go and thumbnail_test.go (newFakeExtract) answers every
// scenario about what happens around the run: which paths are refused before a
// process is forked, the size cap, what argv and environment the child gets,
// and how an exit status or an empty stdout is classified. A real ffmpeg,
// through integration_test.go's requireThumbnailer, answers what only a decoder
// can: that the argv composes a cover out of a JPEG or PNG of any shape, and
// that it refuses what is not one. The real-ffmpeg scenarios skip when ffmpeg
// or ffprobe is absent, as every integration scenario in this package does.
//
// Every image fixture is encoded here with image/jpeg and image/png into the
// test's own temporary directory; nothing is read from testdata.
//
// Package media_test: ComposePoster, PosterRecipe, MaxPosterBytes and
// ErrPosterTooLarge are the surface internal/scanner will use, and asserting
// from outside proves it can. posterArgs, which is unexported, is pinned in
// poster_internal_test.go; the entries that are not regular files are in
// poster_unix_test.go.
//
// Scenarios:
//  1. a cover's recipe is its own — checks: PosterRecipe is not empty, and is
//     not ThumbnailRecipe, so a cover's derived image id can never collide with
//     a frame's for the same inputs
//  2. a poster is handed to ffmpeg as a still image and by descriptor only —
//     checks: the recorded argv carries -format_whitelist jpeg_pipe,png_pipe
//     and -codec_whitelist mjpeg,png, -i names /dev/fd/3, no argument
//     contains the root or the poster's name, and ffmpeg's recorded
//     environment is empty
//  3. how a finished run is read — checks: a non-zero exit is an
//     *ExtractError carrying that status; a clean exit with nothing on stdout,
//     or with a PNG rather than a JPEG on it, is ErrNoFrame; output past the
//     image cap is an error; and no bytes come back with any of them
//  4. a poster past the size cap is refused without running ffmpeg, and one
//     exactly at it is not — checks: errors.Is(err, ErrPosterTooLarge) and no
//     recorded argv for MaxPosterBytes+1 bytes; not ErrPosterTooLarge and a
//     recorded argv for exactly MaxPosterBytes
//  5. a path ComposePoster cannot vouch for is refused before ffmpeg runs —
//     checks: an error and no recorded argv for a relative root, a path
//     climbing out of the root, an absolute path and an empty one; and
//     errors.Is(err, fs.ErrNotExist) for a poster that is not there, with
//     neither the root nor the name in its text
//  6. a cancelled caller is reported as cancelled — checks:
//     errors.Is(err, context.Canceled) for a context cancelled before the call
//  7. no error ComposePoster returns names the poster — checks, for every
//     failure in 3 to 6 at once: neither the error's text nor any layer it
//     wraps contains the root or the poster's file name
//  8. a real ffmpeg composes a 640x360 JPEG from a poster of any shape —
//     checks: the JPEG start-of-image marker at the front, that jpeg.Decode
//     reads the whole image, and its bounds are 640x360, for a portrait JPEG,
//     the same picture as a PNG, a landscape JPEG, an odd-sized PNG, a 2x3
//     PNG, a 16x4000 and a 4000x16 strip PNG, a 1x1 PNG, and a 2x3, a 3x2 and
//     a 1x1 JPEG; for each JPEG fixture also that image/jpeg wrote it 4:2:0
//     (luma sampling factors 2x2), the subsampling an odd size strains
//  9. the whole poster is shown, over a filled background rather than black
//     bars — checks: the dominant colour at the top and bottom of the cover's
//     centre column is the poster's top and bottom band, which a crop to 16:9
//     would cut away, and the cover's left edge is not black
//  10. a real ffmpeg refuses whatever is not a JPEG or PNG, whatever its name —
//     checks: an error that is an *ExtractError or ErrNoFrame, no bytes, and
//     neither the root nor the name in its text, for an ffconcat script, an
//     MP4 video and an empty file, each named poster.jpg
//  11. the frame path still refuses a still image — checks: Extract given a
//     JPEG named .mp4 returns an *ExtractError or ErrNoFrame and no bytes
//  13. a colour profile embedded in the poster does not reach the cover
//     (scenario 12 is poster_unix_test.go's) — checks, for a PNG carrying an
//     iCCP chunk and a JPEG carrying an APP2 ICC_PROFILE segment: that ffprobe
//     reports the poster's frame carrying an ICC profile (so the fixture is
//     one ffmpeg reads the profile out of), that a cover comes back, and that
//     it contains neither the bytes ICC_PROFILE nor the profile's marker
//
// Thumbnailer.ComposePortraitPoster and PortraitPosterRecipe: the same poster
// file, composed into a 480x720 portrait for a portrait series card — the
// poster cropped to its largest centred 2:3 region and scaled, nothing added
// around it (#86). Its input rules, limits and errors are ComposePoster's, so
// scenarios 15 to 20 are scenarios 2 to 7 asked of it:
//
//  14. a portrait's recipe is its own — checks: PortraitPosterRecipe is not
//     empty, and differs from PosterRecipe and from ThumbnailRecipe
//  15. a portrait poster is handed to ffmpeg as a still image and by descriptor
//     only — checks: -format_whitelist jpeg_pipe,png_pipe, -codec_whitelist
//     mjpeg,png and -i /dev/fd/3 in the recorded argv, no argument naming the
//     root or the poster, and an empty recorded environment
//  16. how a finished portrait run is read — checks: a non-zero exit is an
//     *ExtractError carrying that status; a clean exit with nothing, or with a
//     PNG, on stdout is ErrNoFrame; output past the image cap is an error; no
//     bytes come back with any of them
//  17. the size cap — checks: errors.Is(err, ErrPosterTooLarge) and no recorded
//     argv for MaxPosterBytes+1 bytes; not ErrPosterTooLarge and a recorded
//     argv for exactly MaxPosterBytes
//  18. a path ComposePortraitPoster cannot vouch for is refused before ffmpeg
//     runs — checks: an error, no bytes and no recorded argv for a relative
//     root, a path climbing out, an absolute path and an empty one; and
//     errors.Is(err, fs.ErrNotExist) for a missing poster, naming neither the
//     root nor the poster
//  19. a cancelled caller is reported as cancelled — checks:
//     errors.Is(err, context.Canceled)
//  20. no error names the poster — checks, for every failure in 16 to 19: no
//     layer of the error contains the root or the file name
//  21. a real ffmpeg makes a 480x720 JPEG of a poster of any shape — checks:
//     the JPEG start-of-image marker, that jpeg.Decode reads it, and its bounds,
//     for a 400x600 JPEG, a 300x500 PNG, a 500x500 JPEG and a 1920x600 JPEG
//  22. nothing is added around the poster — checks: for a solid-coloured poster
//     of a shape other than 2:3 (300x500, 500x500 and 1200x600), that each
//     corner and the centre of the portrait are that colour within JPEG
//     tolerance; and for a 2:3 poster whose left half is one colour and right
//     half another, that the portrait's left edge, top to bottom, is the first
//     and its right edge the second
//  23. a poster of another shape is cropped to its centre, not fitted — checks,
//     for a 1500x500 poster banded left/centre/right and a 300x900 poster
//     banded top/middle/bottom: that the portrait's edges are all the centre
//     band's colour, the side bands cropped away
//  24. a colour profile in the poster does not reach the portrait — checks, for
//     a PNG with an iCCP chunk and a JPEG with an APP2 ICC_PROFILE segment:
//     that ffprobe reports the poster carrying a profile, that a portrait comes
//     back, and that it contains neither ICC_PROFILE nor the profile's marker
//
// The poster self-check (#87): NewThumbnailer proves, once at startup, that
// its ffmpeg can run both poster graphs, and an ffmpeg that cannot is warned
// about once and composes nothing, rather than refusing every poster of every
// scan. A fake ffmpeg (stagePosterCheckFFmpeg) passes the frame argv and
// descriptor checks and answers each poster graph as its row says; one real
// ffmpeg, skipped without one, proves a working build passes:
//
//  25. an ffmpeg that cannot run a poster graph still constructs, says so once,
//     and composes nothing — checks, for an ffmpeg refusing the cover's graph
//     (boxblur) and one refusing only the portrait's (its max(1,…) crop):
//     NewThumbnailer's error (nil) and Thumbnailer (non-nil), ComposesPosters
//     (false), the WARN records logged (exactly one, after construction and
//     still after both compositions), that its msg contains "poster" and an
//     attribute carries ffmpeg's diagnostic line, and, for ComposePoster and
//     ComposePortraitPoster, errors.Is(err, ErrPosterUnavailable), no bytes,
//     and no line added to the fake's invocation log
//  26. an ffmpeg that runs both poster graphs composes as before — checks:
//     NewThumbnailer's error (nil), ComposesPosters (true), no WARN record,
//     that ComposePoster and ComposePortraitPoster return the fake's JPEG with
//     no error, and that the two runs they add to the invocation log are, argv
//     for argv, the cover and portrait runs the self-check made — the check
//     proves the command line a composition runs, not a narrowed one
//  27. SkipArgvSelfCheck skips the poster check too — checks, over the fake
//     refusing the cover's graph: ComposesPosters (true), the invocation log
//     (empty after construction), no WARN record, and that ComposePoster then
//     runs ffmpeg (one invocation) and returns its *ExtractError rather than
//     ErrPosterUnavailable
//  28. this machine's real ffmpeg passes the poster self-check — checks:
//     NewThumbnailer's error (nil), ComposesPosters (true), and that no WARN
//     record's msg contains "poster"
//
// Thumbnailer.ComposeEmbeddedPortrait and EmbeddedPortraitRecipe: a film's own
// cover art, an MP4 covr atom ffprobe reports as a video stream with the
// attached_pic disposition (Info.CoverStreamIndex), composed into the same
// 480x720 portrait a poster file is (#111). The input is the film itself, so
// no MaxPosterBytes applies; everything else around the run is
// ComposePortraitPoster's, and scenarios 30 to 37 ask scenarios 15 to 20 and 25
// of it where they apply:
//
//  29. an embedded portrait's recipe is its own — checks: EmbeddedPortraitRecipe
//     is not empty, and differs from PosterRecipe, PortraitPosterRecipe and
//     ThumbnailRecipe
//  30. the film is handed to ffmpeg by descriptor, its cover stream mapped —
//     checks: the recorded argv's -format_whitelist equals the frame run's
//     (ThumbnailArgsForTest), -codec_whitelist is mjpeg,png, -i is /dev/fd/3
//     and -map is 0:2; no argument names the root or the film; the recorded
//     environment is empty
//  31. how a finished run is read — checks: a non-zero exit is an
//     *ExtractError carrying that status; a clean exit with nothing, or with a
//     PNG, on stdout is ErrNoFrame; output past the image cap is
//     ErrExtractTooLarge; no bytes come back with any of them
//  32. a film larger than MaxPosterBytes is still handed to ffmpeg — checks,
//     for a sparse film of MaxPosterBytes+1 bytes and of one gibibyte: no
//     error, the fake's JPEG returned byte for byte, and a recorded argv
//  33. a path ComposeEmbeddedPortrait cannot vouch for is refused before
//     ffmpeg runs — checks: an error, no bytes and no recorded argv for a
//     relative root, a path climbing out, an absolute path and an empty one;
//     and errors.Is(err, fs.ErrNotExist) for a missing film, naming neither the
//     root nor the film
//  34. a negative stream index is refused before anything is opened or run —
//     checks: an error, no bytes and no recorded argv for a film that is
//     there; and, for a film that is not, an error that does not unwrap to
//     fs.ErrNotExist (the index was refused before the open)
//  35. a cancelled caller is reported as cancelled — checks:
//     errors.Is(err, context.Canceled)
//  36. no error names the film — checks, for every failure in 31, 34 and 35:
//     no layer of the error contains the root or the file name
//  37. the poster self-check decides for the embedded portrait too — checks:
//     after a self-check whose portrait graph was refused, errors.Is(err,
//     ErrPosterUnavailable), no bytes, and no line added to the fake's
//     invocation log; after one that passed, no error, the fake's JPEG, and
//     exactly one line added, carrying -map 0:2
//  38. a real ffmpeg makes a 480x720 JPEG of a film's embedded cover —
//     checks, for embeddedCoverSource's JPEG cover and for a PNG cover, at the
//     index Probe records as Info.CoverStreamIndex: the JPEG start-of-image
//     marker, that jpeg.Decode reads it, its bounds, and that no WARN record
//     was logged by the composition
//  39. the portrait is the cover's picture, not a frame of the film — checks:
//     for a solid colourA cover over a solid colourB feature, the portrait's
//     colour at each of portraitSamples is colourA
//  40. a colour profile in the cover does not reach the portrait — checks, for
//     a JPEG cover with an APP2 ICC_PROFILE segment and a PNG cover with an
//     iCCP chunk: that ffprobe reports the cover file carrying a profile, that
//     the film's bytes contain the cover file's whole (the copy kept the
//     profile), that a portrait comes back, and that it contains neither
//     ICC_PROFILE nor iccMarker
//  41. a stream the decoder allow list does not admit is refused — checks, for
//     Info.VideoStreamIndex (the H.264 feature): an *ExtractError or
//     ErrNoFrame, and no bytes
//  42. an index past the film's last stream is refused — checks: an
//     *ExtractError or ErrNoFrame, and no bytes
//
// Out of scope:
//   - The filter graph's arithmetic beyond scenario 9's colour bands: asserting
//     on pixels past "which band is where" would be asserting on ffmpeg's
//     scaler and its blur.
//   - Which of *ExtractError and ErrNoFrame a real ffmpeg gives for each
//     refused input. Both cost a season its cover and nothing branches on the
//     difference; scenario 3 pins the classification itself against the fake.
//   - A signal, a timeout and a trampoline failure. ComposePoster shares
//     runFFmpeg and ffmpegExit with Extract, whose own scenarios in
//     thumbnail_test.go and thumbnail_internal_test.go cover them; the spec
//     names no poster-specific behaviour for any of them.
//   - That the size is read from the opened descriptor rather than the name.
//     Telling the two apart needs a file swapped between the open and the
//     stat, which openInRoot's own substitution scenarios already cover.
//   - Where the cover is cached and which id it gets: that is the scanner's.
//   - A cover from the same profile-carrying posters with the sidedata filter
//     removed: no exported path runs another argv. That scenario 13 has teeth
//     was established once by hand, running ffmpeg on posterArgs minus that
//     filter: the profile's marker and ICC_PROFILE both came through, for the
//     PNG and for the JPEG alike. Its first check guards the half of that a
//     test can still see, that ffmpeg reads the fixture's profile at all.
//   - A portrait from a poster of a degenerate shape (a 1x1 or a strip a few
//     pixels wide): the spec names portrait, square and landscape posters, and
//     what a 2:3 crop of one pixel should be is not specified.
//   - The scaler's arithmetic in the portrait: scenarios 22 and 23 sample well
//     inside each colour region, never on a boundary the scaler blends.
//   - The poster self-check run once per uid of a RunAs range: switching to
//     another uid needs root, and the per-uid loop (eachChildUID) is shared
//     with the frame checks, whose own tests cover it.
//   - A poster self-check that cannot be staged or that times out: the spec
//     names the refused-graph case only, and the staging and deadline
//     machinery is runDescriptorSelfCheck's, covered in selfcheck_test.go.
//   - A self-check run of the embedded argv: none is planned, since its
//     demuxer, its two decoders and its graph are each proven by an existing
//     check, and one would need a binary MP4 fixture.
//   - The entries that are not regular files, for ComposeEmbeddedPortrait:
//     openInRoot is shared with Extract and ComposePortraitPoster, whose
//     poster_unix_test.go and thumbnail_unix_test.go scenarios cover it.
//   - Which of *ExtractError and ErrNoFrame a real ffmpeg gives in scenarios
//     41 and 42, on scenario 10's reasoning.
package media_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// coverWidth and coverHeight are the size every composed cover has, whatever
// the poster's shape: a landscape 16:9 card (ADR 0036, ADR 0043).
const (
	// coverWidth is the cover's width in pixels.
	coverWidth = 640
	// coverHeight is the cover's height in pixels.
	coverHeight = 360
)

// posterName is the name the fake-ffmpeg scenarios give their poster: the
// series-folder spelling ADR 0043 recognises, distinctive enough that a
// substring match on it cannot pass by accident.
const posterName = "season01-poster.jpg"

// gradient returns a width x height picture whose colour changes across both
// axes, so that an encoder cannot collapse it to a trivial image.
func gradient(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / max(width-1, 1)), G: uint8(y * 255 / max(height-1, 1)), B: 120, A: 255})
		}
	}
	return img
}

// encodeJPEG returns img as JPEG bytes, failing the test on an encoder error.
func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encoding the JPEG fixture: %v", err)
	}
	return buf.Bytes()
}

// encodePNG returns img as PNG bytes, failing the test on an encoder error.
func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding the PNG fixture: %v", err)
	}
	return buf.Bytes()
}

// encodeJPEG420 returns img as JPEG bytes, as encodeJPEG does, and fails the
// test unless the encoder subsampled its chroma 4:2:0 — the layout whose 2x2
// chroma blocks a poster of odd or single-pixel dimensions only partly fills.
// image/jpeg writes every colour image that way; this pins that the fixture
// is what its scenario says, should the encoder ever change.
func encodeJPEG420(t *testing.T, img image.Image) []byte {
	t.Helper()

	data := encodeJPEG(t, img)
	if components, sampling := jpegLumaSampling(t, data); components != 3 || sampling != 0x22 {
		t.Fatalf("image/jpeg wrote %d components with luma sampling %#x, want 3 with 0x22 (4:2:0)", components, sampling)
	}
	return data
}

// jpegLumaSampling walks data's marker segments to the baseline start-of-frame
// and returns its component count and the first component's sampling factors,
// horizontal in the high nibble and vertical in the low: 0x22 for 4:2:0.
func jpegLumaSampling(t *testing.T, data []byte) (components int, sampling byte) {
	t.Helper()

	// Every segment before the frame header is a marker, FF xx, and a
	// big-endian length counting itself; the SOI marker before them has none.
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xFF {
			t.Fatalf("the JPEG fixture has %#x where a marker belongs at offset %d", data[at], at)
		}
		length := int(binary.BigEndian.Uint16(data[at+2:]))
		// SOF0: precision, height, width, then the count and, per component,
		// its id, its sampling factors and its quantisation table.
		if data[at+1] == 0xC0 && at+12 <= len(data) {
			return int(data[at+9]), data[at+11]
		}
		at += 2 + length
	}
	t.Fatal("the JPEG fixture carries no baseline start-of-frame")
	return 0, 0
}

// requireRecordingThumbnailer is requireThumbnailer with a logger that keeps
// what it is told, and returns that record too: ComposePoster logs the first
// line ffmpeg wrote to standard error, so a scenario whose poster is refused
// can say why.
func requireRecordingThumbnailer(t *testing.T) (*media.Thumbnailer, func() string) {
	t.Helper()

	requireTools(t)

	logger, log := recordingLogger()
	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: logger})
	if err != nil {
		t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer: ffmpeg was found on PATH a moment ago", err)
	}
	return thumbnailer, log
}

// oversizedPoster writes a file of exactly size bytes named posterName into a
// fresh temporary directory and returns the directory and the name. Truncate
// rather than a buffer of that size, so a sixteen-mebibyte fixture costs no
// memory and, on a filesystem with sparse files, no disk.
func oversizedPoster(t *testing.T, size int64) (root, rel string) {
	t.Helper()

	root, rel = mediaFile(t, posterName, nil)
	if err := os.Truncate(filepath.Join(root, rel), size); err != nil {
		t.Fatalf("sizing the poster fixture to %d bytes: %v", size, err)
	}
	return root, rel
}

// requireNoPath fails the test when err's text, or the text of any error it
// wraps, contains root or name — the package's rule that no error names a
// file, asserted on every layer as TestExtractErrorsNameNoFile does.
func requireNoPath(t *testing.T, err error, root, name string) {
	t.Helper()

	for wrapped := err; wrapped != nil; wrapped = errors.Unwrap(wrapped) {
		text := wrapped.Error()
		if strings.Contains(text, root) || strings.Contains(text, name) {
			t.Errorf("ComposePoster() error layer %q names the directory %q or the file %q — the "+
				"scanner logs this beside a season and nothing this package returns may disclose the mount",
				text, root, name)
		}
	}
}

// requireRefusal fails the test unless err is one of the two ways a run that
// produced no cover is reported — an *ExtractError for a non-zero exit, or
// ErrNoFrame for a clean one — and no bytes came back with it.
func requireRefusal(t *testing.T, call string, cover []byte, err error) {
	t.Helper()

	_, isExtractErr := errors.AsType[*media.ExtractError](err)
	if !isExtractErr && !errors.Is(err, media.ErrNoFrame) {
		t.Errorf("%s = %v, want an *ExtractError or ErrNoFrame: what ffmpeg cannot read as a still "+
			"image must cost the season its cover and nothing else", call, err)
	}
	if cover != nil {
		t.Errorf("%s returned %d bytes alongside the error, want none — they would be cached as a cover",
			call, len(cover))
	}
}

// TestPosterRecipe covers scenario 1 in the file header.
func TestPosterRecipe(t *testing.T) {
	// Attributes checked: PosterRecipe's value against "" and against
	// ThumbnailRecipe.
	t.Parallel()

	if media.PosterRecipe == "" {
		t.Error("PosterRecipe is empty, want a version string: a cover's id folds it in so that " +
			"changing the composition invalidates every cached cover")
	}
	if media.PosterRecipe == media.ThumbnailRecipe {
		t.Errorf("PosterRecipe = ThumbnailRecipe = %q, want them to differ: the two derive ids the "+
			"same way, so a shared recipe would let a cover and a frame claim one id", media.PosterRecipe)
	}
}

// TestComposePosterArguments covers scenario 2 in the file header.
func TestComposePosterArguments(t *testing.T) {
	// Attributes checked: the values following -format_whitelist,
	// -codec_whitelist and -i in the recorded argv, that no argument contains
	// the root or the poster's name, and the recorded environment.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

	// The return value is not this scenario's: the fake's canned bytes are not a
	// decodable cover, and what ComposePoster makes of them is scenario 3's.
	_, _ = fake.thumbnailer.ComposePoster(t.Context(), root, rel)

	got := fake.arguments(t)
	if got == nil {
		t.Fatal("ffmpeg never ran, want it started for a poster inside the root")
	}
	for _, want := range []struct {
		// flag is the argument whose value is asserted.
		flag string
		// value is what has to follow it.
		value string
		// why is what goes wrong when it does not.
		why string
	}{
		{
			flag:  "-format_whitelist",
			value: "jpeg_pipe,png_pipe",
			why:   "a poster is decoded as a still image and nothing else; the frame run's MP4 family would refuse every poster",
		},
		{
			flag:  "-codec_whitelist",
			value: "mjpeg,png",
			why:   "only the two still-image decoders may touch bytes the household wrote",
		},
		{
			flag:  "-i",
			value: "/dev/fd/3",
			why:   "ffmpeg reads the descriptor this package opened inside the root, never a name",
		},
	} {
		at := slices.Index(got, want.flag)
		if at < 0 || at == len(got)-1 {
			t.Errorf("ffmpeg ran with %v, want %s %s: %s", got, want.flag, want.value, want.why)
			continue
		}
		if got[at+1] != want.value {
			t.Errorf("%s is %q, want %q: %s", want.flag, got[at+1], want.value, want.why)
		}
	}
	for _, arg := range got {
		if strings.Contains(arg, root) || strings.Contains(arg, "season01-poster") {
			t.Errorf("ffmpeg's argv carries %q, want no argument naming the root %q or the poster — "+
				"a name on the command line is a name a substitution can win against", arg, root)
		}
	}
	if env := fake.environment(t); len(env) != 0 {
		t.Errorf("ffmpeg ran with the environment %v, want none — anything here is handed to a "+
			"process decoding bytes a writer on the share chose, the stream-signing key included", env)
	}
}

// TestComposePosterOutcome covers scenario 3 in the file header.
func TestComposePosterOutcome(t *testing.T) {
	t.Parallel()

	// The PNG signature: an image, but not the JPEG getImage serves under a
	// fixed image/jpeg type.
	pngSignature := string([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'})

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run.
		opts fakeOptions
		// check asserts on the error ComposePoster returned.
		check func(t *testing.T, err error)
	}{
		{
			name: "a non-zero exit is ffmpeg refusing the poster",
			opts: fakeOptions{exit: 4},
			check: func(t *testing.T, err error) {
				t.Helper()
				extractErr, ok := errors.AsType[*media.ExtractError](err)
				if !ok {
					t.Fatalf("ComposePoster() = %v, want a *media.ExtractError", err)
				}
				if extractErr.ExitCode != 4 {
					t.Errorf("ExtractError.ExitCode = %d, want 4", extractErr.ExitCode)
				}
			},
		},
		{
			name: "a clean exit that printed nothing is no cover",
			opts: fakeOptions{stdout: ""},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposePoster() = %v, want it to unwrap to ErrNoFrame — a clean exit is "+
						"not proof of an image, and an empty cached cover is never regenerated", err)
				}
			},
		},
		{
			name: "a clean exit that printed a PNG is no cover either",
			opts: fakeOptions{stdout: pngSignature + "IHDR-and-the-rest-of-a-png"},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposePoster() = %v, want it to unwrap to ErrNoFrame — getImage serves "+
						"every cached image as image/jpeg, so only a JPEG may be returned", err)
				}
			},
		},
		{
			name: "output past the image cap is refused",
			opts: fakeOptions{bulkKiB: 3 * 1024},
			check: func(t *testing.T, err error) {
				t.Helper()
				if err == nil {
					t.Error("ComposePoster() = nil for three mebibytes of output, want an error: a " +
						"640x360 JPEG is tens of kilobytes")
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whatever tc.check names on the error, and that
			// no bytes came back with it.
			t.Parallel()

			fake := newFakeExtract(t, tc.opts)
			root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

			cover, err := fake.thumbnailer.ComposePoster(t.Context(), root, rel)
			tc.check(t, err)
			if cover != nil {
				t.Errorf("ComposePoster() returned %d bytes alongside the error, want none", len(cover))
			}
		})
	}
}

// TestComposePosterSizeCap covers scenario 4 in the file header.
func TestComposePosterSizeCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// size is the poster file's length in bytes.
		size int64
		// wantRefused is whether ComposePoster must refuse it unread.
		wantRefused bool
	}{
		{
			name:        "one byte past MaxPosterBytes is refused before ffmpeg runs",
			size:        media.MaxPosterBytes + 1,
			wantRefused: true,
		},
		{
			name:        "exactly MaxPosterBytes is handed to ffmpeg",
			size:        media.MaxPosterBytes,
			wantRefused: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: errors.Is(err, ErrPosterTooLarge) and whether
			// the fake recorded an argv.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			root, rel := oversizedPoster(t, tc.size)

			cover, err := fake.thumbnailer.ComposePoster(t.Context(), root, rel)
			args := fake.arguments(t)

			if tc.wantRefused {
				if !errors.Is(err, media.ErrPosterTooLarge) {
					t.Errorf("ComposePoster() of %d bytes = %v, want it to unwrap to ErrPosterTooLarge", tc.size, err)
				}
				if args != nil {
					t.Errorf("ffmpeg ran with %v, want it never started: the cap exists so that an "+
						"oversized poster costs a stat, not a decode", args)
				}
				if cover != nil {
					t.Errorf("ComposePoster() returned %d bytes alongside the error, want none", len(cover))
				}
				return
			}
			if errors.Is(err, media.ErrPosterTooLarge) {
				t.Errorf("ComposePoster() of exactly MaxPosterBytes = %v, want the cap to admit its own value", err)
			}
			if args == nil {
				t.Error("ffmpeg never ran for a poster of exactly MaxPosterBytes, want it started")
			}
		})
	}
}

// TestComposePosterPath covers scenario 5 in the file header.
func TestComposePosterPath(t *testing.T) {
	t.Parallel()

	t.Run("a path that is not inside an absolute root is refused before ffmpeg runs", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		writeFile(t, filepath.Join(root, posterName), encodeJPEG(t, gradient(20, 30)))

		tests := []struct {
			// name is the subtest's plain-English scenario.
			name string
			// rootPath and relPath are what ComposePoster is called with.
			rootPath, relPath string
		}{
			{name: "a relative library root", rootPath: filepath.Join("library", "Serien"), relPath: posterName},
			{name: "a path climbing out of the root", rootPath: root, relPath: "../" + posterName},
			{name: "a path that is absolute rather than relative", rootPath: root, relPath: filepath.Join(root, posterName)},
			{name: "no path at all, which names the root itself", rootPath: root, relPath: ""},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that an error came back with no bytes, and
				// that the fake recorded no argv.
				t.Parallel()

				fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
				cover, err := fake.thumbnailer.ComposePoster(t.Context(), tc.rootPath, tc.relPath)
				if err == nil {
					t.Fatal("ComposePoster() = nil, want an error for a path outside an absolute library root")
				}
				if cover != nil {
					t.Errorf("ComposePoster() returned %d bytes alongside the error, want none", len(cover))
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffmpeg ran with %v, want it never started — a name the root does not "+
						"contain must not reach a child process", args)
				}
			})
		}
	})

	t.Run("a poster that is not there is reported without naming it", func(t *testing.T) {
		// Attributes checked: errors.Is(err, fs.ErrNotExist), and that the text
		// names neither the root nor the poster.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root := t.TempDir()

		_, err := fake.thumbnailer.ComposePoster(t.Context(), root, "Staffel 01/poster.jpg")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ComposePoster() = %v, want it to unwrap to fs.ErrNotExist: a poster removed "+
				"since the walk saw it is the scanner's to tell from an unreadable one", err)
		}
		requireNoPath(t, err, root, "Staffel 01")
	})
}

// TestComposePosterCancelled covers scenario 6 in the file header.
func TestComposePosterCancelled(t *testing.T) {
	// Attributes checked: errors.Is(err, context.Canceled).
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

	if _, err := fake.thumbnailer.ComposePoster(ctx, root, rel); !errors.Is(err, context.Canceled) {
		t.Errorf("ComposePoster() = %v, want it to unwrap to context.Canceled — a shutdown is not a "+
			"poster ffmpeg refused", err)
	}
}

// TestComposePosterErrorsNameNoFile covers scenario 7 in the file header.
func TestComposePosterErrorsNameNoFile(t *testing.T) {
	t.Parallel()

	// A name nothing else could produce, so a substring match cannot pass by
	// accident.
	const name = "Geheimnisvolle-Staffel-7f3a-poster.jpg"

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run; its stderr is set below.
		opts fakeOptions
		// size, when positive, sizes the poster to that many bytes instead of
		// writing a small JPEG.
		size int64
		// cancelled cancels the context before the call.
		cancelled bool
	}{
		{name: "ffmpeg refused the poster", opts: fakeOptions{exit: 1}},
		{name: "ffmpeg wrote no image", opts: fakeOptions{stdout: ""}},
		{name: "ffmpeg wrote more than the cap allows", opts: fakeOptions{bulkKiB: 3 * 1024}},
		{name: "the poster is past MaxPosterBytes", opts: fakeOptions{stdout: cannedJPEG}, size: media.MaxPosterBytes + 1},
		{name: "the caller cancelled", opts: fakeOptions{stdout: cannedJPEG}, cancelled: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back, and that neither its
			// text nor any layer it wraps contains the root or the file name.
			t.Parallel()

			root, rel := mediaFile(t, name, encodeJPEG(t, gradient(20, 30)))
			if tc.size > 0 {
				if err := os.Truncate(filepath.Join(root, rel), tc.size); err != nil {
					t.Fatalf("sizing the poster fixture: %v", err)
				}
			}
			// What a real ffmpeg prints: its diagnostics name their input, and
			// this is the text that must not come back out.
			opts := tc.opts
			opts.stderr = filepath.Join(root, rel) + ": Invalid data found when processing input\n"
			fake := newFakeExtract(t, opts)

			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			_, err := fake.thumbnailer.ComposePoster(ctx, root, rel)
			if err == nil {
				t.Fatal("ComposePoster() = nil, want an error for this scenario to be about anything")
			}
			requireNoPath(t, err, root, name)
		})
	}
}

// TestIntegrationComposePosterCover covers scenario 8 in the file header.
func TestIntegrationComposePosterCover(t *testing.T) {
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
			name: "a portrait 2:3 JPEG, the usual shape of a poster",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(1000, 1500)) },
		},
		{
			name: "the same portrait picture as a PNG",
			rel:  "season01-poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(1000, 1500)) },
		},
		{
			name: "a landscape JPEG wider than 16:9",
			rel:  "season02-poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(1920, 600)) },
		},
		{
			// Odd in both dimensions: the 4:2:0 JPEG ffmpeg writes refuses an odd
			// size, so the scaled poster has to be rounded before it is laid out.
			name: "an odd-sized PNG",
			rel:  "season-specials-poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(333, 501)) },
		},
		{
			name: "a 2x3 PNG, far smaller than the card",
			rel:  "POSTER.PNG",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(2, 3)) },
		},
		{
			// The background's 16:9 crop of this is 16x9, and the poster itself
			// scales to 2x360 — the narrowest even width there is.
			name: "a 16x4000 strip PNG, far taller than any poster",
			rel:  "poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(16, 4000)) },
		},
		{
			// The poster scales to 640x2, the shallowest even height there is.
			name: "a 4000x16 strip PNG, far wider than any poster",
			rel:  "poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(4000, 16)) },
		},
		{
			name: "a 1x1 PNG",
			rel:  "poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(1, 1)) },
		},
		{
			name: "a 2x3 JPEG, subsampled 4:2:0 at an odd height",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG420(t, gradient(2, 3)) },
		},
		{
			name: "a 3x2 JPEG, subsampled 4:2:0 at an odd width",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG420(t, gradient(3, 2)) },
		},
		{
			name: "a 1x1 JPEG, one pixel in a 4:2:0 block",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG420(t, gradient(1, 1)) },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the start-of-image marker at the front of the
			// returned bytes, that jpeg.Decode reads all of them, and the decoded
			// image's width and height.
			t.Parallel()

			thumbnailer, log := requireRecordingThumbnailer(t)
			root, rel := mediaFile(t, tc.rel, tc.data(t))

			cover, err := thumbnailer.ComposePoster(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("ComposePoster() = %v, want a cover: the poster is a valid image; ffmpeg "+
					"reported: %s", err, log())
			}
			if want := []byte{0xFF, 0xD8, 0xFF}; !bytes.HasPrefix(cover, want) {
				t.Fatalf("ComposePoster() returned %d bytes beginning %x, want the JPEG start-of-image "+
					"marker %x", len(cover), cover[:min(len(cover), 4)], want)
			}
			img, err := jpeg.Decode(bytes.NewReader(cover))
			if err != nil {
				t.Fatalf("decoding the cover: %v — getImage would serve this as image/jpeg", err)
			}
			if got := img.Bounds().Size(); got.X != coverWidth || got.Y != coverHeight {
				t.Errorf("the cover is %dx%d, want %dx%d: every card is 16:9 at this size, whatever "+
					"shape the poster was", got.X, got.Y, coverWidth, coverHeight)
			}
		})
	}
}

// bandedPoster returns a 1000x1500 portrait poster that is red, except for a
// blue band across its top fifth and a green one across its bottom fifth.
//
// The bands are what tell "the whole poster, scaled to fit" from "the poster
// cropped to 16:9": a crop keeps a band of a little over a third of the
// poster's height from its middle, so neither band survives it.
func bandedPoster() *image.RGBA {
	const width, height = 1000, 1500
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		c := color.RGBA{R: 255, A: 255}
		switch {
		case y < height/5:
			c = color.RGBA{B: 255, A: 255}
		case y >= height-height/5:
			c = color.RGBA{G: 255, A: 255}
		}
		for x := range width {
			img.Set(x, y, c)
		}
	}
	return img
}

// dominant names the strongest of a pixel's three channels: "red", "green" or
// "blue".
func dominant(c color.Color) string {
	r, g, b, _ := c.RGBA()
	switch {
	case r >= g && r >= b:
		return "red"
	case g >= b:
		return "green"
	default:
		return "blue"
	}
}

// TestIntegrationComposePosterShowsWholePoster covers scenario 9 in the file
// header.
func TestIntegrationComposePosterShowsWholePoster(t *testing.T) {
	// Attributes checked: the dominant channel of the cover at (320, 20) and at
	// (320, 340), and the brightness of the cover at (10, 180).
	t.Parallel()

	thumbnailer := requireThumbnailer(t)
	root, rel := mediaFile(t, "poster.png", encodePNG(t, bandedPoster()))

	cover, err := thumbnailer.ComposePoster(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("ComposePoster() = %v, want a cover", err)
	}
	img, err := jpeg.Decode(bytes.NewReader(cover))
	if err != nil {
		t.Fatalf("decoding the cover: %v", err)
	}
	if got := img.Bounds().Size(); got.X != coverWidth || got.Y != coverHeight {
		t.Fatalf("the cover is %dx%d, want %dx%d", got.X, got.Y, coverWidth, coverHeight)
	}

	// Scaled to the card's height, the poster's fifths are 72 rows each, so
	// these two samples sit well inside its top and bottom bands.
	if got := dominant(img.At(coverWidth/2, 20)); got != "blue" {
		t.Errorf("the top of the cover's centre is %s, want blue, the poster's top band: the whole "+
			"poster is shown, and a crop to 16:9 would have cut its top away", got)
	}
	if got := dominant(img.At(coverWidth/2, coverHeight-20)); got != "green" {
		t.Errorf("the bottom of the cover's centre is %s, want green, the poster's bottom band", got)
	}

	// Beside the poster is its blurred, enlarged copy — red here, from the
	// middle of the poster — and not black bars.
	r, g, b, _ := img.At(10, coverHeight/2).RGBA()
	if r>>8+g>>8+b>>8 < 60 {
		t.Errorf("the cover's left edge is (%d, %d, %d), want the blurred poster behind it rather "+
			"than black: a letterboxed poster is what the background copy exists to avoid",
			r>>8, g>>8, b>>8)
	}
}

// TestIntegrationComposePosterRefusesNonImages covers scenario 10 in the file
// header.
func TestIntegrationComposePosterRefusesNonImages(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// stage writes the fixture and returns the root and name to compose.
		stage func(t *testing.T) (root, rel string)
	}{
		{
			// A demuxer chosen by content would read this as a concat list and
			// open the file it names. -format_whitelist is what refuses it.
			name: "an ffconcat script named poster.jpg",
			stage: func(t *testing.T) (string, string) {
				return mediaFile(t, "poster.jpg", []byte("ffconcat version 1.0\nfile x\n"))
			},
		},
		{
			// The format the frame run accepts. A poster run that admitted it
			// would be the frame run's attack surface with none of its gates.
			name: "an MP4 video named poster.jpg",
			stage: func(t *testing.T) (string, string) {
				requireEncoder(t, "libx264")
				return encode(t, "poster.jpg", append(h264AAC(), "-f", "mp4")...)
			},
		},
		{
			name: "an empty file named poster.jpg",
			stage: func(t *testing.T) (string, string) {
				return mediaFile(t, "poster.jpg", nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error is an *ExtractError or
			// ErrNoFrame, that no bytes came back, and that neither the root nor
			// the name is in the error's text.
			t.Parallel()

			thumbnailer := requireThumbnailer(t)
			root, rel := tc.stage(t)

			cover, err := thumbnailer.ComposePoster(t.Context(), root, rel)
			requireRefusal(t, "ComposePoster()", cover, err)
			requireNoPath(t, err, root, rel)
		})
	}
}

// TestIntegrationExtractRefusesPosterStill covers scenario 11 in the file
// header.
func TestIntegrationExtractRefusesPosterStill(t *testing.T) {
	// Attributes checked: that Extract's error is an *ExtractError or
	// ErrNoFrame, and that no bytes came back.
	t.Parallel()

	// ADR 0043: the poster run has its own allow list, and the frame run's is
	// unchanged — a still image is refused there as before. A JPEG behind an
	// .mp4 name is the shape that would slip through if the two lists were
	// ever merged.
	thumbnailer := requireThumbnailer(t)
	root, rel := mediaFile(t, "Manitu.mp4", encodeJPEG(t, gradient(1000, 1500)))

	frame, err := thumbnailer.Extract(t.Context(), root, rel, time.Second, 0)
	requireRefusal(t, "Extract()", frame, err)
}

// iccMarker is the run of bytes scenario 13's profile carries: distinctive,
// so finding it in a cover can only mean the poster's profile was copied in,
// and plain ASCII, so it survives uncompressed in a JPEG's APP2 segment.
const iccMarker = "MEDIAPLAYER-ICC-MARKER"

// iccProfile returns a minimally well-formed ICC profile: a 128-byte header
// carrying its own size, the acsp signature and a display RGB class, an empty
// tag table, and iccMarker repeated after it, counted in the size. Well-formed
// rather than arbitrary bytes, so a decoder that one day checks the profile it
// passes on still passes this one, and the scenario keeps its teeth.
func iccProfile() []byte {
	marker := []byte(strings.Repeat(iccMarker, 20))
	profile := make([]byte, 128+4, 128+4+len(marker))
	profile = append(profile, marker...)
	binary.BigEndian.PutUint32(profile[0:4], uint32(len(profile)))
	binary.BigEndian.PutUint32(profile[8:12], 0x04300000)
	copy(profile[12:16], "mntr")
	copy(profile[16:20], "RGB ")
	copy(profile[20:24], "XYZ ")
	copy(profile[36:40], "acsp")
	return profile
}

// withICCPChunk returns the PNG encoded as data with an iCCP chunk carrying
// profile spliced in after IHDR, where the PNG specification places it.
// image/png writes no such chunk of its own.
func withICCPChunk(t *testing.T, data, profile []byte) []byte {
	t.Helper()

	// The 8-byte signature, then IHDR: length, type, 13 bytes, CRC.
	const afterIHDR = 8 + 4 + 4 + 13 + 4
	if !bytes.Equal(data[12:16], []byte("IHDR")) {
		t.Fatalf("the PNG fixture opens with %q, want IHDR", data[12:16])
	}

	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	if _, err := z.Write(profile); err != nil {
		t.Fatalf("compressing the ICC profile: %v", err)
	}
	if err := z.Close(); err != nil {
		t.Fatalf("compressing the ICC profile: %v", err)
	}

	// The profile's name, its terminating NUL, compression method 0 (zlib),
	// and the compressed profile; the CRC covers the type and that data.
	body := slices.Concat([]byte("iCCP"), []byte("poster\x00\x00"), compressed.Bytes())
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)-4))
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(body))
	return slices.Concat(data[:afterIHDR], chunk, data[afterIHDR:])
}

// withAPP2Profile returns the JPEG encoded as data with an APP2 segment
// carrying profile spliced in after the start-of-image marker: the
// ICC_PROFILE signature, chunk 1 of 1, and the profile whole.
func withAPP2Profile(t *testing.T, data, profile []byte) []byte {
	t.Helper()

	if !bytes.HasPrefix(data, []byte{0xFF, 0xD8}) {
		t.Fatalf("the JPEG fixture opens with %x, want the start-of-image marker", data[:2])
	}
	payload := slices.Concat([]byte("ICC_PROFILE\x00\x01\x01"), profile)
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE2}, uint16(len(payload)+2))
	segment = append(segment, payload...)
	return slices.Concat(data[:2], segment, data[2:])
}

// probeSideData returns the side-data types ffprobe reports on the frames it
// decodes from path, one per line. ffprobe runs directly rather than through
// a Prober: what is asked here is about the decoder, not the library.
func probeSideData(t *testing.T, path string) string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error",
		"-show_entries", "frame_side_data=side_data_type", "-of", "default=noprint_wrappers=1", path).Output()
	if err != nil {
		t.Fatalf("ffprobe on the poster fixture: %v", err)
	}
	return string(out)
}

// TestIntegrationComposePosterDropsColourProfile covers scenario 13 in the
// file header.
func TestIntegrationComposePosterDropsColourProfile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// rel is the poster's name inside the root.
		rel string
		// data builds the poster's bytes, profile included.
		data func(t *testing.T) []byte
	}{
		{
			name: "a PNG carrying an iCCP chunk",
			rel:  "poster.png",
			data: func(t *testing.T) []byte {
				return withICCPChunk(t, encodePNG(t, gradient(40, 60)), iccProfile())
			},
		},
		{
			name: "a JPEG carrying an APP2 ICC_PROFILE segment",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte {
				return withAPP2Profile(t, encodeJPEG(t, gradient(40, 60)), iccProfile())
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ffprobe's side-data types for the poster, that
			// a cover came back, and whether it contains the bytes ICC_PROFILE
			// or iccMarker.
			t.Parallel()

			thumbnailer, log := requireRecordingThumbnailer(t)
			root, rel := mediaFile(t, tc.rel, tc.data(t))

			// Without this the scenario could pass by a decoder that never read
			// the profile, with nothing left for the graph to drop.
			if got := probeSideData(t, filepath.Join(root, rel)); !strings.Contains(got, "ICC profile") {
				t.Fatalf("ffprobe reports the poster's side data as %q, want an ICC profile among it: "+
					"the fixture has to carry one ffmpeg reads for its absence in the cover to mean anything", got)
			}

			cover, err := thumbnailer.ComposePoster(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("ComposePoster() = %v, want a cover; ffmpeg reported: %s", err, log())
			}
			for _, leak := range []string{"ICC_PROFILE", iccMarker} {
				if bytes.Contains(cover, []byte(leak)) {
					t.Errorf("the cover contains %q, want none of the poster's profile in it: those are "+
						"bytes the poster's writer chose, in a file getImage serves without a credential", leak)
				}
			}
		})
	}
}

// portraitWidth and portraitHeight are the size every composed portrait has,
// whatever the poster's shape: a 2:3 card, the shape of a poster (#86).
const (
	// portraitWidth is the portrait's width in pixels.
	portraitWidth = 480
	// portraitHeight is the portrait's height in pixels.
	portraitHeight = 720
)

// The colours scenarios 22 and 23 paint their posters in: saturated, far from
// black and from each other, and away from 0 and 255 so the encoder never
// clips them.
var (
	// colourA is the poster's main colour.
	colourA = color.RGBA{R: 200, G: 60, B: 40, A: 255}
	// colourB is the second colour of a two-coloured poster.
	colourB = color.RGBA{R: 30, G: 90, B: 210, A: 255}
	// colourC is the colour of a band a crop is meant to cut away.
	colourC = color.RGBA{R: 40, G: 190, B: 60, A: 255}
)

// colourTolerance is how far, per channel, a decoded portrait pixel may stray
// from the colour painted there: JPEG quantisation and 4:2:0 chroma move a flat
// colour by a few units, and black bars or a neighbouring band are hundreds of
// units away.
const colourTolerance = 30

// paint returns a width x height picture coloured by at, which is asked for
// each pixel.
func paint(width, height int, at func(x, y int) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, at(x, y))
		}
	}
	return img
}

// near reports whether got is within colourTolerance of want on every channel.
func near(got color.Color, want color.RGBA) bool {
	r, g, b, _ := got.RGBA()
	within := func(channel uint32, target uint8) bool {
		diff := int(channel>>8) - int(target)
		return diff >= -colourTolerance && diff <= colourTolerance
	}
	return within(r, want.R) && within(g, want.G) && within(b, want.B)
}

// rgb renders a decoded pixel as its 8-bit channels, for a failure message.
func rgb(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("(%d, %d, %d)", r>>8, g>>8, b>>8)
}

// portraitSamples are the points scenarios 22 and 23 read a portrait at: each
// corner, the middle of each edge and the centre, each a few pixels in from the
// border so a JPEG block edge never decides the answer.
var portraitSamples = []image.Point{
	{X: 4, Y: 4}, {X: portraitWidth - 5, Y: 4},
	{X: 4, Y: portraitHeight - 5}, {X: portraitWidth - 5, Y: portraitHeight - 5},
	{X: 4, Y: portraitHeight / 2}, {X: portraitWidth - 5, Y: portraitHeight / 2},
	{X: portraitWidth / 2, Y: 4}, {X: portraitWidth / 2, Y: portraitHeight - 5},
	{X: portraitWidth / 2, Y: portraitHeight / 2},
}

// composePortrait runs a real ffmpeg's ComposePortraitPoster over data, written
// as rel into a fresh root, and returns the decoded portrait, failing the test
// unless it is a 480x720 JPEG.
func composePortrait(t *testing.T, rel string, data []byte) image.Image {
	t.Helper()

	thumbnailer, log := requireRecordingThumbnailer(t)
	root, rel := mediaFile(t, rel, data)

	portrait, err := thumbnailer.ComposePortraitPoster(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("ComposePortraitPoster() = %v, want a portrait: the poster is a valid image; ffmpeg "+
			"reported: %s", err, log())
	}
	if want := []byte{0xFF, 0xD8, 0xFF}; !bytes.HasPrefix(portrait, want) {
		t.Fatalf("ComposePortraitPoster() returned %d bytes beginning %x, want the JPEG start-of-image "+
			"marker %x", len(portrait), portrait[:min(len(portrait), 4)], want)
	}
	img, err := jpeg.Decode(bytes.NewReader(portrait))
	if err != nil {
		t.Fatalf("decoding the portrait: %v — getImage would serve this as image/jpeg", err)
	}
	if got := img.Bounds().Size(); got.X != portraitWidth || got.Y != portraitHeight {
		t.Fatalf("the portrait is %dx%d, want %dx%d: every portrait card is 2:3 at this size, whatever "+
			"shape the poster was", got.X, got.Y, portraitWidth, portraitHeight)
	}
	return img
}

// TestPortraitPosterRecipe covers scenario 14 in the file header.
func TestPortraitPosterRecipe(t *testing.T) {
	// Attributes checked: PortraitPosterRecipe's value against "", PosterRecipe
	// and ThumbnailRecipe.
	t.Parallel()

	if media.PortraitPosterRecipe == "" {
		t.Error("PortraitPosterRecipe is empty, want a version string a portrait's id folds in")
	}
	for name, other := range map[string]string{
		"PosterRecipe":    media.PosterRecipe,
		"ThumbnailRecipe": media.ThumbnailRecipe,
	} {
		if media.PortraitPosterRecipe == other {
			t.Errorf("PortraitPosterRecipe = %s = %q, want them to differ: a portrait and a cover of one "+
				"poster derive their ids from the same path, size and time, so a shared recipe would give "+
				"them one id and one cached file", name, other)
		}
	}
}

// TestComposePortraitPosterArguments covers scenario 15 in the file header.
func TestComposePortraitPosterArguments(t *testing.T) {
	// Attributes checked: the values following -format_whitelist,
	// -codec_whitelist and -i in the recorded argv, that no argument contains
	// the root or the poster's name, and the recorded environment.
	t.Parallel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

	// The return value is scenario 16's.
	_, _ = fake.thumbnailer.ComposePortraitPoster(t.Context(), root, rel)

	got := fake.arguments(t)
	if got == nil {
		t.Fatal("ffmpeg never ran, want it started for a poster inside the root")
	}
	for flag, value := range map[string]string{
		"-format_whitelist": "jpeg_pipe,png_pipe",
		"-codec_whitelist":  "mjpeg,png",
		"-i":                "/dev/fd/3",
	} {
		at := slices.Index(got, flag)
		if at < 0 || at == len(got)-1 {
			t.Errorf("ffmpeg ran with %v, want %s %s: the portrait run decodes the same untrusted poster "+
				"the cover run does", got, flag, value)
			continue
		}
		if got[at+1] != value {
			t.Errorf("%s is %q, want %q", flag, got[at+1], value)
		}
	}
	for _, arg := range got {
		if strings.Contains(arg, root) || strings.Contains(arg, "season01-poster") {
			t.Errorf("ffmpeg's argv carries %q, want no argument naming the root %q or the poster", arg, root)
		}
	}
	if env := fake.environment(t); len(env) != 0 {
		t.Errorf("ffmpeg ran with the environment %v, want none", env)
	}
}

// TestComposePortraitPosterOutcome covers scenario 16 in the file header.
func TestComposePortraitPosterOutcome(t *testing.T) {
	t.Parallel()

	pngSignature := string([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'})

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run.
		opts fakeOptions
		// check asserts on the error ComposePortraitPoster returned.
		check func(t *testing.T, err error)
	}{
		{
			name: "a non-zero exit is ffmpeg refusing the poster",
			opts: fakeOptions{exit: 4},
			check: func(t *testing.T, err error) {
				t.Helper()
				extractErr, ok := errors.AsType[*media.ExtractError](err)
				if !ok {
					t.Fatalf("ComposePortraitPoster() = %v, want a *media.ExtractError", err)
				}
				if extractErr.ExitCode != 4 {
					t.Errorf("ExtractError.ExitCode = %d, want 4", extractErr.ExitCode)
				}
			},
		},
		{
			name: "a clean exit that printed nothing is no portrait",
			opts: fakeOptions{stdout: ""},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposePortraitPoster() = %v, want it to unwrap to ErrNoFrame", err)
				}
			},
		},
		{
			name: "a clean exit that printed a PNG is no portrait either",
			opts: fakeOptions{stdout: pngSignature + "IHDR-and-the-rest-of-a-png"},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposePortraitPoster() = %v, want it to unwrap to ErrNoFrame — getImage "+
						"serves every cached image as image/jpeg", err)
				}
			},
		},
		{
			name: "output past the image cap is refused",
			opts: fakeOptions{bulkKiB: 3 * 1024},
			check: func(t *testing.T, err error) {
				t.Helper()
				if err == nil {
					t.Error("ComposePortraitPoster() = nil for three mebibytes of output, want an error")
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whatever tc.check names on the error, and that
			// no bytes came back with it.
			t.Parallel()

			fake := newFakeExtract(t, tc.opts)
			root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

			portrait, err := fake.thumbnailer.ComposePortraitPoster(t.Context(), root, rel)
			tc.check(t, err)
			if portrait != nil {
				t.Errorf("ComposePortraitPoster() returned %d bytes alongside the error, want none", len(portrait))
			}
		})
	}
}

// TestComposePortraitPosterSizeCap covers scenario 17 in the file header.
func TestComposePortraitPosterSizeCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// size is the poster file's length in bytes.
		size int64
		// wantRefused is whether ComposePortraitPoster must refuse it unread.
		wantRefused bool
	}{
		{name: "one byte past MaxPosterBytes is refused before ffmpeg runs", size: media.MaxPosterBytes + 1, wantRefused: true},
		{name: "exactly MaxPosterBytes is handed to ffmpeg", size: media.MaxPosterBytes, wantRefused: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: errors.Is(err, ErrPosterTooLarge), the bytes
			// returned, and whether the fake recorded an argv.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			root, rel := oversizedPoster(t, tc.size)

			portrait, err := fake.thumbnailer.ComposePortraitPoster(t.Context(), root, rel)
			args := fake.arguments(t)

			if tc.wantRefused {
				if !errors.Is(err, media.ErrPosterTooLarge) {
					t.Errorf("ComposePortraitPoster() of %d bytes = %v, want it to unwrap to ErrPosterTooLarge", tc.size, err)
				}
				if args != nil {
					t.Errorf("ffmpeg ran with %v, want it never started for an oversized poster", args)
				}
				if portrait != nil {
					t.Errorf("ComposePortraitPoster() returned %d bytes alongside the error, want none", len(portrait))
				}
				return
			}
			if errors.Is(err, media.ErrPosterTooLarge) {
				t.Errorf("ComposePortraitPoster() of exactly MaxPosterBytes = %v, want the cap to admit its own value", err)
			}
			if args == nil {
				t.Error("ffmpeg never ran for a poster of exactly MaxPosterBytes, want it started")
			}
		})
	}
}

// TestComposePortraitPosterPath covers scenario 18 in the file header.
func TestComposePortraitPosterPath(t *testing.T) {
	t.Parallel()

	t.Run("a path that is not inside an absolute root is refused before ffmpeg runs", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		writeFile(t, filepath.Join(root, posterName), encodeJPEG(t, gradient(20, 30)))

		tests := []struct {
			// name is the subtest's plain-English scenario.
			name string
			// rootPath and relPath are what ComposePortraitPoster is called with.
			rootPath, relPath string
		}{
			{name: "a relative library root", rootPath: filepath.Join("library", "Serien"), relPath: posterName},
			{name: "a path climbing out of the root", rootPath: root, relPath: "../" + posterName},
			{name: "a path that is absolute rather than relative", rootPath: root, relPath: filepath.Join(root, posterName)},
			{name: "no path at all, which names the root itself", rootPath: root, relPath: ""},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that an error came back with no bytes, and
				// that the fake recorded no argv.
				t.Parallel()

				fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
				portrait, err := fake.thumbnailer.ComposePortraitPoster(t.Context(), tc.rootPath, tc.relPath)
				if err == nil {
					t.Fatal("ComposePortraitPoster() = nil, want an error for a path outside an absolute library root")
				}
				if portrait != nil {
					t.Errorf("ComposePortraitPoster() returned %d bytes alongside the error, want none", len(portrait))
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffmpeg ran with %v, want it never started", args)
				}
			})
		}
	})

	t.Run("a poster that is not there is reported without naming it", func(t *testing.T) {
		// Attributes checked: errors.Is(err, fs.ErrNotExist), and that the text
		// names neither the root nor the poster.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root := t.TempDir()

		_, err := fake.thumbnailer.ComposePortraitPoster(t.Context(), root, "Staffel 01/poster.jpg")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ComposePortraitPoster() = %v, want it to unwrap to fs.ErrNotExist", err)
		}
		requireNoPath(t, err, root, "Staffel 01")
	})
}

// TestComposePortraitPosterCancelled covers scenario 19 in the file header.
func TestComposePortraitPosterCancelled(t *testing.T) {
	// Attributes checked: errors.Is(err, context.Canceled).
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, posterName, encodeJPEG(t, gradient(20, 30)))

	if _, err := fake.thumbnailer.ComposePortraitPoster(ctx, root, rel); !errors.Is(err, context.Canceled) {
		t.Errorf("ComposePortraitPoster() = %v, want it to unwrap to context.Canceled", err)
	}
}

// TestComposePortraitPosterErrorsNameNoFile covers scenario 20 in the file
// header.
func TestComposePortraitPosterErrorsNameNoFile(t *testing.T) {
	t.Parallel()

	// A name nothing else could produce, so a substring match cannot pass by
	// accident.
	const name = "Geheimnisvolle-Staffel-7f3a-poster.jpg"

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run; its stderr is set below.
		opts fakeOptions
		// size, when positive, sizes the poster to that many bytes.
		size int64
		// cancelled cancels the context before the call.
		cancelled bool
	}{
		{name: "ffmpeg refused the poster", opts: fakeOptions{exit: 1}},
		{name: "ffmpeg wrote no image", opts: fakeOptions{stdout: ""}},
		{name: "ffmpeg wrote more than the cap allows", opts: fakeOptions{bulkKiB: 3 * 1024}},
		{name: "the poster is past MaxPosterBytes", opts: fakeOptions{stdout: cannedJPEG}, size: media.MaxPosterBytes + 1},
		{name: "the caller cancelled", opts: fakeOptions{stdout: cannedJPEG}, cancelled: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back, and that no layer of
			// it contains the root or the file name.
			t.Parallel()

			root, rel := mediaFile(t, name, encodeJPEG(t, gradient(20, 30)))
			if tc.size > 0 {
				if err := os.Truncate(filepath.Join(root, rel), tc.size); err != nil {
					t.Fatalf("sizing the poster fixture: %v", err)
				}
			}
			opts := tc.opts
			opts.stderr = filepath.Join(root, rel) + ": Invalid data found when processing input\n"
			fake := newFakeExtract(t, opts)

			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			_, err := fake.thumbnailer.ComposePortraitPoster(ctx, root, rel)
			if err == nil {
				t.Fatal("ComposePortraitPoster() = nil, want an error for this scenario to be about anything")
			}
			requireNoPath(t, err, root, name)
		})
	}
}

// TestIntegrationComposePortraitPoster covers scenario 21 in the file header.
func TestIntegrationComposePortraitPoster(t *testing.T) {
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
			name: "a 400x600 JPEG, exactly 2:3",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(400, 600)) },
		},
		{
			name: "a 300x500 PNG, taller than 2:3",
			rel:  "season01-poster.png",
			data: func(t *testing.T) []byte { return encodePNG(t, gradient(300, 500)) },
		},
		{
			name: "a 500x500 square JPEG",
			rel:  "folder.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(500, 500)) },
		},
		{
			name: "a 1920x600 landscape JPEG",
			rel:  "cover.jpg",
			data: func(t *testing.T) []byte { return encodeJPEG(t, gradient(1920, 600)) },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the start-of-image marker, that jpeg.Decode
			// reads the portrait, and its width and height (in composePortrait).
			t.Parallel()

			composePortrait(t, tc.rel, tc.data(t))
		})
	}
}

// TestIntegrationComposePortraitPosterAddsNothing covers scenario 22 in the
// file header.
func TestIntegrationComposePortraitPosterAddsNothing(t *testing.T) {
	t.Parallel()

	t.Run("a solid poster of another shape fills the portrait with its own colour", func(t *testing.T) {
		t.Parallel()

		for _, size := range []image.Point{{X: 300, Y: 500}, {X: 500, Y: 500}, {X: 1200, Y: 600}} {
			t.Run(fmt.Sprintf("%dx%d", size.X, size.Y), func(t *testing.T) {
				// Attributes checked: the colour of the portrait at each of
				// portraitSamples.
				t.Parallel()

				// A poster of one colour cannot show a crop, only what was put
				// beside it: a bar, black or any other colour, is not colourA.
				poster := paint(size.X, size.Y, func(_, _ int) color.RGBA { return colourA })
				img := composePortrait(t, "poster.png", encodePNG(t, poster))
				for _, at := range portraitSamples {
					if got := img.At(at.X, at.Y); !near(got, colourA) {
						t.Errorf("the portrait at %v is %s, want the poster's own %s: nothing but the "+
							"poster belongs in a portrait card, and a bar here is the border the "+
							"household saw", at, rgb(got), rgb(colourA))
					}
				}
			})
		}
	})

	t.Run("a 2:3 poster is shown across its whole width", func(t *testing.T) {
		// Attributes checked: the colour of the portrait down its left edge and
		// down its right edge.
		t.Parallel()

		// Left half one colour and right half another: a pillarbox puts black
		// at both edges, and a crop narrower than the poster would still show
		// both colours, but only a portrait of the whole poster has them at
		// the very edges, top to bottom.
		poster := paint(400, 600, func(x, _ int) color.RGBA {
			if x < 200 {
				return colourA
			}
			return colourB
		})
		img := composePortrait(t, "poster.png", encodePNG(t, poster))
		for _, y := range []int{4, portraitHeight / 2, portraitHeight - 5} {
			if got := img.At(4, y); !near(got, colourA) {
				t.Errorf("the portrait's left edge at y=%d is %s, want the poster's left half, %s",
					y, rgb(got), rgb(colourA))
			}
			if got := img.At(portraitWidth-5, y); !near(got, colourB) {
				t.Errorf("the portrait's right edge at y=%d is %s, want the poster's right half, %s",
					y, rgb(got), rgb(colourB))
			}
		}
	})
}

// TestIntegrationComposePortraitPosterCropsToCentre covers scenario 23 in the
// file header.
func TestIntegrationComposePortraitPosterCropsToCentre(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// poster is the banded picture: colourA where its centred 2:3 region
		// lies, colourC in the bands outside it that a crop cuts away.
		poster *image.RGBA
	}{
		{
			// The largest centred 2:3 region of 1500x500 is x 583 to 916, inside
			// the middle third. Fitted instead of cropped, the poster's left and
			// right thirds would reach the portrait's sides.
			name: "a 1500x500 landscape poster banded left, centre and right",
			poster: paint(1500, 500, func(x, _ int) color.RGBA {
				if x >= 500 && x < 1000 {
					return colourA
				}
				return colourC
			}),
		},
		{
			// The largest centred 2:3 region of 300x900 is y 225 to 675, inside
			// rows 200 to 700.
			name: "a 300x900 portrait poster banded top, middle and bottom",
			poster: paint(300, 900, func(_, y int) color.RGBA {
				if y >= 200 && y < 700 {
					return colourA
				}
				return colourC
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the colour of the portrait at each of
			// portraitSamples.
			t.Parallel()

			img := composePortrait(t, "poster.png", encodePNG(t, tc.poster))
			for _, at := range portraitSamples {
				if got := img.At(at.X, at.Y); !near(got, colourA) {
					t.Errorf("the portrait at %v is %s, want the centre band's %s: the portrait is the "+
						"poster's largest centred 2:3 region, so the outer bands are cropped away rather "+
						"than the whole poster fitted in", at, rgb(got), rgb(colourA))
				}
			}
		})
	}
}

// TestIntegrationComposePortraitPosterDropsColourProfile covers scenario 24 in
// the file header.
func TestIntegrationComposePortraitPosterDropsColourProfile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// rel is the poster's name inside the root.
		rel string
		// data builds the poster's bytes, profile included.
		data func(t *testing.T) []byte
	}{
		{
			name: "a PNG carrying an iCCP chunk",
			rel:  "poster.png",
			data: func(t *testing.T) []byte {
				return withICCPChunk(t, encodePNG(t, gradient(40, 60)), iccProfile())
			},
		},
		{
			name: "a JPEG carrying an APP2 ICC_PROFILE segment",
			rel:  "poster.jpg",
			data: func(t *testing.T) []byte {
				return withAPP2Profile(t, encodeJPEG(t, gradient(40, 60)), iccProfile())
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ffprobe's side-data types for the poster, that a
			// portrait came back, and whether it contains the bytes ICC_PROFILE or
			// iccMarker.
			t.Parallel()

			thumbnailer, log := requireRecordingThumbnailer(t)
			root, rel := mediaFile(t, tc.rel, tc.data(t))

			if got := probeSideData(t, filepath.Join(root, rel)); !strings.Contains(got, "ICC profile") {
				t.Fatalf("ffprobe reports the poster's side data as %q, want an ICC profile among it", got)
			}

			portrait, err := thumbnailer.ComposePortraitPoster(t.Context(), root, rel)
			if err != nil {
				t.Fatalf("ComposePortraitPoster() = %v, want a portrait; ffmpeg reported: %s", err, log())
			}
			for _, leak := range []string{"ICC_PROFILE", iccMarker} {
				if bytes.Contains(portrait, []byte(leak)) {
					t.Errorf("the portrait contains %q, want none of the poster's profile in it: bytes the "+
						"poster's writer chose, in a file getImage serves without a credential", leak)
				}
			}
		})
	}
}

// acceptPosterRun is the poster-check fake's answer to a poster graph its
// build can run: the JPEG start-of-image marker on standard output, which is
// all a composition's output is judged by, and a clean exit.
const acceptPosterRun = "\t\tprintf '\\377\\330\\377\\340'\n\t\texit 0\n"

// refusePosterRun returns the poster-check fake's answer to a poster graph its
// build cannot run: diagnostic on standard error, as ffmpeg reports a filter
// it lacks, and exit status 1.
//
// diagnostic goes into a single-quoted sh string unescaped, so it must carry
// no apostrophe; the ones used here do not.
func refusePosterRun(diagnostic string) string {
	return "\t\tprintf '%s\\n' '" + diagnostic + "' >&2\n\t\texit 1\n"
}

// posterCheckFFmpeg is a shell script standing in for an ffmpeg whose build
// may lack what a poster graph needs, together with the log it appends every
// invocation to.
type posterCheckFFmpeg struct {
	// binary is the script, for ThumbnailOptions.Binary.
	binary string
	// invocationsPath is the file the script appends one line to per run, its
	// argv joined by spaces. It does not exist until the first run, which is
	// how a scenario proves the fake never ran.
	invocationsPath string
}

// stagePosterCheckFFmpeg writes the poster-check fake: an ffmpeg that passes
// NewThumbnailer's frame argv check (recognised by lavfi, which only that
// check's synthetic source carries) and its descriptor check (any clean exit
// is accepted there), and answers the cover's graph with cover and the
// portrait's with portrait — each acceptPosterRun or refusePosterRun.
//
// The cover's run is recognised by boxblur and the portrait's by its crop's
// max(1 guard, pieces of posterArgs' and portraitPosterArgs' graphs no other
// argv this package builds carries (poster_internal_test.go pins both graphs).
// Every invocation is logged first, whatever it then answers.
func stagePosterCheckFFmpeg(t *testing.T, cover, portrait string) posterCheckFFmpeg {
	t.Helper()

	dir := t.TempDir()
	fake := posterCheckFFmpeg{
		binary:          filepath.Join(dir, "ffmpeg"),
		invocationsPath: filepath.Join(dir, "invocations.log"),
	}
	script := "#!/bin/sh\n" +
		fmt.Sprintf("printf '%%s\\n' \"$*\" >> '%s'\n", fake.invocationsPath) +
		"for arg in \"$@\"; do\n" +
		"\tif [ \"$arg\" = 'lavfi' ]; then exit 0; fi\n" +
		"done\n" +
		"for arg in \"$@\"; do\n" +
		"\tcase \"$arg\" in\n" +
		"\t*boxblur*)\n" + cover + "\t\t;;\n" +
		"\t*'max(1'*)\n" + portrait + "\t\t;;\n" +
		"\tesac\n" +
		"done\n" +
		"exit 0\n"
	fakeexec.WriteScript(t, fake.binary, []byte(script))
	return fake
}

// invocations returns one line per run of the fake so far, in order, and nil
// when it never ran.
func (f posterCheckFFmpeg) invocations(t *testing.T) []string {
	t.Helper()

	return recordedArguments(t, f.invocationsPath)
}

// recordingJSONLogger returns a logger that writes JSON records, and a
// function decoding every record written so far into one map each, in order.
//
// JSON rather than recordingLogger's text, so that a record's msg and its
// attributes are read as fields: a substring of a text line could match a
// path attribute naming the test's temporary directory, which carries the
// test's own name.
func recordingJSONLogger() (*slog.Logger, func(t *testing.T) []map[string]any) {
	buf := &syncBuffer{}
	read := func(t *testing.T) []map[string]any {
		t.Helper()

		var records []map[string]any
		for line := range strings.Lines(buf.String()) {
			record := map[string]any{}
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("decoding the log record %q: %v", line, err)
			}
			records = append(records, record)
		}
		return records
	}
	return slog.New(slog.NewJSONHandler(buf, nil)), read
}

// warnRecords returns the records among records whose level is WARN.
func warnRecords(records []map[string]any) []map[string]any {
	var warnings []map[string]any
	for _, record := range records {
		if record["level"] == slog.LevelWarn.String() {
			warnings = append(warnings, record)
		}
	}
	return warnings
}

// carriesAttribute reports whether one of record's attributes, apart from
// its time, level and msg, is a string containing want.
func carriesAttribute(record map[string]any, want string) bool {
	for key, value := range record {
		if key == slog.TimeKey || key == slog.LevelKey || key == slog.MessageKey {
			continue
		}
		if text, ok := value.(string); ok && strings.Contains(text, want) {
			return true
		}
	}
	return false
}

// posterComposition is one of the two ways a Thumbnailer composes a poster,
// for the scenarios that ask the same of both.
type posterComposition struct {
	// name is the method's name, for messages.
	name string
	// compose is the method, bound to the Thumbnailer under test.
	compose func(ctx context.Context, rootPath, relPath string) ([]byte, error)
}

// posterCompositionsOf returns thumbnailer's ComposePoster and then its
// ComposePortraitPoster, the order a scan asks for a poster's two pictures in.
func posterCompositionsOf(thumbnailer *media.Thumbnailer) []posterComposition {
	return []posterComposition{
		{name: "ComposePoster", compose: thumbnailer.ComposePoster},
		{name: "ComposePortraitPoster", compose: thumbnailer.ComposePortraitPoster},
	}
}

// TestNewThumbnailerPosterSelfCheck covers scenarios 25 and 26 in the file
// header.
//
// Built with media.NewThumbnailer, never NewThumbnailerForTest: the check is
// what SkipArgvSelfCheck skips.
func TestNewThumbnailerPosterSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("an ffmpeg that cannot run a poster graph warns once and composes nothing", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's plain-English scenario.
			name string
			// cover and portrait are the fake's answers to the two graphs.
			cover, portrait string
			// diagnostic is the line the refused graph prints, which the
			// warning must carry.
			diagnostic string
		}{
			{
				name:       "the cover's graph is refused",
				cover:      refusePosterRun("No such filter: boxblur"),
				portrait:   acceptPosterRun,
				diagnostic: "No such filter: boxblur",
			},
			{
				name:       "only the portrait's graph is refused",
				cover:      acceptPosterRun,
				portrait:   refusePosterRun("Failed to configure input pad on Parsed_crop_0"),
				diagnostic: "Failed to configure input pad on Parsed_crop_0",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: NewThumbnailer's error and Thumbnailer,
				// ComposesPosters, the WARN records (count, msg, the diagnostic
				// attribute) after construction and after both compositions,
				// each composition's error and bytes, and the fake's
				// invocation log across the compositions.
				t.Parallel()

				logger, records := recordingJSONLogger()
				fake := stagePosterCheckFFmpeg(t, tc.cover, tc.portrait)

				thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: fake.binary, Logger: logger})
				if err != nil {
					t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer: an ffmpeg that cannot compose posters "+
						"still grabs every frame, so it is warned about, not refused", err)
				}
				if thumbnailer == nil {
					t.Fatal("NewThumbnailer() returned no Thumbnailer and no error")
				}
				if thumbnailer.ComposesPosters() {
					t.Errorf("ComposesPosters() = true, want false: this ffmpeg refuses a poster graph (%s), "+
						"so every poster of every scan would fail the same way", tc.diagnostic)
				}

				warnings := warnRecords(records(t))
				if len(warnings) != 1 {
					t.Fatalf("NewThumbnailer() logged %d WARN records, want exactly 1 naming the poster "+
						"problem: %v", len(warnings), warnings)
				}
				if msg, _ := warnings[0][slog.MessageKey].(string); !strings.Contains(msg, "poster") {
					t.Errorf("the warning's msg is %q, want it to say the problem is with posters", msg)
				}
				if !carriesAttribute(warnings[0], tc.diagnostic) {
					t.Errorf("the warning %v carries no attribute holding ffmpeg's own line %q — an operator "+
						"needs it to know which filter or decoder the build lacks", warnings[0], tc.diagnostic)
				}

				ran := len(fake.invocations(t))
				root, rel := mediaFile(t, posterName, encodePNG(t, gradient(20, 30)))
				for _, composition := range posterCompositionsOf(thumbnailer) {
					picture, err := composition.compose(t.Context(), root, rel)
					if !errors.Is(err, media.ErrPosterUnavailable) {
						t.Errorf("%s() = %v, want it to unwrap to ErrPosterUnavailable: the startup check "+
							"already found this ffmpeg cannot compose a poster", composition.name, err)
					}
					if picture != nil {
						t.Errorf("%s() returned %d bytes alongside the error, want none", composition.name, len(picture))
					}
				}
				if got := fake.invocations(t); len(got) != ran {
					t.Errorf("ffmpeg ran %d more times for the two compositions, want none — the check said once "+
						"that it cannot compose them: %q", len(got)-ran, got[ran:])
				}
				if warnings := warnRecords(records(t)); len(warnings) != 1 {
					t.Errorf("%d WARN records after both compositions, want still the 1 of startup — said once, "+
						"not once per poster: %v", len(warnings), warnings)
				}
			})
		}
	})

	t.Run("an ffmpeg that runs both poster graphs composes as before", func(t *testing.T) {
		// Attributes checked: NewThumbnailer's error, ComposesPosters, the WARN
		// records, each composition's error and bytes, and the two runs the
		// compositions add to the invocation log against the self-check's own
		// cover and portrait runs.
		t.Parallel()

		logger, records := recordingJSONLogger()
		fake := stagePosterCheckFFmpeg(t, acceptPosterRun, acceptPosterRun)

		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: fake.binary, Logger: logger})
		if err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: the fake runs every argv it is given", err)
		}
		if !thumbnailer.ComposesPosters() {
			t.Error("ComposesPosters() = false, want true: this ffmpeg runs both poster graphs")
		}
		if warnings := warnRecords(records(t)); len(warnings) != 0 {
			t.Errorf("NewThumbnailer() logged %v, want no warning for an ffmpeg that passes every check", warnings)
		}

		constructed := fake.invocations(t)
		checkRun := func(marker string) string {
			t.Helper()
			at := slices.IndexFunc(constructed, func(line string) bool { return strings.Contains(line, marker) })
			if at < 0 {
				t.Fatalf("NewThumbnailer() ran ffmpeg as %q, want a run carrying %q among them — the poster "+
					"self-check runs the graph a composition runs", constructed, marker)
			}
			return constructed[at]
		}
		want := []string{checkRun("boxblur"), checkRun("max(1")}

		root, rel := mediaFile(t, posterName, encodePNG(t, gradient(20, 30)))
		for _, composition := range posterCompositionsOf(thumbnailer) {
			picture, err := composition.compose(t.Context(), root, rel)
			if err != nil {
				t.Errorf("%s() = %v, want the fake's JPEG", composition.name, err)
			}
			if !bytes.HasPrefix(picture, []byte{0xFF, 0xD8, 0xFF}) {
				t.Errorf("%s() returned %q, want the fake's JPEG", composition.name, picture)
			}
		}
		if got := fake.invocations(t)[len(constructed):]; !slices.Equal(got, want) {
			t.Errorf("the compositions ran ffmpeg as\n\t%q\nwant, argv for argv, the self-check's own runs\n\t%q\n"+
				"— a check that ran another command line would prove nothing about this one", got, want)
		}
	})
}

// TestSkipArgvSelfCheckSkipsThePosterCheck covers scenario 27 in the file
// header.
func TestSkipArgvSelfCheckSkipsThePosterCheck(t *testing.T) {
	// Attributes checked: ComposesPosters, the invocation log after
	// construction and after one composition, the WARN records, and
	// ComposePoster's error.
	t.Parallel()

	logger, records := recordingJSONLogger()
	fake := stagePosterCheckFFmpeg(t, refusePosterRun("No such filter: boxblur"), acceptPosterRun)

	thumbnailer, err := media.NewThumbnailerForTest(media.ThumbnailOptions{Binary: fake.binary, Logger: logger})
	if err != nil {
		t.Fatalf("NewThumbnailerForTest() = %v, want a Thumbnailer", err)
	}
	if !thumbnailer.ComposesPosters() {
		t.Error("ComposesPosters() = false, want true: with SkipArgvSelfCheck nothing was checked, and the " +
			"fake-ffmpeg harnesses that set it compose posters through the fake")
	}
	if got := fake.invocations(t); got != nil {
		t.Errorf("NewThumbnailerForTest() ran ffmpeg as %q, want no run: SkipArgvSelfCheck skips every "+
			"construction-time check, the poster one included", got)
	}
	if warnings := warnRecords(records(t)); len(warnings) != 0 {
		t.Errorf("NewThumbnailerForTest() logged %v, want nothing: no check ran to warn about", warnings)
	}

	root, rel := mediaFile(t, posterName, encodePNG(t, gradient(20, 30)))
	_, err = thumbnailer.ComposePoster(t.Context(), root, rel)
	if errors.Is(err, media.ErrPosterUnavailable) {
		t.Errorf("ComposePoster() = %v, want ffmpeg run and its refusal reported: nothing was checked, so "+
			"nothing may be withheld", err)
	}
	if _, ok := errors.AsType[*media.ExtractError](err); !ok {
		t.Errorf("ComposePoster() = %v, want the *ExtractError of the fake's exit 1", err)
	}
	if got := fake.invocations(t); len(got) != 1 {
		t.Errorf("ffmpeg ran %d times for one composition, want 1: %q", len(got), got)
	}
}

// TestIntegrationNewThumbnailerComposesPosters covers scenario 28 in the file
// header.
func TestIntegrationNewThumbnailerComposesPosters(t *testing.T) {
	// Attributes checked: NewThumbnailer's error, ComposesPosters, and the
	// WARN records whose msg contains "poster".
	t.Parallel()

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("skipping: ffmpeg is not on PATH")
	}
	logger, records := recordingJSONLogger()

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: logger})
	if err != nil {
		t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer: ffmpeg is on PATH", err)
	}
	if !thumbnailer.ComposesPosters() {
		t.Errorf("ComposesPosters() = false, want true: this machine's ffmpeg composes posters (the "+
			"integration scenarios above prove it); the log says %v", records(t))
	}
	for _, warning := range warnRecords(records(t)) {
		if msg, _ := warning[slog.MessageKey].(string); strings.Contains(msg, "poster") {
			t.Errorf("NewThumbnailer() warned %v, want no poster warning for a working ffmpeg", warning)
		}
	}
}

// filmName is the name the embedded-portrait scenarios give their film,
// distinctive enough that a substring match on it cannot pass by accident.
const filmName = "Der Schuh des Manitu.m4v"

// embeddedCoverIndex is the cover's stream index the fake-ffmpeg scenarios
// hand ComposeEmbeddedPortrait: where an MP4's covr atom lands behind a
// feature and a sound track, and not 0, so a -map that ignored the parameter
// and named the first stream would show.
const embeddedCoverIndex = 2

// argumentAfter returns the argument following the first occurrence of flag
// in argv, and false when flag is absent or last.
func argumentAfter(argv []string, flag string) (string, bool) {
	at := slices.Index(argv, flag)
	if at < 0 || at == len(argv)-1 {
		return "", false
	}
	return argv[at+1], true
}

// TestEmbeddedPortraitRecipe covers scenario 29 in the file header.
func TestEmbeddedPortraitRecipe(t *testing.T) {
	// Attributes checked: EmbeddedPortraitRecipe's value against "",
	// PosterRecipe, PortraitPosterRecipe and ThumbnailRecipe.
	t.Parallel()

	if media.EmbeddedPortraitRecipe == "" {
		t.Error("EmbeddedPortraitRecipe is empty, want a version string an embedded portrait's id folds in")
	}
	for name, other := range map[string]string{
		"PosterRecipe":         media.PosterRecipe,
		"PortraitPosterRecipe": media.PortraitPosterRecipe,
		"ThumbnailRecipe":      media.ThumbnailRecipe,
	} {
		if media.EmbeddedPortraitRecipe == other {
			t.Errorf("EmbeddedPortraitRecipe = %s = %q, want them to differ: a film's frame and its cover's "+
				"portrait are derived from the same file, so a shared recipe would give them one id and one "+
				"cached file", name, other)
		}
	}
}

// TestComposeEmbeddedPortraitArguments covers scenario 30 in the file header.
func TestComposeEmbeddedPortraitArguments(t *testing.T) {
	// Attributes checked: the values following -format_whitelist,
	// -codec_whitelist, -i and -map in the recorded argv, that no argument
	// contains the root or the film's name, and the recorded environment.
	t.Parallel()

	frameDemuxers, ok := argumentAfter(media.ThumbnailArgsForTest(time.Second, 0), "-format_whitelist")
	if !ok {
		t.Fatal("ThumbnailArgsForTest() carries no -format_whitelist to compare the embedded run's with")
	}

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, filmName, notMP4)

	// The return value is scenario 31's.
	_, _ = fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, embeddedCoverIndex)

	got := fake.arguments(t)
	if got == nil {
		t.Fatal("ffmpeg never ran, want it started for a film inside the root")
	}
	for _, want := range []struct {
		// flag is the argument whose value is asserted.
		flag string
		// value is what has to follow it.
		value string
		// why is what goes wrong when it does not.
		why string
	}{
		{
			flag:  "-format_whitelist",
			value: frameDemuxers,
			why:   "the input is the film, which a frame's run demuxes as an MP4; the still-image demuxers refuse it",
		},
		{
			flag:  "-codec_whitelist",
			value: "mjpeg,png",
			why:   "only the two still-image decoders may run over the cover a writer on the share chose",
		},
		{
			flag:  "-i",
			value: "/dev/fd/3",
			why:   "ffmpeg reads the descriptor this package opened inside the root, never a name",
		},
		{
			flag:  "-map",
			value: "0:" + strconv.Itoa(embeddedCoverIndex),
			why:   "the cover is the stream ffprobe numbered, not the first video stream, which is the feature",
		},
	} {
		value, ok := argumentAfter(got, want.flag)
		if !ok {
			t.Errorf("ffmpeg ran with %v, want %s %s: %s", got, want.flag, want.value, want.why)
			continue
		}
		if value != want.value {
			t.Errorf("%s is %q, want %q: %s", want.flag, value, want.value, want.why)
		}
	}
	for _, arg := range got {
		if strings.Contains(arg, root) || strings.Contains(arg, "Manitu") {
			t.Errorf("ffmpeg's argv carries %q, want no argument naming the root %q or the film", arg, root)
		}
	}
	if env := fake.environment(t); len(env) != 0 {
		t.Errorf("ffmpeg ran with the environment %v, want none", env)
	}
}

// TestComposeEmbeddedPortraitOutcome covers scenario 31 in the file header.
func TestComposeEmbeddedPortraitOutcome(t *testing.T) {
	t.Parallel()

	pngSignature := string([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'})

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run.
		opts fakeOptions
		// check asserts on the error ComposeEmbeddedPortrait returned.
		check func(t *testing.T, err error)
	}{
		{
			name: "a non-zero exit is ffmpeg refusing the cover",
			opts: fakeOptions{exit: 4},
			check: func(t *testing.T, err error) {
				t.Helper()
				extractErr, ok := errors.AsType[*media.ExtractError](err)
				if !ok {
					t.Fatalf("ComposeEmbeddedPortrait() = %v, want a *media.ExtractError", err)
				}
				if extractErr.ExitCode != 4 {
					t.Errorf("ExtractError.ExitCode = %d, want 4", extractErr.ExitCode)
				}
			},
		},
		{
			name: "a clean exit that printed nothing is no portrait",
			opts: fakeOptions{stdout: ""},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposeEmbeddedPortrait() = %v, want it to unwrap to ErrNoFrame — an empty "+
						"cached portrait is never regenerated", err)
				}
			},
		},
		{
			name: "a clean exit that printed a PNG is no portrait either",
			opts: fakeOptions{stdout: pngSignature + "IHDR-and-the-rest-of-a-png"},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrNoFrame) {
					t.Errorf("ComposeEmbeddedPortrait() = %v, want it to unwrap to ErrNoFrame — getImage "+
						"serves every cached image as image/jpeg", err)
				}
			},
		},
		{
			name: "output past the image cap is refused",
			opts: fakeOptions{bulkKiB: 3 * 1024},
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, media.ErrExtractTooLarge) {
					t.Errorf("ComposeEmbeddedPortrait() = %v for three mebibytes of output, want it to "+
						"unwrap to ErrExtractTooLarge: a 480x720 JPEG is tens of kilobytes", err)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whatever tc.check names on the error, and that
			// no bytes came back with it.
			t.Parallel()

			fake := newFakeExtract(t, tc.opts)
			root, rel := mediaFile(t, filmName, notMP4)

			portrait, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, embeddedCoverIndex)
			tc.check(t, err)
			if portrait != nil {
				t.Errorf("ComposeEmbeddedPortrait() returned %d bytes alongside the error, want none", len(portrait))
			}
		})
	}
}

// TestComposeEmbeddedPortraitNoSizeCap covers scenario 32 in the file header.
func TestComposeEmbeddedPortraitNoSizeCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// size is the film's length in bytes, made sparse with Truncate.
		size int64
	}{
		{name: "one byte past MaxPosterBytes", size: media.MaxPosterBytes + 1},
		{name: "a gibibyte, the size of a film", size: 1 << 30},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error, the bytes returned against the
			// fake's, and whether the fake recorded an argv.
			t.Parallel()

			fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
			root, rel := mediaFile(t, filmName, notMP4)
			if err := os.Truncate(filepath.Join(root, rel), tc.size); err != nil {
				t.Fatalf("sizing the film fixture to %d bytes: %v", tc.size, err)
			}

			portrait, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, embeddedCoverIndex)
			if err != nil {
				t.Errorf("ComposeEmbeddedPortrait() of a %d-byte film = %v, want the fake's JPEG: the input is "+
					"the film itself, which MaxPosterBytes was never meant to bound", tc.size, err)
			}
			if !bytes.Equal(portrait, []byte(cannedJPEG)) {
				t.Errorf("ComposeEmbeddedPortrait() returned %q, want the fake's JPEG %q", portrait, cannedJPEG)
			}
			if fake.arguments(t) == nil {
				t.Error("ffmpeg never ran for the film, want it started")
			}
		})
	}
}

// TestComposeEmbeddedPortraitPath covers scenario 33 in the file header.
func TestComposeEmbeddedPortraitPath(t *testing.T) {
	t.Parallel()

	t.Run("a path that is not inside an absolute root is refused before ffmpeg runs", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		writeFile(t, filepath.Join(root, filmName), notMP4)

		tests := []struct {
			// name is the subtest's plain-English scenario.
			name string
			// rootPath and relPath are what ComposeEmbeddedPortrait is called with.
			rootPath, relPath string
		}{
			{name: "a relative library root", rootPath: filepath.Join("library", "Filme"), relPath: filmName},
			{name: "a path climbing out of the root", rootPath: root, relPath: "../" + filmName},
			{name: "a path that is absolute rather than relative", rootPath: root, relPath: filepath.Join(root, filmName)},
			{name: "no path at all, which names the root itself", rootPath: root, relPath: ""},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that an error came back with no bytes, and
				// that the fake recorded no argv.
				t.Parallel()

				fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
				portrait, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), tc.rootPath, tc.relPath, embeddedCoverIndex)
				if err == nil {
					t.Fatal("ComposeEmbeddedPortrait() = nil, want an error for a path outside an absolute library root")
				}
				if portrait != nil {
					t.Errorf("ComposeEmbeddedPortrait() returned %d bytes alongside the error, want none", len(portrait))
				}
				if args := fake.arguments(t); args != nil {
					t.Errorf("ffmpeg ran with %v, want it never started", args)
				}
			})
		}
	})

	t.Run("a film that is not there is reported without naming it", func(t *testing.T) {
		// Attributes checked: errors.Is(err, fs.ErrNotExist), and that the text
		// names neither the root nor the film.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root := t.TempDir()

		_, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, "Komödie/"+filmName, embeddedCoverIndex)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ComposeEmbeddedPortrait() = %v, want it to unwrap to fs.ErrNotExist", err)
		}
		requireNoPath(t, err, root, "Komödie")
	})
}

// TestComposeEmbeddedPortraitNegativeIndex covers scenario 34 in the file
// header.
func TestComposeEmbeddedPortraitNegativeIndex(t *testing.T) {
	t.Parallel()

	t.Run("a film that is there is refused without running ffmpeg", func(t *testing.T) {
		// Attributes checked: that an error came back with no bytes, and that
		// the fake recorded no argv.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root, rel := mediaFile(t, filmName, notMP4)

		portrait, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, -1)
		if err == nil {
			t.Error("ComposeEmbeddedPortrait() with stream index -1 = nil, want an error: no stream has a " +
				"negative index, so a corrupt row would otherwise be retried every scan")
		}
		if portrait != nil {
			t.Errorf("ComposeEmbeddedPortrait() returned %d bytes alongside the error, want none", len(portrait))
		}
		if args := fake.arguments(t); args != nil {
			t.Errorf("ffmpeg ran with %v, want it never started for a stream index no -map can resolve", args)
		}
	})

	t.Run("the index is refused before the film is opened", func(t *testing.T) {
		// Attributes checked: that an error came back, and that it does not
		// unwrap to fs.ErrNotExist.
		t.Parallel()

		fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
		root := t.TempDir()

		_, err := fake.thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, filmName, -1)
		if err == nil {
			t.Fatal("ComposeEmbeddedPortrait() with stream index -1 = nil, want an error")
		}
		if errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ComposeEmbeddedPortrait() with stream index -1 of a missing film = %v, want the index "+
				"refused before the film is opened, as Extract refuses it", err)
		}
	})
}

// TestComposeEmbeddedPortraitCancelled covers scenario 35 in the file header.
func TestComposeEmbeddedPortraitCancelled(t *testing.T) {
	// Attributes checked: errors.Is(err, context.Canceled).
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	fake := newFakeExtract(t, fakeOptions{stdout: cannedJPEG})
	root, rel := mediaFile(t, filmName, notMP4)

	if _, err := fake.thumbnailer.ComposeEmbeddedPortrait(ctx, root, rel, embeddedCoverIndex); !errors.Is(err, context.Canceled) {
		t.Errorf("ComposeEmbeddedPortrait() = %v, want it to unwrap to context.Canceled", err)
	}
}

// TestComposeEmbeddedPortraitErrorsNameNoFile covers scenario 36 in the file
// header.
func TestComposeEmbeddedPortraitErrorsNameNoFile(t *testing.T) {
	t.Parallel()

	// A name nothing else could produce, so a substring match cannot pass by
	// accident.
	const name = "Geheimnisvoller-Film-7f3a.m4v"

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// opts is the fake ffmpeg's canned run; its stderr is set below.
		opts fakeOptions
		// index is the stream index ComposeEmbeddedPortrait is called with.
		index int
		// cancelled cancels the context before the call.
		cancelled bool
	}{
		{name: "ffmpeg refused the cover", opts: fakeOptions{exit: 1}, index: embeddedCoverIndex},
		{name: "ffmpeg wrote no image", opts: fakeOptions{stdout: ""}, index: embeddedCoverIndex},
		{name: "ffmpeg wrote more than the cap allows", opts: fakeOptions{bulkKiB: 3 * 1024}, index: embeddedCoverIndex},
		{name: "the stream index is negative", opts: fakeOptions{stdout: cannedJPEG}, index: -1},
		{name: "the caller cancelled", opts: fakeOptions{stdout: cannedJPEG}, index: embeddedCoverIndex, cancelled: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that an error came back, and that no layer of
			// it contains the root or the file name.
			t.Parallel()

			root, rel := mediaFile(t, name, notMP4)
			opts := tc.opts
			opts.stderr = filepath.Join(root, rel) + ": Invalid data found when processing input\n"
			fake := newFakeExtract(t, opts)

			ctx := t.Context()
			if tc.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			_, err := fake.thumbnailer.ComposeEmbeddedPortrait(ctx, root, rel, tc.index)
			if err == nil {
				t.Fatal("ComposeEmbeddedPortrait() = nil, want an error for this scenario to be about anything")
			}
			requireNoPath(t, err, root, name)
		})
	}
}

// TestComposeEmbeddedPortraitPosterSelfCheck covers scenario 37 in the file
// header.
//
// Built with media.NewThumbnailer, never NewThumbnailerForTest: the check is
// what SkipArgvSelfCheck skips.
func TestComposeEmbeddedPortraitPosterSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("after a failed poster self-check nothing is composed or run", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest's plain-English scenario.
			name string
			// cover and portrait are the fake's answers to the two graphs.
			cover, portrait string
		}{
			{
				name:     "the portrait's graph, the one the embedded run carries, is refused",
				cover:    acceptPosterRun,
				portrait: refusePosterRun("Failed to configure input pad on Parsed_crop_0"),
			},
			{
				name:     "the cover's graph is refused",
				cover:    refusePosterRun("No such filter: boxblur"),
				portrait: acceptPosterRun,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ComposesPosters as a precondition,
				// ComposeEmbeddedPortrait's error and bytes, and the fake's
				// invocation log across the composition.
				t.Parallel()

				fake := stagePosterCheckFFmpeg(t, tc.cover, tc.portrait)
				thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: fake.binary, Logger: discardLogger()})
				if err != nil {
					t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer", err)
				}
				if thumbnailer.ComposesPosters() {
					t.Fatal("ComposesPosters() = true, want false: the fake refused a poster graph at startup")
				}

				ran := len(fake.invocations(t))
				root, rel := mediaFile(t, filmName, notMP4)
				portrait, err := thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, embeddedCoverIndex)
				if !errors.Is(err, media.ErrPosterUnavailable) {
					t.Errorf("ComposeEmbeddedPortrait() = %v, want it to unwrap to ErrPosterUnavailable: the "+
						"embedded run carries the portrait graph the startup check found this ffmpeg cannot run", err)
				}
				if portrait != nil {
					t.Errorf("ComposeEmbeddedPortrait() returned %d bytes alongside the error, want none", len(portrait))
				}
				if got := fake.invocations(t); len(got) != ran {
					t.Errorf("ffmpeg ran %d more times for the composition, want none: %q", len(got)-ran, got[ran:])
				}
			})
		}
	})

	t.Run("after a passing poster self-check the cover is composed", func(t *testing.T) {
		// Attributes checked: ComposeEmbeddedPortrait's error and bytes, and the
		// number of lines it adds to the fake's invocation log and the -map
		// the added line carries.
		t.Parallel()

		fake := stagePosterCheckFFmpeg(t, acceptPosterRun, acceptPosterRun)
		thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Binary: fake.binary, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("NewThumbnailer() = %v, want nil: the fake runs every argv it is given", err)
		}

		ran := len(fake.invocations(t))
		root, rel := mediaFile(t, filmName, notMP4)
		portrait, err := thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, embeddedCoverIndex)
		if err != nil {
			t.Errorf("ComposeEmbeddedPortrait() = %v, want the fake's JPEG", err)
		}
		if !bytes.HasPrefix(portrait, []byte{0xFF, 0xD8, 0xFF}) {
			t.Errorf("ComposeEmbeddedPortrait() returned %q, want the fake's JPEG", portrait)
		}
		got := fake.invocations(t)[ran:]
		if len(got) != 1 {
			t.Fatalf("the composition ran ffmpeg %d times, want once: %q", len(got), got)
		}
		if want := "-map 0:" + strconv.Itoa(embeddedCoverIndex); !strings.Contains(got[0], want) {
			t.Errorf("the composition ran ffmpeg as %q, want it carrying %q", got[0], want)
		}
	})
}

// requireEmbeddedCover probes the film at root/rel with a real ffprobe and
// returns what Probe recorded. It skips the calling test unless a control
// ffprobe run finds exactly one attached picture beside one other video
// stream in the film, on TestIntegrationEmbeddedCoverStream's terms, and fails
// it when Probe then records no cover or no feature index.
func requireEmbeddedCover(t *testing.T, root, rel string) media.Info {
	t.Helper()

	prober := requireTools(t)
	attached, other := 0, 0
	for _, stream := range videoStreams(t, prober.Binary(), filepath.Join(root, rel)) {
		if stream.Disposition.AttachedPic == 1 {
			attached++
		} else {
			other++
		}
	}
	if attached != 1 || other != 1 {
		t.Skipf("skipping: this ffmpeg muxed %d attached pictures and %d other video streams into the "+
			"film, want one of each — without an attached cover there is nothing to compose", attached, other)
	}

	info, err := prober.Probe(t.Context(), root, rel)
	if err != nil {
		t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
	}
	if info.CoverStreamIndex == nil || info.VideoStreamIndex == nil {
		t.Fatalf("Probe() recorded the cover at %s and the feature at %s, want both: the control run found "+
			"one of each", show(info.CoverStreamIndex), show(info.VideoStreamIndex))
	}
	return info
}

// composeEmbeddedPortrait composes the cover Probe records for the film at
// root/rel with a real ffmpeg and returns the portrait's bytes and its
// decoded image. It fails the test unless the result is a 480x720 JPEG, and
// reports an error, without stopping, for any WARN record the composition
// logged: ComposeEmbeddedPortrait logs whatever ffmpeg wrote to standard
// error, so a WARN on success is a line per film per scan in the journal.
func composeEmbeddedPortrait(t *testing.T, root, rel string) ([]byte, image.Image) {
	t.Helper()

	info := requireEmbeddedCover(t, root, rel)

	logger, records := recordingJSONLogger()
	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: logger})
	if err != nil {
		t.Fatalf("NewThumbnailer() = %v, want a Thumbnailer: ffmpeg was found on PATH a moment ago", err)
	}
	constructed := len(warnRecords(records(t)))

	portrait, err := thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, *info.CoverStreamIndex)
	if err != nil {
		t.Fatalf("ComposeEmbeddedPortrait() of stream %d = %v, want a portrait: the film carries a cover; "+
			"the log says %v", *info.CoverStreamIndex, err, records(t))
	}
	if warnings := warnRecords(records(t))[constructed:]; len(warnings) != 0 {
		t.Errorf("ComposeEmbeddedPortrait() succeeded and logged %v, want no WARN record: a composition that "+
			"worked has nothing to warn about, and one line per film per scan buries every real warning", warnings)
	}
	if want := []byte{0xFF, 0xD8, 0xFF}; !bytes.HasPrefix(portrait, want) {
		t.Fatalf("ComposeEmbeddedPortrait() returned %d bytes beginning %x, want the JPEG start-of-image "+
			"marker %x", len(portrait), portrait[:min(len(portrait), 4)], want)
	}
	img, err := jpeg.Decode(bytes.NewReader(portrait))
	if err != nil {
		t.Fatalf("decoding the portrait: %v — getImage would serve this as image/jpeg", err)
	}
	if got := img.Bounds().Size(); got.X != portraitWidth || got.Y != portraitHeight {
		t.Fatalf("the portrait is %dx%d, want %dx%d: a cover's portrait fills the same 2:3 card a poster's does",
			got.X, got.Y, portraitWidth, portraitHeight)
	}
	return portrait, img
}

// stillFile writes data as name into a fresh temporary directory and returns
// its path, for a cover embeddedCoverFilm muxes into a film.
func stillFile(t *testing.T, name string, data []byte) string {
	t.Helper()

	root, rel := mediaFile(t, name, data)
	return filepath.Join(root, rel)
}

// TestIntegrationComposeEmbeddedPortrait covers scenario 38 in the file
// header.
func TestIntegrationComposeEmbeddedPortrait(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// film encodes the film and returns it in encode's two parts.
		film func(t *testing.T) (root, rel string)
	}{
		{
			name: "a JPEG cover, as embeddedCoverSource attaches it",
			film: func(t *testing.T) (string, string) {
				requireEncoder(t, "mjpeg")
				return embeddedCoverSource(t)
			},
		},
		{
			name: "a PNG cover",
			film: func(t *testing.T) (string, string) {
				cover := stillFile(t, "cover.png", encodePNG(t, gradient(64, 96)))
				return embeddedCoverFilm(t, cover, videoSource)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the start-of-image marker, that jpeg.Decode
			// reads the portrait, its width and height, and the WARN records the
			// composition logged (in composeEmbeddedPortrait).
			t.Parallel()

			requireTools(t)
			requireEncoder(t, "libx264")
			root, rel := tc.film(t)

			composeEmbeddedPortrait(t, root, rel)
		})
	}
}

// TestIntegrationComposeEmbeddedPortraitIsTheCover covers scenario 39 in the
// file header.
func TestIntegrationComposeEmbeddedPortraitIsTheCover(t *testing.T) {
	// Attributes checked: the colour of the portrait at each of
	// portraitSamples.
	t.Parallel()

	requireTools(t)
	requireEncoder(t, "libx264")

	// A solid colourA cover over a solid colourB feature: a portrait of any
	// frame of the film is colourB throughout, and of the cover colourA.
	cover := stillFile(t, "cover.jpg", encodeJPEG(t, paint(64, 96, func(_, _ int) color.RGBA { return colourA })))
	feature := []string{"-f", "lavfi", "-i", fmt.Sprintf("color=c=0x%02X%02X%02X:size=320x240:rate=15:duration=1",
		colourB.R, colourB.G, colourB.B)}
	root, rel := embeddedCoverFilm(t, cover, feature)

	_, img := composeEmbeddedPortrait(t, root, rel)
	for _, at := range portraitSamples {
		if got := img.At(at.X, at.Y); !near(got, colourA) {
			t.Errorf("the portrait at %v is %s, want the cover's %s: the feature is %s, so this is a frame "+
				"of the film rather than its cover art", at, rgb(got), rgb(colourA), rgb(colourB))
		}
	}
}

// TestIntegrationComposeEmbeddedPortraitDropsColourProfile covers scenario 40
// in the file header.
func TestIntegrationComposeEmbeddedPortraitDropsColourProfile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// cover is the still's name, which tells the muxer its format.
		cover string
		// data builds the still's bytes, profile included.
		data func(t *testing.T) []byte
	}{
		{
			name:  "a JPEG cover carrying an APP2 ICC_PROFILE segment",
			cover: "cover.jpg",
			data: func(t *testing.T) []byte {
				return withAPP2Profile(t, encodeJPEG(t, gradient(64, 96)), iccProfile())
			},
		},
		{
			name:  "a PNG cover carrying an iCCP chunk",
			cover: "cover.png",
			data: func(t *testing.T) []byte {
				return withICCPChunk(t, encodePNG(t, gradient(64, 96)), iccProfile())
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ffprobe's side-data types for the cover file,
			// whether the film's bytes contain iccMarker, that a portrait came
			// back, and whether it contains the bytes ICC_PROFILE or iccMarker.
			t.Parallel()

			requireTools(t)
			requireEncoder(t, "libx264")

			still := tc.data(t)
			cover := stillFile(t, tc.cover, still)
			if got := probeSideData(t, cover); !strings.Contains(got, "ICC profile") {
				t.Fatalf("ffprobe reports the cover's side data as %q, want an ICC profile among it", got)
			}
			root, rel := embeddedCoverFilm(t, cover, videoSource)
			film, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("reading the film back: %v", err)
			}
			// The whole still rather than iccMarker: an iCCP chunk carries its
			// profile compressed, so the marker is in the film only as the
			// cover's own bytes are.
			if !bytes.Contains(film, still) {
				t.Fatal("the film carries no verbatim copy of the cover, want the stream copy to have kept " +
					"its bytes, profile included: without it there is nothing for the graph to drop")
			}

			portrait, _ := composeEmbeddedPortrait(t, root, rel)
			for _, leak := range []string{"ICC_PROFILE", iccMarker} {
				if bytes.Contains(portrait, []byte(leak)) {
					t.Errorf("the portrait contains %q, want none of the cover's profile in it: bytes the "+
						"file's writer chose, in a file getImage serves without a credential", leak)
				}
			}
		})
	}
}

// TestIntegrationComposeEmbeddedPortraitRefusesOtherStreams covers scenarios
// 41 and 42 in the file header.
func TestIntegrationComposeEmbeddedPortraitRefusesOtherStreams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// index picks the stream to map out of what Probe recorded.
		index func(info media.Info) int
	}{
		{
			// Scenario 41: the H.264 decoder is not on the allow list.
			name:  "the feature's own stream",
			index: func(info media.Info) int { return *info.VideoStreamIndex },
		},
		{
			// Scenario 42: the film has three streams.
			name:  "an index past the film's last stream",
			index: func(media.Info) int { return 99 },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error is an *ExtractError or
			// ErrNoFrame, and that no bytes came back.
			t.Parallel()

			requireTools(t)
			requireEncoder(t, "libx264")
			requireEncoder(t, "mjpeg")
			root, rel := embeddedCoverSource(t)
			info := requireEmbeddedCover(t, root, rel)

			thumbnailer, log := requireRecordingThumbnailer(t)
			index := tc.index(info)
			portrait, err := thumbnailer.ComposeEmbeddedPortrait(t.Context(), root, rel, index)
			t.Logf("ComposeEmbeddedPortrait(stream %d) = %v; ffmpeg reported: %s", index, err, log())
			requireRefusal(t, "ComposeEmbeddedPortrait()", portrait, err)
		})
	}
}
