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
// portraitPosterArgs, the argv of ComposePortraitPoster (#86: a series card in
// portrait shape, the poster cropped to 2:3 and nothing added around it):
//
//  8. the portrait run is bounded and allow-listed exactly as the cover run is
//     — checks: every flag posterArgs carries before -i is carried by
//     portraitPosterArgs before its own -i, with the same value
//  9. one image of one input goes to standard output — checks: -i appears once
//     and is followed by the operand passed in, -frames:v carries 1, and the
//     last argument is "-"
//  10. no file is named — checks: every argument that begins with a slash is
//     the operand
//  11. the portrait is the poster cropped to 2:3 and scaled, nothing composed
//     around it — checks: the argv carries exactly one filter graph (-vf or
//     -filter_complex), it holds crop= before scale=480:720, and it holds
//     neither boxblur nor overlay
//  12. the portrait drops the poster's colour profile last — checks: the filter
//     graph ends with sidedata=mode=delete:type=ICC_PROFILE
//
// embeddedPortraitArgs, the argv of ComposeEmbeddedPortrait (#111: a film's
// own cover art, an MP4 covr atom ffprobe reports as an attached picture,
// composed into the portrait a poster file is):
//
//  13. the film is demuxed as an MP4 and its cover decoded as a still image,
//     under the portrait run's bounds — checks: every flag portraitPosterArgs
//     carries before -i is carried before embeddedPortraitArgs' own -i with
//     the same value, except -format_whitelist, whose value is thumbnailArgs'
//     (the MP4 family); -codec_whitelist is mjpeg,png
//  14. one stream of one input goes to standard output as the portrait run's
//     JPEG — checks: -i appears once and is followed by the operand passed in;
//     -map appears once, after -i, carrying 0:<index> for the indexes 0, 2 and
//     17; -frames:v carries 1; -f, -c:v, -pix_fmt and -q:v carry
//     portraitPosterArgs' values; and the last argument is "-"
//  15. no file is named — checks: every argument that begins with a slash is
//     the operand
//  16. the cover is cropped and scaled exactly as a poster file is — checks:
//     the -vf value equals portraitPosterArgs' filter graph, and
//     -filter_complex is absent
//  17. nothing seeks into the film — checks: no argument is -ss
//  18. the film's other streams are not analysed, and a poster file's run is
//     as it was — checks: -nofind_stream_info appears once in
//     embeddedPortraitArgs, before -i; posterArgs and portraitPosterArgs carry
//     neither it nor -map
//
// Out of scope:
//   - The rest of the filter graph and the encoder flags: what the cover looks
//     like is poster_test.go's scenarios 8 and 9, and that no profile reaches
//     it is its scenario 13, against a real ffmpeg. The portrait's look is
//     poster_test.go's scenarios 21 to 24.
//   - Exact values of the two bounds: the spec fixes neither, and a poster
//     may never be granted more than a frame, which is what is asserted.
//   - Whether the portrait graph is a -vf or a -filter_complex graph: one
//     chain needs no -filter_complex, and scenario 8 holds the thread flags to
//     posterArgs' whichever it is.
//   - A negative stream index in embeddedPortraitArgs: ComposeEmbeddedPortrait
//     refuses one before the argv is built, which poster_test.go asserts.
//   - Where in the argv after -i the -map stands: ffmpeg reads it as an output
//     option wherever it stands there, and scenario 14 holds it past -i.
package media

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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

// inputOptions returns every flag argv carries before its -i, each with the
// value that follows it, keyed by flag. A flag that takes no value (-nostdin,
// -hide_banner) maps to the empty string. It fails the test when argv has no
// -i.
func inputOptions(t *testing.T, argv []string) map[string]string {
	t.Helper()

	input := slices.Index(argv, "-i")
	if input < 0 {
		t.Fatalf("the argv %v carries no -i", argv)
	}
	options := make(map[string]string)
	for at := range input {
		flag := argv[at]
		if !strings.HasPrefix(flag, "-") {
			continue
		}
		value := ""
		if next := at + 1; next < input && !strings.HasPrefix(argv[next], "-") {
			value = argv[next]
		}
		options[flag] = value
	}
	return options
}

