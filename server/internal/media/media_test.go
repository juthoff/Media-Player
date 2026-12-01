// Tests for internal/media.New and Binary, and the helpers the other external
// test files in this package share.
//
// Everything here runs against a real child process. ffprobe is reached through
// exec.CommandContext, and the failure modes worth testing are the ones a
// process has — a non-zero status, output on the wrong stream, output that never
// stops, a process that outlives its deadline. A fake injected through an
// interface would replace exactly the part being relied on, so instead a
// #!/bin/sh script written into t.TempDir() stands in for ffprobe: it records
// its argv, prints canned output read from a sibling file — or, when a scenario
// asks for it, whatever its own input operand names, which is how
// descriptor_test.go asks what /dev/fd/3 resolves to inside the child — prints
// canned diagnostics on stderr, and exits with a chosen status. Keeping the output in
// its own file rather than inside the script means no amount of quoting can
// corrupt it — which is what also lets the same script stand in for ffmpeg and
// print bytes that are not text at all. Production code gains no test-only seam.
//
// Package media_test: New, Probe, Binary, Info and the three error values are
// the whole surface, and asserting from outside proves the scanner can use them
// the way it will. Nothing unexported is reached for.
//
// The suite needs a POSIX shell, so TestMain skips it whole on Windows. There is
// no testdata directory: every fixture is bytes written into a temporary
// directory by the test that needs them.
//
// Scenarios:
//  1. New refuses to run without a logger — checks: the error message, and that
//     no Prober came back with it
//  2. New reports a deployment with no ffprobe — checks: that the error unwraps
//     to ErrProbeUnavailable for a name that is not on PATH, for an absolute
//     path that does not exist and for a file without an execute bit, and that
//     no Prober came back
//  3. a zero or negative timeout selects the default rather than expiring —
//     checks: the error from Probe and Info.Container for each of the three
//     timeout values
//  4. the binary a probe will run is resolved once — checks: Binary() for an
//     explicit absolute path, and that a bare name found on PATH resolves to an
//     absolute path
//  5. New runs an argv self-check against the binary it just resolved —
//     checks: that a binary rejecting the self-check's synthetic run fails
//     New with an error wrapping ErrProbeArgvRejected and naming the
//     binary's own diagnostic, that a binary accepting it succeeds, and that
//     the self-check's own recorded argv carries probeArgs' three resource
//     bounds (#206) at their real values — issue #208
//
// Out of scope:
//   - Probe itself, which probe_test.go drives against canned ffprobe documents
//     and faststart_test.go against canned bytes.
//   - NewThumbnailer and Extract, which thumbnail_test.go drives against the
//     same fake standing in for ffmpeg, and thumbnail_unix_test.go for the
//     entries that are not regular files.
//   - NewSubtitleConverter, ConvertTrack and ConvertSidecar, which
//     webvtt_test.go drives against the same fake standing in for ffmpeg.
//   - What the descriptor both of them hand their child actually resolves to,
//     which descriptor_test.go covers against the same fake.
//   - Real ffprobe, which integration_test.go covers when the binary is there.
//   - Concurrent use of one Prober. It holds no mutable state after New, so a
//     test would be asserting that three fields are never written to. What backs
//     the claim is `go test -race` over the scenarios that already share one,
//     which is a run to make rather than a case to write.
package media_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
)

