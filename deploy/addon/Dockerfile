# The Home Assistant add-on image: the HA Debian base, Debian's own ffmpeg, and the server binary
# `make build-linux-arm64` already produced. Built from the repository root so the COPY can reach
# bin/ (`make addon-image`). Why this base and this ffmpeg build: README.md, "The ffmpeg build".
FROM ghcr.io/home-assistant/aarch64-base-debian:bookworm

# ffmpeg is the only runtime dependency the server has; jq translates the add-on options for run.sh.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg jq \
    && rm -rf /var/lib/apt/lists/*

# Refuse to build an image whose ffmpeg lacks what the server relies on: the cc_dec decoder that
# turns EIA-608 captions into WebVTT (ADR 0028, #677), and the lavfi input the startup self-checks
# synthesise their test frame with.
RUN ffmpeg -hide_banner -decoders | grep -q -w cc_dec \
    && ffmpeg -hide_banner -formats | grep -q -w lavfi

# Mode 0755 and nothing more: the memlimit trampoline execs whatever path it is given, so the binary
# must never carry a setuid or setgid bit (#219).
COPY --chmod=0755 bin/mediaserver-linux-arm64 /usr/bin/mediaserver
COPY --chmod=0755 deploy/addon/run.sh /run.sh
COPY --chmod=0644 deploy/addon/options-to-config.jq /usr/share/mediaserver/options-to-config.jq

CMD ["/run.sh"]
