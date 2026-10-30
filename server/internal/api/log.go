package api

import (
	"log/slog"
	"net/http"
	"time"
)

// levelFor picks the level a request is logged at from its status.
//
// A 5xx is the server's fault and is worth waking up for; a 4xx is the
// caller's and is worth a warning; everything else is routine. Logging all
// three at info would make the interesting lines invisible in a log that also
// carries every thumbnail fetch.
//
// 501 is the exception among the 5xx codes and is logged at warn, alongside the
// 4xx. It says the server declines to do something rather than that it tried
// and failed, so nothing is broken and no operator is served by being woken for
// it — but a client still asked for something it did not get, which is worth
// seeing when working out why a page is empty. No handler produces one today:
// the arm dates from the build where every unshipped operation answered 501 and
// would otherwise have filled the log with errors nothing could be done about,
// and it stays because the meaning of the status is not a property of which
// handlers happen to exist.
func levelFor(status int) slog.Level {
	switch {
	case status == http.StatusNotImplemented:
		return slog.LevelWarn
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case status >= http.StatusBadRequest:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// attrs builds the attributes of a request log record.
//
// It uses LogAttrs' typed attributes rather than the variadic key-value form so
// that no value is boxed for a record that the configured level discards, and
// so that a mistyped pair is a compile error rather than a "!BADKEY" in the
// log.
//
// The remote address is deliberately absent. On a home LAN it identifies which
// household member's device made the request, and it distinguishes nothing
// useful in the ordinary case where every request comes from the same handful
// of phones.
//
// The host is present only on a 421, where it is the reason for the answer:
// an operator reading the log needs it to know which name to add to
// http.allowedHosts. On every other request it is one of the names the server
// answers to and says nothing new.
func attrs(r *http.Request, rec *recorder, elapsed time.Duration) []slog.Attr {
	record := []slog.Attr{
		slog.String("method", r.Method),
		slog.String("path", redactPath(r)),
		slog.Int("status", rec.status),
		slog.Int64("bytes", rec.bytes),
		slog.Int64("duration_ms", elapsed.Milliseconds()),
	}
	if rec.status == http.StatusMisdirectedRequest {
		record = append(record, slog.String("host", loggableHost(r)))
	}
	return record
}