// TestMain answers memlimit's trampoline before anything else, then skips the
// whole package on Windows. Every scenario stands ffprobe up as a shell
// script, and the ones that do not still need a child process that behaves
// like a POSIX one.
//
// The Dispatch call is what lets memorylimit_test.go prove the trampoline
// against a real ffprobe: os.Executable() inside a test resolves to this test
// binary, not to mediaserver, so this binary has to answer the same sentinel
// mediaserver's own main does. It is a no-op for every other scenario in this
// package — nothing else sets Options.MemoryLimit, so Dispatch never
// recognises what go test itself passes as a trampoline invocation and
// returns immediately.
//
// DispatchKillUID does the same for the per-uid kill helper (#1112): a range
// lease's release execs /proc/self/exe under the leased uid, which inside a
// test is this binary, so killuid_linux_test.go's scenarios need it to answer
// the helper's sentinel as mediaserver's main does. go test never passes that
// sentinel alone, so it returns immediately for every other invocation.
func TestMain(m *testing.M) {
	memlimit.Dispatch(os.Args[1:])
	media.DispatchKillUID(os.Args[1:])
	if runtime.GOOS == "windows" {
		fmt.Println("skipping internal/media: the scenarios need a POSIX shell")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// ptr returns a pointer to v. Info uses pointers for everything a file may
// report nothing about, so building an expected value otherwise needs a named
// variable per field.
func ptr[T any](v T) *T { return &v }

// discardLogger is a logger that records nothing. New requires one, and most
// scenarios are not about what it says.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// syncBuffer collects log output from whichever goroutine writes it. slog's
// handler is safe for concurrent use only if its writer is, and the race
// detector runs over these scenarios.
type syncBuffer struct {
	// mu guards buf.
	mu sync.Mutex
	// buf holds everything written so far.
	buf bytes.Buffer
}

// Write appends p under the lock.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// recordingLogger returns a logger and a function that reads back what it was
// told. It is how a scenario asserts that ffprobe's diagnostics were logged
// while proving they stayed out of the returned error.
func recordingLogger() (*slog.Logger, func() string) {
	buf := &syncBuffer{}
	return slog.New(slog.NewTextHandler(buf, nil)), buf.String
}

// fakeOptions describes one canned run of the fake binary, whether it stands
// in for ffprobe (newFake) or for ffmpeg (newFakeExtract, newFakeConvert).
type fakeOptions struct {
	// stdout is the document the fake prints: an ffprobe JSON body, JPEG bytes
	// or WebVTT text, depending on which binary it stands in for.
	stdout string
	// stderr is what it prints as diagnostics.
	stderr string
	// exit is the status it exits with.
	exit int
	// sleepSeconds delays the fake before it prints anything, for the scenarios
	// about a probe that outlives its deadline.
	sleepSeconds int
	// bulkKiB, when positive, makes the fake print that many kibibytes of filler
	// instead of stdout. It is generated in the script rather than staged on
	// disk, so that the megabytes exist only in the pipe.
	bulkKiB int
	// echoInput makes the fake print whatever its own input operand names —
	// the argument after -i, or the last argument when there is none — instead
	// of the canned stdout, so that a scenario can ask what that operand
	// actually resolves to inside the child process rather than only what it
	// spelled in the argv. See descriptor_test.go, and webvtt_test.go's
	// TestConvertReadsTheDescriptor: with the operand being /dev/fd/3 (#95),
	// the bytes that come back are the file this package opened, and they come
	// back through no other route.
	//
	// Ignored when bulkKiB is set, which prints filler instead of reading
	// anything at all.
	echoInput bool
	// killWithSignal makes the fake kill itself rather than exit, standing in
	// for the OOM killer taking ffprobe on a Pi.
	killWithSignal bool
	// timeout is the Timeout of whichever options type the fake is built
	// with. Zero selects the package's own default.
	timeout time.Duration
	// logger is that options type's Logger. Nil selects a logger that records
	// nothing.
	logger *slog.Logger
	// recordUlimitV makes the fake also capture "ulimit -v" from inside its
	// own shell, into a sibling file a scenario can read back through
	// fakeProbe.ulimitV. It exists for memorylimit_test.go's
	// TestMemoryLimitTrampolineAppliesRealUlimit: the fake's recorded argv
	// alone cannot distinguish a trampolined invocation from a direct one,
	// because memlimit.Dispatch reproduces the wrapped argv byte-for-byte
	// after stripping its own sentinel prefix — a regression that silently
	// trampolined every probe would still leave argv looking exactly as
	// expected. Reading the child's own observed RLIMIT_AS back from inside
	// it is the one signal that can only be produced by Dispatch's Setrlimit
	// actually having run before this shell was exec'd into.
	recordUlimitV bool
}

// fakeProbe is a Prober wired to a shell script standing in for ffprobe,
// together with the file that script records its argv into.
type fakeProbe struct {
	// prober is the Prober under test.
	prober *media.Prober
	// argvPath is where the fake writes one argument per line. It does not exist
	// until the fake has run, which is how a scenario proves it never did.
	argvPath string
	// envPath is where the fake writes its own environment, one "NAME=value"
	// line per variable it was started with. See stageFakeBinary.
	envPath string
	// ulimitPath is where the fake writes back "ulimit -v", when the
	// fakeOptions that built it set recordUlimitV. Empty otherwise, in which
	// case ulimitV must not be called.
	ulimitPath string
}

// newFake stands ffprobe up as a shell script and returns a Prober that runs it.
//
// Built through media.NewForTest rather than media.New: the fake's canned
// exit status and recorded argv exist to test Probe's own handling of a real
// process's failures, not to answer New's argv self-check plausibly, and
// running that check here would both fail construction for every scenario
// that stages a non-zero exit on purpose and corrupt the recorded argv every
// scenario built on this helper asserts against. See NewForTest's own
// comment.
func newFake(t *testing.T, opts fakeOptions) *fakeProbe {
	t.Helper()

	binaryPath, argvPath, envPath, ulimitPath := stageFakeBinary(t, "ffprobe", opts)

	logger := opts.logger
	if logger == nil {
		logger = discardLogger()
	}
	prober, err := media.NewForTest(media.Options{Binary: binaryPath, Timeout: opts.timeout, Logger: logger})
	if err != nil {
		t.Fatalf("NewForTest() with the fake ffprobe = %v, want nil", err)
	}
	return &fakeProbe{prober: prober, argvPath: argvPath, envPath: envPath, ulimitPath: ulimitPath}
}

// stageFakeBinary writes the shell script that stands in for one of the two
// binaries this package runs, and returns the script's path together with the
// files it records its argv and its environment into.
//
// The script, its canned stdout and its canned stderr all live in the test's own
// temporary directory, so two fakes in one test cannot see each other's files.
//
// It is split out of newFake because ffmpeg needs exactly the same treatment:
// the process failures worth covering — a non-zero status, a signal, output past
// a cap, a run that outlives its deadline — are the same failures whichever
// binary is behind them, and only the Options they are handed to differ.
func stageFakeBinary(t *testing.T, name string, opts fakeOptions) (binaryPath, argvPath, envPath, ulimitPath string) {
	t.Helper()

	dir := t.TempDir()
	// Not "stdout.json": the same script prints an ffprobe document for one
	// caller and JPEG bytes for the other, and only the shell ever reads it.
	stdoutPath := filepath.Join(dir, "stdout")
	stderrPath := filepath.Join(dir, "stderr.txt")
	argvPath = filepath.Join(dir, "argv.txt")
	envPath = filepath.Join(dir, "env.txt")
	binaryPath = filepath.Join(dir, name)

	writeFile(t, stdoutPath, []byte(opts.stdout))
	writeFile(t, stderrPath, []byte(opts.stderr))

	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	fmt.Fprintf(&script, "for arg in \"$@\"; do printf '%%s\\n' \"$arg\"; done > '%s'\n", argvPath)
	// The whole point of #197's coverage: cmd.Run's own environment reaches the
	// child through the same POSIX mechanism a shell's own "env" builtin reads,
	// so recording it here is what lets a scenario prove Prober.run and
	// Thumbnailer.run really do hand ffprobe/ffmpeg an empty one rather than
	// this process's own — which would otherwise leak
	// MEDIAPLAYER_STREAMING_SIGNING_KEY to a process parsing untrusted bytes.
	fmt.Fprintf(&script, "env > '%s'\n", envPath)
	if opts.recordUlimitV {
		// Read as early as possible, before anything else the script does —
		// there is nothing between exec'ing into this script and here that
		// could change it, and staying first keeps this observation tied to
		// exactly what memlimit.Dispatch's Setrlimit left behind rather than
		// to some later shell state. ulimit is a POSIX shell builtin, not an
		// external command, so this needs nothing on PATH beyond the shell
		// itself.
		ulimitPath = filepath.Join(dir, "ulimit.txt")
		fmt.Fprintf(&script, "ulimit -v > '%s'\n", ulimitPath)
	}
	if opts.sleepSeconds > 0 {
		fmt.Fprintf(&script, "sleep %d\n", opts.sleepSeconds)
	}
	if opts.bulkKiB > 0 {
		// A kibibyte of digits, repeated: the point is the volume, not the
		// content, and building it in the shell keeps the fixture out of the
		// filesystem entirely.
		script.WriteString("chunk=$(printf '%01024d' 0)\n")
		script.WriteString("i=0\n")
		fmt.Fprintf(&script, "while [ \"$i\" -lt %d ]; do printf '%%s' \"$chunk\"; i=$((i+1)); done\n", opts.bulkKiB)
	} else if opts.echoInput {
		// The operand is found rather than assumed, so that the fake makes no
		// claim of its own about what the package passes: ffmpeg takes its
		// input as the argument after -i, and ffprobe takes it as the last
		// argument on the line. Reading whatever is there is what turns "the
		// argv said /dev/fd/3" into "the child could open what the argv said
		// and it held the file's bytes".
		script.WriteString("input='' prev='' last=''\n")
		script.WriteString("for arg in \"$@\"; do\n")
		script.WriteString("\tif [ \"$prev\" = '-i' ]; then input=$arg; fi\n")
		script.WriteString("\tlast=$arg\n")
		script.WriteString("\tprev=$arg\n")
		script.WriteString("done\n")
		script.WriteString("[ -n \"$input\" ] || input=$last\n")
		script.WriteString("cat \"$input\"\n")
	} else {
		fmt.Fprintf(&script, "cat '%s'\n", stdoutPath)
	}
	fmt.Fprintf(&script, "cat '%s' >&2\n", stderrPath)
	if opts.killWithSignal {
		// SIGKILL against itself: exec reports ExitCode -1, which is what the
		// OOM killer produces and what must not become a verdict on the file.
		script.WriteString("kill -9 $$\n")
	}
	fmt.Fprintf(&script, "exit %d\n", opts.exit)

	fakeexec.WriteScript(t, binaryPath, []byte(script.String()))
	return binaryPath, argvPath, envPath, ulimitPath
}

// arguments returns the argv the fake recorded, and nil when the fake never ran.
func (f *fakeProbe) arguments(t *testing.T) []string {
	t.Helper()

	return recordedArguments(t, f.argvPath)
}

// environment returns what the fake's own "env" printed, once the variables a
// POSIX shell sets on its own are filtered out, failing the test if the fake
// never ran. See filterShellEnv for what those are and why they do not count.
func (f *fakeProbe) environment(t *testing.T) []string {
	t.Helper()

	return filterShellEnv(readEnvFile(t, f.envPath))
}

// ulimitV returns what the fake's own "ulimit -v" printed, trimmed of its
// trailing newline — either the literal text "unlimited", or a decimal count
// of 1 KiB blocks, ulimit -v's own reporting unit. Only valid to call when the
// fakeOptions that built f set recordUlimitV; fails the test otherwise, or if
// the fake never ran, the same way arguments does for an unstaged argvPath.
func (f *fakeProbe) ulimitV(t *testing.T) string {
	t.Helper()

	if f.ulimitPath == "" {
		t.Fatal("ulimitV() called on a fake built without fakeOptions.recordUlimitV")
	}
	raw, err := os.ReadFile(f.ulimitPath)
	if err != nil {
		t.Fatalf("reading the fake's recorded ulimit -v output: %v", err)
	}
	return strings.TrimSpace(string(raw))
}

// readEnvFile reads back one "env" dump a fake wrote, one "NAME=value" line
// per variable, failing the test if the fake never ran — there is no "ran but
// wrote nothing" case here the way there is for recordedArguments, because
// filterShellEnv's callers need to tell a run that truly saw no lines apart
// from the shell's own from one that never happened at all.
func readEnvFile(t *testing.T, envPath string) []string {
	t.Helper()

	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("reading the fake's recorded environment: %v", err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// filterShellEnv drops the handful of variables a POSIX shell sets for itself
// even when it is started with no environment at all, so that what is left is
// only what cmd.Env actually handed the process.
//
// PWD and SHLVL are set by the shell as it starts, not inherited from
// anything; OLDPWD would be too, the moment a script ran cd, though nothing
// staged here does. "_" is dash and bash's own record of the last command's
// resolved path — here, /usr/bin/env or wherever env is found — which the
// script's own first meaningful command (writing argvPath) sets before this
// package's cmd.Env is even in the picture. None of the three came from this
// test binary's own environment, so their presence proves nothing either way
// about the property under test: that MEDIAPLAYER_STREAMING_SIGNING_KEY, and
// everything else this process was started with, stayed out of the child.
func filterShellEnv(vars []string) []string {
	shellOwned := map[string]bool{"PWD": true, "SHLVL": true, "OLDPWD": true, "_": true}

	var significant []string
	for _, kv := range vars {
		name, _, _ := strings.Cut(kv, "=")
		if !shellOwned[name] {
			significant = append(significant, kv)
		}
	}
	return significant
}

// recordedArguments reads back the argv a fake wrote, one argument per line, and
// returns nil when the file is not there — which is how a scenario proves the
// binary was never started at all.
func recordedArguments(t *testing.T, argvPath string) []string {
	t.Helper()

	raw, err := os.ReadFile(argvPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the recorded argv: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// writeFile writes data to path, failing the test rather than the scenario.
func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// mediaFile writes data to a file named name inside the test's own temporary
// directory and returns that directory and the name, in the two parts Probe
// takes them.
//
// Probe requires an absolute root and a local name, and opens the file beneath
// that root before ffprobe runs, so every scenario needs something real on disk
// even when the fake ffprobe ignores what is in it.
func mediaFile(t *testing.T, name string, data []byte) (root, rel string) {
	t.Helper()

	root = t.TempDir()
	writeFile(t, filepath.Join(root, name), data)
	return root, name
}

// notMP4 is a byte sequence that is plainly not an MP4 file: the first four
// bytes read as an implausible box length, so the box walk stops immediately and
// reports nil. Scenarios that are about ffprobe's document rather than the
// file's layout use it, and expect Info.Faststart nil.
var notMP4 = []byte("this file is not an MP4 at all")

// The canned ffprobe fragments the scenarios are built from. They carry the
// shape a real ffprobe prints, including the two things that catch a naive
// decoder out: every numeric format field arrives as a JSON string, while a
// stream's width and height arrive as JSON numbers.
const (
	// mp4Format is the container block of a one-second MP4. The demuxer names the
	// whole family it serves, which is why the extension is what Container ends
	// up reporting.
	mp4Format = `{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"1.000000",` +
		`"size":"27817","bit_rate":"222536","probe_score":100}`
	// h264Stream is an ordinary H.264 video track.
	h264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// aacStream is an ordinary AAC audio track.
	aacStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"duration":"1.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
)

// probeJSON renders an ffprobe document from a format block and the stream
// blocks that follow it, so that a table row shows only the fields its scenario
// is actually about.
func probeJSON(format string, streams ...string) string {
	return `{"programs":[],"streams":[` + strings.Join(streams, ",") + `],"format":` + format + `}`
}

// minimalMP4JSON is the document a plain, playable H.264/AAC MP4 produces. The
// scenarios that are about something other than the document itself — the
// timeout, the box walk — hold it constant and vary what they are testing.
var minimalMP4JSON = probeJSON(mp4Format, h264Stream, aacStream)

// box builds a top-level MP4 box: a big-endian uint32 length covering the header
// as well, then the four-character type, then the payload.
func box(typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	return append(out, payload...)
}

// box64 builds a box in the 64-bit form: the 32-bit length field reads 1 and the
// real length, which likewise counts the whole 16-byte header, follows the type.
func box64(typ string, payload []byte) []byte {
	out := make([]byte, 16, 16+len(payload))
	binary.BigEndian.PutUint32(out[:4], 1)
	copy(out[4:8], typ)
	binary.BigEndian.PutUint64(out[8:16], uint64(16+len(payload)))
	return append(out, payload...)
}

// boxToEOF builds a box whose declared length is zero, which the format defines
// as running to the end of the file. Nothing can follow it, which is why it only
// ever appears last.
func boxToEOF(typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	copy(out[4:8], typ)
	return append(out, payload...)
}

// concat joins byte slices, so that a file layout reads as the list of boxes it
// is.
func concat(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

// equal reports whether two optional values agree, counting nil as a value: the
// difference between "the file reports nothing" and "the file reports zero" is
// exactly what these fields exist to carry.
func equal[T comparable](got, want *T) bool {
	switch {
	case got == nil && want == nil:
		return true
	case got == nil || want == nil:
		return false
	}
	return *got == *want
}

// show renders an optional value for a failure message.
func show[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%v", *p)
}

// checkInfo compares every field of an Info against an expectation, reporting
// each disagreement separately so that one wrong field does not hide the rest.
func checkInfo(t *testing.T, got, want media.Info) {
	t.Helper()

	if !equal(got.Container, want.Container) {
		t.Errorf("Info.Container = %s, want %s", show(got.Container), show(want.Container))
	}
	if !equal(got.VideoCodec, want.VideoCodec) {
		t.Errorf("Info.VideoCodec = %s, want %s", show(got.VideoCodec), show(want.VideoCodec))
	}
	if !equal(got.AudioCodec, want.AudioCodec) {
		t.Errorf("Info.AudioCodec = %s, want %s", show(got.AudioCodec), show(want.AudioCodec))
	}
	if !equal(got.DurationSeconds, want.DurationSeconds) {
		t.Errorf("Info.DurationSeconds = %s, want %s", show(got.DurationSeconds), show(want.DurationSeconds))
	}
	if !equal(got.Width, want.Width) {
		t.Errorf("Info.Width = %s, want %s", show(got.Width), show(want.Width))
	}
	if !equal(got.Height, want.Height) {
		t.Errorf("Info.Height = %s, want %s", show(got.Height), show(want.Height))
	}
	// The two fields the extraction-side decode gate is scaled by (#205). Each
	// is compared on its own rather than as a pair, because unlike Width and
	// Height they are independently nilable: a pix_fmt with no depth beside it
	// is the ordinary case, not half an answer.
	if !equal(got.PixFmt, want.PixFmt) {
		t.Errorf("Info.PixFmt = %s, want %s", show(got.PixFmt), show(want.PixFmt))
	}
	if !equal(got.BitsPerRawSample, want.BitsPerRawSample) {
		t.Errorf("Info.BitsPerRawSample = %s, want %s",
			show(got.BitsPerRawSample), show(want.BitsPerRawSample))
	}
	// The stream the two extraction-side layers have to agree on (#207). It is
	// compared here rather than only in the scenarios that are about stream
	// selection, because every row in every table is a statement about which
	// track the probe picked — and this is the field the extraction's own -map
	// is built from. A row whose geometry, codec and format all come from the
	// track a player would use, carrying an index naming a different one, is
	// exactly the disagreement that made the decode budget answer for the wrong
	// stream.
	if !equal(got.VideoStreamIndex, want.VideoStreamIndex) {
		t.Errorf("Info.VideoStreamIndex = %s, want %s — this is the number thumbnailArgs maps "+
			"by, so the stream DecodableGeometry was answered for and the stream ffmpeg decodes "+
			"are the same one only while it names the track the fields above came from",
			show(got.VideoStreamIndex), show(want.VideoStreamIndex))
	}
	if !equal(got.BitrateBps, want.BitrateBps) {
		t.Errorf("Info.BitrateBps = %s, want %s", show(got.BitrateBps), show(want.BitrateBps))
	}
	if !equal(got.Faststart, want.Faststart) {
		t.Errorf("Info.Faststart = %s, want %s", show(got.Faststart), show(want.Faststart))
	}
	if got.Playable != want.Playable {
		t.Errorf("Info.Playable = %t, want %t", got.Playable, want.Playable)
	}
	if !equal(got.PlayabilityReason, want.PlayabilityReason) {
		t.Errorf("Info.PlayabilityReason = %s, want %s",
			show(got.PlayabilityReason), show(want.PlayabilityReason))
	}
	// Every track, not only the one the verdict was rendered on (#604). Compared
	// in every row for the same reason the tags are: a fixture with one AAC track
	// is also a statement that it lists exactly that one and no subtitles.
	checkAudioTracks(t, got.AudioTracks, want.AudioTracks)
	checkSubtitleTracks(t, got.SubtitleTracks, want.SubtitleTracks)
	// The descriptive tags (#598). Compared in every row, so every untagged
	// fixture in every table also says that a file with nothing to say about
	// itself comes back with all nine nil.
	if !equal(got.TagTitle, want.TagTitle) {
		t.Errorf("Info.TagTitle = %s, want %s", show(got.TagTitle), show(want.TagTitle))
	}
	if !equal(got.TagYear, want.TagYear) {
		t.Errorf("Info.TagYear = %s, want %s", show(got.TagYear), show(want.TagYear))
	}
	if !equal(got.TagGenre, want.TagGenre) {
		t.Errorf("Info.TagGenre = %s, want %s", show(got.TagGenre), show(want.TagGenre))
	}
	if !equal(got.TagDescription, want.TagDescription) {
		t.Errorf("Info.TagDescription = %s, want %s", show(got.TagDescription), show(want.TagDescription))
	}
	if !equal(got.TagShow, want.TagShow) {
		t.Errorf("Info.TagShow = %s, want %s", show(got.TagShow), show(want.TagShow))
	}
	if !equal(got.TagSeason, want.TagSeason) {
		t.Errorf("Info.TagSeason = %s, want %s", show(got.TagSeason), show(want.TagSeason))
	}
	if !equal(got.TagEpisode, want.TagEpisode) {
		t.Errorf("Info.TagEpisode = %s, want %s", show(got.TagEpisode), show(want.TagEpisode))
	}
	if !equal(got.TagEpisodeID, want.TagEpisodeID) {
		t.Errorf("Info.TagEpisodeID = %s, want %s", show(got.TagEpisodeID), show(want.TagEpisodeID))
	}
	if !equal(got.TagMediaKind, want.TagMediaKind) {
		t.Errorf("Info.TagMediaKind = %s, want %s", show(got.TagMediaKind), show(want.TagMediaKind))
	}
}

// aacTrack is the audio track aacStream, or any other playable default AAC
// stream carrying no tags and no channel count, is listed as.
func aacTrack(index int) media.AudioTrack {
	return media.AudioTrack{Index: index, Codec: ptr("aac"), Default: true, Playable: true}
}

// checkAudioTracks compares two audio track lists position by position, field
// by field. The count is checked first and the rest skipped when it differs,
// because every position after a missing or extra track would only repeat it.
func checkAudioTracks(t *testing.T, got, want []media.AudioTrack) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("len(Info.AudioTracks) = %d, want %d", len(got), len(want))
		return
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Index != w.Index {
			t.Errorf("Info.AudioTracks[%d].Index = %d, want %d", i, g.Index, w.Index)
		}
		if !equal(g.Codec, w.Codec) {
			t.Errorf("Info.AudioTracks[%d].Codec = %s, want %s", i, show(g.Codec), show(w.Codec))
		}
		if !equal(g.Language, w.Language) {
			t.Errorf("Info.AudioTracks[%d].Language = %s, want %s", i, show(g.Language), show(w.Language))
		}
		if !equal(g.Title, w.Title) {
			t.Errorf("Info.AudioTracks[%d].Title = %s, want %s", i, show(g.Title), show(w.Title))
		}
		if g.Default != w.Default {
			t.Errorf("Info.AudioTracks[%d].Default = %t, want %t", i, g.Default, w.Default)
		}
		if g.Forced != w.Forced {
			t.Errorf("Info.AudioTracks[%d].Forced = %t, want %t", i, g.Forced, w.Forced)
		}
		if !equal(g.Channels, w.Channels) {
			t.Errorf("Info.AudioTracks[%d].Channels = %s, want %s", i, show(g.Channels), show(w.Channels))
		}
		if g.Playable != w.Playable {
			t.Errorf("Info.AudioTracks[%d].Playable = %t, want %t", i, g.Playable, w.Playable)
		}
		if !equal(g.PlayabilityReason, w.PlayabilityReason) {
			t.Errorf("Info.AudioTracks[%d].PlayabilityReason = %s, want %s",
				i, show(g.PlayabilityReason), show(w.PlayabilityReason))
		}
	}
}

// checkSubtitleTracks is checkAudioTracks for the subtitle list.
func checkSubtitleTracks(t *testing.T, got, want []media.SubtitleTrack) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("len(Info.SubtitleTracks) = %d, want %d", len(got), len(want))
		return
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Index != w.Index {
			t.Errorf("Info.SubtitleTracks[%d].Index = %d, want %d", i, g.Index, w.Index)
		}
		if !equal(g.Codec, w.Codec) {
			t.Errorf("Info.SubtitleTracks[%d].Codec = %s, want %s", i, show(g.Codec), show(w.Codec))
		}
		if !equal(g.Language, w.Language) {
			t.Errorf("Info.SubtitleTracks[%d].Language = %s, want %s", i, show(g.Language), show(w.Language))
		}
		if !equal(g.Title, w.Title) {
			t.Errorf("Info.SubtitleTracks[%d].Title = %s, want %s", i, show(g.Title), show(w.Title))
		}
		if g.Default != w.Default {
			t.Errorf("Info.SubtitleTracks[%d].Default = %t, want %t", i, g.Default, w.Default)
		}
		if g.Forced != w.Forced {
			t.Errorf("Info.SubtitleTracks[%d].Forced = %t, want %t", i, g.Forced, w.Forced)
		}
		if g.HearingImpaired != w.HearingImpaired {
			t.Errorf("Info.SubtitleTracks[%d].HearingImpaired = %t, want %t",
				i, g.HearingImpaired, w.HearingImpaired)
		}
		if !equal(g.UnsupportedReason, w.UnsupportedReason) {
			t.Errorf("Info.SubtitleTracks[%d].UnsupportedReason = %s, want %s",
				i, show(g.UnsupportedReason), show(w.UnsupportedReason))
		}
	}
}

// TestNew checks how a Prober is built and what it resolves. See the file header
// for the scenario list.
func TestNew(t *testing.T) {
	t.Parallel()

	t.Run("New refuses to run without a logger", func(t *testing.T) {
		// Attributes checked: the returned error and its message, and that no
		// Prober came back with it.
		t.Parallel()

		prober, err := media.New(media.Options{})
		if err == nil {
			t.Fatal("New() = nil, want an error: a Prober with no logger would swallow every ffprobe diagnostic")
		}
		if prober != nil {
			t.Error("New() returned a Prober alongside the error")
		}
		if !strings.Contains(err.Error(), "logger") {
			t.Errorf("New() = %v, want the message to name the logger", err)
		}
	})

	t.Run("New reports a deployment with no ffprobe", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		notExecutable := filepath.Join(dir, "ffprobe-without-an-execute-bit")
		writeFile(t, notExecutable, []byte("#!/bin/sh\nexit 0\n"))

		tests := []struct {
			name       string
			binary     string
			skipAsRoot bool
		}{
			{
				name:   "a name that is on no PATH, which is the add-on image built without ffmpeg",
				binary: "ffprobe-that-is-not-installed-9c1f",
			},
			{
				name:   "an absolute path that does not exist, which is a mistyped configuration",
				binary: filepath.Join(dir, "nowhere", "ffprobe"),
			},
			{
				name:       "a file that is there but carries no execute bit",
				binary:     notExecutable,
				skipAsRoot: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the error unwraps to ErrProbeUnavailable,
				// and that no Prober came back with it.
				t.Parallel()

				if tc.skipAsRoot && os.Geteuid() == 0 {
					t.Skip("skipping: running as root, which may execute a file with no execute bit")
				}

				prober, err := media.New(media.Options{Binary: tc.binary, Logger: discardLogger()})
				if !errors.Is(err, media.ErrProbeUnavailable) {
					t.Errorf("New() = %v, want it to unwrap to ErrProbeUnavailable: a missing "+
						"ffprobe is the deployment's problem, not one failure per file", err)
				}
				if prober != nil {
					t.Error("New() returned a Prober alongside the error")
				}
			})
		}
	})

	t.Run("a zero or negative timeout selects the default rather than expiring", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			timeout time.Duration
		}{
			{name: "zero, which is what an Options built by a caller that does not care holds", timeout: 0},
			{name: "negative, which no caller means but the field allows", timeout: -time.Second},
			{name: "positive, which is used as given", timeout: 10 * time.Second},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error from Probe, and Info.Container — a
				// zero timeout taken literally would expire before ffprobe answered.
				t.Parallel()

				fake := newFake(t, fakeOptions{stdout: minimalMP4JSON, timeout: tc.timeout})
				root, rel := mediaFile(t, "Manitu.mp4", notMP4)

				info, err := fake.prober.Probe(t.Context(), root, rel)
				if err != nil {
					t.Fatalf("Probe() = %v, want a probe that ran to completion", err)
				}
				if got, want := show(info.Container), "mp4"; got != want {
					t.Errorf("Info.Container = %s, want %s", got, want)
				}
			})
		}
	})

	t.Run("the binary a probe will run is resolved once", func(t *testing.T) {
		// Attributes checked: Binary() for an explicit absolute path, and that a
		// bare name found on PATH is reported as an absolute path.
		t.Parallel()

		dir := t.TempDir()
		explicit := filepath.Join(dir, "ffprobe")
		fakeexec.WriteScript(t, explicit, []byte("#!/bin/sh\nexit 0\n"))

		// media.NewForTest, not New: "sh" a few lines below understands none of
		// the flags New's own argv self-check would run against it, and the
		// literal "exit 0" script above answers any argv identically only by
		// accident. Binary() is what this subtest is about, not the self-check.
		prober, err := media.NewForTest(media.Options{Binary: explicit, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("NewForTest() with an explicit path = %v, want nil", err)
		}
		if got := prober.Binary(); got != explicit {
			t.Errorf("Binary() = %q, want the path it was configured with, %q", got, explicit)
		}

		// A bare name is what the add-on image actually configures, and the point
		// of resolving it in New is that a startup log line can record which
		// ffprobe a whole scan used. Any executable on PATH proves that; sh is the
		// one this suite already depends on.
		if _, err := exec.LookPath("sh"); err != nil {
			t.Skip("skipping: no sh on PATH to stand in for a bare binary name")
		}
		onPath, err := media.NewForTest(media.Options{Binary: "sh", Logger: discardLogger()})
		if err != nil {
			t.Fatalf("NewForTest() with a bare name = %v, want nil", err)
		}
		if got := onPath.Binary(); !filepath.IsAbs(got) {
			t.Errorf("Binary() = %q, want an absolute path: a relative one would depend on "+
				"whatever directory the scan happened to run in", got)
		}
	})
}

