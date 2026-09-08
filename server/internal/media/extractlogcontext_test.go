// Tests for the context Thumbnailer.Extract hands its own log records.
//
// Extract has two warning sites — ffmpeg's first stderr line, and the
// allocation-ceiling refusal that tells one no-frame cause from the other —
// and both log through slog's *Context form. That distinction is invisible to
// the text handler every other scenario in this package logs into, which
// discards the context it is given: what a *Context call buys is that a
// handler which reads the caller's context, for a request or trace identifier
// the add-on's journal can be grouped by, actually receives it rather than
// context.Background. A regression from WarnContext to Warn would keep every
// existing assertion about *what* was logged passing, and quietly detach both
// lines from whatever the caller was doing.
//
// The handler below is therefore the assertion: it reads a value planted in
// the context passed to Extract, and every record it is handed is checked for
// it. thumbnail_test.go already owns which line is emitted when — scenario 15
// there pins ffmpeg's diagnostics reaching the log, scenario 30 the
// allocation-ceiling line distinct from it — so nothing here re-states that.
//
// Package media_test, on this package's own convention for Extract scenarios:
// everything needed is exported or belongs to the shared media_test harness
// (newFakeExtract, mediaFile, defaultRuntime, defaultStreamIndex).
//
// Scenarios:
//  1. an ffmpeg diagnostic is logged with the caller's context — checks: the
//     number of records the handler received, the marker each record's context
//     carried, and the messages recorded
//  2. an allocation-ceiling refusal is logged with the caller's context —
//     checks: the same three attributes, across both warning sites, since a
//     refusal writes to stderr and so trips the generic site as well
//
// Out of scope:
//   - Every warning site outside Extract. Prober's own diagnostics are
//     probe_test.go's, and nothing about them changed.
//   - Which attributes each record carries beyond its message, which the
//     scenarios named above already assert on through the text handler.
package media_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

// logContextKey is the type of the key contextMarker is planted under. A
// defined type, per context's own rule, so that nothing else in the test
// binary can collide with it.
type logContextKey struct{}

// contextMarker is the value planted in the context handed to Extract. Its
// content is arbitrary; what matters is that the handler can only see it if
// the context reached it.
const contextMarker = "the caller's own context"

// loggedRecord is one record the handler was given, reduced to the two things
// these scenarios ask about.
type loggedRecord struct {
	// message is slog.Record.Message.
	message string
	// marker is what contextMarker's key resolved to in the context the record
	// arrived with, or "" when the context did not carry it.
	marker string
}

// markerHandler is a slog.Handler that records the message of every record it
// is given together with what the accompanying context said, and writes
// nothing anywhere.
//
// Written out rather than assembled from slog's own handlers because none of
// them expose the context they were called with — which is the entire subject
// here.
type markerHandler struct {
	// mu guards records. Extract logs from the calling goroutine, but the race
	// detector runs over these scenarios and a handler that assumed otherwise
	// would be a latent fault in the harness rather than in the subject.
	mu sync.Mutex
	// records holds every record handed over, in order.
	records []loggedRecord
}

// Enabled accepts every level, so that a record is never dropped before the
// context reaches Handle.
func (h *markerHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle records the message and whatever the context carried under
// logContextKey.
func (h *markerHandler) Handle(ctx context.Context, r slog.Record) error {
	marker, _ := ctx.Value(logContextKey{}).(string)

	h.mu.Lock()
	defer h.mu.Unlock()

	h.records = append(h.records, loggedRecord{message: r.Message, marker: marker})
	return nil
}

// WithAttrs returns the same handler: no scenario here groups or decorates.
func (h *markerHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup returns the same handler, for the same reason.
func (h *markerHandler) WithGroup(string) slog.Handler { return h }

// recorded returns a copy of what was logged so far.
func (h *markerHandler) recorded() []loggedRecord {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]loggedRecord(nil), h.records...)
}

