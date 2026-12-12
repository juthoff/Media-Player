# Development image

A container image of the server for `linux/arm64` and `linux/amd64`, so it runs on a laptop or
any Linux box with Docker, whatever the CPU. It is for development and for trying the server out.
It is **not** how the server is deployed; that is the Home Assistant add-on in
[`../addon/`](../addon/README.md).

## What's in here

| Path | |
|---|---|
| `Dockerfile` | Debian trixie-slim (pinned by digest), Debian's `ffmpeg`, the `mediachild` account, and the server binary for the platform being built. |

## How it works

```
make image
  └─ image-context             # bin/image/ = Dockerfile + both binaries, rebuilt from scratch
       ├─ build-linux-arm64    # GOOS=linux GOARCH=arm64, CGO_ENABLED=0
       └─ build-linux-amd64    # GOOS=linux GOARCH=amd64, CGO_ENABLED=0
            (both depend on build-web, so the binaries embed the current UI)
  └─ docker buildx build --platform linux/arm64,linux/amd64 bin/image
```

BuildKit sets `TARGETARCH` for each platform, and the Dockerfile copies
`mediaserver-linux-${TARGETARCH}` to `/usr/bin/mediaserver`. The Go build never runs inside the
image. Both binaries are static, so cross-compiling on the host is enough.

A two-platform build needs a buildx builder with the `docker-container` driver
(`docker buildx create --use` once), and the foreign platform's `RUN` steps need QEMU binfmt
emulation. Docker Desktop ships it; on Linux, install `qemu-user-static` or run
`tonistiigi/binfmt`. A multi-platform result stays in the build cache, because buildx cannot load
one into the classic image store. To start a container, build only your own platform and load it:

```
make image-context
docker buildx build --platform linux/amd64 --load -t mediaplayer:dev bin/image   # or linux/arm64
```

### Running it

The image sets `MEDIAPLAYER_DATA_DIR=/data`, `MEDIAPLAYER_HTTP_ADDR=:8080`, and
`MEDIAPLAYER_RUNTIME_CHILD_UID`/`_GID=2001` and `MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT=4`, so
`ffprobe` and `ffmpeg` run as `mediachild` the way they do in the add-on, each concurrent child
leasing its own uid from 2001–2004 and sharing gid 2001 (#1160). Only 2001 has an account in the
image; `setuid` needs none for the others. A mounted library must therefore be readable by every uid
of that range, through its group or other bits: the owner bits of one uid cover only that uid. Everything else
comes from `MEDIAPLAYER_*` variables (root [`README.md`](../../README.md#configuration)) or from a
mounted configuration file. The library roots can only be given in the file:

```yaml
# mediaserver.yaml
libraries:
  - {name: Movies, type: movie, path: /media/movies}
```

```
docker run --rm -p 127.0.0.1:8080:8080 \
  -v mediaplayer-data:/data \
  -v /path/to/movies:/media/movies:ro \
  -v ./mediaserver.yaml:/config/mediaserver.yaml:ro \
  -e MEDIAPLAYER_CONFIG=/config/mediaserver.yaml \
  -e MEDIAPLAYER_ADMIN_TOKEN \
  mediaplayer:dev
```

The port is published on `127.0.0.1` only, as compose publishes it; a bare `-p 8080:8080` would
expose the admin and pairing routes on every interface. From there, scanning, pairing a browser
and playing a title are the steps in [`../README.md`](../README.md#playing-a-title-from-a-browser),
which compose runs the same way.

## Design

**Why a second image.** The add-on's base is Home Assistant's aarch64 Debian image, pinned by
digest because the add-on's memory limits were measured against exactly that image
([#716](https://github.com/juthoff/Media-Player-archive/issues/716)). Making the add-on multi-arch would
ship it on a platform nobody measured, and the add-on only ever runs on the Pi
([ADR 0002](../../docs/decisions/0002-run-as-a-home-assistant-add-on.md)). This image leaves the
add-on untouched and puts the second architecture somewhere it cannot affect the deployment.

**Same Debian release, same ffmpeg.** trixie is the release under the add-on's base, so both
images run `ffmpeg` 7.1 ([#1434](https://github.com/juthoff/Media-Player-archive/issues/1434)). A behaviour seen in a container on a laptop is then the behaviour the Pi
will show. `ffmpeg` floats within that release for the add-on's reason: Debian drops superseded
versions from the archive, so an exact pin breaks the build at the next security update. The build
refuses an `ffmpeg` without `cc_dec` or `lavfi`
([ADR 0028](../../docs/decisions/0028-convert-eia-608-closed-captions-to-webvtt.md)).

**Pinned by digest, not measured.** The digest makes a rebuild of the same commit reproducible.
Unlike the add-on's, no memory limit depends on it, so bumping it needs no re-measurement.
Dependabot proposes that bump every Monday in a pull request of its own
([`.github/dependabot.yml`](../../.github/dependabot.yml), #941), which `server/image_test.go` keeps
green because it accepts any digest.

**What it does not prove.** No add-on mechanics run here: no Supervisor, no `options.json`, no
`run.sh`, no Ingress. As with compose ([`../README.md`](../README.md)), a green run is evidence
about the server, not about the deployment.

**Media children are unprivileged by default.** The server stays root so it can switch each
`ffprobe` and `ffmpeg` child to `mediachild`, which then cannot read the signing key in `/data`
([ADR 0033](../../docs/decisions/0033-run-media-children-as-an-unprivileged-uid.md)). The add-on
gets that id from `options-to-config.jq`; this image gets it from `ENV`, so a container started
with no configuration at all is no weaker than the add-on.

`server/image_test.go` pins the Dockerfile and the Makefile targets above, and CI's `image` job
builds both platforms on every push.
