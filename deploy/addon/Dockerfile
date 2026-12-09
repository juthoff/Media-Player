# The Home Assistant add-on image: the HA Debian base, Debian's own ffmpeg, and the server binary
# `make build-linux-arm64` already produced. The build context is the add-on folder itself, flat:
# `make addon-context` assembles it in bin/addon/ from this directory plus the binary, and that is
# the folder both `make addon-image` and the Supervisor build (README.md, "The build context is the
# add-on folder"). COPY --chmod needs BuildKit. Why this base and this ffmpeg build: README.md,
# "The ffmpeg build". The base is pinned by digest, the tag kept only for the reader, because the
# memory limits were measured against this exact image (#716); bumping it means measuring again.
FROM ghcr.io/home-assistant/base-debian:trixie@sha256:a7e1db1748f4b3c2d5c01d680f5f85ab32bfd3a0d320d1a9647e6a74e049ed9e

# ffmpeg is the only runtime dependency the server has; jq translates the add-on options for run.sh.
# ffmpeg floats within trixie's 7.1 on purpose: Debian drops a superseded version from the archive,
# so an exact `ffmpeg=<version>` would stop the build at the next security update (#716).
RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg jq \
    && rm -rf /var/lib/apt/lists/*

# Refuse to build an image whose ffmpeg lacks what the server relies on: the cc_dec decoder that
# turns EIA-608 captions into WebVTT (ADR 0028, #677), and the lavfi input the startup self-checks
# synthesise their test frame with. No `grep -q`: it exits on the first match, ffmpeg then dies of
# SIGPIPE (141), and the base image's `bash -o pipefail` fails the step although the match was found.
RUN ffmpeg -hide_banner -decoders | grep -w cc_dec > /dev/null \
    && ffmpeg -hide_banner -formats | grep -w lavfi > /dev/null

# The unprivileged account every ffprobe and ffmpeg child runs as; the server itself stays root and
# switches each child to it (#717, ADR 0033). A fixed id, because the server is told the number
# (options-to-config.jq), not the name. No home and no shell: nothing ever logs in as it.
RUN groupadd --system --gid 2001 mediachild \
    && useradd --system --uid 2001 --gid 2001 --no-create-home --shell /usr/sbin/nologin mediachild

# No file in the image keeps a setuid or setgid bit. The memlimit trampoline sets no_new_privs on
# every child it starts (#959), but a child started without it (a degraded trampoline) has no such
# bit, so an exploited ffprobe could exec the base's setuid-root su, mount or passwd, and a bug in
# any of them would be a path back to root (#778). The server runs as root and needs none of them.
# The second find prints any file that kept a bit and fails the build through `-exec false`, which
# also fails on a find error, where `! find | grep .` under pipefail would pass. This stays the last
# RUN so no later install brings a bit back.
RUN find / -xdev -type f -perm /6000 -exec chmod a-s {} + \
    && find / -xdev -type f -perm /6000 -print -exec false {} +

# Mode 0755 and nothing more: the memlimit trampoline execs whatever path it is given, so the binary
# must never carry a setuid or setgid bit (#219).
COPY --chmod=0755 mediaserver-linux-arm64 /usr/bin/mediaserver
COPY --chmod=0755 run.sh /run.sh
COPY --chmod=0644 options-to-config.jq /usr/share/mediaserver/options-to-config.jq

# Links the package ghcr.io creates on the first publish to this repository (#776).
LABEL org.opencontainers.image.source="https://github.com/juthoff/Media-Player"

CMD ["/run.sh"]