// assertLoggedWithCallerContext fails the test unless at least want records
// were logged and every one of them arrived with the caller's context.
func assertLoggedWithCallerContext(t *testing.T, got []loggedRecord, want int) {
	t.Helper()

	if len(got) < want {
		t.Fatalf("the handler received %d records %+v, want at least %d: Extract logs one line "+
			"per warning site reached, and a site that stopped logging costs an operator the "+
			"only signal this package emits about the file", len(got), got, want)
	}
	for _, record := range got {
		if record.marker != contextMarker {
			t.Errorf("the record %q arrived with a context carrying %q, want %q: the warning "+
				"sites log through slog's *Context form so that a handler reading the caller's "+
				"context — a request or trace identifier — still sees it here", record.message,
				record.marker, contextMarker)
		}
	}
}

// TestExtractLogsCarryTheCallerContext covers scenarios 1 and 2 in the file
// header.
func TestExtractLogsCarryTheCallerContext(t *testing.T) {
	t.Parallel()

	t.Run("an ffmpeg diagnostic", func(t *testing.T) {
		// Attributes checked: the number of records the handler received, the
		// marker each carried, and that the messages name ffmpeg reporting a
		// problem.
		t.Parallel()

		handler := &markerHandler{}
		fake := newFakeExtract(t, fakeOptions{
			stderr: "/dev/fd/3: Invalid data found when processing input\n",
			exit:   4,
			logger: slog.New(handler),
		})
		root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
		ctx := context.WithValue(t.Context(), logContextKey{}, contextMarker)

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime, defaultStreamIndex)

		var extractErr *media.ExtractError
		if !errors.As(err, &extractErr) {
			t.Fatalf("Extract() = %v, want the *media.ExtractError the fake's exit 4 stages: any "+
				"other path through Extract reaches a different set of log lines, and the "+
				"records below would be about something else", err)
		}

		got := handler.recorded()
		assertLoggedWithCallerContext(t, got, 1)
		if !strings.Contains(got[0].message, "ffmpeg reported a problem") {
			t.Errorf("the first record's message = %q, want ffmpeg's generic diagnostic line — "+
				"this scenario is about the context that line carries, and is asserting on the "+
				"wrong record otherwise", got[0].message)
		}
	})

	t.Run("an allocation-ceiling refusal", func(t *testing.T) {
		// Attributes checked: the number of records the handler received, the
		// marker each carried, and that the messages cover both warning sites.
		//
		// A refusal writes to stderr, so the generic site fires first and the
		// ceiling site second: both records are expected, and both are checked,
		// which is what makes this scenario cover the second site rather than
		// merely repeat the first.
		t.Parallel()

		handler := &markerHandler{}
		// The literal line #210 recorded, reused here for the same reason
		// thumbnail_test.go's scenario 30 uses it: isAllocCeilingRefusal is
		// what routes this to the second site.
		fake := newFakeExtract(t, fakeOptions{
			stderr: "[in#0/mov,mp4,m4a,3gp,3g2,mj2] Error during demuxing: Cannot allocate memory\n",
			logger: slog.New(handler),
		})
		root, rel := mediaFile(t, "Manitu.mp4", []byte("this is not a video\n"))
		ctx := context.WithValue(t.Context(), logContextKey{}, contextMarker)

		_, err := fake.thumbnailer.Extract(ctx, root, rel, defaultRuntime, defaultStreamIndex)

		if !errors.Is(err, media.ErrExtractAllocCeiling) {
			t.Fatalf("Extract() = %v, want it to unwrap to media.ErrExtractAllocCeiling: only "+
				"that path reaches the second warning site", err)
		}

		got := handler.recorded()
		assertLoggedWithCallerContext(t, got, 2)

		var messages []string
		for _, record := range got {
			messages = append(messages, record.message)
		}
		joined := strings.Join(messages, "\n")
		if !strings.Contains(joined, "ffmpeg reported a problem") {
			t.Errorf("the handler received %q, want ffmpeg's generic diagnostic among them — "+
				"stderr was not empty", messages)
		}
		if !strings.Contains(joined, "allocation-ceiling refusal") {
			t.Errorf("the handler received %q, want the allocation-ceiling line among them — "+
				"without it this scenario says nothing about the second warning site", messages)
		}
	})
}
