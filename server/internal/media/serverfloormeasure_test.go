// The measurement harness for the RLIMIT_AS floor of the mediaserver binary
// itself (#217), the companion to memoryceilingmeasure_test.go's ffprobe and
// ffmpeg ceilings. Like that harness it asserts nothing about this package:
// it reports, through t.Logf, the smallest address-space limit under which the
// server still works, so that an operator's LimitAS= or `ulimit -v` can be
// sized against it (deploy/addon/README.md, "Sizing an address-space limit").
//
// It lives beside the ffmpeg harness rather than in cmd/mediaserver so one
// run inside the add-on image reports every number the sizing rests on, and
// so it reuses that harness's search, ladder and realistic film. It is skipped
// unless MEDIAPLAYER_MEASURE_MEMORY_CEILING=1 and
// MEDIAPLAYER_MEASURE_SERVER_BINARY names the mediaserver to measure — a path,
// or a bare name looked up on PATH — on linux with ffprobe and ffmpeg on PATH:
//
//	env GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server test -c -o <dir>/media.test ./internal/media/
//	docker run --rm --cpuset-cpus 0-3 --entrypoint <dir>/media.test -e MEDIAPLAYER_MEASURE_MEMORY_CEILING=1 \
//	    -e MEDIAPLAYER_MEASURE_SERVER_BINARY=mediaserver \
//	    -v <dir>:<dir> mediaplayer-addon:dev -test.run MeasureServerFloor -test.v -test.timeout 30m
//
// The ceiling is applied the way an operator applies one, by a shell's
// `ulimit -v` before exec, which sets the soft and the hard limit together as
// systemd's LimitAS= does. internal/memlimit's trampoline cannot stand in: it
// hands its target none of its own environment, and the server reads where its
// configuration lives from MEDIAPLAYER_CONFIG.
//
// What it reports:
//  1. the boot floor: the smallest ceiling under which `mediaserver --version`
//     exits 0 — the Go runtime's own start-up plus every package's init, before
//     any of main's work
//  2. the serve floor: the smallest ceiling under which the server starts from
//     a one-film library, answers /healthz, and completes a scan that indexes
//     the film and caches its frame. Every ffprobe and ffmpeg the scan and the
//     start-up self-checks fork runs under the lower of the server's ceiling and
//     its own (memlimit's clamp), so this floor already includes them — and the
//     trampoline that starts each one, a second mediaserver booting under the
//     server's own ceiling, which is why this floor sits above the boot floor
//     and moves by a few rungs between runs
//  3. the server's own peak resident set across that scan with no ceiling, the
//     figure the Pi's physical memory pays for it
//  4. boot and serve at every rung of measureLadder, so runs compare row for row
//
// The rule that turns the report into a recommendation: the smallest LimitAS=
// worth setting is the serve floor plus a quarter of headroom, the margin
// TestIntegrationMemoryLimitAdmitsRealisticMultiTrack keeps over start-up,
// rounded up, and never below ExtractMemoryLimit, since a parent limit below
// it quietly lowers every extraction's ceiling with it.
package media_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
)

// serverBinaryEnv names the mediaserver binary the harness measures.
const serverBinaryEnv = "MEDIAPLAYER_MEASURE_SERVER_BINARY"

// serverAdminToken is the admin token the measured server is configured with.
// It guards nothing but a temporary server bound to loopback for one run, and
// is drawn from crypto/rand per test binary so another local user who can
// reach that loopback port cannot drive the server's admin routes with a token
// read from this source.
var serverAdminToken = rand.Text()

// serverRunTimeout bounds one start, scan and shutdown. A realistic film
// scans in seconds; a server wedged under a tight ceiling must not hold the
// search for the whole -test.timeout.
const serverRunTimeout = 2 * time.Minute

// ulimitScript applies the ceiling given as its first argument, in KiB, and
// execs the rest of its arguments. `ulimit -v` without -S or -H sets both the
// soft and the hard limit.
const ulimitScript = `ulimit -v "$1" && shift && exec "$@"`

