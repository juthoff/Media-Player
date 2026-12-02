# The development image: Debian bookworm, Debian's own ffmpeg, and the static server binary for
# whichever platform BuildKit is building, linux/arm64 or linux/amd64 (#14). It is not the
# deployment; the Home Assistant add-on in ../addon is (README.md, "Why a second image"). The build
# context is the flat folder `make image-context` assembles in bin/image/ from this file plus both
# cross-compiled binaries. COPY --chmod needs BuildKit, and a two-platform build needs buildx. The
# base is pinned by digest so a rebuild of the same commit gets the same image.
FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

# BuildKit sets TARGETARCH per platform (arm64, amd64); it picks the binary below. Declared without
# a default so a build outside BuildKit fails at the COPY instead of shipping the wrong architecture.
ARG TARGETARCH

# ffmpeg is the only runtime dependency the server has. It floats within bookworm's 5.1, the same
# release the add-on ships, for the add-on's reason: Debian drops a superseded version from the
# archive, so an exact pin would stop the build at the next security update (#716).
RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/*

# Refuse an ffmpeg that lacks the cc_dec decoder (EIA-608 captions to WebVTT, ADR 0028) or the lavfi
# input the startup self-checks synthesise their frame with. No `grep -q`, for the add-on's reason:
# it exits on the first match and ffmpeg then dies of SIGPIPE.
RUN ffmpeg -hide_banner -decoders | grep -w cc_dec > /dev/null \
    && ffmpeg -hide_banner -formats | grep -w lavfi > /dev/null

# The unprivileged account ffprobe and ffmpeg children run as, the same fixed id the add-on uses
# (#717, ADR 0033). The ENV below hands the server that id, as the add-on's options-to-config.jq
# does, so a decoder exploit in a crafted library file does not run as root.
RUN groupadd --system --gid 2001 mediachild \
    && useradd --system --uid 2001 --gid 2001 --no-create-home --shell /usr/sbin/nologin mediachild

# Mode 0755 and nothing more: the memlimit trampoline execs whatever path it is given, so the binary
# must never carry a setuid or setgid bit (#219).
COPY --chmod=0755 mediaserver-linux-${TARGETARCH} /usr/bin/mediaserver

# The index, thumbnails and signing key live in /data; mount a volume there to keep them across
# containers. The listen address matches EXPOSE.
ENV MEDIAPLAYER_DATA_DIR=/data
ENV MEDIAPLAYER_HTTP_ADDR=:8080
# The mediachild account above, and the range of uids the children lease from, as on the Pi
# (#1111, #1160): 2001-2004, all sharing gid 2001, so two children running at once never share a
# uid. Only 2001 has an account; setuid needs none for the rest. A mounted library must be readable
# by every uid of the range, which in practice means through its group or other bits.
ENV MEDIAPLAYER_RUNTIME_CHILD_UID=2001
ENV MEDIAPLAYER_RUNTIME_CHILD_GID=2001
ENV MEDIAPLAYER_RUNTIME_CHILD_UID_COUNT=4
EXPOSE 8080

CMD ["/usr/bin/mediaserver"]
