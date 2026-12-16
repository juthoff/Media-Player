package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/schedule"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// maxLibraries is the largest number of library roots that may be configured.
//
// The bound comes from the API contract rather than from anything here: a scan
// request may name up to 64 library identifiers, so a household with more roots
// than that could not ask for all of them at once. Refusing the configuration
// is better than accepting one the API cannot express.
const maxLibraries = 64

// maxMemoryLimitMiB is the largest Runtime.MemoryLimitMiB that main.go can
// convert to bytes without overflowing an int64.
//
// applyMemoryLimit computes int64(memoryLimitMiB) << 20; a value past this
// bound wraps rather than saturates, and a wrapped value can land negative,
// which debug.SetMemoryLimit treats as a request to leave the limit
// unchanged — so an operator's typo would silently apply nothing while the
// process logged that it had. Refusing it here is cheaper than getting that
// arithmetic right at every call site.
//
// math.MaxInt rather than math.MaxInt64: MemoryLimitMiB is a plain int, and
// deriving the bound from int's own range keeps the comparison below correct
// on a build where int is 32 bits, rather than failing to compile there.
const maxMemoryLimitMiB = math.MaxInt >> 20

// maxStreamLifetime is the longest Streaming.Lifetime Validate accepts,
// mirroring streaming.MaxLifetime — the contract's own cap on a signed
// stream URL, an hour regardless of what this package or an operator would
// otherwise allow.
//
// Deliberately not imported from internal/streaming: config has no other
// reason to depend on a package that pulls in internal/storage and, through
// it, the SQLite driver, and one time.Duration literal is cheaper to keep in
// step by hand than that layering would be. The two copies move together by
// convention rather than by the compiler; streaming.MaxLifetime's own doc
// names the contract clause both constants exist to enforce, so a change to
// one is a change to a value the other's doc already points at.
const maxStreamLifetime = time.Hour

// maxStreamIdleTimeout is the longest Streaming.IdleTimeout Validate accepts.
// Unlike maxStreamLifetime it mirrors nothing: streaming has no cap of its
// own on the idle timeout and takes any positive value it is handed, so this
// check is the only one between an operator's value and a connection. The
// bound is this package's policy, and it exists because the idle timeout is
// the only thing that ends a stalled stream connection — one that has stopped
// reading holds its slot against every connection cap api.LimitConnections
// enforces until the idle window runs out, so an implausibly long window
// lets a few stalled clients hold a per-address or total cap exhausted for
// as long as the misconfiguration allows. An hour is thirty times streaming's
// default and well past any real player's pause, since a paused player
// re-requests on resume and on every seek anyway; it also matches the
// lifetime cap, so the two streaming durations share one documented ceiling.
const maxStreamIdleTimeout = time.Hour

// joinExtensions renders containers, a library.IndexedContainers-shaped list
// of bare names, as the leading-dot, comma-separated form Validate's messages
// quote scan.extensions in — so a problem about the setting names its offender
// the same way the setting itself is written.
func joinExtensions(containers []string) string {
	quoted := make([]string, len(containers))
	for i, c := range containers {
		quoted[i] = "." + c
	}
	return strings.Join(quoted, ", ")
}

// indexFileName is the SQLite database inside the data directory. The files
// SQLite writes beside it — index.db-wal and index.db-shm in WAL mode, and
// index.db-journal where a mount cannot give WAL its shared memory — are named
// after it and so need no constant of their own.
//
// "Writes" is narrower than "opens", and internal/storage depends on the
// difference: the journal name is looked at by every connection whatever the
// journal mode is, because the probe for a hot journal runs before the
// write-ahead log is opened. So a name this server never writes is still a name
// something can be planted at.
const indexFileName = "index.db"

// signingKeyFileName is the stream-URL signing key inside the data directory,
// written on first run when nothing configured one.
//
// The .key suffix is load-bearing rather than decorative. Three separate lists
// in this repository refuse a path by that pattern — .gitignore, the Read deny
// list in .claude/settings.json and .claude/hooks/guard-local-only-staging.sh —
// so naming the file this way puts it behind all three without adding a fourth
// entry to keep in step with the other three.
const signingKeyFileName = "stream-signing.key"

// thumbnailDirName is the directory of generated thumbnails inside the data
// directory, one JPEG per file the scanner grabbed a frame from.
//
// A directory rather than a file, and the one entry here that holds many. Its
// contents are named by the image identifier the index carries, which is derived
// from the source file rather than minted — so the scanner decides whether a
// thumbnail already exists with a stat, and a rescan of a library nothing has
// touched runs no ffmpeg at all. Since ADR 0010 that identifier is also the
// capability getImage accepts, so the names in this directory are credentials
// as much as the key beside it is; ADR 0012 records why they are kept as the
// names all the same.
const thumbnailDirName = "thumbnails"

// subtitleDirName is the directory of converted subtitles inside the data
// directory, one WebVTT file per text subtitle track the scanner converted
// (#607, ADR 0019). Its own directory beside the thumbnails, never the same
// one: each cache's sweep deletes only names of the shape it mints, and a
// subtitle id is a capability as an image id is, keyed under a key of its own.
const subtitleDirName = "subtitles"

// Format is how log records are rendered.
type Format string

const (
	// FormatText is one line per record, aligned key=value pairs. It is the
	// default because the usual reader is a human looking at the Home Assistant
	// add-on log pane, where JSON is unreadable.
	FormatText Format = "text"
	// FormatJSON is one JSON object per record, for anyone piping the log
	// somewhere that parses it.
	FormatJSON Format = "json"
)

// Valid reports whether f is one of the two supported formats.
func (f Format) Valid() bool { return f == FormatText || f == FormatJSON }

// Config is the whole of the server's configuration, resolved.
//
// It is grouped by concern rather than flat, so that a package receiving one
// group is not handed the rest — internal/storage has no business knowing the
// listen address.
type Config struct {
	// HTTP is how the server listens.
	HTTP HTTP
	// Data is where the server writes its own state — the derived index, the
	// thumbnail cache, and the one thing in there that is not derived.
	Data Data
	// Log is how the server reports what it is doing.
	Log Log
	// Scan is how the scanner decides what to index.
	Scan Scan
	// Streaming is how media URLs are secured.
	Streaming Streaming
	// Admin is the credential the administration routes take.
	Admin Admin
	// Runtime is process-wide behaviour that belongs to no single library or
	// request — the same reason HTTP and Log are their own groups rather than
	// folded into Scan.
	Runtime Runtime
	// Libraries are the configured roots of the collection, in the order they
	// were declared. Like Scan.Extensions, it cannot come from the environment
	// or a flag; see the package doc for why.
	Libraries []Library
}

