// The measurement harness ProbeMemoryLimit and ExtractMemoryLimit were
// derived from (#216). It is not a test of this package's behaviour and
// asserts nothing about it: it reports, through t.Logf, what the ffmpeg build
// it runs against needs under RLIMIT_AS, so that the two constants can be
// re-derived whenever that build changes (deploy/addon/README.md, "The ffmpeg
// build").
//
// It is skipped unless MEDIAPLAYER_MEASURE_MEMORY_CEILING=1, on linux, with
// ffprobe and ffmpeg on PATH: RLIMIT_AS enforces nowhere else, and the sweep
// takes minutes, not the seconds a suite run is allowed. Run it inside the
// add-on image itself, so the libraries it measures are the ones the add-on
// ships:
//
//	env GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server test -c -o <dir>/media.test ./internal/media/
//	docker run --rm --cpuset-cpus 0-3 --entrypoint <dir>/media.test -e MEDIAPLAYER_MEASURE_MEMORY_CEILING=1 \
//	    -v <dir>:<dir> mediaplayer-addon:dev -test.run MeasureMemoryCeiling -test.v -test.timeout 30m
//
// What it reports:
//  1. the floor: the smallest ceiling under which New and NewThumbnailer, whose
//     construction self-checks (#329) start the real binary, still succeed —
//     the shared-library loading cost, before any file is read
//  2. per fixture, the smallest ceiling under which Probe and Extract succeed,
//     and how each behaves at a fixed ladder of ceilings
//  3. per fixture, the peak resident set unbounded of ffprobe — the figure
//     #212 reported (~1.4 GB for its 64-track file) — and of the ffmpeg
//     extraction Extract runs (#742), so the address-space ceilings have a
//     resident-size figure beside them against the Pi's one gigabyte; and, for
//     a fixture with a text subtitle stream, of the ffmpeg WebVTT conversion of
//     that stream (#951)
//
// The fixtures: a realistic film (1080p H.264, eight AAC tracks, eight
// mov_text subtitles); #212's aggregate attack three ways — one 4K stream
// stream-copied sixty-four times, and sixty-four separately encoded 4K streams
// muxed together, at two frames each and at twenty-four (maxProbeStreams
// admits exactly sixty-four); and the costliest single pictures
// DecodableGeometry still sends to Extract, HEVC at the full 8-bit budget and
// at the halved 10-bit one.
package media_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
)

// measureCeilingEnv is the variable that opts a run into the measurement.
const measureCeilingEnv = "MEDIAPLAYER_MEASURE_MEMORY_CEILING"

// measureStep is the resolution of every ceiling search: fine enough that the
// result is not dominated by rounding, coarse enough that a search over two
// gibibytes takes at most nine runs.
const measureStep = 8 << 20

// measureMax is the highest ceiling a search tries. A requirement above it is
// reported as "above", not searched further — no ceiling that large could be
// shipped on a one-gigabyte Pi anyway.
const measureMax = 2 << 30

// measureLadder is the fixed set of ceilings every fixture is swept across, in
// mebibytes, so that runs against different builds compare row for row.
var measureLadder = []uint64{256, 320, 384, 448, 512, 640, 768, 1024}

// measureFixture is one file the sweep probes and extracts from.
type measureFixture struct {
	// name says which fixture a reported line is about.
	name string
	// root and rel locate the file, in the two parts Probe and Extract take.
	root, rel string
	// subtitleMap is the -map spec of a text subtitle stream whose WebVTT
	// conversion is measured too, or "" when the fixture carries none.
	subtitleMap string
}