// TestMeasureServerFloor runs the measurement. See the file comment.
func TestMeasureServerFloor(t *testing.T) {
	if os.Getenv(measureCeilingEnv) != "1" {
		t.Skipf("skipping: set %s=1 to measure the RLIMIT_AS floor of the server", measureCeilingEnv)
	}
	binary := os.Getenv(serverBinaryEnv)
	if binary == "" {
		t.Skipf("skipping: set %s to the mediaserver binary to measure", serverBinaryEnv)
	}
	realffmpeg.RequireLinuxX264(t)

	fixture := realisticFixture(t)

	bootFloor := searchCeiling(func(limit uint64) bool { return bootUnder(t, binary, limit) == nil })
	serveFloor := searchCeiling(func(limit uint64) bool {
		_, err := serveUnder(t, binary, fixture, limit)
		return err == nil
	})
	t.Logf("server floor: boots under %s, serves and scans under %s", mib(bootFloor), mib(serveFloor))
	t.Logf("shipped: ProbeMemoryLimit %s, ExtractMemoryLimit %s",
		mib(media.ProbeMemoryLimit), mib(media.ExtractMemoryLimit))

	peak, err := serveUnder(t, binary, fixture, 0)
	t.Logf("server unbounded: %s; peak RSS across the scan %s", outcome(err), peak)

	for _, rung := range measureLadder {
		limit := rung << 20
		_, serveErr := serveUnder(t, binary, fixture, limit)
		t.Logf("server @ %4d MiB: boot %s; serve %s", rung, outcome(bootUnder(t, binary, limit)), outcome(serveErr))
	}
}

// ulimitKiB converts a byte ceiling into the KiB `ulimit -v` takes, rounding
// down so the ceiling the shell applies never exceeds the one requested.
func ulimitKiB(limit uint64) uint64 {
	return limit >> 10
}

// listeningAddr returns the address of the server's "listening" log line, the
// one that says which port a server started on port 0 was given. It reports
// false for every other line, including one whose message only starts with
// the word.
func listeningAddr(line string) (string, bool) {
	listening, addr := false, ""
	for field := range strings.FieldsSeq(line) {
		if field == "msg=listening" {
			listening = true
		} else if value, ok := strings.CutPrefix(field, "addr="); ok {
			addr = value
		}
	}
	if !listening || addr == "" {
		return "", false
	}
	return addr, true
}

// underCeiling builds the command that runs binary with args under limit,
// 0 meaning no ceiling at all.
func underCeiling(ctx context.Context, limit uint64, binary string, args ...string) *exec.Cmd {
	if limit == 0 {
		return exec.CommandContext(ctx, binary, args...)
	}
	// "sh" fills the script's $0, so the KiB count lands in $1 as ulimitScript expects.
	shellArgs := append([]string{"-c", ulimitScript, "sh", strconv.FormatUint(ulimitKiB(limit), 10), binary}, args...)
	return exec.CommandContext(ctx, "/bin/sh", shellArgs...)
}

// bootUnder runs `binary --version` under limit and reports why it did not
// print a version, or nil when it did.
func bootUnder(t *testing.T, binary string, limit uint64) error {
	t.Helper()

	cmd := underCeiling(t.Context(), limit, binary, "--version")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%w: %s", err, firstLine(stderr.String()))
	}
	// cmd/mediaserver's versionString starts every form it prints with "mediaserver".
	if !strings.HasPrefix(string(out), "mediaserver") {
		return fmt.Errorf("unexpected --version output %q", out)
	}
	return nil
}

// firstLine returns s up to its first newline, for an error that would
// otherwise carry a whole Go runtime traceback.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// serveUnder starts binary under limit against a library holding fixture,
// waits for it to listen, checks /healthz, runs one scan to completion and
// checks the film was indexed and its frame cached. It returns the server's
// peak resident set as the kernel reports it just before shutdown, and why the
// run did not get that far, or nil when it did.
func serveUnder(t *testing.T, binary string, fixture measureFixture, limit uint64) (string, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), serverRunTimeout)
	defer cancel()

	dataDir := filepath.Join(t.TempDir(), "data")
	configPath, err := writeServerConfig(t, dataDir, fixture.root)
	if err != nil {
		return "n/a", err
	}

	cmd := underCeiling(ctx, limit, binary)
	// PATH lets the server find ffprobe and ffmpeg, and the shell resolve a bare
	// binary name; nothing else of the test's environment reaches the server.
	cmd.Env = []string{"MEDIAPLAYER_CONFIG=" + configPath, "PATH=" + os.Getenv("PATH")}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "n/a", err
	}
	if err := cmd.Start(); err != nil {
		return "n/a", err
	}

	log := &serverLog{}
	addrs := make(chan string, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			log.add(line)
			if addr, ok := listeningAddr(line); ok {
				select {
				case addrs <- addr:
				default:
				}
			}
		}
		// A line past bufio.Scanner's limit ends the loop with the pipe still
		// open; drain it so the server never blocks writing its log.
		_, _ = io.Copy(io.Discard, stderr)
	}()
	exited := make(chan error, 1)
	go func() {
		// Wait closes the stderr pipe, so it waits for the reader's EOF
		// (os/exec StderrPipe docs).
		<-readDone
		exited <- cmd.Wait()
	}()

	// The exit status is discarded on purpose: SIGTERM and Kill both make Wait
	// report a non-nil error, so it says nothing about the measurement. The
	// receive cannot be written `_ = <-exited` either, which staticcheck's S1005
	// rewrites back to the bare form.
	stop := func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited: //nolint:errcheck // see above
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited //nolint:errcheck // see above
		}
	}

	var addr string
	select {
	case addr = <-addrs:
	case err := <-exited:
		return "n/a", fmt.Errorf("exited before listening (%w): %s", err, log.last())
	case <-ctx.Done():
		stop()
		return "n/a", fmt.Errorf("never listened: %s", log.last())
	}

	runErr := exerciseServer(ctx, "http://"+addr, dataDir)
	// INVARIANT: read before stop, while Wait has not reaped the pid; it is the
	// server's own pid only because ulimitScript execs, so VmHWM and stop's
	// SIGTERM both reach the server.
	peak := peakRSS(cmd.Process.Pid)
	stop()
	if runErr != nil {
		return peak, fmt.Errorf("%w: %s", runErr, log.last())
	}
	return peak, nil
}

