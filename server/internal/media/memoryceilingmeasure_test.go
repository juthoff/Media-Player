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
//  3. per fixture, ffprobe's peak resident set unbounded, the figure #212
//     reported (~1.4 GB for its 64-track file), so the two kinds of number can
//     be set beside each other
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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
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
}

// TestMeasureMemoryCeiling runs the measurement. See the file comment.
func TestMeasureMemoryCeiling(t *testing.T) {
	if os.Getenv(measureCeilingEnv) != "1" {
		t.Skipf("skipping: set %s=1 to measure the RLIMIT_AS ceilings of this ffmpeg build", measureCeilingEnv)
	}
	requireLinuxTools(t)
	requireEncoder(t, "libx264")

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

	t.Logf("%s: ffprobe unbounded peak RSS %s; Probe unbounded: %s; Extract unbounded: %s",
		fixture.name, peakProbeRSS(t, fixture),
		outcome(probeUnder(t, fixture, 0)), outcome(extractUnder(t, fixture, 0)))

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

// peakProbeRSS runs ffprobe over the fixture unbounded, with probeArgs' own
// argv pointed at the path instead of the descriptor, and returns the peak
// resident set the kernel reports for it. Resident, not virtual: it is the
// figure #212 measured, and what the Pi's physical memory pays.
func peakProbeRSS(t *testing.T, fixture measureFixture) string {
	t.Helper()

	path := filepath.Join(fixture.root, fixture.rel)
	argv := media.ProbeArgsForTest()
	for i, arg := range argv {
		if arg == "/dev/fd/3" {
			argv[i] = path
		}
	}
	cmd := exec.CommandContext(t.Context(), "ffprobe", argv...)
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
	return measureFixture{name: "realistic", root: root, rel: rel}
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

// attachmentsFixture is a Matroska film carrying fifty mebibytes of attached
// fonts, five files of ten, the way an anime release carries its typesetting.
// The matroska demuxer reads every attachment into memory while it opens the
// file. Extract refuses Matroska outright (thumbnailArgs' whitelist is the MP4
// family), so only this fixture's Probe figures mean anything.
func attachmentsFixture(t *testing.T) measureFixture {
	t.Helper()

	fonts := t.TempDir()
	font := make([]byte, 10<<20)
	for i := range font {
		font[i] = byte(i * 7)
	}
	args := []string{
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-map", "0:v", "-map", "1:a",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac",
	}
	for i := range 5 {
		path := filepath.Join(fonts, fmt.Sprintf("Schrift%d.ttf", i))
		if err := os.WriteFile(path, font, 0o600); err != nil {
			t.Fatalf("writing attachment %d = %v", i, err)
		}
		args = append(args, "-attach", path,
			fmt.Sprintf("-metadata:s:t:%d", i), "mimetype=application/x-truetype-font")
	}
	root, rel := encode(t, "Schriften.mkv", args...)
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