// portraitGraph returns the filter graph portraitPosterArgs carries, whichever
// of -vf and -filter_complex names it, failing the test unless exactly one of
// the two is present.
func portraitGraph(t *testing.T, argv []string) string {
	t.Helper()

	simple, complexGraph := slices.Index(argv, "-vf"), slices.Index(argv, "-filter_complex")
	switch {
	case simple >= 0 && complexGraph >= 0:
		t.Fatalf("portraitPosterArgs() = %v carries both -vf and -filter_complex, want one filter graph", argv)
	case simple >= 0:
		return flagValue(t, argv, "-vf")
	case complexGraph >= 0:
		return flagValue(t, argv, "-filter_complex")
	}
	t.Fatalf("portraitPosterArgs() = %v carries no filter graph, want -vf or -filter_complex: "+
		"the portrait is a crop and a scale, not the poster as decoded", argv)
	return ""
}

// TestPortraitPosterArgsInputOptions covers scenario 8 in the file header.
func TestPortraitPosterArgsInputOptions(t *testing.T) {
	// Attributes checked: for every flag posterArgs carries before -i, that
	// portraitPosterArgs carries it before its own -i, with the same value.
	t.Parallel()

	cover := inputOptions(t, posterArgs(posterOperand))
	portrait := inputOptions(t, portraitPosterArgs(posterOperand))
	for _, flag := range slices.Sorted(maps.Keys(cover)) {
		got, ok := portrait[flag]
		if !ok {
			t.Errorf("portraitPosterArgs() carries no %s before -i, which posterArgs does: the portrait "+
				"decodes the same untrusted poster, so it needs every allow list and bound the cover run has", flag)
			continue
		}
		if got != cover[flag] {
			t.Errorf("portraitPosterArgs() has %s %q before -i, want posterArgs' %q: a poster may be granted "+
				"no more by one run than by the other", flag, got, cover[flag])
		}
	}
}

// TestPortraitPosterArgsOutput covers scenarios 9 and 10 in the file header.
func TestPortraitPosterArgsOutput(t *testing.T) {
	t.Parallel()

	t.Run("one image of one input goes to standard output", func(t *testing.T) {
		// Attributes checked: the number of -i arguments and the one following
		// it, the argument following -frames:v, and the last argument.
		t.Parallel()

		argv := portraitPosterArgs(posterOperand)
		inputs := 0
		for _, arg := range argv {
			if arg == "-i" {
				inputs++
			}
		}
		if inputs != 1 {
			t.Errorf("portraitPosterArgs() = %v carries %d -i arguments, want exactly one", argv, inputs)
		}
		if got := flagValue(t, argv, "-i"); got != posterOperand {
			t.Errorf("-i is %q, want the operand passed in, %q", got, posterOperand)
		}
		if got := flagValue(t, argv, "-frames:v"); got != "1" {
			t.Errorf("-frames:v is %q, want \"1\": a portrait is one image", got)
		}
		if got := argv[len(argv)-1]; got != "-" {
			t.Errorf("the last argument is %q, want \"-\": the portrait goes to standard output", got)
		}
	})

	t.Run("no file is named", func(t *testing.T) {
		// Attributes checked: every argument beginning with a slash, against the
		// operand.
		t.Parallel()

		for _, arg := range portraitPosterArgs(posterOperand) {
			if strings.HasPrefix(arg, "/") && arg != posterOperand {
				t.Errorf("portraitPosterArgs() carries %q, want no path but the operand", arg)
			}
		}
	})
}

