// export_test.go exposes three constructors this package's own tests use
// throughout: NewForTest, NewThumbnailerForTest and
// NewSubtitleConverterForTest build a Prober, Thumbnailer or
// SubtitleConverter exactly as New, NewThumbnailer and NewSubtitleConverter
// do, except with each options type's SkipArgvSelfCheck already set
// — a convenience over spelling that field out at every one of this
// package's own fake-binary call sites, not a second mechanism: the field
// itself is public API (see its own doc comment), because internal/scanner's
// fake-ffprobe harness needs the identical exemption from outside this
// package, where a _test.go file cannot reach it.
//
// The three RunAsForTest accessors below read back the child identity each
// constructor carried (#717), and SetTrampolineSelfForTest swaps the
// memory-limit trampoline a Prober execs for a stand-in (#788).
//
// The _test.go suffix here keeps every helper in this file out of every
// non-test build — SetTrampolineSelfForTest's unchecked mutation above all —
// so only this package's own test binary carries them.
package media

import "time"

// NewForTest is New with Options.SkipArgvSelfCheck forced true.
//
// This package's own fake-ffprobe harness (media_test.go's newFake, and
// every scenario built on it) is a #!/bin/sh script whose canned exit
// status, stdout and stderr exist to test Probe's own handling of a real
// process's failures — a non-zero exit, a signal, output past a cap — not to
// answer a self-check plausibly. Running the real check against it would
// break two things at once: a scenario that stages a non-zero exit on
// purpose to test Probe's handling of a rejected file would instead fail at
// construction, before Probe is ever called; and each check's own
// invocation would overwrite the fixed file recordedArguments reads back,
// corrupting every scenario that asserts on the recorded argv —
// TestExtractArguments most visibly, but also every "ffmpeg/ffprobe was
// never started" assertion a scenario makes by checking that file does not
// exist yet. Every scenario in this package that builds a Prober against the
// fake harness therefore goes through this rather than through New.
//
// A binary standing in for a real one and known to answer any argv the same
// way regardless of content — such as a literal "#!/bin/sh\nexit 0\n", used
// once in media_test.go to check Binary()'s own resolution — has no such
// conflict and may still be built through New directly.
func NewForTest(opts Options) (*Prober, error) {
	opts.SkipArgvSelfCheck = true
	return New(opts)
}

// NewThumbnailerForTest is NewThumbnailer with
// ThumbnailOptions.SkipArgvSelfCheck forced true. See NewForTest's own
// comment: the same fake-ffmpeg harness (thumbnail_test.go's newFakeExtract)
// needs the same exemption, for the same two reasons.
func NewThumbnailerForTest(opts ThumbnailOptions) (*Thumbnailer, error) {
	opts.SkipArgvSelfCheck = true
	return NewThumbnailer(opts)
}

// NewSubtitleConverterForTest is NewSubtitleConverter with
// SubtitleConverterOptions.SkipArgvSelfCheck forced true, for the fake-ffmpeg
// harness in webvtt_test.go, on NewForTest's terms.
func NewSubtitleConverterForTest(opts SubtitleConverterOptions) (*SubtitleConverter, error) {
	opts.SkipArgvSelfCheck = true
	return NewSubtitleConverter(opts)
}

// RunAsForTest returns the child identity New carried over from
// Options.RunAs, nil when none was configured, so childcmd_internal_test.go
// can assert the constructor kept it without starting a child (#717).
func (p *Prober) RunAsForTest() *Identity { return p.runAs }

// RunAsForTest is Prober.RunAsForTest's counterpart for NewThumbnailer and
// ThumbnailOptions.RunAs.
func (t *Thumbnailer) RunAsForTest() *Identity { return t.runAs }

// RunAsForTest is Prober.RunAsForTest's counterpart for NewSubtitleConverter
// and SubtitleConverterOptions.RunAs.
func (c *SubtitleConverter) RunAsForTest() *Identity { return c.runAs }

// SetTrampolineSelfForTest replaces the executable a Prober built with a
// nonzero Options.MemoryLimit runs as its memory-limit trampoline, after New
// resolved it to this test binary. descriptorconfirm_test.go puts a #!/bin/sh
// stand-in there to stage a trampoline that fails in ways the real one cannot
// be made to on demand — one that drops fd 3 before the exec, one that exits
// with memlimit's own failure code — and so prove Probe's descriptor
// confirmation runs through the same trampoline the probe it confirms did
// (#788). It does not re-run any of New's checks against the replacement.
func (p *Prober) SetTrampolineSelfForTest(self string) { p.trampoline.self = self }

// ProbeArgsForTest returns the argv probeArgs builds, unmodified.
//
// integration_test.go's TestIntegrationProbeDecodeBound is package
// media_test and so cannot call the unexported probeArgs directly; this is
// what lets it derive its control run's argv from what Probe actually runs
// rather than carry a hand-copied list of the same flags. A hand-copied list
// only stays "probeArgs minus the three bounding flags" for as long as
// nobody edits probeArgs without also editing the copy, and nothing checked
// that — this exists so the control follows probeArgs' real shape instead
// (#214).
func ProbeArgsForTest() []string {
	return probeArgs(probeDescriptorPath)
}

// ThumbnailArgsForTest returns the argv thumbnailArgs builds for offset and
// streamIndex, reading from the same descriptor path Extract hands it.
//
// memoryceilingmeasure_test.go is package media_test and so cannot call the
// unexported thumbnailArgs; this lets it run ffmpeg unbounded with exactly
// the flags Extract runs, its operand pointed at the fixture's path, and so
// report the extraction child's peak resident set beside ffprobe's (#742),
// for the reason ProbeArgsForTest exists: a hand-copied argv would drift.
func ThumbnailArgsForTest(offset time.Duration, streamIndex int) []string {
	return thumbnailArgs(offset, streamIndex, probeDescriptorPath)
}

// WebVTTArgsForTest returns the argv webvttArgs builds to convert the embedded
// subtitle stream mapSpec selects, reading from the same descriptor path
// ThumbnailArgsForTest names.
//
// It exists for ThumbnailArgsForTest's reason: memoryceilingmeasure_test.go
// runs the conversion child unbounded with exactly the flags the scanner's
// conversion runs, its operand pointed at the fixture's path, and reports its
// peak resident set beside the other two children's (#951). Embedded only (an
// empty demuxer): a sidecar conversion is not measured.
func WebVTTArgsForTest(mapSpec string) []string {
	return webvttArgs("", mapSpec, probeDescriptorPath)
}