// writeServerConfig writes the measured server's configuration — loopback on
// a port the kernel picks, dataDir, one movie library at root, the admin
// token — and returns its path. JSON, which the server's YAML loader reads as
// it is, the way deploy/addon/options-to-config.jq writes it.
func writeServerConfig(t *testing.T, dataDir, root string) (string, error) {
	t.Helper()

	document := map[string]any{
		"http":      map[string]any{"addr": "127.0.0.1:0"},
		"data":      map[string]any{"dir": dataDir},
		"libraries": []map[string]any{{"name": "Filme", "type": "movie", "path": root}},
		"admin":     map[string]any{"token": serverAdminToken},
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return "", err
	}
	path := filepath.Join(t.TempDir(), "mediaserver.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// scanStatus is the part of the contract's ScanStatus the harness reads.
type scanStatus struct {
	// State is idle, running, completed or failed.
	State string `json:"state"`
	// FilesAdded is how many files the run indexed for the first time.
	FilesAdded int `json:"filesAdded"`
	// Error is why a failed run failed.
	Error *string `json:"error"`
}

// exerciseServer checks /healthz, starts a scan, polls it until it is no
// longer running, and checks it indexed exactly one file and cached one frame
// under dataDir.
func exerciseServer(ctx context.Context, base, dataDir string) error {
	health, err := adminRequest(ctx, http.MethodGet, base+"/healthz")
	if err != nil {
		return fmt.Errorf("healthz: %w", err)
	}
	if health != http.StatusOK {
		return fmt.Errorf("healthz answered %d", health)
	}

	started, err := adminRequest(ctx, http.MethodPost, base+"/api/v1/admin/scan")
	if err != nil {
		return fmt.Errorf("starting the scan: %w", err)
	}
	if started != http.StatusAccepted {
		return fmt.Errorf("starting the scan answered %d", started)
	}

	status, err := awaitScan(ctx, base)
	if err != nil {
		return err
	}
	if status.State != "completed" {
		reason := ""
		if status.Error != nil {
			reason = *status.Error
		}
		return fmt.Errorf("scan ended %s: %s", status.State, reason)
	}
	if status.FilesAdded != 1 {
		return fmt.Errorf("scan indexed %d files, want 1", status.FilesAdded)
	}

	// Mirrors config's thumbnailDirName under data.dir; a rename there fails
	// every rung here.
	frames, err := os.ReadDir(filepath.Join(dataDir, "thumbnails"))
	if err != nil {
		return fmt.Errorf("reading the frame cache: %w", err)
	}
	if len(frames) != 1 {
		return fmt.Errorf("scan cached %d frames, want 1", len(frames))
	}
	return nil
}

// adminRequest sends one bodyless request with the admin token and returns the
// status it was answered with.
func adminRequest(ctx context.Context, method, url string) (int, error) {
	resp, err := adminDo(ctx, method, url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// adminDo sends one bodyless request with the admin token and returns the
// response, whose body the caller closes.
func adminDo(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+serverAdminToken)
	return http.DefaultClient.Do(req)
}

// awaitScan polls the scan status until the run is no longer running.
func awaitScan(ctx context.Context, base string) (scanStatus, error) {
	for {
		resp, err := adminDo(ctx, http.MethodGet, base+"/api/v1/admin/scan/status")
		if err != nil {
			return scanStatus{}, fmt.Errorf("polling the scan: %w", err)
		}
		var status scanStatus
		decodeErr := json.NewDecoder(resp.Body).Decode(&status)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return scanStatus{}, fmt.Errorf("scan status answered %d", resp.StatusCode)
		}
		if decodeErr != nil {
			return scanStatus{}, fmt.Errorf("decoding the scan status: %w", decodeErr)
		}
		if status.State != "running" {
			return status, nil
		}
		select {
		case <-ctx.Done():
			return scanStatus{}, errors.New("scan did not finish in time")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// peakRSS returns the peak resident set /proc reports for pid (VmHWM), or why
// it could not be read.
func peakRSS(pid int) string {
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return fmt.Sprintf("n/a (%v)", err)
	}
	for line := range strings.SplitSeq(string(status), "\n") {
		if value, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			return strings.TrimSpace(value)
		}
	}
	return "n/a (no VmHWM)"
}

// serverLog keeps the measured server's most recent log lines, so a failed
// run can say why without dumping the whole log.
type serverLog struct {
	// mu guards lines.
	mu sync.Mutex
	// lines is the tail of the log, oldest first.
	lines []string
}

// serverLogTail is how many lines serverLog keeps.
const serverLogTail = 3

// add appends line, dropping the oldest beyond serverLogTail.
func (l *serverLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, line)
	if len(l.lines) > serverLogTail {
		l.lines = l.lines[len(l.lines)-serverLogTail:]
	}
}

// last returns the kept lines joined with " | ".
func (l *serverLog) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return strings.Join(l.lines, " | ")
}

// TestServerFloorUlimitKiB pins ulimitKiB's rounding: down, so the ceiling the
// shell applies never exceeds the one the harness requested.
func TestServerFloorUlimitKiB(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// limit is the requested ceiling in bytes.
		limit uint64
		// want is the kibibyte count ulimitKiB must return for it.
		want uint64
	}{
		{name: "exact mebibytes", limit: 768 << 20, want: 786432},
		{name: "partial kibibyte rounds down", limit: 1<<20 + 1023, want: 1024},
		{name: "less than one kibibyte is zero", limit: 1023, want: 0},
		{name: "zero stays zero", limit: 0, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := ulimitKiB(tt.limit); got != tt.want {
				t.Errorf("ulimitKiB(%d) = %d, want %d", tt.limit, got, tt.want)
			}
		})
	}
}

