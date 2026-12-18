// Tests for posterArgs, the argv every ComposePoster run hands ffmpeg (ADR
// 0043, #75).
//
// The poster run decodes bytes a writer on the share chose, so its argv is a
// security boundary: two allow lists that admit still images only, the
// resource bounds the frame run carries, and no name of any file. Most of
// those flags are input options, and ffmpeg takes them after -i without a
// word — where they bind the output instead and bound nothing — so position is
// asserted, not just presence.
//
// Package media, not media_test: posterArgs is unexported, and these
// properties are about the list it builds, which no exported path returns.
// poster_test.go proves through the fake ffmpeg that ComposePoster runs this
// argv, and through a real one that it composes a cover.
//
// Scenarios:
//  1. the argv admits still images only — checks: the value following
//     -format_whitelist is jpeg_pipe,png_pipe, following -codec_whitelist is
//     mjpeg,png, and following -protocol_whitelist is file
//  2. the decode is bounded as a frame's is — checks: -max_pixels and
//     -max_alloc carry positive integers no larger than maxDecodePixels and
//     maxDecodeAlloc, -threads, -filter_threads and -filter_complex_threads
//     carry 1, and -nostdin is present
//  3. every allow list and bound is an input option — checks: the index of
//     -format_whitelist, -codec_whitelist, -protocol_whitelist, -max_pixels,
//     -max_alloc, -threads, -filter_threads and -filter_complex_threads against
//     the index of -i
//  4. one image of one input goes to standard output — checks: -i appears
//     once and is followed by the operand passed in, -frames:v carries 1, and
//     the last argument is "-"
//  5. no file is named — checks: every argument that begins with a slash is
//     the operand
//  6. the background is cropped to 16:9 before it is scaled, never scaled to
//     cover first — checks: in the -filter_complex value's [fill]…[background]
//     chain, the first filter is crop=, crop= stands before scale=, and
//     force_original_aspect_ratio=increase is absent
//  7. the poster's colour profile is dropped from the composed picture —
//     checks: the -filter_complex value's last chain carries overlay= and ends
//     with sidedata=mode=delete:type=ICC_PROFILE
//
// Out of scope:
//   - The rest of the filter graph and the encoder flags: what the cover looks
//     like is poster_test.go's scenarios 8 and 9, and that no profile reaches
//     it is its scenario 13, against a real ffmpeg.
//   - Exact values of the two bounds: the spec fixes neither, and a poster
//     may never be granted more than a frame, which is what is asserted.
package media

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// posterOperand is the operand the scenarios hand posterArgs: a descriptor
// path other than probeDescriptorPath, so an argv that ignored its parameter
// and named /dev/fd/3 itself would fail scenario 4.
const posterOperand = "/dev/fd/7"

// flagValue returns the argument following the first occurrence of flag in
// argv, failing the test when flag is absent or last.
func flagValue(t *testing.T, argv []string, flag string) string {
	t.Helper()

	at := slices.Index(argv, flag)
	if at < 0 {
		t.Fatalf("posterArgs() = %v, want it to carry %s", argv, flag)
	}
	if at == len(argv)-1 {
		t.Fatalf("posterArgs() = %v, want %s followed by a value", argv, flag)
	}
	return argv[at+1]
}

// TestPosterArgsAllowLists covers scenario 1 in the file header.
func TestPosterArgsAllowLists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// flag is the allow list asserted.
		flag string
		// want is the value it must carry.
		want string
		// why is what goes wrong without it.
		why string
	}{
		{
			flag: "-format_whitelist",
			want: "jpeg_pipe,png_pipe",
			why:  "the demuxer is chosen by content, so a poster.jpg holding an ffconcat script would open the files it names",
		},
		{
			flag: "-codec_whitelist",
			want: "mjpeg,png",
			why:  "only the two still-image decoders may run over bytes the household wrote",
		},
		{
			flag: "-protocol_whitelist",
			want: "file",
			why:  "the descriptor is opened through the file protocol, and nothing may reach the network",
		},
	}

	for _, tc := range tests {
		t.Run(tc.flag+" admits only "+tc.want, func(t *testing.T) {
			// Attributes checked: the argument following tc.flag.
			t.Parallel()

			if got := flagValue(t, posterArgs(posterOperand), tc.flag); got != tc.want {
				t.Errorf("%s is %q, want %q: %s", tc.flag, got, tc.want, tc.why)
			}
		})
	}
}