// TestPortraitPosterArgsFilterGraph covers scenarios 11 and 12 in the file
// header.
func TestPortraitPosterArgsFilterGraph(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// check asserts on the filter graph.
		check func(t *testing.T, graph string)
	}{
		{
			// Scenario 11. Cropped before it is scaled, for posterArgs' reason:
			// a strip scaled to cover 480x720 first is a frame no decoder bound
			// limits.
			name: "the poster is cropped to 2:3 before it is scaled to 480x720",
			check: func(t *testing.T, graph string) {
				t.Helper()
				// Attributes checked: the positions of crop= and scale=480:720.
				crop, scale := strings.Index(graph, "crop="), strings.Index(graph, "scale=480:720")
				if crop < 0 || scale < 0 || crop > scale {
					t.Errorf("the portrait graph is %q, want crop= before scale=480:720: the card is 2:3 "+
						"at 480x720, and a crop after the scale works on a frame larger than the poster", graph)
				}
			},
		},
		{
			// Scenario 11. The portrait card shows the poster itself; what the
			// cover adds around a poster is what the household saw as borders.
			name: "nothing is composed around the poster",
			check: func(t *testing.T, graph string) {
				t.Helper()
				// Attributes checked: the absence of boxblur and overlay.
				for _, filter := range []string{"boxblur", "overlay"} {
					if strings.Contains(graph, filter) {
						t.Errorf("the portrait graph is %q, want no %s: the portrait is the poster "+
							"cropped and scaled, with no blurred copy behind it", graph, filter)
					}
				}
			},
		},
		{
			// Scenario 12, posterArgs' scenario 7 for the portrait.
			name: "the portrait drops the poster's colour profile last",
			check: func(t *testing.T, graph string) {
				t.Helper()
				// Attributes checked: that the graph ends with the sidedata filter.
				const drop = "sidedata=mode=delete:type=ICC_PROFILE"
				if !strings.HasSuffix(graph, drop) {
					t.Errorf("the portrait graph is %q, want it to end with %q: the MJPEG encoder writes "+
						"a profile it is handed back out, into a file getImage serves without a credential",
						graph, drop)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.check(t, portraitGraph(t, portraitPosterArgs(posterOperand)))
		})
	}
}

// embeddedStreamIndex is the cover's stream index the embedded-portrait
// scenarios hand embeddedPortraitArgs where the index is not what they vary:
// the index an MP4's covr atom gets behind a feature and a sound track, and
// not 0, so an argv that ignored its parameter and mapped 0:0 would show.
const embeddedStreamIndex = 2

// TestEmbeddedPortraitArgsInputOptions covers scenario 13 in the file header.
func TestEmbeddedPortraitArgsInputOptions(t *testing.T) {
	t.Parallel()

	portrait := inputOptions(t, portraitPosterArgs(posterOperand))
	embedded := inputOptions(t, embeddedPortraitArgs(embeddedStreamIndex, posterOperand))
	// The frame run's demuxer list, read off its own argv so that this
	// asserts the two cannot drift rather than restating the list.
	frameDemuxers := flagValue(t, thumbnailArgs(time.Second, 0, posterOperand), "-format_whitelist")

	t.Run("every input option of the portrait run is carried, the demuxer list excepted", func(t *testing.T) {
		// Attributes checked: for every flag portraitPosterArgs carries before
		// -i other than -format_whitelist, that embeddedPortraitArgs carries it
		// before its own -i, with the same value.
		t.Parallel()

		for _, flag := range slices.Sorted(maps.Keys(portrait)) {
			if flag == "-format_whitelist" {
				continue
			}
			got, ok := embedded[flag]
			if !ok {
				t.Errorf("embeddedPortraitArgs() carries no %s before -i, which portraitPosterArgs does: the "+
					"cover is bytes the file's writer chose, decoded on the same terms a poster file is", flag)
				continue
			}
			if got != portrait[flag] {
				t.Errorf("embeddedPortraitArgs() has %s %q before -i, want portraitPosterArgs' %q: a cover "+
					"may be granted no more than a poster", flag, got, portrait[flag])
			}
		}
	})

	t.Run("the film is demuxed as an MP4, as a frame's run demuxes it", func(t *testing.T) {
		// Attributes checked: the value of -format_whitelist before -i, against
		// thumbnailArgs' own.
		t.Parallel()

		got, ok := embedded["-format_whitelist"]
		if !ok {
			t.Fatalf("embeddedPortraitArgs() carries no -format_whitelist before -i, want %q: past -i or "+
				"absent, every demuxer libavformat has may read the film", frameDemuxers)
		}
		if got != frameDemuxers {
			t.Errorf("-format_whitelist is %q, want thumbnailArgs' %q: the input is the film, not a still "+
				"image, and the still-image demuxers would refuse every MP4", got, frameDemuxers)
		}
	})

	t.Run("only the two still-image decoders may run", func(t *testing.T) {
		// Attributes checked: the value of -codec_whitelist before -i.
		t.Parallel()

		if got := embedded["-codec_whitelist"]; got != "mjpeg,png" {
			t.Errorf("-codec_whitelist is %q before -i, want \"mjpeg,png\": a covr atom holds a JPEG or a "+
				"PNG, and an index naming the feature must find no H.264 decoder to run", got)
		}
	})
}

