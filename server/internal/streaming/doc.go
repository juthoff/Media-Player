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
// cannot carry a field this version does not read, and it refuses a padded
// varint, so neither a length prefix nor the expiry can be widened. Together
// those make the payload a canonical form: one payload has exactly one reading,
// and one set of claims has exactly one payload. Nothing here depends on that
// yet — a token is verified by recomputing its MAC, never looked up by its
// bytes — but a replay cache, a revocation list or a per-token limiter keyed on
// the string would, and readUvarint carries why it was closed before one of
// those arrived rather than after.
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
// is chosen, in New. Verify enforces it a second time, from the other side: it
// refuses an expiry more than MaxLifetime ahead of its own clock. The same key
// only ever signs this server's own tokens, so such an expiry is never a forgery;
// it is a token minted while the clock read later than it does now. A Pi 4 has
// no battery-backed RTC, so that is an ordinary state rather than a fault: until
// NTP first synchronises after boot the clock can read hours or months behind,
// and a correction can step it back later (connLimiterClockStart in internal/api
// records the same fact). Expiry is a wall-clock comparison against whole Unix
// seconds off the wire, with no monotonic reading to fall back on. Without the
// bound, a clock reading behind would revive every stream URL anyone had
// captured since the time it reads, and on this LAN a signed URL is sniffable by
// decision.
//
// The bound caps that exposure rather than closing it, and both halves of what
// it leaves are accepted:
//
//   - a clock reading behind, by any amount, still accepts every token whose
//     expiry lies within MaxLifetime ahead of it, until the clock passes that
//     expiry or NTP corrects it. After a small step those are the URLs that
//     expired during it; after a boot that restores the clock saved at shutdown,
//     they are the URLs still live when the Pi went down. The window is the
//     one-hour cap, not the configured lifetime, so it can hold a dozen
//     default-length URLs' worth of expiries. Closing it needs a clock
//     high-water mark persisted across restarts, because a restart is exactly
//     when the step happens, and nobody can cause the step without control of
//     the Pi's power or its NTP source;
//   - a URL issued legitimately just before a backward step is refused once its
//     expiry lies more than MaxLifetime ahead of the stepped clock. That is one
//     403 and one fresh URL, the recovery the contract already prescribes for
//     every refusal, and Verify cannot tell that URL from a captured one.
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
// generation up in main is only what keeps it from being reached. The same holds
// for a Signer that NewSigner did not build: Signer is exported, so its zero
// value compiles anywhere, and it returns ErrUnsigned from both Sign and Verify
// rather than signing over the empty key it holds.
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
// from the credential that authenticated the createStreamUrl request; for a
// Home Assistant user identified through Ingress, who has no device, it names
// the user instead (ADR 0039). It is attribution and not authorisation;
// UnpairedDevice carries what the contract requires of the field, why nothing
// at stream time branches on it, and what a token minted for no identified
// device holds instead.
//
// That is the thing to hold in mind about revocation, and internal/auth says the
// same from its side. Revoking a device stops its next API request; the stream
// URLs it already holds are checked against the signing key rather than against
// the device, so they keep working until they expire. The one-hour cap on a
// lifetime is what bounds how long that can be, measured on this server's clock.
// A clock that goes backwards can stretch it by up to another hour; see the
// bound Verify applies, above.
//
// # Ranges
//
// http.ServeContent does the range serving, and does it well, but it cannot
// produce the responses the contract describes for a refusal. So the Range
// header is judged here first, and ServeContent only ever sees one it will agree
// with. checkRange and checkSpec hold that policy: what is accepted, where this
// package is deliberately stricter than net/http, and the rule the whole
// arrangement rests on — nothing accepted here may be refused by ServeContent's
// own re-parse afterwards.
//
// A Range header this server will not act on is stripped rather than refused,
// each for its own reason: ifRangeMatches so its verdict and ServeContent's own
// can never disagree, and checkRange's zero-byte case because net/http's two
// answers for one disagree with each other.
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
// Where this package overrides rather than defers, ServeContent would otherwise
// decide badly, and the reason sits where the override happens: Serve strips the
// request's If-Match and If-Unmodified-Since, pinnedFile fixes the length so the
// file cannot be measured twice, and entityTag and contentTypeFor say what a
// weak tag and a derived media type would each cost here.
//
// # Errors belong to the caller
//
// Every refusal is returned rather than written, for internal/api to render in
// the contract's error shape, so that shape stays defined in one place and
// nothing here imports the generated types. The division survives a failure
// mid-copy because http.ServeContent discards its own copy error, so there is
// no error to report after the handoff even in principle; Serve carries the
// two qualifications on "writes only what succeeds" that remain — headers set
// before a refusal is still possible, and the request itself modified.
//
// # Which root is trusted
//
// The index is not evidence of configuration. A library row can name a root
// this boot was never given, so locate tests every row it resolves against the
// set in Options.Roots before anything is opened; those two declarations carry
// why such a row exists, how membership is decided and what a refusal returns.
//
// The half worth stating here is that the check and the open must be the same
// path. locate hands back the form it tested rather than the row's own text,
// and every file this package opens is reached through that return value — a
// root tested in one spelling and then opened in another is a root nothing
// checked.
//
// # Opening a file
//
// The mount is writable by anyone on the share, so what the scan indexed and
// what a request opens are two different questions, and every open here answers
// the second one: through os.Root rather than a composed path, against a root
// opened fresh per request, and refused unless what it lands on is a regular
// file. openInRoot holds that policy and the reasoning behind each part of it;
// statInRoot applies it advisorily, and internal/media opens the files it probes
// the same way for the same reasons. openInRoot and statInRoot both enter the
// root through enterRoot, which hands back the opened root and the
// IsLocal-checked name beneath it, and refuses a root that is no longer the
// directory configured at that path — a symlink, a non-directory, or a directory
// swapped in between its Lstat and the open. That is the establishment check the
// scanner makes once per walk (#279), made here once per request (#351), and
// internal/rootdir is where all three callers make it.
//
// One open still cannot be made non-blocking: os.OpenRoot itself, which takes
// no flags. rootdir.Open's Lstat refuses a named pipe already standing at a
// configured root, but one substituted after that Lstat parks open(2) before the
// descriptor check can see it, with no context to cancel it, no write deadline
// armed yet and no Server.WriteTimeout by design. internal/scanner accepts the
// same residual once per scan (#281); here it is paid per request, so every
// request caught between its Lstat and its open when the pipe lands holds a
// goroutine, a descriptor and an SMB handle until the process restarts. It needs
// write access to the share, an operator's root path and a race won against that
// Lstat, which is the hostile-share-writer profile already accepted, and stdlib
// offers no os.Root minted from a descriptor that would close it.
//
// No context reaches the open or the copy: a wedged mount blocks for the mount's
// own timeout. That is the exposure internal/scanner already carries.
//
// # The write deadline
//
// Nothing outside this package bounds a stream. The api package's write-deadline
// middleware skips /stream/ entirely — no single deadline suits both a JSON
// response and a feature film — and there is no Server.WriteTimeout by design,
// so this package sets its own as it copies. deadlineWriter is that deadline;
// defaultIdleTimeout records why the bound is measured against idleness rather
// than total time, and ReadFrom why the copy is chunked instead of forwarded
// whole.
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