// TestMeasureMemoryCeiling runs the measurement. See the file comment.
func TestMeasureMemoryCeiling(t *testing.T) {
	if os.Getenv(measureCeilingEnv) != "1" {
		t.Skipf("skipping: set %s=1 to measure the RLIMIT_AS ceilings of this ffmpeg build", measureCeilingEnv)
	}
	realffmpeg.RequireLinuxX264(t)
	skipIfRaceBuild(t)

	probeFloor := searchCeiling(func(limit uint64) bool {
		_, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: limit})
		return err == nil
	})
	extractFloor := searchCeiling(func(limit uint64) bool {
		_, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: limit})
		return err == nil
	})
	// probeArgs sets no -threads, so ffprobe sizes its decoder threads by the
	// cores it may run on; a report is only comparable with another taken on
	// the same count. Pin a run to the Pi's four with docker's --cpuset-cpus.
	t.Logf("floor on %d cores: ffprobe starts under %s, ffmpeg under %s",
		runtime.NumCPU(), mib(probeFloor), mib(extractFloor))
	t.Logf("shipped: ProbeMemoryLimit %s, ExtractMemoryLimit %s",
		mib(media.ProbeMemoryLimit), mib(media.ExtractMemoryLimit))

	fixtures := []measureFixture{
		realisticFixture(t), longFilmFixture(t), attachmentsFixture(t), streamCopiedAttack(t),
		distinctlyEncodedAttack(t, 2), distinctlyEncodedAttack(t, 24),
	}
	for _, hevc := range []struct {
		// name says which fixture a reported line is about.
		name string
		// width and height are the encoded frame's geometry.
		width, height int
		// pixFmt is the pixel format libx265 is asked to write.
		pixFmt string
	}{
		{name: "HEVC 8-bit 4096x2160", width: 4096, height: 2160, pixFmt: "yuv420p"},
		// DecodableGeometry halves the pixel budget for a two-byte sample:
		// 4,423,680 pixels, and this is close to the largest 16:9 frame,
		// even in both dimensions as 4:2:0 needs, inside it.
		{name: "HEVC 10-bit 2784x1566", width: 2784, height: 1566, pixFmt: "yuv420p10le"},
	} {
		if fixture, ok := hevcFixture(t, hevc.name, hevc.width, hevc.height, hevc.pixFmt); ok {
			fixtures = append(fixtures, fixture)
		}
	}
	for _, fixture := range fixtures {
		measureFixtureCeilings(t, fixture)
	}
}

// measureFixtureCeilings reports one fixture's unbounded peak, its smallest
// passing ceilings and its outcome at every rung of measureLadder.
func measureFixtureCeilings(t *testing.T, fixture measureFixture) {
	t.Helper()

	t.Logf("%s: unbounded peak RSS ffprobe %s, ffmpeg extraction %s; Probe unbounded: %s; Extract unbounded: %s",
		fixture.name,
		peakChildRSS(t, "ffprobe", media.ProbeArgsForTest(), fixture),
		peakChildRSS(t, "ffmpeg", media.ThumbnailArgsForTest(500*time.Millisecond, defaultStreamIndex), fixture),
		outcome(probeUnder(t, fixture, 0)), outcome(extractUnder(t, fixture, 0)))
	if fixture.subtitleMap != "" {
		t.Logf("%s: unbounded peak RSS ffmpeg WebVTT conversion of %s %s", fixture.name, fixture.subtitleMap,
			peakChildRSS(t, "ffmpeg", media.WebVTTArgsForTest(fixture.subtitleMap), fixture))
	}

	probeNeeds := searchCeiling(func(limit uint64) bool { return probeUnder(t, fixture, limit) == nil })
	extractNeeds := searchCeiling(func(limit uint64) bool { return extractUnder(t, fixture, limit) == nil })
	t.Logf("%s: Probe needs %s, Extract needs %s", fixture.name, mib(probeNeeds), mib(extractNeeds))

	for _, rung := range measureLadder {
		limit := rung << 20
		t.Logf("%s @ %4d MiB: Probe %s; Extract %s", fixture.name, rung,
			outcome(probeUnder(t, fixture, limit)), outcome(extractUnder(t, fixture, limit)))
	}
}

// searchCeiling returns the smallest multiple of measureStep up to measureMax
// for which ok holds, or 0 when it holds for none. It assumes ok is monotonic
// in the limit — more address space never makes a run fail that passed with
// less. That holds for the start-up floor and on the add-on's ffmpeg 5.1, but
// not near Ubuntu 24.04's 6.1 extraction edge, where a run can pass at one
// ceiling and fail at a higher one; there the search returns some boundary
// rather than the smallest passing ceiling, and measureLadder's fixed rungs
// are the authority.
func searchCeiling(ok func(limit uint64) bool) uint64 {
	if !ok(measureMax) {
		return 0
	}
	low, high := uint64(0), uint64(measureMax/measureStep)
	for high-low > 1 {
		mid := (low + high) / 2
		if ok(mid * measureStep) {
			high = mid
		} else {
			low = mid
		}
	}
	return high * measureStep
}

// probeUnder probes fixture with a Prober built for limit, 0 meaning no
// trampoline at all. A construction failure counts as the probe's own: under
// that ceiling, no probe of anything would run.
func probeUnder(t *testing.T, fixture measureFixture, limit uint64) error {
	t.Helper()

	prober, err := media.New(media.Options{Logger: discardLogger(), MemoryLimit: limit})
	if err != nil {
		return err
	}
	_, err = prober.Probe(t.Context(), fixture.root, fixture.rel)
	return err
}

