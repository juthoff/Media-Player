#!/bin/sh
# Entry point of the add-on container: turns the Supervisor's /data/options.json into the server's
# configuration file, then replaces this shell with the server so it receives SIGTERM directly.
#
# The generated file holds the admin token, so it is written under umask 077 (mode 0600) and handed
# over by path in MEDIAPLAYER_CONFIG, never as an argument or a token variable a process listing or
# a child's environment could show.
set -eu
umask 077

# A file left by an earlier start of the same container keeps its old mode through `>`; start fresh
# so the umask above is what decides it. Noclobber (set -C) makes the redirect create the file
# exclusively, so anything that reappears at the path after the rm, a symlink included, fails the
# start instead of being written through.
rm -f /tmp/mediaserver.yaml
set -C
jq -f /usr/share/mediaserver/options-to-config.jq /data/options.json > /tmp/mediaserver.yaml

export MEDIAPLAYER_CONFIG=/tmp/mediaserver.yaml
exec /usr/bin/mediaserver
