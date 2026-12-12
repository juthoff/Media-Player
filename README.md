# Media-Player

A self-hosted media server for a personal video library, built to be watched on iPhones and iPads over the home network.

> **Status: the library is indexed, served, playable and behind a credential.** The repository layout, build tooling, [architecture decisions](docs/decisions/README.md) and the API contract with its generated clients are in place; the server boots, migrates its index, walks the configured roots to reconcile them into it, and answers the contract's metadata operations — browse, detail, continue-watching, progress, and the admin scan trigger. It sends video: `createStreamUrl` issues a short-lived HMAC-signed URL and `streamMedia` range-serves the file behind it, so seeking works. And it authenticates: the whole device-token lifecycle is implemented — a device displays a short code, someone with the admin token approves it, the device collects a token the server keeps only a hash of, and `revokeDevice` ends it. A scan now also grabs one frame per title with `ffmpeg` and caches it on the server's own disk, under a name derived from the file it came from, so a rescan of a library nothing has touched regenerates none of them — and a scan that reconciled every root collects the frames a changed or removed file left behind. `getImage` serves those frames back, reading the cached file for an image id straight off disk; it joins the small closed set of routes that carry no bearer token, because an `<img>` tag cannot send one and [ADR 0010](docs/decisions/0010-image-ids-are-the-capability.md) makes the content-addressed id itself the capability. Every operation the contract declares now has a handler behind it. The web client is written too, and ships inside the server binary: a device pairs on its pairing screen, and the paired app offers a home page of a billboard and rows, Movies and Series grids, search and a title detail, and plays a title under its own controls, with subtitles, resume and a next-episode countdown ([`web/README.md`](web/README.md)). Work is broken down into [milestones and issues](../../milestones). Run `make` for the available targets.

## What this is

The library lives on a **Synology DS223j** as MP4/M4V files. This project adds the two things the NAS itself cannot provide: a server that indexes and streams that library, and a browser-based player to watch it on.

Two components, one repository:

- **`server/`** — a Go service that scans the library, keeps an index, and serves video over HTTP
- **`web/`** — a React PWA that browses the library and plays it back

## How it works

```
  DS223j                Raspberry Pi 4 (HAOS add-on)              iPhone / iPad
 ┌────────┐            ┌────────────────────────────┐            ┌──────────────┐
 │ .mp4   │  SMB (ro)  │  scanner ──► SQLite index  │    HTTP    │  React PWA   │
 │ .m4v   │───────────►│                            │───────────►│  <video>     │
 │ files  │            │  HTTP range-serve original │            │  direct play │
 └────────┘            └────────────────────────────┘            └──────────────┘
     ▲                                                                    │
     └──────────────── bytes are never re-encoded ────────────────────────┘
```

The library is already encoded for Apple devices — H.264/HEVC video with AAC audio in MP4 — so files play natively in Safari and AVPlayer. **The server never transcodes.** It reads bytes off the NAS and serves them with HTTP range requests; seeking works because the browser asks for the byte ranges it needs.

That keeps the server's job small: walk the files, probe each one *once* with `ffprobe`, store the metadata, and serve. Steady-state CPU is close to idle. The real throughput limit is the Pi's single gigabit NIC — every byte crosses it twice, inbound from the NAS and outbound to the client, which works out to roughly 30 concurrent 1080p streams. Far beyond what a household needs.

## Why it's built this way

| Decision | Rationale |
|---|---|
| **Server does not run on the NAS** | The DS223j is a j-series (Realtek RTD1619B, 1 GB RAM). Synology does not offer Container Manager for it, so Docker on the NAS is not possible. The NAS stays a plain file store. |
| **Runs on a Raspberry Pi 4 as a Home Assistant add-on** | The Pi already runs HAOS. HAOS does not permit arbitrary containers — third-party containers mark the system unsupported — so a custom add-on is the sanctioned mechanism. |
| **Go, not TypeScript** | Cross-compiles to a static `arm64` binary with pure-Go SQLite and no cgo. Removes the multi-arch build complexity that would otherwise dominate deployment. |
| **React PWA, not a native iOS app** | No Xcode, no Apple Developer account, no weekly re-signing of sideloaded builds. Works on iPad, Mac and Android for free. Reversible — the API is client-agnostic. |
| **Direct play only, `.mp4` / `.m4v`** | The library is already iDevice-targeted. No transcoding path means no codec matrix, no audio fallbacks, and no CPU ceiling. |
| **LAN-only, plain HTTP** | Service Workers would need HTTPS, but offline caching is pointless for a server you can only reach from home. Avoids running a local CA. |
| **OpenAPI is the shared contract** | The one artifact that can genuinely be shared across Go, TypeScript and Swift. |