// TestNewArgvSelfCheck covers New's own argv self-check, run once against the
// binary New just resolved and before any Prober is handed back. See
// scenario 5 in the file header.
//
// Built with media.New directly, deliberately not through newFake: this test
// is about the self-check itself, which newFake's helper (media.NewForTest)
// exists specifically to skip.
func TestNewArgvSelfCheck(t *testing.T) {
	t.Parallel()

	t.Run("a binary that rejects the self-check's synthetic run fails New", func(t *testing.T) {
		// Attributes checked: that New returns an error wrapping
		// ErrProbeArgvRejected rather than a Prober, and that the message
		// carries the binary's own diagnostic — this is what "naming the
		// rejected flag" means in practice, since neither ffprobe nor ffmpeg
		// exposes anything more structured than a stderr line for an
		// unrecognised option.
		t.Parallel()

		dir := t.TempDir()
		binary := filepath.Join(dir, "ffprobe")
		// Standing in for an ffprobe old enough, or built without a filter
		// -max_streams touches, to reject #206's own addition — the wording
		// is ffprobe's real one for an unrecognised option, staged here
		// rather than run against a real old build this repository has no
		// way to pin.
		script := "#!/bin/sh\necho \"Unrecognized option 'max_streams'.\" >&2\nexit 1\n"
		fakeexec.WriteScript(t, binary, []byte(script))

		prober, err := media.New(media.Options{Binary: binary, Logger: discardLogger()})
		if prober != nil {
			t.Error("New() returned a Prober alongside the error")
		}
		if !errors.Is(err, media.ErrProbeArgvRejected) {
			t.Errorf("New() = %v, want it to unwrap to ErrProbeArgvRejected: a binary that rejects "+
				"the self-check's synthetic run would otherwise reject every real probe identically, "+
				"which a full rescan reads as the whole library having vanished (issue #208)", err)
		}
		if !strings.Contains(err.Error(), "Unrecognized option 'max_streams'") {
			t.Errorf("New() = %v, want the message to carry the binary's own diagnostic naming "+
				"what it rejected", err)
		}
	})

	t.Run("a binary that accepts the self-check's synthetic run succeeds", func(t *testing.T) {
		// Attributes checked: that New returns no error for a binary that
		// exits cleanly regardless of its argv — the accept half of the same
		// gate, and what proves the self-check does not fail construction on
		// its own against an otherwise-working binary.
		t.Parallel()

		dir := t.TempDir()
		binary := filepath.Join(dir, "ffprobe")
		fakeexec.WriteScript(t, binary, []byte("#!/bin/sh\nexit 0\n"))

		if _, err := media.New(media.Options{Binary: binary, Logger: discardLogger()}); err != nil {
			t.Errorf("New() = %v, want nil: a binary that exits cleanly for any argv passes the "+
				"self-check", err)
		}
	})

	t.Run("the self-check runs the resource bounds probeArgs itself carries", func(t *testing.T) {
		// Attributes checked: that the argv the self-check ran with includes
		// -max_pixels, -max_alloc and -max_streams at the same values
		// probeArgs itself uses — pinned so that a self-check quietly
		// checking the wrong numbers, or dropping one of the three flags
		// #206 actually put at risk, passes every other scenario in this
		// file while checking nothing that matters.
		t.Parallel()

		binary, argvPath, _, _ := stageFakeBinary(t, "ffprobe", fakeOptions{})
		if _, err := media.New(media.Options{Binary: binary, Logger: discardLogger()}); err != nil {
			t.Fatalf("New() = %v, want nil: the fake exits 0 for any argv", err)
		}

		got := recordedArguments(t, argvPath)
		// The same two literals TestExtractArguments pins for thumbnailArgs'
		// identical pair (#195 and #206 share both values, on doc.go's own
		// account of why): 4096x2160 pixels, and a single allocation wide
		// enough for a 4K frame in the deepest packed format the whitelist
		// admits.
		if got := decodeBound(t, got, "-max_pixels"); got != 8847360 {
			t.Errorf("the self-check ran with -max_pixels %d, want 8847360", got)
		}
		if got := decodeBound(t, got, "-max_alloc"); got != 100663296 {
			t.Errorf("the self-check ran with -max_alloc %d, want 100663296", got)
		}
		// maxProbeStreams' own value, unexported and so pinned as a literal
		// here on the same convention: sixty-four, chosen against real
		// content rather than derived (see ffprobe.go's own comment).
		if got := decodeBound(t, got, "-max_streams"); got != 64 {
			t.Errorf("the self-check ran with -max_streams %d, want 64", got)
		}
	})
}
