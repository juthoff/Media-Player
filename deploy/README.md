# Deployment

How a build reaches the Raspberry Pi. One target that matters — a Home Assistant add-on — and a
local-development convenience that is not how the thing actually runs.

## What's in here

| Path | |
|---|---|
| [`addon/`](addon/README.md) | The Home Assistant add-on: `config.yaml` and a Dockerfile. This is the real deployment. Image and manifest built (`make addon-image`); reaches a Supervisor as a local add-on over scp (`make addon-push`), built from the flat folder `make addon-context` assembles; no registry image. |
| [`image/`](image/README.md) | The development image: the same server and ffmpeg for `linux/arm64` and `linux/amd64`, built with `make image`, so it runs on a laptop. Not a deployment. |
| `docker-compose.yml` | Local development only. **Not written yet.** |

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