// extractUnder is probeUnder for one frame of the fixture's first stream,
// half a second in — inside every fixture, the shortest of which is one second
// long.
func extractUnder(t *testing.T, fixture measureFixture, limit uint64) error {
	t.Helper()

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{Logger: discardLogger(), MemoryLimit: limit})
	if err != nil {
		return err
	}
	_, err = thumbnailer.Extract(t.Context(), fixture.root, fixture.rel, 500*time.Millisecond, defaultStreamIndex)
	return err
}

// measureDescriptorOperand is the input operand ProbeArgsForTest and
// ThumbnailArgsForTest name, which withOperand swaps for a fixture's path.
const measureDescriptorOperand = "/dev/fd/3"

// withOperand returns a copy of argv with its one measureDescriptorOperand
// replaced by path, leaving argv itself untouched. It refuses an argv naming
// the descriptor zero times or more than once: either means the argv builders
// changed shape, and running it anyway would report the peak of a run that
// failed to open its input rather than of the real one.
func withOperand(argv []string, path string) ([]string, error) {
	if n := countOf(argv, measureDescriptorOperand); n != 1 {
		return nil, fmt.Errorf("argv names %s %d times, want exactly once: %q", measureDescriptorOperand, n, argv)
	}
	out := slices.Clone(argv)
	out[slices.Index(out, measureDescriptorOperand)] = path
	return out, nil
}

// peakChildRSS runs binary with argv unbounded, its descriptor operand pointed at
// the fixture's path, and returns the peak resident set the kernel reports
// for it. Resident, not virtual: it is the figure #212 measured, and what the
// Pi's physical memory pays. Standard output is discarded — the extraction
// argv writes its frame there.
func peakChildRSS(t *testing.T, binary string, argv []string, fixture measureFixture) string {
	t.Helper()

	argv, err := withOperand(argv, filepath.Join(fixture.root, fixture.rel))
	if err != nil {
		return fmt.Sprintf("n/a (%v)", err)
	}
	cmd := exec.CommandContext(t.Context(), binary, argv...)
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		return fmt.Sprintf("n/a (%v)", err)
	}
	usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok {
		return "n/a (no rusage)"
	}
	// Linux reports ru_maxrss in kibibytes.
	return mib(uint64(usage.Maxrss) << 10)
}

// outcome renders a run's result for the report: "ok", or why it failed,
// classified by the error types this package returns.
func outcome(err error) string {
	var probeErr *media.ProbeError
	var extractErr *media.ExtractError
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, media.ErrProbeMemoryCeilingUnusable), errors.Is(err, media.ErrExtractMemoryCeilingUnusable):
		return "cannot start"
	case errors.As(err, &probeErr):
		return fmt.Sprintf("refused (exit %d, %q)", probeErr.ExitCode, probeErr.Message)
	case errors.As(err, &extractErr):
		return fmt.Sprintf("refused (exit %d)", extractErr.ExitCode)
	default:
		return "error: " + err.Error()
	}
}

// mib renders a byte count in mebibytes, and 0 as "above" the search range.
func mib(bytes uint64) string {
	if bytes == 0 {
		return fmt.Sprintf("more than %d MiB", measureMax>>20)
	}
	return fmt.Sprintf("%d MiB", bytes>>20)
}

// realisticFixture is a film as a household's library holds one: a 1080p
// H.264 video, eight AAC tracks and eight mov_text subtitles.
func realisticFixture(t *testing.T) measureFixture {
	t.Helper()

	srt := filepath.Join(t.TempDir(), "Untertitel.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:01,500\nHallo\n"), 0o600); err != nil {
		t.Fatalf("writing the subtitle source = %v", err)
	}
	args := []string{
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-i", srt,
		"-map", "0:v",
	}
	for range 8 {
		args = append(args, "-map", "1:a")
	}
	for range 8 {
		args = append(args, "-map", "2:s")
	}
	args = append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-c:s", "mov_text")
	root, rel := encode(t, "Spielfilm.mp4", args...)
	// The first of the eight mov_text tracks; the conversion maps one at a time.
	return measureFixture{name: "realistic", root: root, rel: rel, subtitleMap: "0:s:0"}
}

// longFilmFixture is a three-hour film with eight audio tracks. Its cost is
// not in any picture but in the header: the mov demuxer builds an index entry
// for every sample of every track while it opens the file, a few million
// here, before anything is decoded. The picture is tiny and the audio cheap,
// since what the index costs depends on the sample count alone; a one-minute
// base is encoded once and looped into three hours without re-encoding.
func longFilmFixture(t *testing.T) measureFixture {
	t.Helper()

	args := []string{
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=24:duration=60",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=60",
		"-map", "0:v",
	}
	for range 8 {
		args = append(args, "-map", "1:a")
	}
	args = append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "16k")
	baseRoot, baseRel := encode(t, "Basis.mp4", args...)

	root, rel := encode(t, "Langfilm.mp4",
		"-stream_loop", "179", "-i", filepath.Join(baseRoot, baseRel), "-map", "0", "-c", "copy")
	return measureFixture{name: "long film, 3 h, 8 audio", root: root, rel: rel}
}