// TestEmbeddedPortraitArgsOutput covers scenarios 14 and 15 in the file
// header.
func TestEmbeddedPortraitArgsOutput(t *testing.T) {
	t.Parallel()

	for _, index := range []int{0, embeddedStreamIndex, 17} {
		t.Run("the cover at stream "+strconv.Itoa(index)+" is the one stream mapped", func(t *testing.T) {
			// Attributes checked: the number of -map arguments, the index of -map
			// against the index of -i, and the argument following -map.
			t.Parallel()

			argv := embeddedPortraitArgs(index, posterOperand)
			mapCount := 0
			for _, arg := range argv {
				if arg == "-map" {
					mapCount++
				}
			}
			if mapCount != 1 {
				t.Errorf("embeddedPortraitArgs(%d) = %v carries %d -map arguments, want exactly one", index, argv, mapCount)
			}
			input, mapped := slices.Index(argv, "-i"), slices.Index(argv, "-map")
			if mapped < input {
				t.Errorf("-map is at %d and -i at %d, want it after the input: it selects a stream of the "+
					"input, and before -i it is an error", mapped, input)
			}
			if got, want := flagValue(t, argv, "-map"), "0:"+strconv.Itoa(index); got != want {
				t.Errorf("-map is %q, want %q: the absolute index ffprobe gave the attached picture, or "+
					"ffmpeg picks the feature, the first video stream", got, want)
			}
		})
	}

	t.Run("one image of one input goes to standard output as the portrait run's JPEG", func(t *testing.T) {
		// Attributes checked: the number of -i arguments and the one following
		// it, the argument following -frames:v, the values of -f, -c:v, -pix_fmt
		// and -q:v against portraitPosterArgs', and the last argument.
		t.Parallel()

		argv := embeddedPortraitArgs(embeddedStreamIndex, posterOperand)
		inputs := 0
		for _, arg := range argv {
			if arg == "-i" {
				inputs++
			}
		}
		if inputs != 1 {
			t.Errorf("embeddedPortraitArgs() = %v carries %d -i arguments, want exactly one: the film", argv, inputs)
		}
		if got := flagValue(t, argv, "-i"); got != posterOperand {
			t.Errorf("-i is %q, want the operand passed in, %q", got, posterOperand)
		}
		if got := flagValue(t, argv, "-frames:v"); got != "1" {
			t.Errorf("-frames:v is %q, want \"1\": a portrait is one image", got)
		}
		portrait := portraitPosterArgs(posterOperand)
		for _, flag := range []string{"-f", "-c:v", "-pix_fmt", "-q:v"} {
			if got, want := flagValue(t, argv, flag), flagValue(t, portrait, flag); got != want {
				t.Errorf("%s is %q, want portraitPosterArgs' %q: a cover's portrait is served as a "+
					"poster's is, as image/jpeg", flag, got, want)
			}
		}
		if got := argv[len(argv)-1]; got != "-" {
			t.Errorf("the last argument is %q, want \"-\": the portrait goes to standard output", got)
		}
	})

	t.Run("no file is named", func(t *testing.T) {
		// Attributes checked: every argument beginning with a slash, against the
		// operand.
		t.Parallel()

		for _, arg := range embeddedPortraitArgs(embeddedStreamIndex, posterOperand) {
			if strings.HasPrefix(arg, "/") && arg != posterOperand {
				t.Errorf("embeddedPortraitArgs() carries %q, want no path but the operand", arg)
			}
		}
	})
}

