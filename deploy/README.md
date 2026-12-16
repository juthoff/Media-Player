# Deployment

How a build reaches the Raspberry Pi. One target that matters — a Home Assistant add-on — and a
local-development convenience that is not how the thing actually runs.

## What's in here

| Path | |
|---|---|
| [`addon/`](addon/README.md) | The Home Assistant add-on: `config.yaml` and a Dockerfile. This is the real deployment. Image and manifest built (`make addon-image`); reaches a Supervisor as a local add-on over scp (`make addon-push`), built from the flat folder `make addon-context` assembles; no registry image. `make addon-push-measure` copies the memory-ceiling harness there to run on the Pi. |
| [`image/`](image/README.md) | The development image: the same server and ffmpeg for `linux/arm64` and `linux/amd64`, built with `make image`, so it runs on a laptop. Not a deployment. |
| `docker-compose.yml` | Local development only: the development image started against one folder on this machine. See [Local development with compose](#local-development-with-compose). |
| `mediaserver.compose.yaml` | The configuration compose mounts at `/config/mediaserver.yaml`: the library root, which only a file can name. |

## How it works

```
make build-linux-arm64        # GOOS=linux GOARCH=arm64, CGO_ENABLED=0
  └─ depends on build-web     # so the binary embeds the current UI, never a stale one
        │
        ▼
bin/mediaserver-linux-arm64 ──► deploy/addon Dockerfile ──► add-on image ──► HA Supervisor on the Pi
```

One artifact. The PWA is embedded into the binary with `go:embed`, so there is no separate web
container, no reverse proxy and no static file mount to keep in step.

The binary is static because `CGO_ENABLED=0` is forced for every Go invocation and SQLite goes
through `modernc.org/sqlite`
([ADR 0003](../docs/decisions/0003-write-the-server-in-go.md)). That is what makes the image a
single `COPY` rather than a cross-toolchain build.

### Local development with compose

`docker-compose.yml` runs the [development image](image/README.md) against a folder on this
machine. Compose builds only this machine's platform, from the build context `make image-context`
assembles, so run that first and again whenever the server changes:

```
make image-context
export MEDIAPLAYER_LIBRARY=/path/to/movies
export MEDIAPLAYER_ADMIN_TOKEN=$(openssl rand -base64 32)
docker compose -f deploy/docker-compose.yml up --build
```

`MEDIAPLAYER_LIBRARY` is required; compose refuses to start without it. `MEDIAPLAYER_ADMIN_TOKEN`
is passed through to the server, and generated rather than typed so it never lands in shell
history. The lines carry no trailing comments because an interactive zsh does not treat `#` as
one and would run the words after it.

| Mount | Container path | |
|---|---|---|
| `$MEDIAPLAYER_LIBRARY` | `/media/library` | Read-only, as the NAS share is on the Pi. |
| `mediaserver.compose.yaml` | `/config/mediaserver.yaml` | Read-only; `MEDIAPLAYER_CONFIG` points at it. It declares one `movie` root at `/media/library`. Another root is a line there and a volume in `docker-compose.yml`, added together. |
| named volume `mediaplayer-data` | `/data` | The index, the thumbnails and the generated signing key. `docker compose -f deploy/docker-compose.yml down -v` deletes it. |

The server is published on `127.0.0.1:8080` only, because a bare `8080:8080` publishes on every
interface of the laptop, past its host firewall. To reach it from a phone on a LAN you trust, drop
the `127.0.0.1:` from the `ports` entry. It scans the library once at startup, because
`mediaserver.compose.yaml` sets `scan.onStartup` (#899). A file added later shows up after the
nightly rescan at `03:00` (`scan.schedule`, #44), or at once after a manual rescan, which the
[walkthrough below](#playing-a-title-from-a-browser) shows. `scan.onStartup` is off in the server's
defaults and not offered by the add-on, where every Supervisor restart would re-walk the NAS.

**The library must be readable by uid 2001.** The server runs as root so that it can run every
`ffprobe` and `ffmpeg` child as the image's `mediachild` account, uid 2001
([ADR 0033](../docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md)). A folder only
your own account can read is neither probed nor, without `DAC_OVERRIDE` (below), walked.
`chmod -R o+rX` on the folder is enough on a laptop. Do not add a `user:` to the service to work
around it: a server that is not root cannot switch its children's uid at all.

**Root, with three capabilities.** The service drops every capability and adds back only `SETUID`
and `SETGID`, which switch each child to uid 2001, and `KILL`, which lets the server end that
child's process group, owned by another uid (#779). It also sets `no-new-privileges` (#897).
Without `DAC_OVERRIDE` the server reads only what a file's mode lets it, and that includes the
bind-mounted `mediaserver.compose.yaml`: a checkout made under a `077` umask leaves it `0600` and
the server cannot load it. `chmod` is the remedy for both, never another capability.

`server/compose_test.go` pins the compose file and checks that the configuration it mounts loads
and names only paths under the library mount.

### Playing a title from a browser

From a mounted file to a picture in a browser, against the container compose started (#891). The
web client has no pairing screen or library page yet, so two steps happen by hand: the device token
goes into the browser's storage from the developer console, and the title is opened by its id.

1. **Put a playable file in the library.** The client only direct-plays, so use H.264 with AAC in
   an MP4 (or anything else the browser plays natively); a file it cannot play is refused when its
   stream URL is asked for, never transcoded. Make the folder readable by uid 2001 (see above), then
   `docker compose -f deploy/docker-compose.yml up --build`.
2. **Poll the startup scan until `state` is `completed`.** `filesAdded` counts the file; a file
   named in `report.unmatched` was walked but not recognised as a title. A file put in the library
   after the container started needs a rescan: run the `POST` first, then poll again.

   ```
   printf 'Authorization: Bearer %s\n' "$MEDIAPLAYER_ADMIN_TOKEN" | curl -H @- \
     http://localhost:8080/api/v1/admin/scan/status
   printf 'Authorization: Bearer %s\n' "$MEDIAPLAYER_ADMIN_TOKEN" | curl -X POST -H @- \
     -H "Content-Type: application/json" -d '{}' http://localhost:8080/api/v1/admin/scan
   ```

   The header goes in on stdin (`-H @-`) rather than as an argument because a process's
   arguments are visible to every local user through `ps`; `printf` is a shell builtin, so the
   token is never an argument to anything.
3. **Pair the browser.** Issue an already-approved pairing with the admin token, then claim its
   `deviceCode` within its `expiresAt` (minutes). The claim answers with `token` exactly once; a
   second claim, an expired code or a mistyped one all answer `404`.

   ```
   printf 'Authorization: Bearer %s\n' "$MEDIAPLAYER_ADMIN_TOKEN" | curl -X POST -H @- \
     -H "Content-Type: application/json" -d '{"deviceName": "Laptop browser"}' \
     http://localhost:8080/api/v1/admin/pairing
   read -rs DEVICE_CODE
   printf '{"deviceCode": "%s"}' "$DEVICE_CODE" | curl -X POST \
     -H "Content-Type: application/json" -d @- http://localhost:8080/api/v1/pairing/claim
   read -rs DEVICE_TOKEN
   ```

   Each `read` waits for a paste: the first takes the `deviceCode` from the issue answer, the
   second the `token` the claim answered with. Nothing is echoed. There are no trailing comments
   on those lines because an interactive zsh, macOS's default, does not treat `#` as a comment
   and would run them as arguments.

   The `deviceCode` is a bearer credential until it is claimed, and the token after it; neither
   belongs in a URL, a log or shell history, which is why both are pasted into `read -s` rather
   than typed into a command.
4. **Find the title's id**, and optionally check that the server will stream it: a `200` from
   `stream-url` means it is direct-playable, a `409` carries the reason it is not.

   ```
   printf 'Authorization: Bearer %s\n' "$DEVICE_TOKEN" | curl -H @- http://localhost:8080/api/v1/movies
   printf 'Authorization: Bearer %s\n' "$DEVICE_TOKEN" | curl -H @- \
     http://localhost:8080/api/v1/items/movie/<id>/stream-url
   ```
5. **Play it.** Open `http://localhost:8080/`, store the token from the developer console, then
   open `http://localhost:8080/#/play/movie/<id>` and reload the page. The app reads the token
   once, when it loads, so without the reload it stays on the pairing screen:

   ```
   localStorage.setItem("media-player.device-token", prompt("Device token"))
   ```

   The token is pasted into the prompt, not into the line itself, so it stays out of the
   console's saved history.

   The page asks for a stream URL with that token and hands it to a `<video>` element, which
   range-requests the file from `/stream/…`. A `401` on the page means the token was not stored
   under that key; revoking the device (`DELETE /api/v1/admin/devices/<id>`) or `down -v` ends it.

`make test-playback` runs the same steps without a person (#902). It starts this compose file under
its own project name with a generated clip and a fresh admin token, and has headless Google Chrome
play the clip ([`tools/README.md`](../tools/README.md#how-playback-checksh-works),
[`web/e2e/README.md`](../web/e2e/README.md)). CI's `playback` job runs it on every push. Stop your
own compose run first, since both publish `127.0.0.1:8080`.

`server/deploy_walkthrough_test.go` checks this walkthrough against its sources: every call is an
operation in the contract, in the order above, the storage key is the web client's
`DEVICE_TOKEN_KEY`, and the play URL is a route the client parses. It reads the fenced curl lines,
so keep `-X METHOD` as two words, URLs on `http://localhost:8080`, ids as `<id>`, every credential
piped in through `-H @-` rather than passed as an `Authorization` argument, and no heading above
`####` inside this section.

## Design

**The add-on is the only sanctioned mechanism.** HAOS does not permit arbitrary containers —
running a third-party one marks the system unsupported — so the add-on API is the way in
([ADR 0002](../docs/decisions/0002-run-as-a-home-assistant-add-on.md)). Nothing here runs on the NAS
either; the DS223j is a j-series with 1 GB of RAM and no Container Manager, and it stays a plain file
store ([ADR 0001](../docs/decisions/0001-server-does-not-run-on-the-nas.md)).

**Library roots map one-to-one onto Home Assistant network storage mounts.** The library is not one
root with `Movies/` and `Series/` inside it; it is several independent roots in different locations,
each declaring its own type. Each one is a separate HA mount and a separate config line. Adding a
location is configuration, never a code change — see the root
[`README.md`](../README.md#configuration).

**`options.json` never enters the repository.** The add-on's resolved options hold the SMB
credentials for the NAS mount. `.gitignore` covers it with two patterns (`**/addon/options.json` and
`deploy/addon/**/options.json` — the canonical path and a per-environment copy beside it), the `Read`
deny list in `.claude/settings.json` blocks reading it, and
`.claude/hooks/guard-local-only-staging.sh` denies staging it. Those three lists have to be kept in
step: a path only one of them knows about is a path that can be committed.

**Compose is for a laptop, not for the Pi.** Nothing about the add-on's behaviour — its options
schema, its mounts, its supervisor integration — is exercised by compose. Treat a green compose run
as evidence about the server, not about the deployment.

## Not covered here

What goes into the add-on package and how HA reads it is in [`addon/README.md`](addon/README.md).
The binary itself, and the constraints that shape it, are in
[`../server/README.md`](../server/README.md).
