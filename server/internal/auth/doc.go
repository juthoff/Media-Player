// Package auth owns every credential this server accepts: the per-device tokens
// it issues through the pairing flow, and the admin bootstrap token it is
// configured with.
//
// It is the counterpart to internal/streaming. That package secures the bytes,
// with a signature a video element can carry in a URL; this one secures
// everything else, with a bearer token a client sends in a header. Both are the
// shape [ADR 0006] chose when it put the server on a plain-HTTP LAN: no
// sessions, no OAuth, no secure cookies and no Web Crypto, because none of them
// works outside a secure context.
//
// Nothing above this package sees a token, a pairing code or a hash of either,
// except in the responses that hand codes out — Start's, and Issue's — and the
// one that hands the token over. internal/api asks a question — which device is this, may this
// caller administer — and gets back a device or a refusal.
//
// # The flow, and why it issues two codes
//
// A device with no token cannot present one to ask for one, so [Service.Start]
// and [Service.Claim] are the only route this API has from no credential to a
// credential. Start returns a short code the device displays and a long one it
// keeps. A person reads the short one across a room and approves it with the
// admin token through [Service.Approve]; the device's next Claim then returns
// its token. Collapsing them would make the string being read aloud the same
// string that mints the credential.
//
// [Service.Issue] is the operator's side door into the same Claim. Someone
// holding the admin token opens an attempt that is already approved and hands
// its device code to the new device, which needs no user code because the
// caller is the approver. It exists because neither cap below can tell a flood
// from the household on a LAN sharing one /64 (#362), so an issued attempt is
// exempt from both and is not bound to an address at Claim.
//
// Every bound on that flow is a requirement the contract states rather than a
// precaution taken here, and each is met in one place:
//
//   - Both codes come from crypto/rand. The device code and the token carry 130
//     bits; the user code carries 40, which is what an alphabet of exactly 32
//     characters and a length of 8 produce — see userCodeAlphabet.
//   - Both are stored only as hashes, and matched by looking a presented hash
//     up rather than by comparing candidates. That is what rules out bcrypt and
//     its relatives: a per-row salt would make authentication a scan, and there
//     is no dictionary for it to defend against at 128 bits.
//   - A user code is unique across every attempt that is open or approved and
//     unclaimed. The unique index is what enforces it and a retry on collision
//     is what handles it, so two concurrent attempts cannot race past a check.
//   - An attempt is consumed by one conditional write, and the response is
//     decided by whether that write touched a row. A read, a check and a later
//     write would let two claims of a stolen code both succeed.
//   - Expiry is minted and checked against this server's clock, never against
//     anything a caller restates, and expired attempts are deleted rather than
//     refused.
//
// # A clock that reads behind
//
// Expired attempts are deleted only inside the next pairing write, so an attempt
// can outlive its expiry on disk. A Pi 4 has no battery-backed RTC: until NTP
// first synchronises after boot, or after a correction steps it back, the clock
// reads earlier than it did, and an attempt that expired unpurged would read as
// live again. internal/storage bounds that, as internal/streaming bounds a
// stream URL (#373), by refusing what only a clock gone backwards produces —
// though by a different check: an attempt whose created_at lies after now was minted by a
// clock that read later than this one, and Claim, Approve and the pending poll
// all treat it as a miss (#594). That bounds the horizon by each attempt's own
// lifetime rather than by MaxLifetime (#674), and an attempt keeps the
// lifetime it was minted with even if a restart configures a shorter one —
// the expiry the device was told stands.
//
// The bound caps the exposure rather than closing it, and what it leaves is
// accepted:
//
//   - after a backward step, an attempt that had expired unpurged before it is
//     live again while the stepped clock lies between its creation and its
//     expiry — at most its own lifetime. It is still single-use, still
//     needs the admin token if it was not yet approved (one already approved
//     or issued is claimable with its device code alone), and — unless
//     issued — still bound to the address that opened it. Closing
//     the window needs a clock high-water mark persisted across restarts, the
//     same thing internal/streaming declines to keep;
//   - an attempt opened legitimately just before a backward step is refused
//     while the stepped clock reads earlier than its creation. The device
//     starts pairing again, as it does after any expiry;
//   - an attempt minted ahead of the clock is not yet expired, so the purge
//     leaves it and both open limits still count it until the clock passes
//     its creation. After a large step that can hold slots for attempts
//     nothing can use; it fails closed and heals itself.
//
// # Two credentials, not one
//
// A device token grants reading the library and recording progress. The admin
// token grants administration, and is not issued by this API at all — it is
// configured before anything can pair, because the first device has to be
// approved by someone the server already trusts.
//
// They are separate because a scan is the most expensive thing this server can
// be asked to do and its report discloses the library's filesystem layout, and
// because [Service.Approve], [Service.Issue] and [Service.Revoke] are what
// create and destroy credentials: a device that could reach any of them could
// enrol itself a second one or lock the household out of its own player.
//
// # What it does not do
//
// It does not decide which routes need which credential. That is a property of
// the contract, and internal/api reads it off the router rather than restating
// it here.
//
// It does not reach a signed stream URL. Revoking a device stops its next
// request; URLs it already minted are checked against the signing key rather
// than against the device and keep working until they expire, which is why that
// lifetime is capped at an hour.
//
// It does not rate-limit — how fast one caller may ask belongs where the
// address is, which is internal/api. What is here is how many attempts may
// exist at once, whether bounded across the whole server or bounded per
// caller: both are facts about the index rather than about a request in
// flight, which is what makes them this package's rather than the rate
// limiter's. See OpenLimits in internal/storage for why there are two, and
// [Service.Issue] for the attempts neither applies to.
//
// [ADR 0006]: https://github.com/juthoff/Media-Player/blob/main/docs/decisions/0006-lan-only-plain-http.md
package auth
