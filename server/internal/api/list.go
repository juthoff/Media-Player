package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strconv"
)

// listBufferSize is how many bytes of a streamed list are held before they are
// handed to the connection.
//
// Large enough that a few hundred list items go out in one write rather than one
// write each, and small next to the list itself, which is the point: the buffer
// is what this response holds instead of a second and third copy of the library
// (#66).
const listBufferSize = 32 << 10

// writeList answers 200 with rows as the contract's {items, total} list,
// leaving out every row keep rejects and converting the rest with convert. A nil
// keep keeps every row.
//
// It streams rather than builds. The response is written one item at a time as
// each row is converted and marshalled, so the only full-length value this
// request holds is rows itself, which storage handed over. Building a slice of
// the generated type and handing that to writeJSON — the obvious shape — holds
// two more: that slice, and the buffer json.Marshal builds of the whole value
// before writeJSON writes it. On a Pi with a gigabyte of memory and a library of a few
// thousand titles, those copies are the difference #66 is about; the contract has
// no paging to bound them instead.
//
// Because total is counted while the items are written, it follows them in the
// object rather than preceding them. JSON object members have no order a client
// may rely on, and every list type in the contract decodes the same either way.
// An empty list is written as "items":[] rather than null, as the contract
// requires.
//
// A failure once the first byte has gone cannot become an error response. Unlike
// writeJSON's single write, it can strike partway through, after some items have
// already reached the client, and the response would otherwise end as a
// well-formed chunked body around a list that is not valid JSON. So it is logged
// and the handler aborts with http.ErrAbortHandler, which net/http answers by
// dropping the connection: a client sees a failed request, not a short list.
// Neither case is reachable from a working index — a value json.Marshal refuses
// is a non-finite float, which is refused on the way into the index — except a
// client that hangs up mid-response.
func writeList[D, G any](s *Server, w http.ResponseWriter, r *http.Request,
	rows []D, keep func(D) bool, convert func(D) G) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	out := bufio.NewWriterSize(w, listBufferSize)
	total := 0

	// fail logs err and gives up on the response; see the doc comment above for
	// why that has to be an abort rather than a return.
	fail := func(err error) {
		s.logger.ErrorContext(r.Context(), "writing a list response failed",
			"path", redactPath(r), "error", err)
		panic(http.ErrAbortHandler)
	}

	// bufio.Writer's error is sticky, so checking it once per item is enough to
	// stop converting rows for a client that has gone.
	_, _ = out.WriteString(`{"items":[`)
	for _, row := range rows {
		if keep != nil && !keep(row) {
			continue
		}
		item, err := json.Marshal(convert(row))
		if err != nil {
			fail(err)
		}
		if total > 0 {
			_ = out.WriteByte(',')
		}
		if _, err := out.Write(item); err != nil {
			fail(err)
		}
		total++
	}
	// The trailing newline matches writeJSON, which ends every body with one
	// as json.Encoder.Encode did.
	_, _ = out.WriteString(`],"total":` + strconv.Itoa(total) + "}\n")
	if err := out.Flush(); err != nil {
		fail(err)
	}
}