// TestEmbeddedPortraitArgsFilterGraph covers scenarios 16 and 17 in the file
// header.
func TestEmbeddedPortraitArgsFilterGraph(t *testing.T) {
	t.Parallel()

	t.Run("the cover is cropped and scaled by the portrait run's own graph", func(t *testing.T) {
		// Attributes checked: the -vf value against portraitPosterArgs' graph,
		// and the absence of -filter_complex.
		t.Parallel()

		argv := embeddedPortraitArgs(embeddedStreamIndex, posterOperand)
		if slices.Contains(argv, "-filter_complex") {
			t.Errorf("embeddedPortraitArgs() = %v carries -filter_complex, want the one -vf chain", argv)
		}
		want := portraitGraph(t, portraitPosterArgs(posterOperand))
		if got := flagValue(t, argv, "-vf"); got != want {
			t.Errorf("-vf is %q, want portraitPosterArgs' graph %q: a film's cover and a poster file make "+
				"the same 2:3 card, and only the poster self-check proves this graph runs", got, want)
		}
	})

	t.Run("nothing seeks into the film", func(t *testing.T) {
		// Attributes checked: that no argument is -ss.
		t.Parallel()

		if argv := embeddedPortraitArgs(embeddedStreamIndex, posterOperand); slices.Contains(argv, "-ss") {
			t.Errorf("embeddedPortraitArgs() = %v carries -ss, want none: the cover is one packet with no "+
				"place in the film's timeline, and a seek can step past it", argv)
		}
	})
}

// TestEmbeddedPortraitArgsStreamInfo covers scenario 18 in the file header.
func TestEmbeddedPortraitArgsStreamInfo(t *testing.T) {
	t.Parallel()

	t.Run("the film's other streams are not analysed", func(t *testing.T) {
		// Attributes checked: how often -nofind_stream_info appears, and that
		// it stands before -i.
		t.Parallel()

		argv := embeddedPortraitArgs(embeddedStreamIndex, posterOperand)
		at, input := slices.Index(argv, "-nofind_stream_info"), slices.Index(argv, "-i")
		if at < 0 || at > input || strings.Count(strings.Join(argv, " "), "-nofind_stream_info") != 1 {
			t.Errorf("embeddedPortraitArgs() = %v, want -nofind_stream_info once and before -i: without it "+
				"ffmpeg opens a decoder for the feature and the audio, the allow list refuses both, and "+
				"every film's composition is logged as a problem", argv)
		}
	})

	for name, argv := range map[string][]string{
		"posterArgs":         posterArgs(posterOperand),
		"portraitPosterArgs": portraitPosterArgs(posterOperand),
	} {
		t.Run("a poster file's run is as it was: "+name, func(t *testing.T) {
			// Attributes checked: that neither -nofind_stream_info nor -map is
			// among the arguments.
			t.Parallel()

			for _, flag := range []string{"-nofind_stream_info", "-map"} {
				if slices.Contains(argv, flag) {
					t.Errorf("%s() = %v carries %s, want none: a still has one stream, and its size is "+
						"read by the analysis this skips", name, argv, flag)
				}
			}
		})
	}
}