// HTTP is the server's listening configuration.
type HTTP struct {
	// Addr is the host:port to listen on, in the form net.Listen accepts. An
	// empty host means every interface, which is what the add-on needs: the
	// container's address is not knowable from inside it.
	Addr string

	// MaxConnections bounds how many TCP connections the listener will hold
	// open at once, across every address combined. Zero means no cap.
	//
	// Every route including /healthz is unauthenticated to a connection —
	// authentication happens per request, once a handler runs — so nothing
	// upstream of this bounds how many connections one LAN host can hold
	// open. Each is cheap alone (on the order of tens of kilobytes for the
	// kernel's own buffers, before this process's), but a Pi's memory is
	// finite and the add-on supervisor restarting a killed process is a worse
	// failure than queuing a connection briefly. cmd/mediaserver wraps the
	// listener with api.LimitConnections when this is positive; a connection
	// past the cap waits for an existing one to close rather than being
	// refused outright, so a brief burst above the cap still drains rather
	// than failing. The wait is logged at WARN, at most once a second and
	// naming this cap, so a log that shows it is the signal to raise this.
	//
	// Defaults' 256 is "the low hundreds" this was filed asking for: a
	// household's browsers and video players do not come close to it even
	// with several devices open at once, so it costs nothing in the ordinary
	// case, and it is a fraction of what a Pi 4's roughly 1 GB can be driven
	// to exhaust one connection at a time.
	MaxConnections int

	// MaxConnectionsPerAddress bounds how many of those a single remote
	// address may hold concurrently. Zero means no cap.
	//
	// MaxConnections alone bounds the total, but a single address could still
	// claim a disproportionate share of it, crowding out the rest of the
	// household without exceeding the total itself. This is the per-address
	// half of the same defence, enforced ahead of MaxConnections: a
	// connection past this cap is refused immediately rather than counted
	// against the shared total at all. It raises the price of that crowding
	// rather than ruling it out — an attacker able to present several
	// addresses (a LAN host is not limited to one) still divides the total
	// among them, just more of them than without this cap. Several IPv6
	// addresses from one /64 are what MaxConnectionsPerAddressGroup bounds;
	// several IPv4 addresses on one host are bounded only by how many
	// addresses it can take times this cap.
	//
	// Defaults' 16 is generous against a single device's own concurrency — a
	// browser opens only a handful of connections per origin at once even
	// loading a full grid of thumbnails — while keeping the number of
	// distinct addresses a flood needs to exhaust MaxConnections' own
	// default in the tens rather than the low single digits.
	MaxConnectionsPerAddress int

	// MaxConnectionsPerAddressGroup bounds how many connections one address
	// group may hold concurrently: an IPv6 /64, or a single IPv4 address.
	// Zero means no cap.
	//
	// One IPv6 host can take as many addresses inside its /64 as it likes,
	// each with its own MaxConnectionsPerAddress allowance, so the
	// per-address cap alone does not stop one host claiming the whole of
	// MaxConnections (issue #365). This is checked after the per-address cap
	// and refuses the same way. It is a separate, looser setting rather than
	// a regrouping of the per-address one because a home LAN usually shares
	// a single /64 — every IPv6 device in the house lands in the same group —
	// so it has to leave room for the household's ordinary use.
	//
	// Defaults' 128 is half of MaxConnections' default. What it does not do
	// is separate a flooder from its neighbours. A flooder inside the
	// household's own /64 shares that group with everyone else in it, and
	// once the group is full the rest of the house's IPv6 devices are refused
	// rather than queued. 128 means that takes eight addresses at
	// MaxConnectionsPerAddress' default — half the sixteen it took to fill
	// the whole total before this cap existed — while the other half of the
	// total stays free for IPv4 clients and other groups. A smaller value
	// would protect the rest of the total more and the household's own /64
	// less.
	//
	// It does not bound one host, either: a host has several IPv6 groups (its
	// global /64, link-local fe80::/64, and a ULA /64 where the router
	// advertises one), each with its own allowance, plus whatever IPv4
	// addresses it can claim, each its own group. Spread across those, one
	// host can still reach MaxConnections. What this cap removes is the
	// unbounded case, where any number of addresses in one /64 each count
	// afresh.
	MaxConnectionsPerAddressGroup int

	// AllowedHosts are further host names the server answers to, beyond the
	// ones it answers to without configuration: an IP address, localhost, a
	// name of a single label, and a name under .local, .home.arpa or
	// .internal. Every other name a request carries is refused with 421.
	//
	// The refusal is what keeps the LAN-only boundary (ADR 0006) from being
	// crossed by DNS rebinding: a page on the internet can point its own name
	// at this server's address, and a browser then reads the answers as
	// same-origin, but it cannot make its requests carry a name public DNS
	// could never have given it (ADR 0017). A household reaching the server by
	// a name its router hands out, such as nas.lan, lists that name here. Each
	// entry matches exactly, ignoring ASCII case and a trailing dot: no
	// wildcards and no suffixes, since a suffix is only safe for a zone the
	// household controls and one exact name covers the real case.
	//
	// An entry under a TLD that exists in public DNS gives that protection up
	// for that one name. fritz.box is the common case: .box is a real TLD, so
	// whoever controls the zone can publish the exact name, and a browser that
	// resolves through DNS over HTTPS before falling back to the router can be
	// rebound through it. cmd/mediaserver warns at startup about every entry
	// whose last label is not one routers use privately.
	AllowedHosts []string

	// TrustedProxies are the reverse proxies whose X-Forwarded-For header the
	// server believes, each an IP address or a CIDR prefix. Empty, the
	// default, means none: the server is reached directly on the LAN and a
	// request is attributed to the connection's own address, whatever header
	// it carries (ADR 0029).
	//
	// It exists for Home Assistant Ingress (#85). Behind Ingress every request
	// arrives from the Supervisor's proxy, so without this the pairing rate
	// limit, the per-address-group cap on open pairing attempts and the
	// binding of a pairing claim to the address that opened it (#83) would all
	// see one address for the whole household. The add-on lists the
	// Supervisor (172.30.32.2), the connecting peer, here — never the whole
	// hassio network, 172.30.32.0/23, whose other addresses are other
	// add-ons' containers that could then forward for anyone — and Core
	// (172.30.32.1), which only appears in the header, under TrustedHops.
	//
	// Only a connection from inside one of these prefixes has its header read,
	// and the header is read from the right, skipping entries inside these
	// prefixes or TrustedHops: the first entry in neither is the client. A caller
	// can write anything at the left of the header, but not past the entry its
	// proxy appended. An entry here that is not a proxy hands that
	// address the power to name any client it likes, so list only what is.
	//
	// It does not decide who is a Home Assistant user: that is IdentityProxies
	// alone (ADR 0040), so an ordinary reverse proxy listed here for
	// attribution is not thereby believed about X-Remote-User-Id. Nothing else
	// in internal/api reads it; the connection caps above count the
	// connection's own address regardless.
	TrustedProxies []string

	// IdentityProxies are the proxies whose Home Assistant identity headers the
	// server believes, each an IP address or a CIDR prefix. Empty, the
	// default, means none: no request is a Home Assistant user's, and every
	// one needs a device token or the admin token (ADR 0040).
	//
	// Only a request whose connecting peer is inside one of these prefixes has
	// its X-Remote-User-Id and X-Remote-User-Name believed (ADR 0038), and such
	// a user may approve a pairing in place of the admin token and, in place of
	// a device token, read the library, play it and record progress (#1560).
	// An entry therefore hands that address the whole library and the power to
	// approve devices, as any Home Assistant user it names, with no credential
	// at all.
	//
	// It exists apart from TrustedProxies because the two trusts differ
	// (#1584). The Supervisor replaces the identity headers with the logged-in
	// user's own (#1294); an ordinary reverse proxy such as nginx, Caddy or
	// Traefik passes on whatever the client wrote, and is still a proxy whose
	// X-Forwarded-For is worth reading. List here only a proxy that
	// authenticates the user and overwrites the headers itself. The add-on
	// fixes this at the Supervisor, 172.30.32.2, and offers no option for it.
	//
	// The two lists are independent: an entry here is not read for
	// X-Forwarded-For unless TrustedProxies lists it too, and a TrustedProxies
	// or TrustedHops entry is never enough for the identity.
	IdentityProxies []string

	// TrustedHops are addresses believed as hops inside a trusted proxy's
	// X-Forwarded-For header but never as the connecting peer, each an IP
	// address or a CIDR prefix. Empty, the default, means none.
	//
	// It exists for Home Assistant Core, 172.30.32.1 on the hassio network
	// (#765). The Supervisor appends Core's address to the header, so it must
	// be skipped there, but that address is the bridge gateway, which
	// everything in the host's network namespace connects from: host-network
	// add-ons, host processes, and possibly LAN clients Docker proxies. Listed
	// under TrustedProxies, any of them could forge the header; listed here, a
	// connection from it is attributed to its own address. Without
	// TrustedProxies this has no effect, since no header is ever read.
	TrustedHops []string
}

