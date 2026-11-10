// Tests for internal/api's writeList, the helper every unpaginated list
// operation answers through.
//
// Placement note: this file is `package api` rather than `package api_test`.
// writeList is unexported, and three of the behaviours below cannot be reached
// from outside at all: no handler can hand it a value json.Marshal refuses, no
// request makes httptest's recorder fail a write, and whether the body leaves
// item by item is invisible once the response is complete. The lists each
// operation returns are asserted from outside, in handlers_test.go.
//
// Scenarios:
//  1. the kept rows are listed in input order with their count — checks, per
//     case: the status code, Content-Type, the decoded items and total, and
//     that total follows items in the raw body
//  2. an empty list is an empty array, not null — checks, per case: the raw
//     body's "items":[] and the decoded total of 0
//  3. a nil keep keeps every row — checks: the decoded items and total
//  4. the list is streamed rather than built first — checks: that the first
//     item's bytes had reached the ResponseWriter by the time convert ran for
//     the last row
//  5. a row that cannot be marshalled aborts the response and is logged —
//     checks: the value writeList panics with, and the log record's level,
//     path and error attributes
//  6. a final flush that fails aborts the response and is logged — checks: the
//     value writeList panics with, the log record's level, path and error
//     attributes, that convert ran for every row, and that the client was
//     sent no body bytes
//  7. an item write that fails aborts before converting the rest — checks, per
//     case (the first item's write fails; a later one fails after earlier
//     bytes were sent): the value writeList panics with, the log record's
//     level, path and error attributes, the rows convert ran for, and the
//     bytes the client was sent
//
// Scenarios 5, 6 and 7 are writeList's three failure sites — marshalling an
// item, writing an item, and the closing flush — one each.
//
// Out of scope:
//   - Which rows each list operation keeps and how it converts them. That is
//     the subject of each handler's own tests.
//   - The exact wording of the log message. The level and the attributes are
//     what an operator searches on; the sentence is writeList's to choose.
package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// listRow is a stand-in for a storage row: what a handler hands writeList.
type listRow struct {
	// ID identifies the row, and orders the expected output.
	ID int
	// Name is carried through to the listed item.
	Name string
	// Hidden is what keepVisible filters on.
	Hidden bool
}

// listItem is a stand-in for a gen type: what writeList marshals per row.
type listItem struct {
	// ID is listRow.ID.
	ID int `json:"id"`
	// Name is listRow.Name.
	Name string `json:"name"`
}

// decodedList is the contract's {items, total} shape as a client reads it.
type decodedList struct {
	// Items is the listed values.
	Items []listItem `json:"items"`
	// Total is the count the server claims.
	Total int `json:"total"`
}

// keepVisible keeps every row that is not hidden.
func keepVisible(row listRow) bool { return !row.Hidden }

// toItem converts a row into the item listed for it.
func toItem(row listRow) listItem { return listItem{ID: row.ID, Name: row.Name} }

// callWriteList runs writeList and returns whatever it panicked with, or nil.
//
// The abort writeList ends a broken response with is a panic, which the
// server's recovery middleware passes through to net/http; here nothing sits
// above the call to catch it, so it is caught and handed back for asserting.
func callWriteList(f func()) (panicked any) {
	defer func() { panicked = recover() }()
	f()
	return nil
}

// isAbort reports whether a recovered value is net/http's abort sentinel.
func isAbort(v any) bool {
	err, ok := v.(error)
	return ok && errors.Is(err, http.ErrAbortHandler)
}

