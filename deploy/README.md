# Deployment

How a build reaches the Raspberry Pi. One target that matters — a Home Assistant add-on — and a
local-development convenience that is not how the thing actually runs.

## What's in here

| Path | |
|---|---|
| [`addon/`](addon/README.md) | The Home Assistant add-on: `config.yaml` and a Dockerfile. This is the real deployment. Image and manifest built (`make addon-image`); reaches a Supervisor as a local add-on over scp (`make addon-push`), built from the flat folder `make addon-context` assembles; no registry image. |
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
export MEDIAPLAYER_LIBRARY=/path/to/movies     # required; compose refuses to start without it
export MEDIAPLAYER_ADMIN_TOKEN=$(openssl rand -base64 32)   # passed through; generated, so not in shell history
docker compose -f deploy/docker-compose.yml up --build
```

| Mount | Container path | |
|---|---|---|
| `$MEDIAPLAYER_LIBRARY` | `/media/library` | Read-only, as the NAS share is on the Pi. |
| `mediaserver.compose.yaml` | `/config/mediaserver.yaml` | Read-only; `MEDIAPLAYER_CONFIG` points at it. It declares one `movie` root at `/media/library`. Another root is a line there and a volume in `docker-compose.yml`, added together. |
| named volume `mediaplayer-data` | `/data` | The index, the thumbnails and the generated signing key. `docker compose -f deploy/docker-compose.yml down -v` deletes it. |

The server is published on `127.0.0.1:8080` only, because a bare `8080:8080` publishes on every
interface of the laptop, past its host firewall. To reach it from a phone on a LAN you trust, drop
the `127.0.0.1:` from the `ports` entry. It does not scan at startup: start one with the admin
token, then poll the status:

```
curl -X POST -H "Authorization: Bearer $MEDIAPLAYER_ADMIN_TOKEN" \
  -H "Content-Type: application/json" -d '{}' http://localhost:8080/api/v1/admin/scan
curl -H "Authorization: Bearer $MEDIAPLAYER_ADMIN_TOKEN" http://localhost:8080/api/v1/admin/scan/status
```

**The library must be readable by uid 2001.** The server runs as root so that it can run every
`ffprobe` and `ffmpeg` child as the image's `mediachild` account, uid 2001
([ADR 0033](../docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md)). A folder only
your own account can read is walked but cannot be probed. `chmod -R o+rX` on the folder is enough
on a laptop. Do not add a `user:` to the service to work around it: a server that is not root cannot
switch its children's uid at all.

`server/compose_test.go` pins the compose file and checks that the configuration it mounts loads
and names only paths under the library mount.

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