The trade-off accepted with the PWA: iOS pauses web media when the screen locks, so background playback is not possible. That matters for music, not for watching a film. Offline downloads are likewise out of reach. Neither is in scope.

## Repo structure

```
Media-Player/
├── contracts/
│   └── openapi.yaml           # single source of truth for the API
├── server/                    # Go module — scanner, index, streaming
│   ├── cmd/mediaserver/       # entrypoint
│   ├── internal/
│   │   ├── addrgroup/         # the address-group key the connection and pairing caps count by
│   │   ├── api/
│   │   │   └── gen/           # generated types + handler interfaces
│   │   ├── auth/              # device tokens, pairing, the admin token
│   │   ├── cachefile/         # the thumbnail and subtitle caches' file names, and the owner rule
│   │   ├── config/            # library roots, paths, secrets
│   │   ├── contracttest/      # test support: finds and parses the contract for the contract checks
│   │   ├── fakeexec/          # test support: stand-in ffprobe / ffmpeg scripts
│   │   ├── hostname/          # host-name spelling and the LAN-only zones the host check answers
│   │   ├── library/           # domain: movies, series, seasons, episodes
│   │   ├── media/             # ffprobe / ffmpeg wrappers
│   │   ├── memlimit/          # trampoline that bounds a child process's memory
│   │   ├── naming/            # path and episode-number parsing
│   │   ├── realffmpeg/        # test support: real-ffmpeg skip gates and fixtures
│   │   ├── rootdir/           # opens a library root or cache directory, confined
│   │   ├── scanner/           # incremental walk and reconcile
│   │   ├── storage/           # SQLite, migrations, repositories
│   │   │   └── storagetest/   # test support: scratch index and one-row fixtures for other tests
│   │   ├── streaming/         # range serving, signed URLs
│   │   ├── textsafe/          # strips, folds and escapes untrusted text before it is shown
│   │   └── webui/             # go:embed of the built web assets
│   └── migrations/
├── packages/
│   └── api-client/            # TypeScript types for the API, no client object (npm workspace)
│       └── src/generated/     # generated from the contract; the rest is hand-written
├── web/                       # React + Vite PWA; its API client is web/src/api/client.ts
├── ios/                       # notes for a future SwiftUI client; nothing built
├── deploy/
│   ├── docker-compose.yml     # local development: the development image against one folder
│   ├── image/                 # development image for linux/arm64 and linux/amd64
│   └── addon/                 # Home Assistant add-on: config.yaml + Dockerfile
├── docs/
│   ├── architecture.md
│   └── decisions/             # ADRs
└── tools/                     # codegen, generated-tree, tracked-binary and playback-check scripts
```

Every directory carries its own `README.md` covering that directory's purpose, mechanics and design
— the local detail this tree deliberately leaves out. The convention, and the three places it does
not apply, are in [`docs/README.md`](docs/README.md).

## How the parts share code

They don't — Go, TypeScript and Swift cannot share source. What they share is the **contract**.

`contracts/openapi.yaml` is authoritative. From it:

| Target | Generator | Output |
|---|---|---|
| Go server | `oapi-codegen` | `server/internal/api/gen/` — request/response types + handler interfaces |
| TypeScript client | `openapi-typescript` | `packages/api-client/src/generated/` |
| Swift client *(future)* | `swift-openapi-generator` | none — a SwiftPM build plugin, generated at compile time |

One `make generate` regenerates both committed trees. Changing an endpoint means editing the YAML and regenerating; the compiler then points at every call site that needs updating. This is also what makes a native iOS app a drop-in later rather than a rewrite — Apple ships an official OpenAPI generator, so the client comes for free and only the UI is new work. That one is a build plugin rather than a command-line tool, so it writes nothing into the repository; [`ios/README.md`](ios/README.md) covers what it would take.

The built web assets are embedded into the Go binary with `go:embed`, so the add-on ships as a single artifact containing both server and UI.

## Configuration

The library is **not** one root with `Movies/` and `Series/` inside it. There are several independent roots in different locations, and each declares its own type:

```yaml
libraries:
  - { name: "Movies",     type: movie,  path: /media/movies }
  - { name: "Series (1)", type: series, path: /media/series-a }
  - { name: "Series (2)", type: series, path: /media/series-b }
```

Because the root declares its type, the scanner never has to infer movie-versus-series from the shape of a path. The type is the *default kind* of its files: a file whose embedded MP4 media kind (`stik`) says Movie is indexed as a film, and one that says TV Show — with its show, season and episode tags — as an episode, in either kind of root; a TV-Show file in no series folder joins a series keyed by its show, and a file tagged as music, an audiobook, a music video or a podcast is not indexed ([ADR 0022](docs/decisions/0022-route-titles-by-their-embedded-media-kind.md)). An untagged library indexes exactly as its root's type says. Adding another location is a config line, not a code change. Each root maps to its own Home Assistant network-storage mount. A `series` root may carry two more keys, `numberingOverrides` and `bareSeasonFolders`, which are the subject of [Episode numbering](#episode-numbering) below; on a `movie` root either is refused rather than ignored.