// TestServerFloorListeningAddr pins listeningAddr: it reports the addr of the
// line whose msg is exactly "listening", and nothing for any other line.
func TestServerFloorListeningAddr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// line is one line of the server's slog text log.
		line string
		// wantAddr is the address listeningAddr must return.
		wantAddr string
		// wantOK is whether listeningAddr must report a listening line.
		wantOK bool
	}{
		{
			name:     "IPv4 address last on the line",
			line:     "time=2026-11-16T12:00:00.000Z level=INFO msg=listening addr=127.0.0.1:43211",
			wantAddr: "127.0.0.1:43211",
			wantOK:   true,
		},
		{
			name:     "IPv6 address in brackets",
			line:     "time=2026-11-16T12:00:00.000Z level=INFO msg=listening addr=[::1]:8080",
			wantAddr: "[::1]:8080",
			wantOK:   true,
		},
		{
			name:     "address followed by another attribute",
			line:     "time=2026-11-16T12:00:00.000Z level=INFO msg=listening addr=127.0.0.1:1 extra=x",
			wantAddr: "127.0.0.1:1",
			wantOK:   true,
		},
		{
			name: "quoted message that starts with listening",
			line: `time=2026-11-16T12:00:00.000Z level=ERROR msg="listening failed" addr=127.0.0.1:1`,
		},
		{
			name: "different message carrying an address",
			line: "time=2026-11-16T12:00:00.000Z level=INFO msg=ready addr=127.0.0.1:1",
		},
		{
			name: "empty line",
			line: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			addr, ok := listeningAddr(tt.line)
			if addr != tt.wantAddr || ok != tt.wantOK {
				t.Errorf("listeningAddr(%q) = (%q, %t), want (%q, %t)", tt.line, addr, ok, tt.wantAddr, tt.wantOK)
			}
		})
	}
}
