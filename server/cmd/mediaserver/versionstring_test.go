// Tests for versionString, the one line --version prints.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach neither versionString nor the variable it reads.
// main_test.go records the same constraint for run.
//
// Nothing here calls t.Parallel, and that is load-bearing rather than an
// oversight in a directory where nearly everything else does. version is one
// package-level variable, stamped at link time and read by run as well — a test
// that moved it while TestRun was building an api.Server would be a race with no
// lock to take. t.Parallel's own contract is what makes the serial phase safe: a
// parallel test runs "with (and only with) other parallel tests", so it has not
// begun its body while a non-parallel top-level test is still in its own.
// umask_test.go and TestApplyMemoryLimit rest on the same guarantee for the
// process umask and the runtime memory limit.
//
// Scenarios:
//  1. a build with no version stamped says so in words — checks: the returned
//     string against the development-build sentence, on the empty value every
//     `go build` without the release pipeline produces
//  2. a stamped version is rendered after the program name — checks: the
//     returned string, that it carries the stamped value verbatim, and that it
//     is not the development-build sentence
//
// Out of scope:
//   - What the linker does with -X. Stamping is the release pipeline's, and this
//     file asserts on the variable's two states rather than on how one of them
//     comes to be set.
//   - Where the line goes. run writes it to the stdout stream it was handed, and
//     main_test.go's scenario 7 owns that; this is the text alone.
package main

import "testing"

// TestVersionString covers both states of the link-time version. See the file
// header for the scenario list and for why nothing here runs in parallel.
func TestVersionString(t *testing.T) {
	// Saved and restored around both scenarios rather than inside either,
	// because neither owns it: the variable belongs to the binary, and a test
	// that left a stamp behind would change what every later scenario in this
	// package reports through api.Options.Version.
	original := version
	t.Cleanup(func() { version = original })

	t.Run("a build with no version stamped says so in words", func(t *testing.T) {
		// Attributes checked: the returned string for an empty version.
		version = ""

		const want = "mediaserver (development build)"
		if got := versionString(); got != want {
			t.Errorf("versionString() = %q, want %q — an empty line is what a build outside the "+
				"release pipeline would otherwise print, and it tells whoever ran --version nothing",
				got, want)
		}
	})

	t.Run("a stamped version is rendered after the program name", func(t *testing.T) {
		// Attributes checked: the returned string, and that it is not the
		// development-build sentence.
		version = "1.4.2"

		const want = "mediaserver 1.4.2"
		if got := versionString(); got != want {
			t.Errorf("versionString() = %q, want %q", got, want)
		}
		if got := versionString(); got == "mediaserver (development build)" {
			t.Errorf("versionString() = %q for a stamped build; the release pipeline's whole "+
				"reason for stamping is that this line names the build somebody is running", got)
		}
	})
}