// TestPosterArgsBounds covers scenario 2 in the file header.
func TestPosterArgsBounds(t *testing.T) {
	t.Parallel()

	t.Run("the pixel and allocation bounds are no looser than a frame's", func(t *testing.T) {
		// Attributes checked: the integers following -max_pixels and
		// -max_alloc against 0 and against maxDecodePixels and maxDecodeAlloc.
		t.Parallel()

		argv := posterArgs(posterOperand)
		for _, bound := range []struct {
			// flag is the bounding flag.
			flag string
			// ceiling is the frame run's own value, which a poster may not exceed.
			ceiling int
		}{
			{flag: "-max_pixels", ceiling: maxDecodePixels},
			{flag: "-max_alloc", ceiling: maxDecodeAlloc},
		} {
			raw := flagValue(t, argv, bound.flag)
			value, err := strconv.Atoi(raw)
			if err != nil {
				t.Errorf("%s is %q, want an integer: ffmpeg refuses the whole command line otherwise", bound.flag, raw)
				continue
			}
			if value <= 0 || value > bound.ceiling {
				t.Errorf("%s is %d, want a positive value no larger than the frame run's %d: a poster "+
					"header can claim any size, and the Pi has one gigabyte", bound.flag, value, bound.ceiling)
			}
		}
	})

	t.Run("the decode and the filter graph each get one thread", func(t *testing.T) {
		// Attributes checked: the arguments following -threads, -filter_threads
		// and -filter_complex_threads.
		t.Parallel()

		// -filter_complex_threads is the one that binds: the poster's graph is a
		// -filter_complex graph, which ignores -filter_threads and otherwise
		// takes one thread per core.
		argv := posterArgs(posterOperand)
		for _, flag := range []string{"-threads", "-filter_threads", "-filter_complex_threads"} {
			if got := flagValue(t, argv, flag); got != "1" {
				t.Errorf("%s is %q, want \"1\": the Pi may be range-serving a film while a scan composes covers", flag, got)
			}
		}
	})

	t.Run("ffmpeg does not read this process's standard input", func(t *testing.T) {
		// Attributes checked: that -nostdin is present.
		t.Parallel()

		if argv := posterArgs(posterOperand); !slices.Contains(argv, "-nostdin") {
			t.Errorf("posterArgs() = %v, want -nostdin", argv)
		}
	})
}

// TestPosterArgsInputOptions covers scenario 3 in the file header.
func TestPosterArgsInputOptions(t *testing.T) {
	// Attributes checked: the index of each flag below against the index of -i.
	t.Parallel()

	argv := posterArgs(posterOperand)
	input := slices.Index(argv, "-i")
	if input < 0 {
		t.Fatalf("posterArgs() = %v, want an -i", argv)
	}
	for _, flag := range []string{
		"-format_whitelist", "-codec_whitelist", "-protocol_whitelist",
		"-max_pixels", "-max_alloc", "-threads", "-filter_threads", "-filter_complex_threads",
	} {
		switch at := slices.Index(argv, flag); {
		case at < 0:
			t.Errorf("posterArgs() = %v, want %s", argv, flag)
		case at > input:
			t.Errorf("%s is at %d and -i at %d, want it before the input: past -i it configures the "+
				"output and the poster is decoded unbounded", flag, at, input)
		}
	}
}

// TestPosterArgsOutput covers scenario 4 in the file header.
func TestPosterArgsOutput(t *testing.T) {
	// Attributes checked: the number of -i arguments and the one following it,
	// the argument following -frames:v, and the last argument.
	t.Parallel()

	argv := posterArgs(posterOperand)
	inputs := 0
	for _, arg := range argv {
		if arg == "-i" {
			inputs++
		}
	}
	if n := inputs; n != 1 {
		t.Errorf("posterArgs() = %v carries %d -i arguments, want exactly one: the poster is the "+
			"only input", argv, n)
	}
	if got := flagValue(t, argv, "-i"); got != posterOperand {
		t.Errorf("-i is %q, want the operand passed in, %q — the descriptor attachDescriptor derived", got, posterOperand)
	}
	if got := flagValue(t, argv, "-frames:v"); got != "1" {
		t.Errorf("-frames:v is %q, want \"1\": a cover is one image", got)
	}
	if got := argv[len(argv)-1]; got != "-" {
		t.Errorf("the last argument is %q, want \"-\": the cover goes to standard output, so ffmpeg "+
			"writes nowhere on this machine's disk", got)
	}
}

