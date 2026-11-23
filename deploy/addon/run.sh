#!/bin/sh
# Entry point of the add-on container: turns the Supervisor's /data/options.json into the server's
# configuration file, then replaces this shell with the server so it receives SIGTERM directly.
#
# The generated file holds the admin token, so it is written under umask 077 (mode 0600) and handed
# over by path in MEDIAPLAYER_CONFIG, never as an argument or a token variable a process listing or
# a child's environment could show.
set -eu
umask 077

# The server finds ffprobe and ffmpeg with a PATH lookup, and this script finds jq and rm the same
# way, so the PATH is set here rather than inherited from the base image or s6 (#345). Both
# directories are root-owned in the image, so nothing running as mediachild can place a binary the
# lookup would find first. Debian's ffmpeg, ffprobe and jq all install to /usr/bin.
export PATH=/usr/bin:/bin

# A file left by an earlier start of the same container keeps its old mode through `>`; start fresh
# so the umask above is what decides it. Noclobber (set -C) makes the redirect create the file
# exclusively, so anything that reappears at the path after the rm, a symlink included, fails the
# start instead of being written through.
rm -f /tmp/mediaserver.yaml
set -C
jq -f /usr/share/mediaserver/options-to-config.jq /data/options.json > /tmp/mediaserver.yaml

export MEDIAPLAYER_CONFIG=/tmp/mediaserver.yaml
exec /usr/bin/mediaserver