// TestWriteList checks writeList's output, its streaming, and how it ends a
// response it cannot finish. See the file header for why it is in-package.
func TestWriteList(t *testing.T) {
	t.Parallel()

	t.Run("the kept rows are listed in input order with their count", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest name.
			name string
			// rows is what the handler hands writeList.
			rows []listRow
			// want is the items a client must decode.
			want []listItem
		}{
			{
				name: "a single row",
				rows: []listRow{{ID: 1, Name: "Amélie"}},
				want: []listItem{{ID: 1, Name: "Amélie"}},
			},
			{
				// Out of ID order, so a list that sorted rather than kept input
				// order would fail.
				name: "several rows, some filtered",
				rows: []listRow{
					{ID: 3, Name: "Dark"},
					{ID: 1, Name: "hidden", Hidden: true},
					{ID: 2, Name: "Staffel 01"},
					{ID: 5, Name: "also hidden", Hidden: true},
					{ID: 4, Name: "Babylon Berlin"},
				},
				want: []listItem{{ID: 3, Name: "Dark"}, {ID: 2, Name: "Staffel 01"},
					{ID: 4, Name: "Babylon Berlin"}},
			},
			{
				name: "the first and last rows filtered",
				rows: []listRow{
					{ID: 1, Hidden: true},
					{ID: 2, Name: "kept"},
					{ID: 3, Hidden: true},
				},
				want: []listItem{{ID: 2, Name: "kept"}},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Content-Type, the decoded
				// items and total, and that total follows items in the raw body.
				t.Parallel()

				server, _ := testServer(t)
				rec := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil)

				if p := callWriteList(func() { writeList(server, rec, r, tc.rows, keepVisible, toItem) }); p != nil {
					t.Fatalf("writeList panicked with %v, want a complete response", p)
				}

				if rec.Code != http.StatusOK {
					t.Errorf("the status = %d, want %d", rec.Code, http.StatusOK)
				}
				if got, want := rec.Header().Get("Content-Type"), "application/json"; got != want {
					t.Errorf("Content-Type = %q, want %q", got, want)
				}
				var got decodedList
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decoding %q: %v", rec.Body, err)
				}
				if !slices.Equal(got.Items, tc.want) {
					t.Errorf("items = %+v, want %+v", got.Items, tc.want)
				}
				if got.Total != len(tc.want) {
					t.Errorf("total = %d, want %d — the count of kept rows, not of rows handed in",
						got.Total, len(tc.want))
				}
				// total can only be known once every row has been filtered, so a
				// streamed list states it last.
				body := rec.Body.String()
				if items, total := strings.Index(body, `"items"`), strings.Index(body, `"total"`); items < 0 ||
					total < 0 || total < items {
					t.Errorf("the body %q does not carry total after items", body)
				}
			})
		}
	})

	t.Run("an empty list is an empty array, not null", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			// name is the subtest name.
			name string
			// rows is what the handler hands writeList.
			rows []listRow
		}{
			{name: "no rows at all", rows: nil},
			{name: "every row filtered out", rows: []listRow{{ID: 1, Hidden: true}, {ID: 2, Hidden: true}}},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the raw body's "items":[] and the decoded
				// total.
				t.Parallel()

				server, _ := testServer(t)
				rec := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil)

				if p := callWriteList(func() { writeList(server, rec, r, tc.rows, keepVisible, toItem) }); p != nil {
					t.Fatalf("writeList panicked with %v, want a complete response", p)
				}

				// The contract requires items; a generated client reading null
				// where it expects an array fails on the first library with
				// nothing in it.
				if !strings.Contains(rec.Body.String(), `"items":[]`) {
					t.Errorf("the body = %q, want it to carry \"items\":[]", rec.Body)
				}
				var got decodedList
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decoding %q: %v", rec.Body, err)
				}
				if got.Total != 0 {
					t.Errorf("total = %d, want 0", got.Total)
				}
			})
		}
	})

	t.Run("a nil keep keeps every row", func(t *testing.T) {
		// Attributes checked: the decoded items and total.
		t.Parallel()

		server, _ := testServer(t)
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil)
		// Hidden is set on one row, so a nil keep that fell back to
		// keepVisible-like filtering would drop it.
		rows := []listRow{{ID: 1, Name: "a"}, {ID: 2, Name: "b", Hidden: true}, {ID: 3, Name: "c"}}

		if p := callWriteList(func() { writeList(server, rec, r, rows, nil, toItem) }); p != nil {
			t.Fatalf("writeList panicked with %v, want a complete response", p)
		}

		var got decodedList
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decoding %q: %v", rec.Body, err)
		}
		want := []listItem{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}, {ID: 3, Name: "c"}}
		if !slices.Equal(got.Items, want) {
			t.Errorf("items = %+v, want %+v", got.Items, want)
		}
		if got.Total != len(want) {
			t.Errorf("total = %d, want %d", got.Total, len(want))
		}
	})

	t.Run("the list is streamed rather than built first", func(t *testing.T) {
		// Attributes checked: whether the first item's bytes had reached the
		// ResponseWriter when convert ran for the last row.
		t.Parallel()

		// Each item is far larger than any write buffer writeList could
		// plausibly hold, so an implementation that streams must have pushed
		// the first one through to the writer before converting the last. One
		// that builds the list first has written nothing at that point — which
		// is the three-copies-in-memory shape issue #66 removes.
		const rowCount = 4
		payload := strings.Repeat("x", 64<<10)
		rows := make([]listRow, rowCount)
		for i := range rows {
			rows[i] = listRow{ID: i + 1, Name: payload}
		}

		server, _ := testServer(t)
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil)

		firstMarker := `"id":1,`
		var sawFirstBeforeLast, reachedLast bool
		var bytesBeforeLast int
		convert := func(row listRow) listItem {
			if row.ID == rowCount {
				reachedLast = true
				bytesBeforeLast = rec.Body.Len()
				sawFirstBeforeLast = strings.Contains(rec.Body.String(), firstMarker)
			}
			return toItem(row)
		}

		if p := callWriteList(func() { writeList(server, rec, r, rows, nil, convert) }); p != nil {
			t.Fatalf("writeList panicked with %v, want a complete response", p)
		}

		if !reachedLast {
			t.Fatalf("convert never ran for row %d", rowCount)
		}
		if !sawFirstBeforeLast {
			t.Errorf("when convert ran for the last row the writer held %d bytes and no %s — the "+
				"list was built in memory before any of it was written", bytesBeforeLast, firstMarker)
		}
		var got decodedList
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decoding the finished body (%d bytes): %v", rec.Body.Len(), err)
		}
		if got.Total != rowCount || len(got.Items) != rowCount {
			t.Errorf("total = %d with %d items, want %d of each", got.Total, len(got.Items), rowCount)
		}
	})

	t.Run("a row that cannot be marshalled aborts the response and is logged", func(t *testing.T) {
		// Attributes checked: the value writeList panics with, and the log
		// record's level, path and error attributes.
		t.Parallel()

		// The status line is out before the first row is marshalled, so a row
		// json.Marshal refuses leaves a half-written body that cannot be
		// repaired. Aborting is the only way to keep a client from reading a
		// truncated list as a complete one.
		type unmarshallable struct {
			// Value is NaN, which encoding/json refuses.
			Value float64 `json:"value"`
		}
		server, logged := testServer(t)
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/continue-watching", nil)
		rows := []float64{1, math.NaN(), 3}

		p := callWriteList(func() {
			writeList(server, rec, r, rows, nil, func(v float64) unmarshallable { return unmarshallable{Value: v} })
		})

		if !isAbort(p) {
			t.Errorf("writeList panicked with %v, want http.ErrAbortHandler — a list that could "+
				"not be finished must not end as if it had been", p)
		}
		record := lastRecord(t, logged)
		if got, want := record["level"], "ERROR"; got != want {
			t.Errorf("the record's level = %v, want %v", got, want)
		}
		if got, want := record["path"], "/api/v1/continue-watching"; got != want {
			t.Errorf("the record's path = %v, want %v", got, want)
		}
		if got, ok := record["error"].(string); !ok || !strings.Contains(got, "NaN") {
			t.Errorf("the record's error = %v, want the marshal error naming NaN", record["error"])
		}
	})

	t.Run("a final flush that fails aborts the response and is logged", func(t *testing.T) {
		// Attributes checked: the value writeList panics with, the log record's
		// level, path and error attributes, the rows convert ran for, and the
		// bytes the client was sent.
		t.Parallel()

		// Both items fit in the write buffer, so no write reaches the
		// connection until the closing flush — the last of writeList's three
		// failure sites, and the one a short list whose client hung up meets.
		server, logged := testServer(t)
		const cause = "write tcp 192.0.2.1:8080->192.0.2.9:51234: connection reset by peer"
		under := httptest.NewRecorder()
		w := &failingWriter{ResponseWriter: under, err: errors.New(cause)}
		r := httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil)
		rows := []listRow{{ID: 1, Name: "phone"}, {ID: 2, Name: "tv"}}
		var converted []int
		convert := func(row listRow) listItem {
			converted = append(converted, row.ID)
			return toItem(row)
		}

		p := callWriteList(func() { writeList(server, w, r, rows, nil, convert) })

		if want := []int{1, 2}; !slices.Equal(converted, want) {
			t.Errorf("convert ran for rows %v, want %v — nothing failed until the list was complete",
				converted, want)
		}
		if !isAbort(p) {
			t.Errorf("writeList panicked with %v, want http.ErrAbortHandler — a client whose "+
				"connection failed mid-list must not be sent the rest as if nothing happened", p)
		}
		if under.Code != http.StatusOK {
			t.Errorf("the client was sent %d, want %d — the status goes out first", under.Code, http.StatusOK)
		}
		record := lastRecord(t, logged)
		if got, want := record["level"], "ERROR"; got != want {
			t.Errorf("the record's level = %v, want %v", got, want)
		}
		if got, want := record["path"], "/api/v1/devices"; got != want {
			t.Errorf("the record's path = %v, want %v", got, want)
		}
		if got, ok := record["error"].(string); !ok || !strings.Contains(got, cause) {
			t.Errorf("the record's error = %v, want it to carry %q", record["error"], cause)
		}
		if under.Body.Len() != 0 {
			t.Errorf("the client was sent %d bytes through a writer that refused every one",
				under.Body.Len())
		}
	})

	t.Run("an item write that fails aborts before converting the rest", func(t *testing.T) {
		t.Parallel()

		// Every item is larger than the write buffer, so writing one forces
		// the buffer out to the connection there and then: a refused write
		// surfaces at that item rather than at the closing flush. allowed sets
		// how many connection writes succeed first — none, or one, so that
		// part of the list has already reached the client when it fails.
		payload := strings.Repeat("y", listBufferSize+(8<<10))
		tests := []struct {
			// name is the subtest name.
			name string
			// allowed is how many connection writes succeed before the rest fail.
			allowed int
			// path is the request path the log record must carry.
			path string
			// wantConverted is the rows convert must have run for — every row up
			// to the one whose write failed, and none after.
			wantConverted []int
			// wantSent is how many body bytes reached the client before the failure.
			wantSent int
		}{
			{
				name:          "the first item's write fails",
				allowed:       0,
				path:          "/api/v1/movies",
				wantConverted: []int{1},
				wantSent:      0,
			},
			{
				name:          "a later item's write fails after earlier bytes were sent",
				allowed:       1,
				path:          "/api/v1/series",
				wantConverted: []int{1, 2},
				wantSent:      listBufferSize,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the value writeList panics with, the log
				// record's level, path and error attributes, the rows convert ran
				// for, and the bytes the client was sent.
				t.Parallel()

				server, logged := testServer(t)
				const cause = "write tcp 192.0.2.1:8080->192.0.2.9:51235: broken pipe"
				under := httptest.NewRecorder()
				w := &cutOffWriter{ResponseWriter: under, allowed: tc.allowed, err: errors.New(cause)}
				r := httptest.NewRequest(http.MethodGet, tc.path, nil)
				rows := []listRow{{ID: 1, Name: payload}, {ID: 2, Name: payload}, {ID: 3, Name: payload}}
				var converted []int
				convert := func(row listRow) listItem {
					converted = append(converted, row.ID)
					return toItem(row)
				}

				p := callWriteList(func() { writeList(server, w, r, rows, nil, convert) })

				if !isAbort(p) {
					t.Errorf("writeList panicked with %v, want http.ErrAbortHandler", p)
				}
				// Stopping at the failed item is what spares the server marshalling
				// the rest of the library for a client that has gone.
				if !slices.Equal(converted, tc.wantConverted) {
					t.Errorf("convert ran for rows %v, want %v", converted, tc.wantConverted)
				}
				if got := under.Body.Len(); got != tc.wantSent {
					t.Errorf("the client was sent %d bytes, want %d", got, tc.wantSent)
				}
				record := lastRecord(t, logged)
				if got, want := record["level"], "ERROR"; got != want {
					t.Errorf("the record's level = %v, want %v", got, want)
				}
				if got := record["path"]; got != tc.path {
					t.Errorf("the record's path = %v, want %v", got, tc.path)
				}
				if got, ok := record["error"].(string); !ok || !strings.Contains(got, cause) {
					t.Errorf("the record's error = %v, want it to carry %q", record["error"], cause)
				}
			})
		}
	})
}

// cutOffWriter is a ResponseWriter that passes its first allowed body writes
// through and refuses every one after, standing in for a client that hung up
// partway through a list.
type cutOffWriter struct {
	// ResponseWriter is the recorder the status, headers and the allowed
	// writes reach.
	http.ResponseWriter
	// allowed is how many more body writes succeed.
	allowed int
	// err is what every write past the allowed ones is refused with.
	err error
}

// Write passes p through while writes remain allowed, and otherwise refuses
// with the configured error, having written nothing.
func (w *cutOffWriter) Write(p []byte) (int, error) {
	if w.allowed == 0 {
		return 0, w.err
	}
	w.allowed--
	return w.ResponseWriter.Write(p)
}