The rest of the settings are scalars, apart from one list of host names. Each can come from a file or the environment, and most can also come from a flag — defaults, then that YAML file, then the environment, then the command line, each overriding the one before it. Only what a source actually specifies is overridden, so an unset variable is not the same as an empty one:

| Setting | Flag | Environment | Default |
|---|---|---|---|
| Configuration file | `--config` | `MEDIAPLAYER_CONFIG` | none — the file is optional |
| Listen address | `--http-addr` | `MEDIAPLAYER_HTTP_ADDR` | `:8080` |
| Data directory | `--data-dir` | `MEDIAPLAYER_DATA_DIR` | `data` |
| Log level | `--log-level` | `MEDIAPLAYER_LOG_LEVEL` | `info` |
| Log format | `--log-format` | `MEDIAPLAYER_LOG_FORMAT` | `text` |
| Stream-URL signing key | *(none)* | `MEDIAPLAYER_STREAMING_SIGNING_KEY` | none configured; one is generated per install |
| Stream URL lifetime | *(none)* | `MEDIAPLAYER_STREAMING_LIFETIME` | 5 minutes |
| Stream idle timeout | *(none)* | `MEDIAPLAYER_STREAMING_IDLE_TIMEOUT` | 2 minutes, 1 hour at most |
| Admin token | *(none)* | `MEDIAPLAYER_ADMIN_TOKEN` | none, and no default is possible |
| Go runtime memory limit (MiB) | *(none)* | `MEDIAPLAYER_RUNTIME_MEMORY_LIMIT_MIB` | unset — the runtime is unbounded |
| Max connections | *(none)* | `MEDIAPLAYER_HTTP_MAX_CONNECTIONS` | `256` |
| Max connections per address | *(none)* | `MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS` | `16` |
| Max connections per address group | *(none)* | `MEDIAPLAYER_HTTP_MAX_CONNECTIONS_PER_ADDRESS_GROUP` | `128` |
| Allowed host names (`http.allowedHosts`) | *(none)* | `MEDIAPLAYER_HTTP_ALLOWED_HOSTS`, comma-separated | none — only the names below that need no entry |
| Trusted proxies (`http.trustedProxies`) | *(none)* | `MEDIAPLAYER_HTTP_TRUSTED_PROXIES`, comma-separated | none — `X-Forwarded-For` is ignored |
| Trusted hops (`http.trustedHops`) | *(none)* | `MEDIAPLAYER_HTTP_TRUSTED_HOPS`, comma-separated | none |
| Identity proxies (`http.identityProxies`) | *(none)* | `MEDIAPLAYER_HTTP_IDENTITY_PROXIES`, comma-separated | none — `X-Remote-User-Id` is ignored |
| Child uid (`runtime.childUid`) | *(none)* | `MEDIAPLAYER_RUNTIME_CHILD_UID` | `0` — `ffprobe` and `ffmpeg` run as the server does |
| Child gid (`runtime.childGid`) | *(none)* | `MEDIAPLAYER_RUNTIME_CHILD_GID` | `0` — set together with the uid |
| Child uid count (`runtime.childUidCount`) | *(none)* | `MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT` | `0` — every child runs as the one child uid; set, each concurrent child leases its own uid from that many consecutive ones, 64 at most |
| Scan on startup (`scan.onStartup`) | *(none)* | `MEDIAPLAYER_SCAN_ON_STARTUP`, `true` or `false` | `false` — the first scan is a `POST /api/v1/admin/scan` |

