# Home Assistant add-on

The package the Home Assistant Supervisor installs and runs on the Raspberry Pi. This is how the
server is actually deployed ([ADR 0002](../../docs/decisions/0002-run-as-a-home-assistant-add-on.md));
everything else in [`../`](../README.md) is development convenience.

**Status: the add-on installs and runs under a real Supervisor, and serves the PWA through Ingress
there.** `make addon-image` builds the
image locally, CI builds it on every push, and it has been run once under Docker
([#713](https://github.com/juthoff/Media-Player-archive/issues/713)). The build passed its `cc_dec`/`lavfi`
check, the server started from a sample `options.json` with every `ffmpeg` and `ffprobe` startup
self-check passing, `/healthz` answered 200, and the signing key and the generated config were both
mode `0600`.

On 2026-11-15 it was installed as a local add-on on a Raspberry Pi under the Home Assistant
Supervisor ([#731](https://github.com/juthoff/Media-Player-archive/issues/731)):

- It starts with `init: false`: the base image's s6-overlay is PID 1 and runs `run.sh`.
- The Supervisor accepts an empty `admin_token` for schema `password`, so the option stays required.
  The server starts and warns that no device can pair.
- The watchdog probes `/healthz` every two minutes and gets 200, so it never restarts the add-on.
  Its `[HOST]` is the container's IP literal, which ADR 0017's Host check accepts without an
  `allowed_hosts` entry ([#591](https://github.com/juthoff/Media-Player-archive/issues/591)).
- On a first start the server reports `/data` at `0755` and `index.db`, `-wal` and `-shm` at `0640`,
  then narrows them. `/data` is how the Supervisor creates it. `0640` is SQLite's `0644` less the
  server's own `0027` umask, not a property of the mount, so it happens everywhere. A restart finds
  nothing to narrow. Since [#737](https://github.com/juthoff/Media-Player-archive/issues/737) the server
  creates `index.db` at `0600` before SQLite opens it, so a first start reports only `/data`.

On 2026-11-17 it was checked under Ingress on the same Pi
([#764](https://github.com/juthoff/Media-Player-archive/issues/764)), with a Synology NAS mounted as network
storage and 89 films indexed:

- Opened from the sidebar, the PWA loads, and every request through the Ingress proxy answers 200.
  No 421 appears, so the proxy's `Host` passes ADR 0017's check with `allowed_hosts` left empty
  ([#591](https://github.com/juthoff/Media-Player-archive/issues/591)).
- The proxy passes `Authorization` through: `listMovies` with a device token answers 200, and a film
  plays from `#/play/movie/{id}`.
- The `trusted_proxies` and `trusted_hops` defaults attribute each client correctly. A pairing was
  started from one LAN machine through Ingress and approved. A `claimPairing` from a second machine
  through Ingress got 404, and the first machine's own claim got 200. Had every Ingress request
  collapsed to one address, the second claim would have got 200. The server logs no client address,
  so this binding is the observable proof.
- A fresh install shows both defaults in the form. An install made before those options existed
  showed neither after a push and a Rebuild, because the version had not changed. A version bump,
  then **Check for updates** and **Update**, upgraded a running install with every saved option
  kept (see "Install on the Pi").

On 2026-12-08 the identity Home Assistant forwards through Ingress was checked on the same Pi
([#1294](https://github.com/juthoff/Media-Player-archive/issues/1294)), under Home Assistant OS 18.5,
Supervisor 2026.12.0 and Core 2026.12.0, for the device-grant decision of
[#1293](https://github.com/juthoff/Media-Player-archive/issues/1293). The requests were captured inside the
add-on's own network namespace, so what is recorded here is what the server receives (see "Watching
what reaches the add-on" below):

- **Every Ingress request comes from `172.30.32.2`** and carries the logged-in Home Assistant user as
  `X-Remote-User-Id` (32 hexadecimal characters), `X-Remote-User-Name` (the login name),
  `X-Remote-User-Display-Name` and `X-Remote-User-Groups`, which is `system-admin` for an
  administrator. #1293 did not name the groups header. Beside them come `X-Hass-Source:
  core.ingress`, `X-Ingress-Path` and `X-Forwarded-Prefix` (both `/api/hassio_ingress/<token>`),
  `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto`, and the browser's
  `ingress_session` cookie. `Host` is the address the browser used for Home Assistant itself, port
  `8123` included.
- **A browser cannot forge that identity through Ingress.** A `fetch` from the panel sending its own
  `X-Remote-User-Id`, `-Name`, `-Display-Name` and `-Groups` values reached the add-on with the
  logged-in user's values only, each header once.
- **On the host port `8080` the same headers arrive exactly as sent**, from the client's own LAN
  address, never from `172.30.32.x`. A server that honours them only from the trusted proxy is
  therefore not fooled by a LAN client.
- **A non-admin user cannot reach the panel** while `panel_admin` keeps its default, `true`: the
  sidebar has no entry, and the panel URL sends them to the login page. ADR 0038 lets every Home
  Assistant user approve a waiting device, so the manifest now sets `panel_admin: false` (#5, add-on
  `0.3.2`). With it, a non-admin user is expected to see the Media Player entry in the sidebar, open
  the same app an administrator does, reach "Approve a device" (`#/approve`) from the top bar, and
  send Ingress requests that carry their own `X-Remote-User-Id`. That has not yet been observed on
  the Pi; the check is tracked as a follow-up of #5.
- **The panel URL is `http://<home assistant>:8123/local_mediaplayer`**, with no `/hassio/ingress/`
  and no Ingress token in it. Under this Supervisor the container is named `app_local_mediaplayer`.
- **A fragment on the panel URL never reaches the add-on's page.** Opened in a browser already
  logged in to Home Assistant, `/local_mediaplayer#/admin/pairing` keeps the fragment in Home
  Assistant's own address bar, but the add-on's page opens at its start page. In a browser not yet
  logged in, the login drops the fragment before that. A link through the panel therefore cannot
  carry a user code to the approval page. The Companion app was not tried.
- **`X-Forwarded-For` held only the browser's address.** The Supervisor did not append Core's
  `172.30.32.1` on these requests (see "Behind Ingress" below).

The add-on reaches a Supervisor as a local add-on: `make addon-context` assembles the add-on folder,
and `push.sh` copies it over (see "Install on the Pi"). The Supervisor builds the image from that
folder ([#714](https://github.com/juthoff/Media-Player-archive/issues/714)). A release is published too: a
`v<version>` tag pushes the image to ghcr.io, and `config.yaml`'s `image:` names it, so a host
given the manifest alone pulls the image instead of building it
([#776](https://github.com/juthoff/Media-Player-archive/issues/776); see "Publishing a release"). The
add-on is reached on host port 8080, and from the Home Assistant sidebar through Ingress on the same
port ([#762](https://github.com/juthoff/Media-Player-archive/issues/762)). The Ingress proxy strips its
`/api/hassio_ingress/<token>` prefix, and the web client puts it back in front of every URL it
builds ([ADR 0032](../../docs/decisions/0032-resolve-client-urls-against-the-page-directory.md)).

## What's in here

| Path | |
|---|---|
| `config.yaml` | The add-on manifest. It declares the name, version, the published `image:`, `aarch64` only, port 8080, `/media` and `/share` mounted read-only, the `/healthz` watchdog, and the options schema. |
| `Dockerfile` | Builds the image. It starts from the HA Debian base, pinned by digest, adds Debian's unversioned `ffmpeg` and `jq`, refuses an `ffmpeg` that lacks `cc_dec` or `lavfi`, creates the `mediachild` account (uid and gid 2001) the media children run as, strips every setuid and setgid bit, then copies in the server binary, `run.sh` and the jq program. Its build context is the flat add-on folder `make addon-context` assembles in `bin/addon/`, never the repository root. |
| `run.sh` | The container's command. It sets `PATH` to `/usr/bin:/bin`, translates `/data/options.json` into a 0600 config file and execs the server with `MEDIAPLAYER_CONFIG` pointing at it. |
| `options-to-config.jq` | The translation itself: add-on options in, the server's config document out. The output is JSON, which the YAML loader reads as it is. jq leaves U+0085, U+2028 and U+2029 raw, and YAML would fold them as line breaks, so the loader refuses any option holding one and the start fails instead (#718). |
| `push.sh` | A developer helper, not part of the image. It runs `make addon-context` and copies the assembled folder to a Home Assistant host's `/addons/mediaplayer` over scp (`make addon-push HOST=…`). With `--measure` (`make addon-push-measure HOST=…`) it copies the media package's test binary to `/addons/mediaplayer-measure` instead, for the memory-ceiling harness (see "The ffmpeg build"). With `--release` (`make addon-push-release HOST=…`) it builds nothing, copies `config.yaml` as it is, `image:` included, and removes the four build inputs from the host folder, for a release install (see "Install on the Pi"). It takes at most one flag. |
| `options.json` | **Never committed.** The Supervisor writes it at install time, and it holds the admin token. |
| `/data/stream-signing.key` | **Never committed, and not a file in this directory.** The server generates it into its data directory on first start unless a key is configured. It signs every stream URL, and image ids are derived from it. |

`server/addon_test.go` pins the manifest, the Dockerfile and `run.sh`. It also runs the jq
translation on sample options and loads the result through `internal/config`, and it runs
`push.sh --release` against stand-in `ssh`, `scp` and `make` commands.

## How it works

The Supervisor reads `config.yaml`, presents the `options` schema as a form in the Home Assistant
UI, and writes the resolved answers to `/data/options.json` inside the container. `run.sh` turns
that file into the server's configuration and execs the server.

```
config.yaml  ──schema──►  HA add-on UI  ──user input──►  /data/options.json
                                                               │ run.sh: jq -f options-to-config.jq
                                                               ▼
                                         /tmp/mediaserver.yaml (0600)  ──MEDIAPLAYER_CONFIG──►  mediaserver
```

The add-on fixes four settings instead of offering them: the data directory is `/data`, the
directory the Supervisor persists; the listen address is `:8080`; the identity proxy,
`http.identityProxies`, is the Supervisor, `172.30.32.2` (#1584); and the child identity,
`runtime.childUid`/`childGid`, is `2001`, the `mediachild` account, with `runtime.childUidCount`
`4`, so each concurrent child leases its own uid from 2001–2004 (#1111). An optional option left empty
is omitted from the generated file, so the server's own default applies. A blank `log.level`, for
example, would stop the server from starting. Every other server setting is an option, except three
that are deliberately not offered. The parity table under "Design" lists each one
([#44](https://github.com/juthoff/Media-Player-archive/issues/44)).

The image is a `COPY` rather than a build, because `make build-linux-arm64` has already produced a
static `arm64` binary with no cgo and with the PWA embedded. `ffmpeg` is the only runtime dependency
— `ffprobe` inspects each file once during a scan, and `ffmpeg` extracts thumbnails. Neither is on
the streaming path; the server never transcodes
([ADR 0005](../../docs/decisions/0005-direct-play-only.md)).

## Install on the Pi

There are two ways in. **A development install** (below) has the Supervisor build the add-on from a
local folder, from whatever is checked out. **A release install** pulls the published image:
`make addon-push-release HOST=root@homeassistant.local` (add `PORT=…` as for `addon-push`, after
step 1 below) builds nothing. It copies `deploy/addon/config.yaml` alone, `image:` line included,
to `/addons/mediaplayer`, then removes the `Dockerfile`, `run.sh`, `options-to-config.jq` and
`mediaserver-linux-arm64` a development push left there, which a pulled image never uses
([#956](https://github.com/juthoff/Media-Player-archive/issues/956)). Then **Check for updates** and install
or **Update**. The Supervisor then pulls
`ghcr.io/juthoff/aarch64-addon-mediaplayer:<version>` instead of building. That needs the
`version` in that manifest to have been published (see "Publishing a release").

1. In Home Assistant, install the **Advanced SSH & Web Terminal** add-on. Set `username: root` (only
   root can write to `/addons`), set a password or `authorized_keys`, keep port 22 under Network,
   and start it.
2. From the repository root: `make addon-push HOST=root@homeassistant.local` (add `PORT=…` for a
   different SSH port). This assembles `bin/addon/` and copies its five files to
   `/addons/mediaplayer`. The password is asked for once. The copied `config.yaml` has no `image:`
   line, so the Supervisor builds it (see "Design").
3. Add-on Store → ⋮ → **Check for updates**, then install **Media Player** under Local add-ons. The
   Pi runs the Docker build, `apt` and the `cc_dec`/`lavfi` check included, so it takes a few
   minutes.

After a later push, what to press depends on what changed. A change only to the binary, the
Dockerfile, `run.sh` or the jq program needs **Rebuild**. A change to `config.yaml` (an option, the
schema, ports, Ingress) needs a higher `version` there as well, then **Check for updates** and
**Update**. The Supervisor reads the manifest at install and update only. Rebuild rebuilds the image
against the copy it already holds. On the Pi, `trusted_proxies` and `trusted_hops` never appeared
in the form of an install that predated them. The bump from 0.2.0 to 0.2.1 was then offered as an
Update, and it kept every saved option
([#764](https://github.com/juthoff/Media-Player-archive/issues/764)). Uninstalling and installing again also
reads the manifest afresh, but it deletes `/data`, and with it the index, the cached frames, the
signing key and every paired device.

The same `version` is what the server says it is. The Makefile reads it when it links the binary and
stamps `<version>+<short commit>` (with `-dirty` for uncommitted tracked changes) into it, so
`mediaserver --version` and `getServerInfo` name the add-on release and the exact commit
([#91](https://github.com/juthoff/Media-Player-archive/issues/91)). A bump in `config.yaml` therefore shows up
in both after the next build.

The folder on the host is flat: `config.yaml`, `Dockerfile`, `run.sh`, `options-to-config.jq` and
`mediaserver-linux-arm64`. An earlier push left `bin/` and `deploy/` subdirectories there, under the
old repository-root layout; `push.sh` removes them. `push.sh` uses scp's legacy protocol
(`-O`) because the SSH add-on may run without SFTP. It also shares one ssh connection across every
call, which is why the password is asked for only once.

### A library on a NAS

The add-on reads a NAS only through a Home Assistant network storage mount. A NAS integration, such
as Synology DSM's, only reports the NAS's state and makes no file reachable.

1. On the NAS, enable SMB (minimum SMB2) and create a user with read-only access to the shared
   folder that holds the videos and to nothing else.
2. Settings → System → Storage → **Add network storage**: protocol Samba/Windows (CIFS), the share
   and that user, and **Usage: Media**. The add-on maps only `/media` and `/share`, and only
   read-only, so a mount with Usage: Media named `nas` appears in the container as `/media/nas`.
3. In the add-on's configuration, add one `libraries` entry per folder: `name`, `type` (`movie` or
   `series`), and `path` under the mount, such as `/media/nas/Filme`. Set an `admin_token`, then
   restart the add-on.
4. Start the first scan: `POST /api/v1/admin/scan` with the admin token as a bearer token, and
   follow it with `GET /api/v1/admin/scan/status`.

The files must be readable by uid 2001, which the CIFS mount's default `file_mode=0755` already
allows (see "`ffprobe` and `ffmpeg` run as `mediachild`" below).

### Watching what reaches the add-on

The server logs no request headers and no client address, so the Ingress checks above read the
traffic itself. In the SSH add-on with protection mode off, a throwaway container that joins the
add-on's network namespace prints one line per HTTP request the server receives, with the connecting
address first:

```
docker ps --format "{{.Names}}" | grep -i mediaplayer
docker run --rm -it --network container:app_local_mediaplayer nicolaka/netshoot tshark -l -i any -f "tcp dst port 8080" -Y http.request -T fields -e ip.src -e http.request.method -e http.request.uri -e http.request.line
```

The first command names the container; use its answer in the second. The output carries the
`ingress_session` cookie and any device token in plain text, so it is never pasted into an issue
as it is. Afterwards, `docker rmi nicolaka/netshoot` removes the image, and protection mode goes
back on.

## Design

**The build context is the add-on folder.** A Supervisor builds a local add-on with its own folder
as the Docker context, so the Dockerfile `COPY`s only bare names that sit in that folder. `make
addon-context` assembles the folder in `bin/addon/`: three files from this directory, `config.yaml`
less its `image:` line, and the `arm64` binary. `make addon-image` builds from that same folder and
`push.sh` copies it as it is, so the local image comes from exactly what the Pi builds. The binary never lands in this source
directory, and no `.dockerignore` is needed, because the context holds nothing else.
`server/addon_test.go` refuses a `COPY` source with a `/` and a non-binary source missing from this
directory. CI builds the image from this same folder on every push, through the `addon-image` job
([#715](https://github.com/juthoff/Media-Player-archive/issues/715)). The manifest loses its `image:` line
there (`make addon-manifest`) because with `image:` set the Supervisor pulls and never builds, so a
pushed folder would run the last release instead of the binary beside it.

**Publishing a release.** Bump `version` in `config.yaml`, merge, then tag that commit `v<version>`
and push the tag. [`publish-addon.yml`](../../.github/workflows/publish-addon.yml) runs
`make addon-image` in a read-only job and hands the saved image, with its digest, to a second job
that holds the ghcr.io token and runs no build code. That job verifies and loads the image, logs in
and runs `make addon-tag-push TAG=v<version>`, which retags it and pushes it as
`ghcr.io/juthoff/aarch64-addon-mediaplayer:<version>`
([#776](https://github.com/juthoff/Media-Player-archive/issues/776),
[#954](https://github.com/juthoff/Media-Player-archive/issues/954),
[#1051](https://github.com/juthoff/Media-Player-archive/issues/1051)). By hand, after a `docker login ghcr.io`,
`make addon-publish TAG=v<version>` does both halves. The Supervisor fills `{arch}` in
`image:` and pulls the tag `version`, so the git tag, the image tag and the manifest must agree, and
both targets refuse a tag that is not exactly `v` plus the manifest's `version` before they build,
tag or push anything.

Two more checks keep a tag from replacing what hosts already run
([#955](https://github.com/juthoff/Media-Player-archive/issues/955)). The workflow's build job checks out the
full history and, before it builds, refuses a tagged commit that is not an ancestor of `origin/main`.
`make addon-tag-push` refuses a version whose image `docker manifest inspect` already finds in the
registry, so a release that went wrong is fixed by bumping `version`, never by moving the tag. Only a
successful inspect refuses. Any other inspect failure falls through to the push, which reports its
own error. Both checks are **accident guards**. A tag runs the workflow file of the commit it names,
so a tag on a commit that edits the file can remove them. The real control is a repository tag
ruleset for `v*` that limits creating, updating and deleting those tags to maintainers. The
maintainer creates it by hand in the repository settings (Rules, Rulesets).

The Dockerfile's `org.opencontainers.image.source` label links the package to this
repository. The repository is private, so ghcr.io creates the package private. Make it **public
once** after the first publish (the package's settings on GitHub, Change visibility) so the Pi pulls
it without credentials. Later pushes keep that visibility. The image holds nothing secret: the
admin token, the signing key and the options all live under `/data`, never in the image.

**The build needs BuildKit.** `COPY --chmod` exists only under BuildKit. The Supervisor's build on
the Pi accepted it ([#731](https://github.com/juthoff/Media-Player-archive/issues/731)), and Docker Desktop
and Docker Engine 23 and later use BuildKit for `docker build` by default. Under the legacy builder
the build fails on that flag rather than producing an image with the wrong modes.

**`make addon-image` pins `--platform linux/arm64`.** The base is multi-arch and the release
workflow runs on amd64, so without the flag it would publish an amd64 base holding the arm64 binary
under the aarch64 tag. `server/addon_test.go` fails if the flag goes
([#1582](https://github.com/juthoff/Media-Player-archive/issues/1582)). The Supervisor's build on the Pi
needs no flag.

**The ffmpeg build is Debian trixie's own, dynamically linked.** The base is
`ghcr.io/home-assistant/base-debian:trixie`, Home Assistant's multi-arch name for it, pinned by its
index digest, and `ffmpeg` comes from `apt` (7.1). There were three candidates: Debian, the Alpine
base with musl, and a pinned third-party static build. Debian won because #212's `RLIMIT_AS`
measurements were taken on it (on bookworm, until the move to trixie in
[#1434](https://github.com/juthoff/Media-Player-archive/issues/1434), when bookworm's security support
passed to the LTS team). Its libraries also sit in the standard paths, and they have to: the
memlimit trampoline starts `ffprobe` and `ffmpeg` with nothing in their environment but
`MALLOC_ARENA_MAX=1` (below), so `LD_LIBRARY_PATH` is never available to them.

**Each child gets one malloc arena.** The trampoline sets `MALLOC_ARENA_MAX=1` for every `ffprobe`
and `ffmpeg` it starts ([#1555](https://github.com/juthoff/Media-Player-archive/issues/1555)). glibc gives
each thread that allocates at the same time as another an arena of its own, and each arena reserves
up to 64 MiB of address space however little it holds. `RLIMIT_AS` counts those reservations.
`ffmpeg` 7 runs the demuxer, decoder, filters and muxer on threads of their own, so without the cap
trixie's 7.1 needed twice what bookworm's single-threaded 5.1 did to extract a frame while the
resident size stayed put: measured under Docker Desktop on four cores on 2026-12-08, the 4K HEVC
frame needed 616 MiB without the cap and 360 MiB with it, at 95 MiB resident either way. On 5.1 the
cap moved no figure.

`ProbeMemoryLimit` (512 MiB) and `ExtractMemoryLimit` (640 MiB) were measured against this image
([#216](https://github.com/juthoff/Media-Player-archive/issues/216)), most recently on the base
`sha256:a7e1db1748f4b3c2d5c01d680f5f85ab32bfd3a0d320d1a9647e6a74e049ed9e` (`ffmpeg`
7.1.6-0+deb13u1), under Docker Desktop on four cores on 2026-12-08
([#1434](https://github.com/juthoff/Media-Player-archive/issues/1434)), and on the Pi itself on 2026-12-12
with the same figures ("Measured on the Pi" below). Its `ffprobe` needs 240 MiB of
address space just to load its shared libraries, its `ffmpeg` 312 MiB. A film with eight audio and
eight subtitle tracks needs 256 MiB to probe and 336 MiB to extract from. The costliest probe
measured is a Matroska carrying 50 MiB of attached fonts, at 400 MiB. The costliest extraction is
from a three-hour film, whose sample index is built on open, at 448 MiB; the costliest admitted
HEVC pictures need 360 MiB (8-bit 4096x2160) and 352 MiB (10-bit 2784x1566). Each limit keeps its
quarter of headroom over those: 400 × 1.25 rounds up to 512, and 448 × 1.25 to 576, under 640. The
64-stream attack files now need 600 to 624 MiB to probe, so `ProbeMemoryLimit` refuses them at the
probe, where on bookworm they probed under it (304 MiB). `server/addon_test.go` fails when the
`Dockerfile` pins a digest this README does not name, so a bump cannot skip the measurement.

**The base is pinned, `ffmpeg` floats.** The `FROM` names the base by digest
([#716](https://github.com/juthoff/Media-Player-archive/issues/716)), so the image the limits above were
measured against is the image every build starts from; `server/addon_test.go` holds the exact line.
`ffmpeg` carries no `apt` version on purpose. Debian keeps only the current trixie build in its
archive and drops the superseded one at each security update or point release, so an exact
`ffmpeg=<version>` would stop the image from building until someone re-pinned it. Floating keeps the
security fixes and stays on 7.1, the major version trixie ships for its whole life; the build-time
`cc_dec` and `lavfi` check below still refuses a build the server cannot use. Dependabot proposes a
new digest in a pull request of its own each week a new one exists
([`.github/dependabot.yml`](../../.github/dependabot.yml), #701); that pull request fails `make test`
until the test below is updated and this README names the new digest, so the steps here still
apply to it. To bump the base by hand, run
`docker buildx imagetools inspect ghcr.io/home-assistant/base-debian:trixie` and copy the
top-level `Digest:` (the index), not the `linux/arm64` entry under `Manifests:`. Put it in the
`Dockerfile` and the test, measure again, and name it beside the new figures in this README.

Changing the base or the `ffmpeg` build means measuring again. Build `make addon-image`, then
cross-compile the media tests and run the harness inside the image, pinned to the Pi's four cores:

```
env GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server test -c -o <dir>/media.test ./internal/media/
docker run --rm --cpuset-cpus 0-3 --entrypoint <dir>/media.test -e MEDIAPLAYER_MEASURE_MEMORY_CEILING=1 \
    -v <dir>:<dir> mediaplayer-addon:dev -test.run MeasureMemoryCeiling -test.v -test.timeout 30m
```

Each fixture's report line also carries the peak resident set of an unbounded `ffprobe` and of the
unbounded `ffmpeg` extraction `Extract` runs, so the two address-space ceilings have a resident-size
figure beside them against the Pi's 1 GB ([#742](https://github.com/juthoff/Media-Player-archive/issues/742)).
For a fixture with a text subtitle stream (the realistic film), a further line reports the peak
resident set of the third child, the unbounded `ffmpeg` WebVTT conversion of its first embedded
subtitle track ([#951](https://github.com/juthoff/Media-Player-archive/issues/951)), the last column of the
table below.

**Measuring on the Pi itself.** Docker Desktop's kernel is only a stand-in: page size, overcommit
and glibc's arena behaviour are the Pi's own. To run the same harness there, inside the installed
add-on, push the test binary with `make addon-push-measure HOST=root@homeassistant.local` (add
`PORT=…` as for `addon-push`). It goes to `/addons/mediaplayer-measure`, which has no `config.yaml`,
so the Supervisor ignores it. Then, in the SSH add-on with protection mode off (that is what gives it
the `docker` CLI):

```
docker ps -a | grep -i media
docker cp /addons/mediaplayer-measure/media.test <container>:/tmp/media.test
docker exec <container> env MEDIAPLAYER_MEASURE_MEMORY_CEILING=1 /tmp/media.test -test.run MeasureMemoryCeiling -test.v -test.timeout 180m
```

The first command finds the add-on's container: `<container>` is the last column of its line, and
the add-on has to be running. Keep the last command on one line, with `env` inside it: when the
variable gets lost, for example to a broken line continuation, the harness only reports `skipping`.
That runs against the shipped libraries, on the Pi's kernel and its four cores. The server keeps
running beside it, so start the run while no scan is going. Encoding the fixtures takes much longer
on the Pi than on a laptop, hence the longer timeout; the run below took 21 minutes. Afterwards,
`docker exec <container> rm /tmp/media.test` removes the binary, and a Rebuild of the add-on
discards everything the run left behind. Turn the SSH add-on's protection mode back on.

**Measured on the Pi, 2026-12-12, on the trixie base** (installed add-on, four cores, base
`sha256:a7e1db1748f4b3c2d5c01d680f5f85ab32bfd3a0d320d1a9647e6a74e049ed9e`, `ffmpeg` 7.1, each child
with one malloc arena, [#10](https://github.com/juthoff/Media-Player/issues/10)). Every
address-space figure matches the Docker Desktop run on this base above, to the MiB. `ffprobe`
starts under 240 MiB, `ffmpeg` under 312 MiB. The realistic film needs 256 MiB to probe and 336 MiB
to extract from, and the Matroska with 50 MiB of fonts needs 400 MiB to probe. The three-hour film
needs 248 MiB to probe and 448 MiB to extract from. The costliest admitted HEVC pictures need
360 MiB (8-bit 4096x2160) and 352 MiB (10-bit 2784x1566) to extract from. Every real fixture passes
at both shipped limits. The 64-stream attacks need 600 to 624 MiB to probe and 624 MiB to extract
from, so `ProbeMemoryLimit` refuses all three at the probe, as `ffprobe ran out of the memory its
ceiling allows`.

The resident sizes behind those ceilings, each child run unbounded:

| Fixture | `ffprobe` peak RSS | `ffmpeg` extraction peak RSS | `ffmpeg` WebVTT conversion peak RSS |
|---|---|---|---|
| realistic film, 8 audio + 8 subtitles | 63 MiB | 68 MiB | 62 MiB |
| three-hour film, 8 audio | 169 MiB | 169 MiB | no text subtitle stream |
| Matroska, 50 MiB attachments | 220 MiB | refused (not MP4 family) | no text subtitle stream |
| attack, 64 stream-copied 4K streams | 421 MiB | 421 MiB | no text subtitle stream |
| attack, 64 distinct 4K streams, 2 or 24 frames | 442 MiB | 442 MiB | no text subtitle stream |
| HEVC 8-bit 4096x2160 | 55 MiB | 95 MiB | no text subtitle stream |
| HEVC 10-bit 2784x1566 | 55 MiB | 87 MiB | no text subtitle stream |

Each is within 5 MiB of the run on the previous bookworm base (2026-11-28, `ffmpeg` 5.1, base
`sha256:77e9ecf7505ad48fefec20a7adae323479cd1544de7bdf74441f267aaed3d776`,
[#1056](https://github.com/juthoff/Media-Player-archive/issues/1056)): trixie moved the address space
`ffmpeg` reserves, not the memory it uses.

So the worst one child ever held resident was 442 MiB, from the attack files, and an ordinary film
stays under 170 MiB. The scanner probes two files at once but extracts from one at a time
(`server/internal/scanner/doc.go`), so ordinary films never come near the Pi's 1 GB. The risk #742
named, the OOM killer picking the server or Home Assistant core, remains for one case only: two
crafted 64-stream files probed side by side. Unbounded, they would hold about 880 MiB together.
Under `ProbeMemoryLimit` each probe now runs out of its 512 MiB and fails before it finishes.

The rules that turn the report into the two constants are in their doc comments:
`ProbeMemoryLimit` in `server/internal/media/ffprobe.go` and `ExtractMemoryLimit` in
`server/internal/media/thumbnail.go`.

**Sizing an address-space limit: no lower than 1 GiB.** The add-on sets no limit on the server
itself, and the Supervisor offers none. An operator who adds one, with a systemd unit's `LimitAS=`
or `ulimit -v` before exec, cannot go below the floor `mediaserver` needs just to start
([#217](https://github.com/juthoff/Media-Player-archive/issues/217)). These figures were measured in this
image on four cores, under Docker Desktop's arm64 kernel, on 2026-11-16, and measured again on the
base `sha256:77e9ecf7505ad48fefec20a7adae323479cd1544de7bdf74441f267aaed3d776` on 2026-11-28
([#1056](https://github.com/juthoff/Media-Player-archive/issues/1056)): the same 736 MiB boot and 744 MiB
serve floors, with the serve run at 768 MiB failing as the second bullet describes:

- **Boot: 736 MiB.** Below that, the Go runtime aborts before `main` with `failed to reserve page
  summary memory` or `out of memory: cannot allocate 4194304-byte block`. That is address space the
  runtime reserves at start-up, sized by the architecture's 48-bit heap address range. It is not
  memory the server uses, so no setting of ours lowers it.
- **Serving and a scan: 744 MiB in one run, 776 MiB in the next.** The server starts, answers
  `/healthz` and scans a one-film library, indexing the film and caching its frame. This floor
  sits above the boot floor and moves between runs because it pays the boot cost twice. Every
  `ffprobe` and `ffmpeg` is started through the memlimit trampoline, which is `mediaserver`
  itself, re-executed. It inherits the server's limit and must boot the Go runtime and every
  package's init under it before it can lower the limit for its child. Close to the edge that
  boot fails some of the time. The server then refuses to start, reporting that `ffprobe` could
  not run under its ceiling. At 768 MiB the second run saw exactly that. The trampoline stays in
  Go on purpose. [ADR 0035](../../docs/decisions/0035-keep-the-memlimit-trampoline-in-go.md)
  explains why a non-Go one isn't worth what it would save.
- **Near the floor, a boot fails in no fixed way.** Within about 64 MiB above the boot floor, a few
  boots in a hundred die ([#755](https://github.com/juthoff/Media-Player-archive/issues/755)). Some die
  with the runtime's honest `fatal error: out of memory`. Others fault on an instruction of the
  binary's own code (`SIGSEGV`, fault address equal to `pc`), or misread its read-only data:
  `invalid type descriptor`, a malformed language tag in `x/text`, a JSON marshal of a fixed
  value failing. The same binary boots cleanly every time at 2 GiB and at 8 GiB, and it fails the
  same way when it runs from the container's own disk rather than a bind mount. So the stderr
  of such a failure names wherever start-up happened to be, not the cause. The server's own init
  no longer marshals anything, but nothing it can do makes a boot that close to the floor
  reliable. The headroom below is what does.
- **Resident: about 20 MiB.** That is the server's own peak across that scan, with no limit.

Two facts decide the recommendation. First, `RLIMIT_AS` is per process. The server's limit and the
512/640 MiB of each `ffprobe` or `ffmpeg` it forks do not add up, so they are not a shared budget.
Second, the memlimit trampoline clamps each child to the lower of its own ceiling and the server's
(`clampRequestedLimit`). A server limit below 640 MiB would shrink `ExtractMemoryLimit` too, but
nothing that low boots anyway. The smallest limit worth setting is the higher serve floor plus the
quarter of headroom `TestIntegrationMemoryLimitAdmitsRealisticMultiTrack` keeps, about 970 MiB,
rounded up to **1 GiB**. Anything lower saves no memory, because what the limit bounds is
reservations, not use.

What the Pi's physical memory pays is resident memory: the server's ~20 MiB plus the children in
flight, at most two probes (`defaultProbeConcurrency`) or one extraction
(`defaultThumbnailConcurrency`), since a scan probes before it extracts. A realistic film stays
far below the Pi's 1 GiB. [#212](https://github.com/juthoff/Media-Player-archive/issues/212)'s adversarial 64-stream file is the outlier: `ffprobe` 5.1 holds
439 MiB resident for it, so two such probes at once come close to a 1 GiB Pi's whole memory. An
address-space limit on the server does not change that, because each child is bounded by its own
ceiling.

Measure again whenever the Go toolchain or the base image changes. The harness is
`server/internal/media/serverfloormeasure_test.go`. Run it like the `ffmpeg` one, adding
`-e MEDIAPLAYER_MEASURE_SERVER_BINARY=mediaserver` and `-test.run MeasureServerFloor`.

**The image refuses an `ffmpeg` the server cannot use.** The build fails unless `ffmpeg` lists the
`cc_dec` decoder and the `lavfi` input. Without `cc_dec`, EIA-608 captions convert to nothing
([ADR 0028](../../docs/decisions/0028-convert-eia-608-closed-captions-to-webvtt.md),
[#677](https://github.com/juthoff/Media-Player-archive/issues/677)). The startup self-checks generate their
test frame through `lavfi`.

**The binary is never setuid or setgid.** The memlimit trampoline execs whatever path it is
given, so a privileged bit would make it a primitive for anyone who can run it. The Dockerfile
copies it with mode `0755`, `server/addon_test.go` refuses any special bit, and no wrapper may pass
an unprivileged caller's arguments through
([#219](https://github.com/juthoff/Media-Player-archive/issues/219)).

**No file in the image is setuid or setgid.** The memlimit trampoline sets `no_new_privs` on every
child it starts ([#959](https://github.com/juthoff/Media-Player-archive/issues/959)), but a child started
without it, when the trampoline is degraded, has no such bit. The pinned base ships `su`, `mount`,
`umount`, `passwd`, `chsh`, `chfn`, `gpasswd`, `newgrp` and s6's `s6-overlay-suexec` setuid-root.
An exploited `ffprobe` could exec any of them, so a bug in one would be a way back to root. The
last `RUN` clears every such bit image-wide, then fails the build if any file still has mode
`/6000`. The server already runs as root and needs none of these bits. s6's `suexec` needs its bit
only when a container starts as non-root, and the Supervisor starts this one as root. The step
stays the last `RUN`, so a later package install cannot bring a bit back, and
`server/addon_test.go` pins both of those properties ([#778](https://github.com/juthoff/Media-Player-archive/issues/778)).

**`ffprobe` and `ffmpeg` run as `mediachild`, the server as root.** They are the only processes that
parse files nobody in this repository wrote, so they run as uid and gid `2001`, with no
supplementary groups. A decoder exploit in a crafted file then cannot read `options.json` or
`stream-signing.key`, which belong to root under `/data`
([ADR 0033](../../docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md),
[#717](https://github.com/juthoff/Media-Player-archive/issues/717)). The server stays root, so `/data`
and its ownership checks are unchanged. The memlimit trampoline drops with the child, and the
startup self-checks run as `mediachild` too, so an image where the switch cannot happen refuses to
boot.

The cost: **every library file must be readable by uid 2001**, which in practice means
other-readable. The child re-opens the descriptor it is handed through `/dev/fd/3`, and Linux
checks that open against the file's own mode. A Supervisor CIFS mount defaults to `file_mode=0755`
and passes. A file that is not readable stops the scan of its root with an unusable-descriptor
error rather than dropping titles; widen the mount's `file_mode` (or the NFS export's modes) to fix
it.

**`ffprobe` and `ffmpeg` are found on a `PATH` the add-on sets.** The server passes no binary path
of its own. `internal/media` finds `ffprobe` and `ffmpeg` with `exec.LookPath`, so whatever
`PATH` the server inherits decides which program it runs as root, and which one it then drops to
`mediachild`. The base image and s6 hand down a `PATH` this repository doesn't control, so `run.sh`
replaces it with `/usr/bin:/bin` before running anything
([#345](https://github.com/juthoff/Media-Player-archive/issues/345)). Both directories are root-owned in
the image, so nothing running as `mediachild` can place a binary the lookup would find first.
Debian's `ffmpeg`, `ffprobe` and `jq` all install to `/usr/bin`. The lookup happens once, at
startup. After that every child, the memlimit trampoline included, is started by its absolute
path with no `PATH` in its environment. A base bump has to keep `ffprobe` and `ffmpeg` in `/usr/bin` or
`/bin`. Otherwise the server still starts, but it logs a warning that the binary was not found, and
scans then fail or make no thumbnails. `server/addon_test.go` pins the exact line and its place
before the first command.

**The admin token never reaches argv or the environment.** `run.sh` writes it into the generated
config file under `umask 077` and passes only the file's path. The server's ffprobe and ffmpeg
children inherit none of its environment anyway (they hold only `MALLOC_ARENA_MAX=1`), but a
process listing still shows argv.

**The options schema mirrors `server/internal/config`, by checklist.** The schema is a second
declaration of the server's configuration shape, in a different language. No test compares the two
([#44](https://github.com/juthoff/Media-Player-archive/issues/44) chose a documented checklist over a
reflection test or a generator), so this table is the contract. Every key the server's YAML loader
accepts has a row:

| Server key | Add-on option | |
|---|---|---|
| `http.addr` | fixed | `:8080`, the port `config.yaml` maps and Ingress reaches |
| `http.maxConnections` | `max_connections` | `int(0,)?`; 0 is written through and means no cap |
| `http.maxConnectionsPerAddress` | `max_connections_per_address` | as above |
| `http.maxConnectionsPerAddressGroup` | `max_connections_per_address_group` | as above |
| `http.allowedHosts` | `allowed_hosts` | list of strings |
| `http.trustedProxies` | `trusted_proxies` | list of strings, defaults to the Supervisor |
| `http.trustedHops` | `trusted_hops` | list of strings, defaults to Core |
| `http.identityProxies` | fixed | `172.30.32.2`, the Supervisor: the one peer whose `X-Remote-User-*` headers are believed, never something an operator can widen ([#1584](https://github.com/juthoff/Media-Player-archive/issues/1584)) |
| `data.dir` | fixed | `/data`, the directory the Supervisor persists |
| `log.level` | `log_level` | `list(debug\|info\|warn\|error)?` |
| `log.format` | `log_format` | `list(text\|json)?` |
| `scan.extensions` | **not offered** | only `.mp4` and `.m4v` pass validation, so the form would have nothing to choose |
| `scan.onStartup` | **not offered** | the Supervisor restarts a server that exits, and each restart would re-walk the NAS; the first scan stays an explicit `POST /api/v1/admin/scan` (#899) |
| `scan.schedule` | `scan_schedule` | `match(^(off\|([01]?[0-9]\|2[0-3]):[0-5][0-9])$)?`: the daily rescan, `HH:MM` in Home Assistant's time zone (the Supervisor sets `TZ`), or `off`; unset or empty is omitted and the server rescans at `03:00`, since an empty `scan.schedule` in the server's file would turn it off. Offered where `scan.onStartup` is not because a restart does not re-run it ([#44](https://github.com/juthoff/Media-Player/issues/44)) |
| `streaming.signingKey` | `signing_key` | `password?`; unset, the server generates one into `/data` |
| `streaming.lifetime` | `stream_lifetime` | `str?`, a Go duration such as `5m`, at most `1h` |
| `streaming.idleTimeout` | `stream_idle_timeout` | as above |
| `admin.token` | `admin_token` | `password`, required |
| `runtime.memoryLimitMiB` | `memory_limit_mib` | `int(0,)?`; the Go runtime's soft heap ceiling (`debug.SetMemoryLimit`, see `Runtime.MemoryLimitMiB`), not the address-space limit below; 0 is the same as unset; a value from 1 to 63 is applied but logs a boot warning, since it leaves the runtime collecting garbage near-continuously and is most likely a MiB/GiB slip |
| `runtime.childUid`, `runtime.childGid` | fixed | `2001`, the `mediachild` account, never something an operator can clear |
| `runtime.childUidCount` | fixed | `4`: each concurrent child leases one uid from 2001–2004, all sharing gid 2001 |
| `libraries[].name`, `.type`, `.path` | `libraries[]` | one entry per root |
| `libraries[].bareSeasonFolders` | `libraries[].bare_season_folders` | `bool?`; written only when true |
| `libraries[].numberingOverrides` | **not offered** | decided not to offer ([#918](https://github.com/juthoff/Media-Player-archive/issues/918)): run the server outside the add-on to use them |

An optional option left unset, or empty, is omitted from the generated file, so the server's own
default applies. A whole-number option is the exception to "empty": the Supervisor writes no value
for it at all, and a 0 it does write is a real setting.

Adding a setting to `internal/config` means working through this list in one change:

1. The schema entry in `config.yaml`, optional (`?`) unless the server cannot start without it, and
   with no `options:` default unless the add-on needs one other than the server's.
2. The line in `options-to-config.jq` that writes it, omitted when unset.
3. A row in `TestAddonSchemaMatchesOptions` and a value in `TestAddonOptionsTranslateToServerConfig`
   (`server/addon_test.go`).
4. A higher `version` in `config.yaml`, or an installed add-on never shows the new option (#764).
5. A row in this table. A setting that stays off the form gets one too, with the reason.

An `allowed_hosts` entry is what a household reaching the add-on by a router-assigned name needs
([ADR 0017](../../docs/decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md)).

**Behind Ingress, trust the Supervisor as a proxy and Core only as a hop.** Every Ingress request
reaches the server from the Supervisor's proxy. The `trusted_proxies` and `trusted_hops` options
are lists of strings, which `options-to-config.jq` writes to `http.trustedProxies` and
`http.trustedHops` when they are not empty.
- `trusted_proxies` defaults to `172.30.32.2`, the Supervisor.
- `trusted_hops` defaults to `172.30.32.1`, Core, whose address the Supervisor appends to the
  header. Under Supervisor 2026.12.0 the header held only the browser's address
  ([#1294](https://github.com/juthoff/Media-Player-archive/issues/1294)), so the entry had nothing to skip
  there; it stays harmless either way.

Core goes only under `trusted_hops`, because `.1` is the bridge gateway that every host-network
process connects from. Any of them could forge the header if it were a trusted peer
([#765](https://github.com/juthoff/Media-Player-archive/issues/765)). An install whose saved options list
`172.30.32.1` under `trusted_proxies` should move it to `trusted_hops`.

Neither list may be the whole `172.30.32.0/23` network, because every other add-on's container has
an address in it and could then forward for any client it liked. `server/addon_test.go` refuses a
default entry with a `/`. If `trusted_proxies` is emptied on the form, the pairing rate limit and the
address a pairing claim is bound to see one address for the whole household
([ADR 0029](../../docs/decisions/0029-attribute-pairing-through-an-explicitly-trusted-proxy.md)).

**The sidebar needs no pairing and keeps no device token**
([#1560](https://github.com/juthoff/Media-Player-archive/issues/1560),
[#1583](https://github.com/juthoff/Media-Player-archive/issues/1583)). The server authorises every device
operation through Ingress by the Home Assistant identity
([ADR 0039](../../docs/decisions/0039-a-home-assistant-user-has-no-device.md)). The web client,
served under the Ingress prefix, asks the server once whether that is so, with one library request
that carries no token. Answered 200, it opens the library without the pairing screen, removes a
`media-player.device-token` an earlier version left in Home Assistant's `localStorage`, and writes
none. If the panel's requests reach the server from any address but the Supervisor's,
`172.30.32.2`, that request answers 401 and the panel pairs like a browser on the LAN port, token
included. The `trusted_proxies` option has no part in that. When nothing of the server's comes back,
as while the add-on restarts, a panel with no token says so and offers to try again rather than to
pair ([#1588](https://github.com/juthoff/Media-Player-archive/issues/1588)). A browser on host port 8080 is never
asked and pairs as before. Not yet checked on the
Pi: the record above predates this change.

Removing the token from the browser does not revoke it. A device that was paired through the
sidebar before this change stays in `listDevices`, and its token, which other panels' scripts could
read while it sat on Home Assistant's origin, still works on host port 8080. Revoke such devices
with `revokeDevice` once the sidebar has been opened with the new version.

**Who is a Home Assistant user is not an option.** `options-to-config.jq` writes
`http.identityProxies` as the Supervisor, `172.30.32.2`, on every start
([ADR 0038](../../docs/decisions/0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md),
[ADR 0040](../../docs/decisions/0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md),
[#1584](https://github.com/juthoff/Media-Player-archive/issues/1584)). Only a request whose connecting peer
is that address has its `X-Remote-User-Id` and `X-Remote-User-Name` believed, and such a user reads
the library without a device token and may approve a pairing without the admin token.
`trusted_proxies` and `trusted_hops` do not count: an entry added to either is read for
`X-Forwarded-For` and names no user, and emptying `trusted_proxies` does not switch the identity
off. An install updated from a version where `trusted_proxies` decided both needs no change to its
options.

**The Ingress `Host` passes the Host check as is.** The Supervisor's proxy reaches the container
under a `Host` that
[ADR 0017](../../docs/decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md) accepts
without an `allowed_hosts` entry, so the add-on sets no default. This was confirmed under a real
Supervisor ([#764](https://github.com/juthoff/Media-Player-archive/issues/764)). Should a later Supervisor
change that, the add-on log names the cause: a `421 misdirected_request` line carries the `Host` to
list under `allowed_hosts`. A `401` on every API request through the sidebar would instead mean the
server no longer believes the identity headers: the Supervisor's address is no longer the
`172.30.32.2` that `options-to-config.jq` fixes as the identity proxy. The panel then shows the
pairing screen.

**Each library root is its own mount.** The library is several independent roots, each declaring its
own type, so each maps to a separate Home Assistant network storage mount and a separate entry in
the options. The scanner never infers movie-versus-series from a path shape because the root already
says — as the default kind of its files, which a file's own embedded MP4 media kind outranks
([ADR 0022](../../docs/decisions/0022-route-titles-by-their-embedded-media-kind.md)).

**Mount the library read-only.** The server indexes and serves; it has no reason to write to the NAS,
and the mount is the cheapest place to guarantee that.

**`options.json` is a credential file.** It is gitignored twice over, denied to `Read` by
`.claude/settings.json`, and refused by `.claude/hooks/guard-local-only-staging.sh`. Do not copy its
contents into an issue, a log or a commit message. It is not the only credential under `/data`; see
the next paragraph.

**A backup of `/data` holds the stream-signing key.** `/data` is the server's data directory, and the
Supervisor puts all of it into every Home Assistant backup by default: `options.json`, the SQLite
index, the thumbnail cache, and `stream-signing.key`, the key the server generates on first start and
keeps (mode `0600`). Whoever has a copy of that backup — a download, an off-site copy, a backup
shared for support — holds a working credential: with it they can sign stream URLs for any file in
the library. Treat a backup the way `options.json` is treated. Restoring an old backup also
silently brings back the key it was taken with. Configuring the key through an add-on option
instead of letting the server generate it changes nothing here, because the option lands in
`options.json`, which is in `/data` too.

The manifest can leave the file out with `backup_exclude: ["stream-signing.key"]`, but that is a
trade-off, not a free fix. Image ids are derived from the signing key
([ADR 0010](../../docs/decisions/0010-image-ids-are-the-capability.md)), and each cached frame is
named by its id ([ADR 0012](../../docs/decisions/0012-keep-the-image-id-as-the-cache-filename.md)).
A restore without the key therefore starts with a fresh key, finds none of the restored frames under
their new names, and re-extracts the whole library with `ffmpeg` on the next scan. Whoever writes
`config.yaml` makes this choice explicitly and records it here.

**The choice: backups keep the key.** `config.yaml` has no `backup_exclude`. A restore keeps every
image id and every cached frame, at the price of every backup being a credential, as described
above. Either way, the key is rotated by deleting the file and restarting the add-on, which
invalidates every stream URL already issued.

## Not covered here

How the binary is produced and why it is static is in [`../README.md`](../README.md) and
[`../../server/README.md`](../../server/README.md). The configuration model — why there are several
roots rather than one — is in the root [`README.md`](../../README.md#configuration).