// TestPosterArgsNameNoFile covers scenario 5 in the file header.
func TestPosterArgsNameNoFile(t *testing.T) {
	// Attributes checked: every argument beginning with a slash, against the
	// operand.
	t.Parallel()

	for _, arg := range posterArgs(posterOperand) {
		if strings.HasPrefix(arg, "/") && arg != posterOperand {
			t.Errorf("posterArgs() carries %q, want no path but the operand: a name on ffmpeg's "+
				"command line is one a substitution on the share can win against", arg)
		}
	}
}

// backgroundChain returns the filters of the -filter_complex value's
// background branch: what stands between the [fill] label that opens the
// chain and the [background] label that closes it. The split that produces
// [fill] also names it, so the chain is found by the semicolon before it.
func backgroundChain(t *testing.T, graph string) string {
	t.Helper()

	_, chain, ok := strings.Cut(graph, ";[fill]")
	if !ok {
		t.Fatalf("-filter_complex is %q, want a chain that opens with [fill]", graph)
	}
	chain, _, ok = strings.Cut(chain, "[background]")
	if !ok {
		t.Fatalf("-filter_complex is %q, want the [fill] chain to close with [background]", graph)
	}
	return chain
}

// TestPosterArgsFilterGraph covers scenarios 6 and 7 in the file header.
func TestPosterArgsFilterGraph(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// check asserts on the -filter_complex value.
		check func(t *testing.T, graph string)
	}{
		{
			// Scenario 6. Scaled to cover the card first, a 16x4000 strip that
			// -max_pixels admits becomes a 640x160000 frame — a few hundred
			// megabytes no decoder bound limits, on a Pi with one gigabyte.
			name: "the background is cropped to 16:9 before it is scaled, so no frame outgrows the poster",
			check: func(t *testing.T, graph string) {
				t.Helper()
				// Attributes checked: the first filter of the background chain,
				// the order of crop= and scale= in it, and the absence of
				// force_original_aspect_ratio=increase.
				chain := backgroundChain(t, graph)
				if !strings.HasPrefix(chain, "crop=") {
					t.Errorf("the background chain is %q, want it to open with crop=: any filter before "+
						"the crop works on the poster's full, possibly extreme, shape", chain)
				}
				crop, scale := strings.Index(chain, "crop="), strings.Index(chain, "scale=")
				if crop < 0 || scale < 0 || crop > scale {
					t.Errorf("the background chain is %q, want crop= before scale=: scaling first builds "+
						"a frame larger than the poster and the cover", chain)
				}
				if strings.Contains(chain, "force_original_aspect_ratio=increase") {
					t.Errorf("the background chain is %q, want no scale-to-cover: that is the enlargement "+
						"the crop exists to avoid", chain)
				}
			},
		},
		{
			// Scenario 7. The MJPEG encoder writes a profile it is handed back
			// out verbatim, into a file getImage serves without a credential.
			name: "the composed picture drops the poster's colour profile last",
			check: func(t *testing.T, graph string) {
				t.Helper()
				// Attributes checked: that the last chain carries overlay= and
				// ends with the sidedata filter.
				const drop = ",sidedata=mode=delete:type=ICC_PROFILE"
				last := graph[strings.LastIndex(graph, ";")+1:]
				if !strings.Contains(last, "overlay=") {
					t.Fatalf("the graph's last chain is %q, want it to be the overlay that composes the cover", last)
				}
				if !strings.HasSuffix(last, drop) {
					t.Errorf("the graph's last chain is %q, want it to end with %q: a profile dropped on "+
						"one branch alone still reaches the cover through the other", last, drop[1:])
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.check(t, flagValue(t, posterArgs(posterOperand), "-filter_complex"))
		})
	}
}
