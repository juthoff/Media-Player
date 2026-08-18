// Package streaming issues short-lived signed URLs for titles and serves the
// original files behind them over HTTP, with byte-range support.
//
// Nothing here re-encodes or remuxes anything: the bytes on the mount are the
// bytes on the wire. That is decision [0005], and it is what keeps this package
// small enough to reason about — a correct HTTP range implementation and no more.
//
// # Why both halves are one package
//
// Signing and verifying are one secret. A signer without a verifier mints
// credentials nothing checks; a verifier without a signer accepts credentials
// nothing issues. Streamer therefore owns Issue and Serve together, and the two
// operations the contract declares — createStreamUrl and streamMedia — are
// implemented in the same change for the same reason.
//
// # The token
//
// A token is three dot-separated sections:
//
//	v1.<base64url(payload)>.<base64url(HMAC-SHA256)>
//
// with the MAC computed over everything before the last dot, so the version
// prefix is covered by the signature. That is what makes the format versioned
// rather than merely labelled: a later v2 with a different payload layout cannot
// be reached by rewriting a v1 prefix, and a v1 token cannot be replayed as v2.
//
// The payload names the item type, the item, the device and an expiry — the type
// alongside the identifier so a token minted for a movie cannot resolve an
// episode that happens to share one. Every variable-length field is
// length-prefixed rather than delimited. With a delimiter, an identifier
// containing that byte could be re-read as a shorter identifier plus a device of
// someone else's choosing, and the only defence would be remembering to reject
// the byte everywhere a field is set; the length prefix removes the class
// instead of guarding against it. Decoding rejects trailing bytes, so a payload
// cannot carry a field this version does not read — see decodeClaims for why
// that is unambiguity rather than a canonical form.
//
// Base64url without padding, so every byte of a token is legal in a URL path
// segment and it survives r.PathValue unescaped.
//
// # The order of the checks
//
// Verify's sequence is the security property, not a style choice. The contract
// states each requirement and notes that getting any of them wrong is silent:
//
//   - the length cap is applied before any allocation or hashing;
//   - the MAC must decode to exactly sha256.Size bytes before it is compared.
//     hmac.Equal refuses a truncated one on its own, being a constant-time
//     comparison that returns false on a length mismatch, so this states the
//     contract's "full, untruncated MAC" rather than implementing it — a
//     property that holds only through a detail of another package is one
//     nobody notices losing;
//   - the signature is checked before the payload is decoded, so a forged
//     payload never reaches the parser;
//   - the expiry is evaluated against this server's clock and never against
//     anything the caller restates;
//   - nothing touches the filesystem until both have passed, so a bad token
//     cannot be used to probe which files exist.
//
// The one-hour cap the contract puts on a lifetime is enforced where a lifetime
// is chosen, in New, rather than in Verify. The same key only ever signs this
// server's own tokens, so a verify-side cap would guard against nothing and
// would turn a clock adjustment into a run of unexplained 403s.
//
// Serve collapses malformed, badly signed and expired into one refusal. The
// contract gives all three the same status and the same advice — fetch a fresh
// URL — and telling them apart in a response tells a forger whether the
// structure they guessed was right. The three stay distinguishable inside the
// package so a test can prove which check refused a token.
//
// # No usable signing key
//
// A key this package will not sign with — absent, or shorter than
// MinSigningKeyBytes — does not stop the server starting. The add-on supervisor
// restarts a container that exits, so refusing to build here would turn a
// missing environment variable into a restart loop and take browsing away from a
// household that could still browse — the judgement main.go already records for
// a missing mount and a missing ffprobe. Playback alone fails, and it fails
// closed at both ends: Issue returns ErrUnsigned, and Serve refuses every token
// before computing anything. That second branch is the load-bearing one. An HMAC
// over an empty key is a perfectly valid HMAC, so without it a server with no
// key configured would accept tokens minted by anyone who knows this format,
// while looking from the outside exactly like a working one.
//
// The length floor is there for the same reason one step along. This LAN runs
// plain HTTP by decision, so a signed URL is observable; a key short enough to
// enumerate offline against that one signature lets an attacker mint URLs for
// every title in the library, which walks straight past device pairing. Signing
// with such a key is worse than not signing, because only one of the two states
// admits what it is. So the floor refuses, and the operator hears about it once,
// from main's startup warning.
//
// An *absent* key is no longer a state a normal install reaches:
// cmd/mediaserver generates one and keeps it in the data directory when nothing
// configured a key, so what arrives here is either an operator's value or 32
// random bytes. The empty-key branch stays anyway, and not out of caution. A
// package that mints and verifies credentials must fail closed on its own terms
// rather than on its caller's provisioning policy, which is a thing a future
// caller can change without reading this file. That branch is the guarantee; the
// generation up in main is only what keeps it from being reached.
//
// The key handed to hmac.New is derived from the configured text rather than
// being it. Say plainly what that does and does not buy: it adds no entropy —
// HMAC already hashes an over-long key and zero-pads a short one, so the offline
// guess costs the same either way, and the floor is what closes that attack, not
// the derivation. What it buys is a key of fixed length bound to this one
// purpose whatever shape the value arrived in, which is what lets this package
// stop asking whether it ought to be base64-decoding its own configuration.
//
// # The device field
//
// The payload names the device the URL was issued to, which internal/api takes
// from the credential that authenticated the createStreamUrl request. The
// contract requires the field and states plainly that this is attribution rather
// than authorisation — the stream endpoint carries no device credential to check
// a token against, so Verify returns the device and Serve never branches on it.
// A token minted for no identified device carries UnpairedDevice instead.
//
// That is the thing to hold in mind about revocation, and internal/auth says the
// same from its side. Revoking a device stops its next API request; the stream
// URLs it already holds are checked against the signing key rather than against
// the device, so they keep working until they expire. The one-hour cap on a
// lifetime is what bounds how long that can be.
//
// # Ranges
//
// http.ServeContent does the range serving, and does it well, but it cannot
// produce the responses the contract describes for a refusal. It writes a
// text/plain body carrying its own parse error, and it answers a multi-range
// request with a multipart/byteranges 206 rather than a 416 at all. So the Range
// header is judged here first and ServeContent only ever sees one it will agree
// with.
//
// That makes one rule load-bearing: everything checkRange accepts must be
// accepted by net/http's parseRange too, because ServeContent re-parses the
// header and is what sets Content-Range and copies the bytes. The clamping cases
// are where that is easy to get wrong — a range reaching past the end of the
// file is clamped, not refused — and ranges_test.go is the guard. The reverse
// does not have to hold, and in four places this package is deliberately
// stricter: a header past the contract's length cap, a multi-range request, a
// range unit with no range after it, and a zero-length suffix.
//
// Two headers are stripped rather than judged. An If-Range validator that does
// not match means the range is disregarded entirely and the whole file is sent,
// which is both what RFC 7233 section 3.2 says and what ServeContent concludes
// on its own; stripping keeps the two verdicts the same one. And a zero-byte
// file has no satisfiable range at all, while net/http's answers for one
// disagree with each other, so the header goes.
//
// The alternative considered and rejected was wrapping the ResponseWriter to
// intercept a 416 from ServeContent and swap its plain-text body for JSON. It
// reads as less duplication and is not: it never fires for a multi-range request,
// which becomes a 206 rather than a 416; it rewrites a body under a status
// already committed; and it would still need a parser of its own to know the
// file's length.
//
// # What ServeContent owns and what this package owns
//
// This package sets ETag, Content-Type and Cache-Control, and pins the length
// ServeContent measures; ServeContent supplies 200, 206 and 304 along with
// Accept-Ranges, Content-Length, Content-Range and Last-Modified, and its 304
// already keeps the entity tag while dropping the content headers, which is
// exactly the shape the contract asks for.
//
// It also decides two things ServeContent would otherwise decide badly.
// If-Match and If-Unmodified-Since are stripped, because the contract declares
// neither and ServeContent answers both with a bare 412 that nothing here can
// shape into the contract's error body. And the length is pinned, because
// ServeContent measures the content by seeking to the end rather than taking a
// size — a second measurement, on a mount anyone on the share can write to,
// which if it disagreed with the one checkRange was given would produce exactly
// the plain-text 416 this package exists to prevent. See pinnedFile.
//
// The entity tag is strong, and that is not cosmetic: net/http compares If-Range
// with a strong comparison, which requires a leading quote. A W/-prefixed tag
// would make every conditional seek fall back to a full 200. Size and
// modification time come from a stat of the open descriptor rather than from the
// index, so the tag describes the bytes about to be served rather than the ones
// the last scan saw; a stale row would otherwise produce a Content-Range whose
// total disagrees with the body.
//
// Content-Type is set from the extension rather than left to ServeContent, which
// would consult mime.TypeByExtension — whose answer for .m4v depends on
// /etc/mime.types existing in the add-on image — or sniff, costing a 512-byte
// read and a seek back over SMB on every request.
//
// # Errors belong to the caller
//
// This package writes only responses that succeed. Every refusal is returned,
// for internal/api to render in the contract's error shape, so that shape stays
// defined in one place and nothing here imports the generated types.
//
// The division survives a failure mid-copy for a stronger reason than tidiness:
// http.ServeContent returns nothing and discards the copy error itself, so there
// is no error to report after the handoff even in principle. Every error Serve
// can return is therefore raised before a byte is written.
//
// # Opening a file
//
// os.Root, not a filepath.Join and a check afterwards. The mount is writable by
// anyone on the share, and a join validates the path this process composed while
// the kernel resolves the one on disk — every component of which could have
// become a symlink since the scan. os.Root refuses an escape at each component
// as it resolves. A fresh root per request, because a cached one survives an SMB
// remount as a handle to the old filesystem, and serving stale bytes off an
// unmounted share is worse than one extra openat per playback.
//
// A non-regular file is refused, which is stricter than os.Root itself: what the
// scanner indexed and probed was a regular file, and anything else in its place
// is a substitution. The lstat that says so is the only thing refusing a symlink
// pointing back inside the root, which os.Root would follow — it refuses only an
// escape.
//
// That lstat is advisory, because the entry can change before the open. So the
// open carries O_NONBLOCK, which is what keeps a named pipe substituted into that
// window from waiting for a writer forever — no context reaches here, the write
// deadline is not armed until Serve holds the descriptor, and there is no
// Server.WriteTimeout by design, so one such request would otherwise hold a
// goroutine, a descriptor and an SMB handle until the process restarts. What the
// verdict is then taken on is the descriptor rather than the name, which closes
// the window rather than narrowing it. internal/media opens the files it probes
// the same way, for the same reasons.
//
// No context reaches the open or the copy: a wedged mount blocks for the mount's
// own timeout. That is the exposure internal/scanner already carries. Issue's
// existence check stays a stat rather than an open because it needs no bytes, not
// because an open would be unsafe.
//
// # The write deadline
//
// The api package's write-deadline middleware skips /stream/ entirely, because
// no single deadline suits both a JSON response and a feature film, and leaves
// this package to set its own as it copies. deadlineWriter is that deadline: an
// idle bound, re-armed on every write, so a two-hour film and a twenty-minute
// episode need the same number and only a client that has stopped reading trips
// it. Without it nothing bounds a stream at all — there is no Server.WriteTimeout
// by design — and one dead client would hold a goroutine, a descriptor and an SMB
// handle until the process restarts.
//
// Its ReadFrom chunks rather than forwarding the whole copy, because
// ServeContent copies a range with a single io.CopyN and the deadline would
// otherwise be armed once for the entire film. The chunking peels the caller's
// io.LimitedReader and re-applies the limit one chunk at a time, because
// net.sendFile unwraps exactly one LimitedReader before requiring a syscall.Conn
// — nesting a second one makes sendfile decline and copies every byte through
// userspace, which is what the api package's recorder.ReadFrom exists to prevent.
//
// # Nothing here may name a secret
//
// No error, log record or response body produced in this package is formatted
// with a value derived from the token, its payload, the library root or the
// stored path. Every error is a constant sentence. The LAN runs plain HTTP, so a
// token that reaches a log file is a working credential sitting in it for far
// longer than the token's own expiry, and an error text is the easiest way to put
// one there — one fmt.Errorf with a %q is all it takes. The same applies to the
// URL Issue returns, which is a credential from the moment it is minted; see
// Grant.
//
// The request path is redacted by internal/api's request log, which collapses
// /stream/<token> before it is recorded.
//
// [0005]: https://github.com/juthoff/Media-Player/blob/main/docs/decisions/0005-direct-play-only.md
package streaming