The library roots are the one setting a flag or a variable cannot express, because they are a list of structured entries. Sixteen settings above have no flag, for two different reasons: the two credentials, because a command line is readable by every user on the machine, and the memory limit, the three connection caps, the two streaming durations, the allowed host names, the trusted proxies, the trusted hops, the identity proxies, the child uid, gid and uid count and the startup scan, because each is a once-per-deployment value, not something worth overriding per invocation. Generate the admin token with `openssl rand -base64 32`, which yields 44 characters; a shorter one is warned about at startup. The memory limit, left unset, changes nothing — the process behaves exactly as it always has; set, it caps this process's own Go runtime via `debug.SetMemoryLimit` and says nothing about the `ffprobe`/`ffmpeg` children forked alongside it, which carry their own separate limit. The three connection caps bound how many TCP connections the listener holds open at once: in total, per remote address, and per address group. A connection is accepted before any credential is looked at — authentication happens per request, not per connection — so nothing else stops one LAN host from holding open as many as a Pi's memory will allow. An address group is an IPv6 `/64`, or a single IPv4 address: one IPv6 host can take as many addresses inside its `/64` as it likes, so the per-address cap alone would not stop it claiming the whole total. The group cap is looser than the per-address one because a home network usually shares one `/64`, so every IPv6 device in the house counts against the same group. That is also its limit: a device that fills the household's own `/64` — eight addresses at the defaults — gets every other IPv6 device in the house refused until it lets go, though IPv4 clients and the other half of the total are untouched. Nor does it bound one host outright, since a host also has a link-local `/64`, possibly a private (ULA) one, and any IPv4 addresses it can claim, each counted separately; what it removes is the case where any number of addresses in one `/64` each start a fresh allowance. The per-address and group caps are applied first and refuse on the spot; a connection over the total cap is held, unserved, until another closes, so an ordinary burst queues rather than fails. Zero disables any cap; all three ship with a working default, unlike the memory limit, because a generous connection cap costs an ordinary household nothing. The two streaming durations bound a signed URL's own lifetime and how long a stream may sit idle before it is dropped, and both take a Go duration string such as `30s`, `5m` or `1h`. The contract caps a URL's lifetime at an hour; a longer value is refused at startup rather than quietly clamped to it, so the room to tune runs from that hour down to as short as a client can live with, with five minutes as the default. Lowering it narrows the window in which a URL observed on plain HTTP still works, at the cost of a client re-fetching one more often. Raising it widens that same window, up to the hour cap, and is warned about at startup: a URL observed on the network stays replayable for as long as it lives, and revoking a device does not withdraw the URLs it already holds — only rotating the signing key does. Changing the lifetime in either direction does not reach a URL already issued — an outstanding one keeps working until the expiry it was signed with. The idle timeout is idle time and not total time, so it does not have to be long enough for a feature film: only a client that has stopped reading trips it, and a player paused for longer re-requests when it resumes, which it does on every seek anyway. It is also the only thing that ends a stalled stream connection, and until it does that connection keeps its slot against all three connection caps, so a very long idle timeout lets a few stalled clients hold a per-address or total cap exhausted for as long as the value allows. For that reason it is capped at an hour like the lifetime — far past any real pause — and a longer value is refused at startup rather than clamped.

**The server answers only to names that public DNS cannot produce**, so that a web page which re-points its own domain at the server's address — DNS rebinding — is refused rather than read as same-origin ([ADR 0017](docs/decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md)). With nothing configured it answers an IP address, `localhost`, a name without a dot such as `mediaserver`, and anything under `.local`, `.home.arpa` or `.internal`. A name your router hands out, such as `nas.lan`, or a Tailscale or reverse-proxy name is not on that list and has to be added to `http.allowedHosts`, one exact name per entry: case and a trailing dot do not matter, and there are no wildcards. Prefer a name under a top-level domain that does not exist publicly: a FRITZ!Box's `fritz.box` sits under `.box`, which anyone can register under, so whoever controls that zone could publish the same name and rebind a browser through it. The server logs a warning at startup for every listed name like that. In the environment the variable is a comma-separated list that replaces the file's rather than adding to it, and left blank it changes nothing. A device reaching the server by a name that is not listed gets `421 Misdirected Request` on every request, and the server logs a warning naming the host it refused — that name is the one to add.