// TrustedProxyPrefixes returns TrustedProxies as prefixes, in order: a bare
// address becomes the single-address prefix of its family (/32 or /128) and a
// CIDR entry is masked to its network, so 172.30.33.9/23 is 172.30.32.0/23. An
// IPv4-mapped entry becomes its IPv4 form; see parseTrustedPrefix.
//
// It assumes Validate has passed and skips an entry that does not parse
// rather than reporting it; Validate is where a bad entry is refused.
func (h HTTP) TrustedProxyPrefixes() []netip.Prefix {
	return trustedPrefixes(h.TrustedProxies)
}

// TrustedHopPrefixes returns TrustedHops as prefixes, on TrustedProxyPrefixes'
// exact terms.
func (h HTTP) TrustedHopPrefixes() []netip.Prefix {
	return trustedPrefixes(h.TrustedHops)
}

// IdentityProxyPrefixes returns IdentityProxies as prefixes, on
// TrustedProxyPrefixes' exact terms.
func (h HTTP) IdentityProxyPrefixes() []netip.Prefix {
	return trustedPrefixes(h.IdentityProxies)
}

// trustedPrefixes parses entries with parseTrustedPrefix, in order, skipping
// any it refuses: the shared body of TrustedProxyPrefixes, TrustedHopPrefixes
// and IdentityProxyPrefixes.
func trustedPrefixes(entries []string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(entries))
	for _, entry := range entries {
		if prefix, ok := parseTrustedPrefix(entry); ok {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes
}

// parseTrustedPrefix reads one http.trustedProxies, http.trustedHops or
// http.identityProxies entry, an IP address or a CIDR prefix, as a masked
// prefix. An address carrying an IPv6 zone is refused: a zoned address never
// matches a prefix, so such an entry would trust nothing while looking as
// though it trusted something.
//
// An IPv4-mapped entry is read as the IPv4 address or prefix it maps, since
// internal/api decides trust on the unmapped address and an IPv6 prefix never
// contains an IPv4 one: kept as written, ::ffff:172.30.32.2 would trust
// nothing. A mapped prefix shorter than /96 maps no single IPv4 prefix and is
// refused.
func parseTrustedPrefix(entry string) (netip.Prefix, bool) {
	if strings.Contains(entry, "/") {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return netip.Prefix{}, false
		}
		if prefix.Addr().Is4In6() {
			// The first 96 bits of a mapped address are the fixed ::ffff: head
			// (RFC 4291 2.5.5.2), so a mapped /n covers the IPv4 /n-96.
			if prefix.Bits() < 96 {
				return netip.Prefix{}, false
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		return prefix.Masked(), true
	}
	addr, err := netip.ParseAddr(entry)
	if err != nil || addr.Zone() != "" {
		return netip.Prefix{}, false
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), true
}

// Data is where the server's own state is written.
//
// It is never the media mount. The NAS is mounted read-only on purpose, so
// everything the server derives — the index and the thumbnail cache — lives on
// the machine's own disk instead.
//
// Not everything in there is derived, though, and the difference matters to
// whoever backs the directory up or wipes it: the stream-URL signing key is
// generated once and kept, so the directory holds a credential as well as a
// cache. A rescan rebuilds the index; nothing rebuilds the key. The cache is
// not free of credentials either — each frame's name is the image id that
// fetches it (ADR 0010), which a backup copies alongside the key that mints
// them; ADR 0012 records why that is accepted.
type Data struct {
	// Dir is the directory holding the SQLite index, the generated stream-URL
	// signing key and the thumbnail cache. It is created at startup if it does
	// not exist.
	Dir string
}

// Log is how the server reports what it is doing.
type Log struct {
	// Level is the minimum severity that is emitted.
	Level slog.Level
	// Format is how each record is rendered.
	Format Format
}

// Scan is how the scanner decides what to index.
type Scan struct {
	// Extensions are the file extensions that are indexed, lowercase and
	// leading-dot. This server plays files directly and never transcodes, so
	// the list is short by design rather than by omission.
	//
	// Validate also refuses any extension library.IndexedContainer does not
	// name: a file this server would index, probe and stream, but never
	// generate a thumbnail for, is a gap this package would rather fail loudly
	// on than leave the operator to notice as a permanently blank picture
	// (#199).
	Extensions []string

	// OnStartup starts one scan of every root as the server comes up, before
	// it reports itself listening, so a fresh deployment indexes its library
	// without anyone posting to the admin scan route (#899). The scan is the
	// same incremental one that route starts with an empty body, so a root that
	// walks empty is still refused rather than emptied.
	//
	// It defaults to false because a scan walks the whole share and probes what
	// changed, and a supervisor that restarts a crashing server would repeat
	// that on every restart. The dev compose setup turns it on; the add-on does
	// not offer it (deploy/addon/README.md).
	OnStartup bool

	// Schedule is the time of day, as 24-hour "HH:MM" in the server's local
	// time zone, at which every root is rescanned without anyone asking (#44):
	// the same incremental scan an empty startLibraryScan body starts, so a
	// file copied onto the share shows up by the next morning. internal/schedule's
	// package doc gives why it is a time of day rather than a cron expression, and
	// what happens on the two days a year the clocks change.
	//
	// It defaults to "03:00", nightly, unlike OnStartup: a scheduled run is
	// one walk a day however often the supervisor restarts the server, and
	// over a library nothing has touched it probes nothing and regenerates no
	// thumbnail. "off", or an empty value in the file, turns it off. A blank
	// MEDIAPLAYER_SCAN_SCHEDULE does not, for the reason a blank variable
	// never does here (see the package doc), so a variable says "off".
	//
	// A run that comes due while another scan is running is skipped, never
	// queued; cmd/mediaserver logs the skip. Validate refuses anything
	// schedule.ParseDaily refuses, so a typo fails the boot instead of quietly
	// turning the rescan off. Read it through DailyAt.
	Schedule string
}

// scheduleOff is the Scan.Schedule value that turns the scheduled scan off,
// besides the empty string. normalize lowercases it, so "OFF" and "Off" are
// the same value.
const scheduleOff = "off"

// DailyAt returns the time of day Schedule names and true, or false when the
// scheduled scan is off. It assumes Validate has passed, as
// HTTP.TrustedProxyPrefixes does, and reports a value it cannot parse as off;
// Validate is where such a value is refused. "off" and the empty string are
// two such values, so they need no case of their own.
func (s Scan) DailyAt() (schedule.Daily, bool) {
	at, err := schedule.ParseDaily(s.Schedule)
	return at, err == nil
}

// Streaming is how media URLs are secured.
type Streaming struct {
	// SigningKey is the HMAC key that signs expiring stream URLs. It has no
	// default and cannot have one: a signing key with a known value is not a
	// signing key.
	//
	// Leaving it unset is now the ordinary case rather than a broken one.
	// cmd/mediaserver generates a key on first run and keeps it at
	// SigningKeyPath, which is not a default in the sense the sentence above
	// forbids — a default is a value shipped in the source and therefore known
	// to everyone holding the source, and this one is 32 bytes of crypto/rand,
	// different on every install.
	//
	// The setting survives that for three reasons an operator can actually
	// reach: a household that keeps its secrets somewhere else and injects
	// them, a deployment whose data directory does not persist across restarts,
	// and reproducing one install's URLs on another machine. What it is no
	// longer for is being the only way to get playback working.
	//
	// A value shorter than streaming.MinSigningKeyBytes is still permitted here
	// and warned about at startup rather than refused, and it is never quietly
	// replaced by a generated one: an operator who set a value has to be told it
	// is the value being refused. The add-on supervisor restarts a container
	// that exits, so refusing at boot would turn one bad line in a settings form
	// into a restart loop. Validate deliberately checks nothing about it: the
	// refusal belongs at the point of signing.
	SigningKey Secret

	// Lifetime is how long a signed stream URL lives once issued. Zero, the
	// default, means streaming.DefaultLifetime, which is five minutes.
	//
	// The upper bound is the hour the contract puts on a signed URL — held
	// here as maxStreamLifetime and in the other package as
	// streaming.MaxLifetime — and a value past it is refused rather than
	// clamped: Validate rejects it here so it joins whatever else is wrong in
	// one report, and streaming.New refuses the same value again where a
	// lifetime is actually chosen. Exactly the cap is inside it; a negative
	// value is refused too.
	//
	// Any value up to the cap is legal, in either direction from the default.
	// A shorter lifetime narrows the window in which a signed URL observed on
	// the wire — this server runs on plain HTTP, per ADR 0006 — still works,
	// at the cost of a client re-fetching one more often; a longer one widens
	// that window, and the cap is all that bounds how far. Neither direction
	// reaches a URL already issued: the signing key is unchanged by this
	// setting, so an outstanding URL keeps working until the expiry it was
	// minted with, and shortening this shortens only the next one.
	Lifetime time.Duration

	// IdleTimeout bounds how long a stream may make no progress before it is
	// dropped. Zero, the default, means streaming's own defaultIdleTimeout,
	// which is two minutes.
	//
	// This is not the URL's own lifetime: a stream already in progress when
	// Lifetime's window closes keeps running, since the token was verified
	// once at the start of the request rather than checked again as bytes
	// are copied. IdleTimeout is the bound that matters for a stalled
	// connection instead — one that stopped reading rather than one that
	// simply started earlier than Lifetime allows. A paused player looks the
	// same as a stalled one from here, deliberately: it re-requests when it
	// resumes, which it does on every seek anyway, so a low value costs a
	// resumed pause one request rather than the playback.
	//
	// Validate holds it to maxStreamIdleTimeout, an hour, because a stalled
	// connection keeps its slot against every connection cap for the whole
	// idle window and nothing else ends it; streaming applies no cap of its
	// own, so a value past that one is refused here or not at all. Validate
	// also refuses a negative value, which streaming would not: it treats
	// anything at or below zero as its own default, so a negative one would
	// otherwise be accepted, ignored, and indistinguishable from having been
	// applied.
	IdleTimeout time.Duration
}

// Admin is the credential the administration routes take.
type Admin struct {
	// Token is the bootstrap credential for everything under /api/v1/admin. It
	// has no default, and no endpoint returns it: unlike a device token it is not
	// issued by this API at all, because the first device to pair has to be
	// approved by someone the server already trusts.
	//
	// An empty value is permitted and warned about rather than refused, for the
	// reason Streaming.SigningKey is: the add-on supervisor restarts a container
	// that exits, so a missing variable must not become a restart loop. It fails
	// closed — every administration route answers 401, so nothing can be approved
	// and therefore nothing can pair, while a household that has already paired
	// keeps browsing and playing.
	Token Secret
}

// Runtime is process-wide behaviour that belongs to no single library or
// request.
type Runtime struct {
	// MemoryLimitMiB is the ceiling debug.SetMemoryLimit is given for this Go
	// runtime's own accounted memory, in mebibytes. Zero, the default, means
	// unset: cmd/mediaserver never calls debug.SetMemoryLimit, and the
	// process runs exactly as it always has.
	//
	// It exists as an operator-set backstop for the roughly 1 GB Pi this
	// server targets, not a value this project is confident enough in to
	// enforce by default — see scanner's maxWalkedFiles doc for the
	// arithmetic it backstops (a saturated root can cost the process on the
	// order of 510 MB of live heap at peak, and about 845 MB at worst-case
	// path lengths before the index's own copy of those paths is counted).
	// It covers this process alone: the ffprobe and ffmpeg children forked to
	// inspect and extract frames carry their own, separate RLIMIT_AS ceiling
	// from internal/memlimit, so this value is not the machine's whole
	// footprint and setting it to the machine's RAM does not by itself rule
	// out an OOM kill. Go has read the
	// GOMEMLIMIT environment variable natively since 1.19; this field exists
	// so the same ceiling can be set through this server's own configuration
	// surface instead of a raw environment variable injected outside it.
	// applyMemoryLimit takes the stricter of the two rather than letting this
	// value always win — the same clamp-never-widen precedent
	// internal/memlimit follows for the ffprobe/ffmpeg trampoline's own
	// RLIMIT_AS ceiling — so setting both never leaves the more conservative
	// one overridden by the other.
	//
	// A limit set too low is not refused: debug.SetMemoryLimit treats it as
	// a soft target, so the runtime degrades into near-continuous garbage
	// collection rather than failing an allocation or exiting.
	//
	// A limit set implausibly high is not refused either. Validate's upper
	// bound (maxMemoryLimitMiB) guards only against the int64 overflow
	// applyMemoryLimit's byte conversion would otherwise risk — it is not a
	// plausibility check, and a value such as several exabytes of MiB passes
	// it and gets applied and logged as if it were a real ceiling on a
	// machine with roughly 1 GB of RAM. Rejecting that would need a sane
	// multiple of plausible host RAM to reject against, which this project
	// is not yet confident enough in to pick out of thin air.
	//
	// A limit set but below 64 MiB is warned about at boot, though still
	// applied (#273): cmd/mediaserver's minPlausibleMemoryLimitMiB is about
	// three times the roughly 20 MiB resident peak this server was measured
	// at, so a value under it leaves the runtime GC-thrashing and is most
	// likely a MiB/GiB slip.
	MemoryLimitMiB int
	// ChildUID and ChildGID are the identity every ffprobe and ffmpeg child,
	// and the memlimit trampoline that starts them, runs as (#717). Zero for
	// both, the default, means the children run as this server does. The add-on
	// sets both to its own unprivileged system account, so a decoder exploit in
	// a crafted file on the share cannot read the admin token or the
	// stream-signing key under /data, both of which belong to root.
	//
	// They are numbers rather than an account name because the static, cgo-free
	// binary has no name service to ask, and the add-on creates the account
	// with a fixed id anyway. They come as a pair: Validate refuses one without
	// the other, because a child with root's gid and another uid still reads
	// whatever root's group can.
	//
	// Setting them takes privilege. A server needs CAP_SETUID and CAP_SETGID to
	// switch to them, which root has and an unprivileged account does not, not
	// even to its own uid and gid, because the switch also empties the
	// supplementary groups and setgroups needs CAP_SETGID; without them the
	// media constructors' startup self-checks fail and the server refuses to
	// boot rather than probing nothing.
	//
	// The uids must also be ones the server does not run as: cmd/mediaserver
	// refuses to boot when any of its real, effective or saved uids is ChildUID
	// or, with ChildUIDCount, any uid of the range (#1170, #1207). Validate cannot, because it never sees the
	// process, only the configuration.
	ChildUID int
	// ChildGID is the group half of ChildUID's pair; see that field.
	ChildGID int
	// ChildUIDCount is how many consecutive uids, from ChildUID on, the
	// children may run as (#1111): each run leases one of ChildUID …
	// ChildUID+ChildUIDCount-1 for its lifetime, so two children running at
	// once never share a uid and cannot signal or trace each other. ChildGID
	// stays shared. Zero, the default, means the single uid ChildUID. Validate
	// refuses it without a child identity, since it would mean nothing, refuses
	// a count above 64 (#1208), and
	// refuses a range that runs past the largest uid Linux accepts. The add-on
	// fixes it at 4, uids 2001–2004.
	ChildUIDCount int
}

// maxChildUIDCount is the largest Runtime.ChildUIDCount Validate accepts
// (#1208). The pool's self-check allocates and probes once per uid, and a
// readability probe loops the whole range per file, so an unbounded count turns
// a typo such as 200000000 into gigabytes or millions of forks at boot. 64 is
// far above the add-on's 4 and any realistic number of concurrent probes.
const maxChildUIDCount = 64

// validateChildIdentity reports what is wrong with ChildUID and ChildGID. Each
// must fit a uint32, the width of a Linux uid_t and gid_t, short of its
// maximum: 4294967295 is (uid_t)-1, which setuid and setgid read as "leave
// unchanged" and refuse with EINVAL, so it is reported here by name rather than
// as a self-check failure at boot. Once both are in range, they must be set
// together or not at all. The pair check waits for the range checks so one bad
// value is reported once, under its own key.
//
// ChildUIDCount is checked last, and each of its faults is reported once under
// runtime.childUidCount: a negative count, a count with no child identity to
// count from, a count above maxChildUIDCount, and a range whose last uid,
// ChildUID+ChildUIDCount-1, passes (uid_t)-1's predecessor.
func (r Runtime) validateChildIdentity() []error {
	var problems []error
	for _, id := range []struct {
		key   string
		value int
	}{
		{"runtime.childUid", r.ChildUID},
		{"runtime.childGid", r.ChildGID},
	} {
		switch {
		case id.value < 0:
			problems = append(problems, fmt.Errorf("%s: must not be negative", id.key))
		case uint64(id.value) >= math.MaxUint32:
			problems = append(problems, fmt.Errorf("%s: %d exceeds %d, the largest id Linux accepts",
				id.key, id.value, uint64(math.MaxUint32-1)))
		}
	}
	if len(problems) == 0 && (r.ChildUID == 0) != (r.ChildGID == 0) {
		problems = append(problems, errors.New("runtime.childUid and runtime.childGid: set both "+
			"or neither; a child with only one of them dropped keeps the other at root's"))
	}
	switch {
	case r.ChildUIDCount < 0:
		problems = append(problems, errors.New("runtime.childUidCount: must not be negative"))
	case r.ChildUIDCount > 0 && r.ChildUID == 0 && r.ChildGID == 0:
		problems = append(problems, errors.New("runtime.childUidCount: set without a child "+
			"identity; it counts uids from that identity's own uid, so it means nothing alone"))
	// Before the range-end check, so a count that is both too large and past the
	// top of the uid space is one problem, not two (#1208).
	case r.ChildUIDCount > maxChildUIDCount:
		problems = append(problems, fmt.Errorf("runtime.childUidCount: %d exceeds %d, the most child uids "+
			"this server leases from; a larger value is almost certainly a typo and would allocate "+
			"and fork per uid at boot", r.ChildUIDCount, maxChildUIDCount))
	// Only from a ChildUID that is itself in range: one past it is already
	// reported under runtime.childUid, and once is enough.
	case r.ChildUIDCount > 0 && r.ChildUID > 0 && uint64(r.ChildUID) < math.MaxUint32 &&
		uint64(r.ChildUID)+uint64(r.ChildUIDCount)-1 >= math.MaxUint32:
		problems = append(problems, fmt.Errorf("runtime.childUidCount: %d uids from %d run past %d, "+
			"the largest id Linux accepts", r.ChildUIDCount, r.ChildUID, uint64(math.MaxUint32-1)))
	}
	return problems
}

// Library is one configured root of the collection.
//
// The root declares what it holds by default, which is the whole point of the
// shape: the scanner never has to infer movie-versus-series from the shape of a
// path — a file's embedded media kind is the only thing that outranks it (ADR
// 0022) — and adding a location is a line of configuration rather than a code
// change.
type Library struct {
	// Name is the display name, surfaced in scan reports.
	Name string
	// Type is what this root holds: movie or series.
	Type library.Type
	// Path is the absolute mount point of the root.
	Path string
	// NumberingOverrides forces the numbering mode internal/naming would
	// otherwise detect, for named series and seasons within this root.
	// Empty is the ordinary case. Only meaningful for a Type of
	// library.TypeSeries; Validate rejects a non-empty list on any other
	// type.
	//
	// A series or season named here that the scanner never finds — because it
	// does not exist, has not been scanned yet, or the name is misspelled —
	// is not an error: nothing here is checked against a mount, only against
	// itself, so an override simply matches nothing until a scan turns up a
	// series or season by that name. It is not silent, though: a scan logs
	// every such entry it consulted and never matched, at info level, naming
	// the series (and the season, for a Seasons entry) — see
	// scanner.Scanner's logUnmatchedOverrides.
	NumberingOverrides []SeriesNumberingOverride
	// BareSeasonFolders lets a scan of this root read a season folder named
	// with a bare number and a title — "04 - The Final Case" — as well as the
	// "Season 04" / "Staffel 04" form it always reads (#613, ADR 0020). Off by
	// default, so a root that never set it indexes exactly as before. Only
	// meaningful for a Type of library.TypeSeries; Validate rejects it on any
	// other type.
	BareSeasonFolders bool
}

// SeriesNumberingOverride forces the numbering mode for one series, named by
// its folder — naming.ParsedSeries.FolderName is "the series' natural key —
// a series is its folder", and this is the same key.
//
// It has to force something: Validate rejects an entry that sets neither Mode
// nor Seasons, because a series named but overridden in no way is a line
// somebody meant to finish rather than a deliberate no-op.
type SeriesNumberingOverride struct {
	// Series is the series' folder name, matched exactly. Naming one series
	// twice within a root is rejected rather than resolved, since which of the
	// two entries wins would otherwise be a rule nobody wrote down.
	Series string
	// Mode is the mode every season in the series takes unless Seasons names
	// it specifically. Empty means no series-wide default — only the seasons
	// Seasons lists are overridden. When set, it must be
	// library.NumberingSeasonRelative or library.NumberingAbsolute:
	// library.NumberingAmbiguous is a detection result, never something
	// meaningful to force.
	Mode library.NumberingMode
	// Seasons overrides one season specifically, by its folder-derived
	// number, and wins over Mode regardless of what Mode says.
	Seasons []SeasonNumberingOverride
}

// SeasonNumberingOverride forces the numbering mode for one season, named by
// its number — naming.ParsedSeason.Number, read from the season folder's
// name.
type SeasonNumberingOverride struct {
	// Number is the season number. Zero is legal: specials are season 0.
	// Negative is not, and listing one number twice within a series is
	// rejected for the same reason a duplicate Series is.
	Number int
	// Mode is the forced mode: library.NumberingSeasonRelative or
	// library.NumberingAbsolute. Required — a season listed with nothing to
	// force is a mistake, not a no-op.
	Mode library.NumberingMode
}

// Defaults returns the configuration the server runs with when nothing else is
// specified. Every value here has to be one a fresh checkout can start on,
// because `make run` passes no arguments at all.
func Defaults() Config {
	return Config{
		HTTP: HTTP{Addr: ":8080", MaxConnections: 256, MaxConnectionsPerAddress: 16, MaxConnectionsPerAddressGroup: 128},
		Data: Data{Dir: "data"},
		Log: Log{
			Level:  slog.LevelInfo,
			Format: FormatText,
		},
		Scan: Scan{
			// The two containers this server plays directly. Anything else
			// would need transcoding, which it does not do.
			Extensions: []string{".mp4", ".m4v"},
			// Nightly, at an hour nobody is watching; see Scan.Schedule.
			Schedule: "03:00",
		},
	}
}

// IndexPath returns the path of the SQLite index file.
//
// Composed here rather than by the package that opens it, so that what the data
// directory holds is declared in one place; SigningKeyPath below is the other
// half of that declaration.
func (c Config) IndexPath() string {
	return filepath.Join(c.Data.Dir, indexFileName)
}

// SigningKeyPath returns the path of the generated stream-URL signing key.
//
// It is only read and written when Streaming.SigningKey is unset; a configured
// key never touches the filesystem. The two paths sit together here so that
// what the data directory contains is declared in one place rather than
// discovered by grepping for the packages that write into it.
func (c Config) SigningKeyPath() string {
	return filepath.Join(c.Data.Dir, signingKeyFileName)
}

// ThumbnailDir returns the directory holding the generated thumbnails.
//
// The third of the four paths declared here, for the reason the other three
// give: what the data directory holds is stated in one place rather than
// discovered by grepping for the packages that write into it.
//
// It is disposable in full, as SubtitleDir is. Deleting it costs a rescan of
// the frames and nothing else — where deleting the index strands playback
// progress, and deleting the signing key invalidates every stream URL
// outstanding. What it costs in the meantime is visible rather than silent:
// internal/api serves getImage out of this directory, so every poster answers
// 404 until a scan puts the frames back under the same names.
func (c Config) ThumbnailDir() string {
	return filepath.Join(c.Data.Dir, thumbnailDirName)
}

// SubtitleDir returns the directory holding the converted subtitles, the
// fourth path declared here and the second disposable one (#607): deleting it
// costs one ffmpeg run per text track on the next scan and nothing else, since
// every row keeps the name its file will be converted back to.
func (c Config) SubtitleDir() string {
	return filepath.Join(c.Data.Dir, subtitleDirName)
}

// PriorStatePaths returns the paths of the server's own state beside the index
// — the signing key, the thumbnail cache and the subtitle cache — for
// storage.Options.PriorState (#736). Anything standing at one of them means an
// earlier run used this data directory, even if the index itself is gone, so
// storage.Open does not treat a loose directory as a first run's.
//
// The signing key is named even when Streaming.SigningKey is configured: what
// matters is whether something of an earlier run is there, not whether this run
// reads it.
func (c Config) PriorStatePaths() []string {
	return []string{c.SigningKeyPath(), c.ThumbnailDir(), c.SubtitleDir()}
}

// Validate reports every problem with the configuration at once, joined into a
// single error.
//
// Reporting them all matters more than it looks: this configuration is edited
// through a Home Assistant add-on form and read back on a machine somebody has
// to SSH into. A loader that surfaces one problem per restart turns three typos
// into three round trips.
func (c Config) Validate() error {
	var problems []error

	if c.HTTP.Addr == "" {
		problems = append(problems, errors.New("http.addr: must not be empty"))
	}
	for _, limit := range []struct {
		key   string
		value int
	}{
		{"http.maxConnections", c.HTTP.MaxConnections},
		{"http.maxConnectionsPerAddress", c.HTTP.MaxConnectionsPerAddress},
		{"http.maxConnectionsPerAddressGroup", c.HTTP.MaxConnectionsPerAddressGroup},
	} {
		if limit.value < 0 {
			problems = append(problems, fmt.Errorf("%s: must not be negative", limit.key))
		}
	}
	if c.Data.Dir == "" {
		problems = append(problems, errors.New("data.dir: must not be empty"))
	}
	if !c.Log.Format.Valid() {
		problems = append(problems, fmt.Errorf("log.format: %q is not one of text, json", c.Log.Format))
	}
	if len(c.Scan.Extensions) == 0 {
		problems = append(problems, errors.New("scan.extensions: must list at least one extension"))
	}
	for i, ext := range c.Scan.Extensions {
		if !strings.HasPrefix(ext, ".") || ext != strings.ToLower(ext) {
			problems = append(problems, fmt.Errorf(
				"scan.extensions[%d]: %q must be lowercase and start with a dot", i, ext))
			continue
		}
		// library's own list rather than one restated here: it is the list
		// media.containerFromExtension resolves to a named container instead of
		// "unknown" and the only one media.ExtractableContainer answers true
		// for, so an extension refused here is one that would have scanned,
		// probed and streamed without ever getting a thumbnail (#199). Asked
		// of library because this package has no other reason to depend on
		// internal/media, which shells out to ffprobe.
		if container := strings.TrimPrefix(ext, "."); !library.IndexedContainer(container) {
			problems = append(problems, fmt.Errorf(
				"scan.extensions[%d]: %q would index and stream but this server can only "+
					"generate thumbnails for %s — see media.ExtractableContainer", i, ext,
				joinExtensions(library.IndexedContainers())))
		}
	}
	// Compared exactly: normalize, which Load runs first, has already trimmed
	// the value and folded any spelling of off to scheduleOff.
	if s := c.Scan.Schedule; s != "" && s != scheduleOff {
		if _, err := schedule.ParseDaily(s); err != nil {
			problems = append(problems, fmt.Errorf("scan.schedule: %w, or off", err))
		}
	}
	switch {
	case c.Streaming.Lifetime < 0:
		problems = append(problems, errors.New("streaming.lifetime: must not be negative"))
	case c.Streaming.Lifetime > maxStreamLifetime:
		problems = append(problems, fmt.Errorf(
			"streaming.lifetime: %s exceeds %s, the contract's own cap on a signed URL",
			c.Streaming.Lifetime, maxStreamLifetime))
	}
	switch {
	case c.Streaming.IdleTimeout < 0:
		problems = append(problems, errors.New("streaming.idleTimeout: must not be negative"))
	case c.Streaming.IdleTimeout > maxStreamIdleTimeout:
		problems = append(problems, fmt.Errorf(
			"streaming.idleTimeout: %s exceeds %s, the cap on how long a stalled stream may hold a connection slot",
			c.Streaming.IdleTimeout, maxStreamIdleTimeout))
	}
	switch {
	case c.Runtime.MemoryLimitMiB < 0:
		problems = append(problems, errors.New("runtime.memoryLimitMiB: must not be negative"))
	case c.Runtime.MemoryLimitMiB > maxMemoryLimitMiB:
		problems = append(problems, fmt.Errorf(
			"runtime.memoryLimitMiB: %d exceeds the largest value that converts to bytes without "+
				"overflowing, %d", c.Runtime.MemoryLimitMiB, maxMemoryLimitMiB))
	}
	problems = append(problems, c.Runtime.validateChildIdentity()...)

	problems = append(problems, c.validateAllowedHosts()...)
	problems = append(problems, validateTrustedList("http.trustedProxies", c.HTTP.TrustedProxies)...)
	problems = append(problems, validateTrustedList("http.trustedHops", c.HTTP.TrustedHops)...)
	problems = append(problems, validateTrustedList("http.identityProxies", c.HTTP.IdentityProxies)...)
	problems = append(problems, c.validateLibraries()...)

	return errors.Join(problems...)
}

// validateTrustedList checks one list of trusted addresses, HTTP.TrustedProxies,
// HTTP.TrustedHops or HTTP.IdentityProxies, which key names in its messages:
// one problem per entry that parseTrustedPrefix refuses, so that an entry
// trustedPrefixes would silently skip is reported at startup instead.
func validateTrustedList(key string, entries []string) []error {
	var problems []error
	for i, entry := range entries {
		if _, ok := parseTrustedPrefix(entry); !ok {
			problems = append(problems, fmt.Errorf(
				"%s[%d]: %q is not an IP address or a CIDR prefix such as 192.0.2.0/24",
				key, i, entry))
		}
	}
	return problems
}

// maxHostLabel is the longest a single dot-separated label of a DNS name may
// be (RFC 1035).
const maxHostLabel = 63

// hostNameSyntax lists what a request's name could carry but an allowed host
// never should: the pieces of a URL around a name, and a wildcard. Any of
// them means the entry was written as something other than a bare name, and
// would match no request.
const hostNameSyntax = ":/*[]@?#% \t"

// validateAllowedHosts checks HTTP.AllowedHosts, one problem per entry at
// most, with the advice that entry needs. Each rule guards against a list the
// server would accept and then never match, which locks out the very name the
// operator meant to add.
func (c Config) validateAllowedHosts() []error {
	var problems []error
	for i, host := range c.HTTP.AllowedHosts {
		switch {
		case host == "":
			problems = append(problems, fmt.Errorf("http.allowedHosts[%d]: must not be empty", i))
		case strings.HasPrefix(host, "."):
			problems = append(problems, fmt.Errorf(
				"http.allowedHosts[%d]: %q starts with a dot; entries match exactly — "+
					"names under %s need no entry", i, host, lanOnlyZones()))
		case strings.ContainsAny(host, hostNameSyntax):
			problems = append(problems, fmt.Errorf(
				"http.allowedHosts[%d]: %q must be a host name alone, without a scheme, port, path or "+
					"wildcard — IP addresses need no entry", i, host))
		case !textsafe.IsASCII(host):
			problems = append(problems, fmt.Errorf(
				"http.allowedHosts[%d]: %q is not ASCII; write an internationalised name in its "+
					"xn-- form, which is what a browser sends", i, host))
		case !validHostName(host):
			problems = append(problems, fmt.Errorf(
				"http.allowedHosts[%d]: %q is not a valid host name — ASCII letters, digits, hyphens "+
					"and underscores in dot-separated labels of at most %d characters", i, host, maxHostLabel))
		}
	}
	return problems
}

// validHostName reports whether host is made of dot-separated labels of one
// to maxHostLabel letters, digits, hyphens and underscores. Underscores are
// outside the hostname grammar but inside what routers hand out from a
// device's own name, and a browser sends them unchanged.
//
// A trailing root dot is not allowed here: normalize has already removed the
// one a person may write, so a dot still trailing means there were two, and
// the empty label it leaves is refused like any other.
func validHostName(host string) bool {
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > maxHostLabel {
			return false
		}
		for i := 0; i < len(label); i++ {
			if !hostNameByte(label[i]) {
				return false
			}
		}
	}
	return true
}

// hostNameByte reports whether b may appear in a label validHostName accepts:
// an ASCII letter or digit, '-', or '_'.
func hostNameByte(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || b == '-' || b == '_'
}

// lanOnlyZones renders hostname.LANOnlySuffixes, the zones the server answers
// without an entry, as validateAllowedHosts' advice names them:
// comma-separated, with "and" before the last. It reads the list the host
// check itself asks, so the advice cannot name a zone the server would refuse.
//
// It takes that list to hold two zones or more; internal/hostname's own test
// pins the three it holds.
func lanOnlyZones() string {
	zones := hostname.LANOnlySuffixes()
	last := len(zones) - 1
	return strings.Join(zones[:last], ", ") + " and " + zones[last]
}

// validateLibraries checks the library roots, which carry most of what a human
// can get wrong here. It is split out of Validate only because that function
// would otherwise be two screens long.
func (c Config) validateLibraries() []error {
	var problems []error

	if len(c.Libraries) > maxLibraries {
		problems = append(problems, fmt.Errorf(
			"libraries: %d roots configured, at most %d are supported", len(c.Libraries), maxLibraries))
	}

	// Duplicate detection is by value rather than by sorting, so that the
	// reported index is the one the human sees in their file.
	seenNames := make(map[string]int, len(c.Libraries))
	seenPaths := make(map[string]int, len(c.Libraries))

	for i, lib := range c.Libraries {
		if lib.Name == "" {
			problems = append(problems, fmt.Errorf("libraries[%d].name: must not be empty", i))
		} else if first, dup := seenNames[lib.Name]; dup {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].name: %q is already used by libraries[%d]", i, lib.Name, first))
		} else {
			seenNames[lib.Name] = i
		}

		if !lib.Type.Valid() {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].type: %q is not one of movie, series", i, lib.Type))
		}

		switch {
		case lib.Path == "":
			problems = append(problems, fmt.Errorf("libraries[%d].path: must not be empty", i))
		case !filepath.IsAbs(lib.Path):
			// A relative root would resolve against whatever directory the
			// process happened to start in, which on the add-on is not a thing
			// anyone configuring it can see.
			problems = append(problems, fmt.Errorf(
				"libraries[%d].path: %q must be absolute", i, lib.Path))
		default:
			if first, dup := seenPaths[lib.Path]; dup {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].path: %q is already used by libraries[%d]", i, lib.Path, first))
			} else {
				seenPaths[lib.Path] = i
			}
		}

		problems = append(problems, validateNumberingOverrides(i, lib)...)

		if lib.BareSeasonFolders && lib.Type != library.TypeSeries {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].bareSeasonFolders: only meaningful for a series library, this one is %q",
				i, lib.Type))
		}
	}

	return problems
}