// attachmentsFixture is realffmpeg.EncodeFontsMatroska's film: a Matroska
// carrying fifty mebibytes of attached fonts, which the matroska demuxer reads
// into memory while it opens the file. Extract refuses Matroska outright
// (thumbnailArgs' whitelist is the MP4 family), so only this fixture's Probe
// figures mean anything.
func attachmentsFixture(t *testing.T) measureFixture {
	t.Helper()

	const rel = "Schriften.mkv"
	root := t.TempDir()
	realffmpeg.EncodeFontsMatroska(t, filepath.Join(root, rel))
	return measureFixture{name: "matroska, 50 MiB attachments", root: root, rel: rel}
}

// fourKSource returns the arguments for a one-second 4K source of frames
// frames, whose picture hue shifts with seed so that no two seeds encode to
// the same bitstream.
func fourKSource(seed, frames int) []string {
	return []string{"-f", "lavfi", "-i",
		fmt.Sprintf("testsrc2=size=3840x2160:rate=%d:duration=1,hue=h=%d", frames, seed*5)}
}

// encodeFourK encodes one 4K stream from fourKSource and returns its path.
func encodeFourK(t *testing.T, seed, frames int) string {
	t.Helper()

	args := append(fourKSource(seed, frames),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-threads", "1")
	root, rel := encode(t, fmt.Sprintf("Quelle%02d-%d.mp4", seed, frames), args...)
	return filepath.Join(root, rel)
}

// hevcFixture encodes one HEVC stream of the given geometry and pixel format,
// two frames long, and reports whether it could. A build without libx265, or
// one that cannot write the pixel format, skips this fixture alone rather
// than the whole run. The verdict DecodableGeometry gives the geometry is
// reported with it: only a fixture the scanner would send to Extract at all
// says anything about what Extract's ceiling must admit.
func hevcFixture(t *testing.T, name string, width, height int, pixFmt string) (measureFixture, bool) {
	t.Helper()

	args := []string{
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=2:duration=1", width, height),
		"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", pixFmt, "-tag:v", "hvc1",
	}
	root, rel, err := mux(t, fmt.Sprintf("HEVC-%dx%d-%s.mp4", width, height, pixFmt), args...)
	if err != nil {
		t.Logf("%s: skipped, %v", name, err)
		return measureFixture{}, false
	}
	t.Logf("%s: DecodableGeometry admits it: %t", name, media.DecodableGeometry(&width, &height, &pixFmt, nil))
	return measureFixture{name: name, root: root, rel: rel}, true
}

// streamCopiedAttack is one 4K stream copied into sixty-four tracks of one
// file: sixty-four streams, one bitstream of two frames.
func streamCopiedAttack(t *testing.T) measureFixture {
	t.Helper()

	args := []string{"-i", encodeFourK(t, 0, 2)}
	for range 64 {
		args = append(args, "-map", "0:v")
	}
	root, rel := encode(t, "Kopiert.mp4", append(args, "-c", "copy")...)
	return measureFixture{name: "attack, stream-copied", root: root, rel: rel}
}

// distinctlyEncodedAttack is sixty-four separately encoded 4K streams of
// frames frames each, muxed into one file without re-encoding: sixty-four
// streams, sixty-four bitstreams. Each is encoded on its own run,
// single-threaded, so the harness never holds sixty-four 4K encoders at once.
// The frame count is a parameter because how many frames ffprobe buffers per
// stream before it settles each stream's parameters is the first suspect for
// the gap between this harness's numbers and #212's.
func distinctlyEncodedAttack(t *testing.T, frames int) measureFixture {
	t.Helper()

	var inputs, maps []string
	for seed := range 64 {
		inputs = append(inputs, "-i", encodeFourK(t, seed, frames))
		maps = append(maps, "-map", fmt.Sprintf("%d:v", seed))
	}
	args := append(append(inputs, maps...), "-c", "copy")
	root, rel := encode(t, fmt.Sprintf("Verschieden-%d.mp4", frames), args...)
	return measureFixture{name: fmt.Sprintf("attack, distinctly encoded, %d frames", frames), root: root, rel: rel}
}

// TestMeasureCeilingSearch pins searchCeiling's arithmetic, which every number
// the measurement reports rests on, without needing linux or ffmpeg.
func TestMeasureCeilingSearch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// needs is the smallest limit the stand-in predicate accepts.
		needs uint64
		// want is the ceiling searchCeiling must return for it.
		want uint64
		// wantText is how mib must render want.
		wantText string
	}{
		{name: "exact multiple of the step", needs: 256 << 20, want: 256 << 20, wantText: "256 MiB"},
		{name: "rounds up to the next step", needs: 250<<20 + 1, want: 256 << 20, wantText: "256 MiB"},
		{name: "smallest step", needs: 1, want: measureStep, wantText: "8 MiB"},
		{name: "top of the range", needs: measureMax, want: measureMax, wantText: "2048 MiB"},
		{name: "above the range", needs: measureMax + 1, want: 0, wantText: "more than 2048 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := searchCeiling(func(limit uint64) bool { return limit >= tt.needs })
			if got != tt.want {
				t.Errorf("searchCeiling(needs %d) = %d, want %d", tt.needs, got, tt.want)
			}
			if text := mib(got); text != tt.wantText {
				t.Errorf("mib(%d) = %q, want %q", got, text, tt.wantText)
			}
		})
	}
}

