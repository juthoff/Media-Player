package streaming

import (
	"errors"
	"fmt"
)

// The errors Issue and Serve return. Each maps to exactly one status in
// internal/api, which is the only package that renders them; the mapping is
// recorded beside each one so a new caller cannot invent a second answer.
//
// Every message is a constant sentence. Nothing in this package formats an
// error with a token, a payload field, a library root or a stored path: an
// error text reaches the add-on log, and a token that reaches a log is a
// working credential sitting in it for longer than the token's own expiry.
var (
	// ErrTitleNotFound is an item type and identifier the index does not hold,
	// or one it holds under a library root this boot was not configured with —
	// locate reports both the same way, since the second is an ordinary
	// operator edit rather than a title anyone asked for. Issue only; Serve
	// maps it to ErrFileGone instead. Rendered as 404.
	ErrTitleNotFound = errors.New("streaming: no title with that identifier")

	// ErrUnsigned is a request to sign or verify on something that holds no
	// usable key: no signing key was configured, or the one that was is too
	// short to sign with. Returned by Issue for both states, by NewSigner for an
	// empty key, and by Sign and Verify on a Signer NewSigner did not build.
	// Rendered as 500: it is a deployment fault the caller can do nothing
	// about, which is what the contract's InternalError response — declared on
	// every operation — describes.
	//
	// The sentence says "usable" rather than naming emptiness, because Issue
	// cannot tell the two apart by the time it answers and the operator-facing
	// distinction is drawn once, in the startup warning that names which it was.
	ErrUnsigned = errors.New("streaming: no usable signing key is configured")

	// ErrKeyTooShort is a configured signing key below MinSigningKeyBytes.
	// Returned by NewSigner only, wrapped in a message carrying the two lengths.
	//
	// New collapses it into a nil signer rather than propagating it, so a short
	// key costs a deployment its playback and not its boot; nothing that builds
	// a Streamer through New ever sees it. A caller that reaches NewSigner
	// directly does, which is why it is exported. It is separate from ErrUnsigned
	// so a test can prove which of the two checks refused a key rather than only
	// that one did.
	ErrKeyTooShort = errors.New("streaming: the signing key is too short to sign with")

	// ErrTokenRejected is a token that did not verify. Serve only. Rendered as
	// 403.
	//
	// It deliberately collapses ErrTokenMalformed, ErrTokenSignature and
	// ErrTokenExpired into one value before leaving Serve. The contract gives
	// all three the same status and the same advice — fetch a fresh URL — and
	// distinguishing them in a response tells a forger whether the structure
	// they guessed was right.
	ErrTokenRejected = errors.New("streaming: the stream token was rejected")

	// ErrFileGone is a correctly signed token that no longer resolves to bytes:
	// the file is not on the mount, is no longer a regular file, or the title
	// itself has left the index since the token was minted. Serve only.
	//
	// Rendered as 404, which is the one status the contract gives all three — a
	// caller holding a valid token learns the URL is dead, and nothing about
	// which of them it was.
	ErrFileGone = errors.New("streaming: the file is not on the mount")
)

// The errors Verify returns. Exported only because the tests are external:
// Serve collapses all three into ErrTokenRejected before they leave the package,
// for the reason recorded there, so nothing outside should match on them. They
// exist separately so a test can prove which check refused a token rather than
// only that some check did.
var (
	// ErrTokenMalformed is a token that is not this server's shape at all: too
	// long, the wrong number of sections, an unknown version, undecodable
	// base64, a MAC of the wrong length, or a payload that does not parse.
	ErrTokenMalformed = errors.New("streaming: the token is malformed")

	// ErrTokenSignature is a well-formed token whose MAC does not verify.
	ErrTokenSignature = errors.New("streaming: the token signature does not verify")

	// ErrTokenExpired is a well-formed, correctly signed token whose expiry has
	// passed on this server's clock, or lies further ahead of it than
	// MaxLifetime — which only a clock that has since gone backwards produces.
	ErrTokenExpired = errors.New("streaming: the token has expired")
)

// NotPlayableError is a title the index holds whose file cannot be played as it
// is. Issue only. Rendered as 409, with Reason as the message.
//
// Reason is what the last probe recorded — internal/media builds it from a
// fixed set of prefixes naming containers and codecs, and internal/media's own
// documentation states it is served in this 409. It names no path and no
// identifier, which is what makes it safe to put in a response body.
type NotPlayableError struct {
	// Reason is the recorded verdict, for example "unsupported audio codec:
	// ac3".
	Reason string
}

// Error renders the reason. It is prefixed so that an error travelling through
// a log alone still says which layer refused.
func (e *NotPlayableError) Error() string {
	return fmt.Sprintf("streaming: the file cannot be played: %s", e.Reason)
}

// RangeError is a Range header this server will not serve. Serve only.
// Rendered as 416.
//
// Size is the file's actual length, which the contract requires the 416 to
// report back as `Content-Range: bytes */<size>` so a client can correct
// itself. It is a length, not a path or an identifier, so it is safe to send.
type RangeError struct {
	// Size is the length of the file the range was asked against.
	Size int64
}

// Error says a range was refused without repeating the header that was sent.
// The header came from the caller, and reflecting it into a log line that also
// carries a redacted stream path is a needless second copy of caller input.
func (e *RangeError) Error() string {
	return fmt.Sprintf("streaming: the requested range is not satisfiable against %d bytes", e.Size)
}