// validateNumberingOverrides checks one library's NumberingOverrides, purely
// against itself — nothing here is checked against a scanned mount, since a
// library is scanned independently of and later than config validation. See
// Library.NumberingOverrides' own doc for what that means for an override
// that never matches anything.
func validateNumberingOverrides(i int, lib Library) []error {
	var problems []error

	if len(lib.NumberingOverrides) > 0 && lib.Type != library.TypeSeries {
		problems = append(problems, fmt.Errorf(
			"libraries[%d].numberingOverrides: only meaningful for a series library, this one is %q",
			i, lib.Type))
	}

	seenSeries := make(map[string]int, len(lib.NumberingOverrides))
	for j, series := range lib.NumberingOverrides {
		switch {
		case series.Series == "":
			problems = append(problems, fmt.Errorf(
				"libraries[%d].numberingOverrides[%d].series: must not be empty", i, j))
		case !naming.ValidFolderName(series.Series):
			// naming.ValidFolderName is the shape a real series folder can have —
			// no "/", since the scanner's lookup key is a single path segment
			// (strings.Cut(relPath, "/")), and no leading or trailing whitespace,
			// since that segment is compared literally against this string.
			// Either shape is one this entry can never match, so it is caught
			// here rather than left to log a silent no-match at scan time (#306,
			// #308).
			problems = append(problems, fmt.Errorf(
				"libraries[%d].numberingOverrides[%d].series: %q is not a name a series folder "+
					"can have — it must not contain \"/\" or have leading or trailing whitespace",
				i, j, series.Series))
		default:
			if first, dup := seenSeries[series.Series]; dup {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].numberingOverrides[%d].series: %q is already used by "+
						"libraries[%d].numberingOverrides[%d]", i, j, series.Series, i, first))
			} else {
				seenSeries[series.Series] = j
			}
		}

		// Guarded on empty, unlike the season Mode check below: a series-wide
		// mode is optional, and an entry that forces nothing at all is caught
		// next. A season entry has no such optional reading — see there.
		if series.Mode != "" && !series.Mode.Overridable() {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].numberingOverrides[%d].mode: %q is not one of season-relative, absolute",
				i, j, series.Mode))
		}

		if series.Mode == "" && len(series.Seasons) == 0 {
			problems = append(problems, fmt.Errorf(
				"libraries[%d].numberingOverrides[%d]: names %q but overrides nothing "+
					"— set mode, list seasons, or remove it", i, j, series.Series))
		}

		seenSeasons := make(map[int]int, len(series.Seasons))
		for k, season := range series.Seasons {
			if season.Number < 0 {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].numberingOverrides[%d].seasons[%d].number: must not be negative",
					i, j, k))
			} else if first, dup := seenSeasons[season.Number]; dup {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].numberingOverrides[%d].seasons[%d].number: %d is already used by "+
						"libraries[%d].numberingOverrides[%d].seasons[%d]",
					i, j, k, season.Number, i, j, first))
			} else {
				seenSeasons[season.Number] = k
			}

			if !season.Mode.Overridable() {
				problems = append(problems, fmt.Errorf(
					"libraries[%d].numberingOverrides[%d].seasons[%d].mode: %q is not one of "+
						"season-relative, absolute", i, j, k, season.Mode))
			}
		}
	}

	return problems
}