// TestMeasureOperandSubstitution pins withOperand, which points the argv Probe
// and Extract really run at a file's path instead of the descriptor, so that
// the harness's unbounded runs measure the same command, without needing
// linux or ffmpeg. Scenarios and the attributes each checks:
//  1. probeArgs' argv: the result's length, the path occurring exactly once,
//     "/dev/fd/3" occurring nowhere, every other element unchanged, no error
//  2. thumbnailArgs' argv, and webvttArgs' argv for an embedded stream
//     (#951): the same
//  3. every row: the input slice is element for element what it was before
//     the call, so the descriptor argv is not edited in place
//  4. an argv without "/dev/fd/3": a non-nil error and a nil slice
//  5. an argv with "/dev/fd/3" twice: a non-nil error and a nil slice
func TestMeasureOperandSubstitution(t *testing.T) {
	t.Parallel()

	const descriptor = "/dev/fd/3"
	const path = "/media/Filme/Der Würger (1964)/Der Würger.mp4"

	tests := []struct {
		// name is the subtest's name.
		name string
		// argv is the argument list handed to withOperand.
		argv []string
		// wantErr says whether withOperand must refuse argv.
		wantErr bool
	}{
		{name: "probe argv gets the path in place of the descriptor", argv: media.ProbeArgsForTest()},
		{
			name: "thumbnail argv gets the path in place of the descriptor",
			argv: media.ThumbnailArgsForTest(500*time.Millisecond, 0),
		},
		{
			name: "webvtt argv gets the path in place of the descriptor",
			argv: media.WebVTTArgsForTest("0:s:0"),
		},
		{name: "argv without the descriptor is refused", argv: []string{"-v", "error", "-i", "pipe:0"}, wantErr: true},
		{name: "argv with the descriptor twice is refused", argv: []string{"-i", descriptor, "-i", descriptor}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			before := slices.Clone(tt.argv)
			got, err := withOperand(tt.argv, path)

			if !slices.Equal(tt.argv, before) {
				t.Errorf("withOperand modified its input: now %q, was %q", tt.argv, before)
			}
			if tt.wantErr {
				if err == nil {
					t.Errorf("withOperand(%q) error = nil, want an error", before)
				}
				if got != nil {
					t.Errorf("withOperand(%q) = %q, want a nil slice", before, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("withOperand(%q) error = %v, want nil", before, err)
			}
			if n := slices.Index(before, descriptor); n < 0 {
				t.Fatalf("test argv %q carries no %s to substitute", before, descriptor)
			}
			if len(got) != len(before) {
				t.Errorf("len(withOperand) = %d, want %d", len(got), len(before))
			}
			if n := countOf(got, path); n != 1 {
				t.Errorf("withOperand result holds the path %d times, want 1: %q", n, got)
			}
			if n := countOf(got, descriptor); n != 0 {
				t.Errorf("withOperand result still holds %s %d times: %q", descriptor, n, got)
			}
			want := slices.Clone(before)
			want[slices.Index(want, descriptor)] = path
			if !slices.Equal(got, want) {
				t.Errorf("withOperand = %q, want %q", got, want)
			}
		})
	}
}

// countOf returns how many elements of argv equal arg.
func countOf(argv []string, arg string) int {
	n := 0
	for _, a := range argv {
		if a == arg {
			n++
		}
	}
	return n
}
