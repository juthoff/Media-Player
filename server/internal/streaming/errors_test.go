// Tests for the sentences internal/streaming's two error types render.
//
// Package streaming_test, and every error below is taken from the operation that
// produces it rather than constructed here, because the property under test is
// about what reaches a log and a response body in production: a constructed
// value would prove the format string and nothing about what gets put into it.
//
// Both types carry a field that is deliberately not a path, an identifier or a
// token — a probe's recorded verdict and a file's length — and errors.go says
// why in as many words: an error text reaches the add-on log, and this package
// handles two values (a token and a mount path) that must never land in one.
// NotPlayableError.Reason additionally goes out in a 409 body, so it is asserted
// as the whole sentence a client is shown rather than as a substring.
//
// The index harness, the fixture builder and the request helper live in
// streamer_test.go.
//
// Scenarios:
//  1. a file that cannot be played renders the verdict and nothing else —
//     checks: the whole of NotPlayableError.Error(), and that it names neither
//     the stored path, the library root nor the title's identifier
//  2. a refused range renders the length it was refused against — checks: the
//     whole of RangeError.Error(), and that it does not repeat the Range header
//     it was sent
//
// Out of scope:
//   - The five sentinels. They are constant sentences with no field to render,
//     and every scenario that matters about them asserts identity with
//     errors.Is rather than text.
//   - Which status each becomes. internal/api renders them and asserts that
//     there.
package streaming_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// TestErrorText checks the sentences this package's two error types render. See
// the file header for the scenario list.
func TestErrorText(t *testing.T) {
	t.Parallel()

	t.Run("a file that cannot be played renders the verdict and nothing else", func(t *testing.T) {
		// Attributes checked: NotPlayableError.Error() in full, and that it names
		// neither the stored path, the root nor the identifier.
		t.Parallel()

		const relPath = "Ein geheimer Ordner/Ein Film (2019).mp4"
		const reason = "unsupported audio codec: ac3"

		db := openIndex(t)
		root := seedRoot(t, db, t.TempDir())
		writeUnder(t, root.Path, relPath, mediaBytes(64))
		file := indexFile(t, db, root, relPath, false, new(reason))
		movie := indexMovie(t, db, root, file, "Ein Film")
		stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

		_, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
		var notPlayable *streaming.NotPlayableError
		if !errors.As(err, &notPlayable) {
			t.Fatalf("Issue() = %v, want a *NotPlayableError", err)
		}

		// Prefixed with the package, because this sentence travels to the add-on log
		// on its own, where nothing else says which layer refused the file.
		want := "streaming: the file cannot be played: " + reason
		if got := notPlayable.Error(); got != want {
			t.Errorf("NotPlayableError.Error() = %q, want %q", got, want)
		}
		for _, secret := range []struct {
			name  string
			value string
		}{
			{name: "the stored relative path", value: relPath},
			{name: "the library root", value: root.Path},
			{name: "the title's identifier", value: movie.ID},
		} {
			if strings.Contains(notPlayable.Error(), secret.value) {
				t.Errorf("NotPlayableError.Error() names %s: %q", secret.name, notPlayable.Error())
			}
		}
	})

	t.Run("a refused range renders the length it was refused against", func(t *testing.T) {
		// Attributes checked: RangeError.Error() in full, RangeError.Size, and that
		// the text does not repeat the Range header.
		t.Parallel()

		// The length is in the sentence because the contract's 416 has to report it
		// back as `Content-Range: bytes */<size>` so a client can correct itself. The
		// header is not, because it came from the caller and reflecting it into a log
		// line beside a redacted stream path is a second copy of caller input for no
		// gain.
		const header = "bytes=99999-"
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(2048))

		_, err := serve(t, p.stream, p.token(t), http.Header{"Range": []string{header}})
		var refused *streaming.RangeError
		if !errors.As(err, &refused) {
			t.Fatalf("Serve() = %v, want a *RangeError", err)
		}

		if refused.Size != 2048 {
			t.Errorf("RangeError.Size = %d, want the 2048 bytes on disk", refused.Size)
		}
		want := "streaming: the requested range is not satisfiable against 2048 bytes"
		if got := refused.Error(); got != want {
			t.Errorf("RangeError.Error() = %q, want %q", got, want)
		}
		if strings.Contains(refused.Error(), header) {
			t.Errorf("RangeError.Error() repeats the header it was sent: %q", refused.Error())
		}
	})
}