// normalize cleans the values that later code would otherwise have to keep
// re-cleaning: library paths are the ones that matter, because they are joined
// against filenames from the mount and compared against each other to detect
// duplicates. Cleaning before that comparison is what makes /media/movies and
// /media/movies/ the same root rather than two.
func (c *Config) normalize() {
	// An empty path is left empty rather than cleaned. filepath.Clean("")
	// returns ".", so cleaning first would turn "not set" into "the working
	// directory" — silently putting the index wherever the process happened to
	// start, and reporting a blank library root as `"." must be absolute`
	// instead of as the omission it is. Validate needs to see the empty string.
	c.Data.Dir = cleanPath(c.Data.Dir)
	for i := range c.Libraries {
		c.Libraries[i].Path = cleanPath(c.Libraries[i].Path)
	}
	// Cloned before lowercasing: this slice can alias the one the YAML decoder
	// produced, and normalizing must not reach back into the caller's document.
	c.Scan.Extensions = slices.Clone(c.Scan.Extensions)
	for i, ext := range c.Scan.Extensions {
		c.Scan.Extensions[i] = strings.ToLower(strings.TrimSpace(ext))
	}
	// Cloned for the same reason, and brought to the spelling a browser sends
	// a name in — lowercase, without the root dot — so the server matches it
	// with a plain lookup. hostname.Normalize gives the spelling internal/api
	// reduces a request's name to, so the two cannot disagree on one.
	//
	// The round trip through []rune replaces each byte that is not UTF-8,
	// which an environment variable can carry, with U+FFFD. Validate refuses
	// such an entry either way; the replacement is what makes its message
	// quote the entry as text rather than as escaped bytes.
	c.HTTP.AllowedHosts = slices.Clone(c.HTTP.AllowedHosts)
	for i, host := range c.HTTP.AllowedHosts {
		c.HTTP.AllowedHosts[i] = hostname.Normalize(string([]rune(strings.TrimSpace(host))))
	}
	// Trimmed so a space typed around the time is not a refusal, and "off"
	// folded to lowercase in any spelling. The time itself is left as written:
	// schedule.ParseDaily takes digits and a colon, which have no case.
	c.Scan.Schedule = strings.TrimSpace(c.Scan.Schedule)
	if strings.EqualFold(c.Scan.Schedule, scheduleOff) {
		c.Scan.Schedule = scheduleOff
	}
	c.HTTP.TrustedProxies = trimmedClone(c.HTTP.TrustedProxies)
	c.HTTP.TrustedHops = trimmedClone(c.HTTP.TrustedHops)
	c.HTTP.IdentityProxies = trimmedClone(c.HTTP.IdentityProxies)
}

// trimmedClone returns a copy of entries with each one's surrounding space
// trimmed, for the three trusted-address lists.
//
// Cloned for normalize's reason — the slice can alias the one the YAML decoder
// produced, and normalizing must not reach back into the caller's document —
// and trimmed so a space a person typed after a comma in the add-on form is not
// read as part of the address.
func trimmedClone(entries []string) []string {
	trimmed := slices.Clone(entries)
	for i, entry := range trimmed {
		trimmed[i] = strings.TrimSpace(entry)
	}
	return trimmed
}

// cleanPath is filepath.Clean, except that it leaves an empty path empty.
//
// filepath.Clean("") is ".", which is a real path and a valid one, so cleaning
// an unset value produces a plausible-looking result that no validation can
// distinguish from a deliberate ".". Preserving the empty string keeps "not
// configured" reportable as itself.
func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}
