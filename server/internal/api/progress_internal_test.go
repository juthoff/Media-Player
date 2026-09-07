// Tests for the one branch of internal/api's progress handling that no request
// can reach: runtimeOf's refusal of a kind of title this server does not play.
//
// It is in package api rather than beside the rest of the progress scenarios in
// playback_test.go because it cannot be driven through the wire at all.
// upsertProgress is the only caller, and it checks ItemType.Valid before it
// calls, so every value that survives the handler is one of the two the switch
// already handles; the routing table cannot deliver a third, because the type is
// a path segment the handler validates itself. Asserting it from outside would
// mean asserting that a fallthrough nobody can trigger is a fallthrough nobody
// can trigger.
//
// It is still worth asserting, and that is the difference between this and a
// panic guard the type system forecloses: library.ItemType is a string type, a
// third kind of playable title is a plausible future change, and a caller added
// with the validation forgotten would otherwise get a plausible-looking 400
// saying the title has no known runtime. The guarantee this earns is that such a
// caller gets an error instead.
//
// Scenarios:
//  1. a kind of title this server does not play is an error, not a missing
//     runtime — checks: that an error came back, that its message names the type
//     it was given, and the runtime and the "has a runtime" flag returned
//     alongside it
//
// Out of scope: the two kinds the switch does handle, and everything
// upsertProgress does with what comes back. Both are driven through the wire in
// playback_test.go and handlers_test.go, which is where they belong.
package api

import (
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestRuntimeOfUnknownItemType checks the guard upsertProgress's own validation
// keeps unreachable. See the file header for the scenario list.
func TestRuntimeOfUnknownItemType(t *testing.T) {
	t.Parallel()

	t.Run("a kind of title this server does not play is an error, not a missing runtime", func(t *testing.T) {
		// Attributes checked: that an error came back, that its message names the
		// type it was given, and the runtime and flag returned alongside it.
		t.Parallel()

		// A series is the value a client can actually put in the path — the contract
		// declares the parameter as an enumeration of movie, episode and series, and
		// upsertProgress answers 400 for the third. This asks what the layer behind
		// that check would do if it ever stopped happening.
		server, _ := testServer(t)

		duration, ok, err := server.runtimeOf(t.Context(), library.ItemType("series"), "sr_7d41b0c2")
		if err == nil {
			t.Fatalf("runtimeOf(series) = %v, %t, nil; want an error rather than a verdict about "+
				"a runtime", duration, ok)
		}
		if !strings.Contains(err.Error(), "series") {
			t.Errorf("runtimeOf(series) = %v, want the message to name the type it was given, "+
				"which is the only clue an operator reading the 500 would have", err)
		}

		// Zero and false alongside the error, so a caller that ignored the error
		// would still not read this as a title with a runtime. The 400 the flag
		// alone would produce reads as a fact about the library rather than as the
		// programming error it is.
		if duration != 0 || ok {
			t.Errorf("runtimeOf(series) = %v, %t alongside its error; want 0, false",
				duration, ok)
		}
	})
}