**Behind a reverse proxy such as Home Assistant Ingress, list the proxy in `http.trustedProxies`.** Each entry is an IP address or a CIDR prefix. Behind Home Assistant Ingress, list the Supervisor, `172.30.32.2`, there and Core, `172.30.32.1`, in `http.trustedHops`. List those addresses, not the `172.30.32.0/23` network they sit on, because every other add-on's container also has an address in that network. An address in `http.trustedHops` is skipped in the header like a proxy but is never believed as the connecting peer. Core's address is the gateway that everything on the host connects from, so trusting it as a peer would let any of those processes forge the header ([#765](https://github.com/juthoff/Media-Player-archive/issues/765)). Pairing is rate-limited per address, and a pairing claim is accepted only from the address that started it. Behind a proxy every request comes from the proxy's address, so without this the whole household shares one pairing budget and the claim check stops telling devices apart. Listed, a request from one of those addresses is attributed to the client its `X-Forwarded-For` header names, read from the right past any other listed proxy. A request from anywhere else is still attributed to its own address whatever it claims, so list only addresses that really are proxies ([ADR 0029](docs/decisions/0029-attribute-pairing-through-an-explicitly-trusted-proxy.md)). The connection caps above are not affected and still count the proxy as one address.

**Who is a Home Assistant user is decided by a second list, `http.identityProxies`, which is empty by default.** Only a request from an address listed there that carries an `X-Remote-User-Id` header is served the library with no device token, and may approve a pairing ([ADR 0038](docs/decisions/0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md)). `http.trustedProxies` grants none of that: it says whose `X-Forwarded-For` is read, and nothing more ([ADR 0040](docs/decisions/0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md)). The two lists are separate because the two trusts are. The Supervisor replaces the `X-Remote-User-*` headers with the logged-in user's own; an ordinary reverse proxy such as nginx, Caddy or Traefik passes on whatever the client wrote. So such a proxy belongs in `http.trustedProxies` alone, and there a client that writes `X-Remote-User-Id` itself is refused as unauthenticated. List an address in `http.identityProxies` only if what answers there authenticates the user and overwrites every `X-Remote-User-*` request header itself, because anyone who can make it forward a header of their own reads the library without pairing. The add-on sets the list to the Supervisor, `172.30.32.2`, and offers no option for it. An entry has the same form as a trusted proxy's, and an address in `http.trustedHops` is never enough.

**Neither credential is shipped with a default value** — a signing key with a known value is not a signing key, and an admin token with a known value is not a credential — and neither is refused when unset. The add-on supervisor restarts a container that exits, so a missing variable must not become a restart loop.

They part company on what happens next, and the difference is what each credential is for. **Leave the signing key unset and the server generates one for you**: 32 random bytes on first run, written to `stream-signing.key` in the data directory and reused on every start after that. That is not a default in the sense above — a default is a value shipped in the source, and therefore known to everyone who has the source, while this one is different on every install. The setting stays because there are three reasons to override it: a household that keeps its secrets somewhere else — through the variable, not by linking the file there, which is refused for the reasons below — a deployment whose data directory does not survive a restart, and reproducing one install's URLs on another machine — copy the file's contents into the variable and the derived key is identical.

The admin token is **not** generated the same way, and the asymmetry is deliberate: a signing key is only ever compared by the server against itself, so it can be a value no person ever sees, while an admin token has to be typed by somebody. Generating one and filing it away would be a credential nobody can use. Without it, everything already paired keeps working and nothing new can pair. Approving is the only route from no credential to a credential, and it is the one step in the pairing flow the device cannot drive itself — so an unset admin token means every administration route refuses, deliberately, rather than standing open.

A signing key that is **configured and shorter than 32 bytes** is a different case from an unset one, and it is refused: no URL is issued and no token is accepted until it is replaced or removed, and the startup log says so. No new thumbnails are generated either. Thumbnail ids are derived from the same key ([ADR 0010](docs/decisions/0010-image-ids-are-the-capability.md)) and appear in every list response, so an id minted under a short key would be one more way to recover it offline. Titles already indexed keep the pictures and ids they had, so an index built by an earlier version under the short key goes on exposing those ids until the key is replaced. Replacing or removing it re-mints every id, and the next scan re-extracts the whole cache with `ffmpeg`, the same cost described below for a refused key file. It is never quietly backed by a generated key either, because a deployment that looked like it worked while the configured setting meant nothing would be the same failure one level up. Signing with a key that short is worse than not signing, because only one of the two is honest about it — the LAN runs plain HTTP, so one observed signed URL is enough to recover a short key offline and then mint URLs for the whole library, which is exactly the barrier device pairing is standing behind. Removing the setting is now strictly better than leaving a weak value in it.

The key is not used as the HMAC key directly; a fixed-length key is derived from it, which makes the server indifferent to whether the value was pasted as text, base64 or hex. Surrounding whitespace is trimmed before the length is measured, so a value pasted with a trailing newline is the same key as one typed without it and a run of spaces cannot pad a short key over the floor. Note that 32 is a length floor and not an entropy one — nothing can measure how guessable a passphrase is by looking at it. That is precisely why the generated key exists: it takes the guess out of the one place a length check cannot reach.

Every setting has a working default and the file is optional, so `make run` starts a server with no arguments at all. Its index and its generated signing key go to `server/data/`, which is gitignored; the add-on writes to the `/data` volume instead. That directory is therefore not purely disposable any more — wiping it costs a rescan *and* invalidates every stream URL outstanding at the time, and backing it up copies a credential. A container run without a persistent volume still works, but silently: nothing can tell an ephemeral directory from a permanent one, so the server writes the key, says so at info level, and generates a fresh one next boot — every URL it issued stops verifying at that point. A configuration file that is *asked for* and missing is always an error, though — starting on defaults because a path was mistyped produces a server that looks healthy while serving nothing.

**A `stream-signing.key` that is a symbolic link, or that belongs to a user other than the one the server runs as, is refused rather than used.** Both are a well-formed key somebody else chose, and signing with it would let them forge every URL the server issues — but both are just as reachable by a household's own hand: a link pointed at a secret store, a backup restored with the uid it was archived under, an add-on image that changes the user it runs as between versions, or rootless Podman or a user-namespace remap presenting the same file under a different uid. Either way the file is left exactly as it is, one warning is logged, and the server signs with a key held only in memory — a different one on every start. That costs more than it looks like from the log line: every restart invalidates every playback URL outstanding, and because thumbnail ids are derived from the same key ([ADR 0010](docs/decisions/0010-image-ids-are-the-capability.md)), it also re-mints every title's image id, so the next scan finds none of the cached frames and re-extracts the whole library with `ffmpeg`. There are two ways out. Give the file back to the server — `chown` it to the user the server runs as, but only when you can account for it, such as a backup you restored yourself or an image upgrade; a file nobody in the household put there is exactly the planted key the refusal exists for, so delete it instead and let a new one be generated. A link is replaced with the key itself, or deleted the same way. Or set `MEDIAPLAYER_STREAMING_SIGNING_KEY`, which is the supported way to keep the key outside the data directory: a configured key means the file is never read, and pasting the file's contents into the variable brings back the URLs and thumbnail ids that file's key minted before the refusal began.

## Episode numbering

There is no online metadata scraping. A title's name, year and numbers come from the metadata the file carries about itself when it has any, and from its path otherwise — see [Embedded tags](#embedded-tags) — and its plot text and genres from a sidecar file beside it when the file carries none (see [Descriptions](#descriptions) and [Genres](#genres)). The rules below are how a path is read. Series are organised into season folders, and episode filenames begin with digits — but those digits mean one of two things: the position **within the season**, or the position **within the whole series**. Both conventions appear in the library.

This is resolved **per season folder**, not per file:

1. The season number comes from the containing folder (`Season 01` / `Staffel 01`). The folder is authoritative over the path; filenames never override it, and only a file's own season tag does. A root with `bareSeasonFolders: true` also reads a bare number with a title, such as `04 - The Final Case`: one or two digits, a separator, and a title, so `2019 - Extras`, `1080p` and a lone `04` are still not seasons. A series holding any `Season`/`Staffel` folder reads none of its bare ones ([ADR 0020](docs/decisions/0020-read-bare-number-season-folders-behind-an-opt-in.md)).
2. The episode number is the **leading digit run** of the filename. The rest — separator, title — is ignored for numbering.
3. For each season folder, compute the **min** and **max** of those numbers. Seasons are processed in order, and season 1 anchors the series.
4. `min ≈ 1` → **season-relative**. This is normal for *any* season; a fourth season whose files start at `01` is not an anomaly.
5. `min > max(previous season)` → **absolute**. The season-relative number is `n − max(previous season)`, and the absolute number is kept alongside it.
6. Neither holds → the season is marked ambiguous, indexed anyway, and counted in the scan report rather than guessed at.

Worked example — season 4 of a series whose season 3 ends at `60`:

| Filename | Leading number | Verdict | Stored as |
|---|---|---|---|
| `01 - Title.mp4` | `1` | `min ≈ 1` → season-relative | S04E01 |
| `61 - Title.mp4` | `61` | `61 = 60 + 1` → absolute | S04E01, absolute 61 |

Both describe the *first episode of season 4*; only the encoding differs.

Two constraints worth stating explicitly:

- **Numbering is not assumed continuous.** Gaps within a season are expected and must not affect detection — which is why the rules key on the per-season *minimum* rather than on run length or completeness.
- **There is no combined `SxxEyy`-in-digits form.** A leading `103` means absolute episode 103, never S01E03. The parser must not attempt that split.

`server/internal/naming` implements this, and pins down three things the rules above leave open. The `min ≈ 1` of rule 4 is `min ≤ 3`, so that a season missing its first episode or two still counts from its own start. A `Season 0` folder is indexed but never anchors rule 5 — specials are numbered independently of the run of episodes, so a bonus disc must not decide how season 1 reads. And rule 5 needs a previous season that actually produced a number: with no anchor there is nothing for an absolute reading to continue from, so a first season starting at `10` is ambiguous rather than absolute on the technicality that `10` exceeds nothing.

A scanner bounding how much of one oversized series folder it hands over in a single call cannot tell a season it left out from one that never existed, so it says so explicitly: seasons resolved from a call marked this way are never chained to one another at all, each read as though it were the first. A season-relative reading is unaffected; a season that would otherwise have read absolute comes back ambiguous instead of silently wrong.

The detected mode is stored per season and served with the season, counted — not named — in the scan report. Auto-detection will occasionally be wrong, and fixing it must never require a code change, so a series root's config can force the mode instead of detecting it:

```yaml
libraries:
  - name: "Series (1)"
    type: series
    path: /media/series-a
    numberingOverrides:
      - series: "Some Show"
        mode: absolute
        seasons:
          - number: 3
            mode: season-relative
```

`series` names the series by its folder — the same key the scanner already uses. `mode`, at that level, forces every season in the series that `seasons` does not name specifically; a `seasons` entry then wins over it for that one season. Neither level accepts `ambiguous` — that is a detection result, not a reading to configure. An override naming a series or season the scanner has not (yet) found is not an error: it is checked only against itself, and simply matches nothing until a scan turns one up by that name. It is not silent either, though — a scan logs, at info level, every configured override that matched no folder or no season that time, naming the series (and season, where that is the part that did not match), so a typo or a name a mount's Unicode normalization does not agree with shows up in the log rather than as nothing happening.

An entry that would override nothing is refused rather than ignored, since it is always a line somebody meant to finish: every `seasons` entry needs a `mode` of its own, and a `series` entry needs a `mode`, a `seasons` list, or both. Naming one series twice under a root, or one season number twice within a series, is refused on the same principle — which of the two won would otherwise be a rule nobody wrote down. What an override never changes is anything but the mode: a file the parser could not place is still reported, and a season inside a series folder the scan could only read part of still resolves without an anchor, so forcing it to `absolute` stores its numbers exactly as written.

Files that cannot be classified at all are recorded with a reason and reported. Nothing is silently dropped.

## Embedded tags

What an MP4 says about itself has the highest priority when it is indexed ([ADR 0021](docs/decisions/0021-embedded-tags-take-precedence.md)). Each field is taken from the first source that supplies it — the file's embedded tag, then its `.nfo` sidecar, then its path — and falls through on its own, so a file that tags only its year still takes its title from its name, and an untagged library indexes exactly as the rules above describe.

| Field | Tag | Otherwise |
|---|---|---|
| Movie title | `©nam` | the filename |
| Movie year | `©day` | the `(YYYY)` in the filename |
| Episode title | `©nam` | what follows the filename's number |
| Season number | `tvsn` | the season folder |
| Episode number | `tves` | the filename's leading digits |
| Description (movies, episodes) | `ldes`, then `desc`, then `©cmt` | the `.nfo` sidecar |
| Genres (movies, episodes) | `©gen` | the `.nfo` sidecar's `<genre>` elements, else none |
| Series title | the `tvsh` most of its episodes carry | the folder name |
| Series genres | every genre its live episodes carry, rolled up | its `tvshow.nfo`'s `<genre>` elements, else none |

- A tag year wins over the filename's even when they disagree. A tag that renders as nothing — only invisible characters — counts as absent.
- A film whose name yields no title is indexed from its `©nam` rather than reported.
- A series is still keyed by its folder; retagging a show renames it. When its episodes disagree on `tvsh`, the name most of them carry wins, a tie going to the one whose first file sorts first.
- A season tag places a file wherever it sits below the series folder, even loose or in `Extras/`; a season only tags name has no folder name, no title and no `season.nfo`. A tagged episode number is season-relative: it is never read as absolute and does not decide the season's numbering mode, while the next season is still anchored on the numbers written on the files.
- A tag never takes a file out of a season withheld for a lookalike folder name, nor puts one into it.
- Two files that swap episode tags move in one scan.

## Descriptions

A title's plot is one of the two pieces of text it carries that are not derived from its name — its [genres](#genres) are the other — and it comes from the share too, never from the network: a movie or an episode takes the description embedded in the file when it carries one ([Embedded tags](#embedded-tags)), and otherwise a scan reads the Kodi-style `.nfo` XML sidecar that Kodi and Jellyfin leave beside media, and stores its `<plot>` as the title's `description` ([ADR 0016](docs/decisions/0016-metadata-comes-from-sidecars-not-the-network.md)). The layout is Kodi's, with Jellyfin's season file:

| Title | Sidecar | Root element |
|---|---|---|
| Movie `Foo (2001).mp4` | `Foo (2001).nfo` beside it, same base name | `<movie>` |
| Series folder `Show/` | `Show/tvshow.nfo` | `<tvshow>` |
| Season folder `Show/Season 01/` | `Show/Season 01/season.nfo` | `<season>` |
| Episode `Show/Season 01/03 - Title.mp4` | `03 - Title.nfo` beside it | `<episodedetails>` (the first, if several) |

The description is the text of the first `<plot>`, or of `<outline>` when there is no non-blank plot; it is trimmed, stripped of control characters other than newlines and tabs, and cut at 4000 characters or 8 KiB, whichever comes first. The only other thing read from the file is its `<genre>` elements, from every sidecar but `season.nfo` (see [Genres](#genres)). Titles, years and episode numbers come from the file's tags and its path, and a sidecar never overrides them. The extension is matched without regard to case, a dot-prefixed `.nfo` is ignored like any hidden file, and a sidecar for a media file is keyed by its base name to a file the scan indexed, so a stray `.nfo` with no media beside it puts text on nothing.

The sidecar is the source of truth and is re-read on every scan, with each read bounded at 64 KiB and a root's descriptions at 32 MiB in all. A row is rewritten only when the text differs, so a rescan of an untouched library still writes nothing; editing a sidecar changes the description on the next scan, and **removing one clears it** — unlike a thumbnail, which a scan that cannot regenerate keeps. A sidecar that cannot be parsed, or holds no plot, costs its title the description and nothing more: it is never a scan failure and never an entry in the unmatched report, only a debug line. A sidecar that is there but cannot be read — a permission refusal, an I/O error, a symbolic link in its place — says nothing about its content, so the title keeps the text it had, and the scan writes one warning per root counting such files.

The description is served on a movie's and a series' detail, on each season and on each episode summary. The list endpoints deliberately do not carry it.

## Genres

A movie or an episode takes its genres from the file's `©gen` tag when that names any, and otherwise from the `<genre>` elements directly under the root of its own `.nfo` sidecar; with neither it has none, and nothing is read from the path ([ADR 0023](docs/decisions/0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md)). The tag and the sidecar are weighed separately from the description, so a file whose synopsis tag outranks its `.nfo` still takes its genres from that `.nfo` when it has no `©gen`.

Either source may name several genres in one value, as in `Drama; Thriller`, `Action/Adventure` or `Krimi, Drama`. Each value is split on `;`, `/` and `,`, and each piece is trimmed, with blank pieces dropped. A genre named twice, compared without regard to case, is kept once with its first spelling. A title keeps at most 16 genres, in the order its source wrote them. There is no fixed vocabulary: a genre is whatever text the share holds.

A series' genres are worked out each time it is read, as every genre its live episodes carry. They are ordered by how many episodes carry each, most first, and then alphabetically, and where two episodes spell one differently the earliest episode's spelling is kept. Like a title, a series carries at most 16 of them.

When none of its live episodes carries a genre, a series falls back to the `<genre>` elements of its folder's `tvshow.nfo`, split and capped by the rules above and kept in the order written ([ADR 0024](docs/decisions/0024-fall-back-to-tvshow-nfo-genres-when-no-episode-carries-any.md)). The two are never merged: one episode with a genre is enough for the episodes' list to win, and the `tvshow.nfo`'s is then not shown at all. A series made of loose files grouped by their show tag has no folder and so no fallback. `season.nfo`'s `<genre>` elements are not read, and a season carries no genres.

Genres are served as an optional `genres` array on every movie, series and episode, in list items as well as on detail pages, because a list is what genres filter. The array is omitted when a title has none. Like a description, editing a tag or a sidecar changes the genres on the next scan, and removing both clears them.

## Development

### Prerequisites

```sh
brew install go node ffmpeg
```

Xcode is only needed if the optional iOS client is built.

### Common tasks

```sh
npm ci                  # install the web workspaces
make                    # list every target
make generate           # rewrite the generated clients from contracts/openapi.yaml
make build              # web bundle, then the server binary into bin/
make test               # Go and web suites, plus the tracked-binary check
make run                # start the server from source
make build-linux-arm64  # cross-compile the add-on binary for the Pi
```

`npm ci` is a prerequisite of `make generate`, not just of the web build: the TypeScript generator is
a workspace devDependency rather than something the script installs for you. Both generators fetch
their pinned version on a cold machine, so the first run needs a network — as any Go build or `npm
ci` here does.

### Roadmap

Work is tracked as [GitHub milestones](../../milestones):

| Milestone | Scope |
|---|---|
| **M1 - Foundation** | Repo scaffold, OpenAPI contract, codegen, Go server + SQLite |
| **M2 - Library indexing** | ffprobe inspection, path/episode parsing, incremental scanner, thumbnails |
| **M3 - Serving** | REST handlers, range streaming with signed URLs, device-token auth |
| **M4 - Hardening & deploy** | Tests, multi-arch Docker image, HA add-on packaging |
| **M5 - Web PWA** | React client in a Netflix-inspired design ([ADR 0036](docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)): home rows, browse, detail, player with overlay controls, resume, next episode |
| **M6 - Pi deployment** | HAOS network storage, add-on install, end-to-end on hardware |
| **M7 - iOS app** *(optional)* | SwiftUI client via the generated Swift client |
