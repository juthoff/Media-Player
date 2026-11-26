#!/usr/bin/env bash
#
# Plays a title from the development container in a headless browser (#902):
# the scripted form of deploy/README.md's "Playing a title from a browser"
# walkthrough, which #891 checked by hand.
#
# Invoked by `make test-playback`, which first assembles bin/image through
# image-context, and by CI's `playback` job. Not part of `make test`: it needs
# Docker, Docker Compose v2 and an installed Google Chrome (web/e2e/README.md
# says why Chrome and not Playwright's bundled Chromium).
#
# The steps:
#   1. build the development image for this machine's platform through compose;
#   2. generate a ten-second H.264/AAC clip with that image's own ffmpeg, so the
#      host needs none, into a library folder under bin/;
#   3. start the container with a fresh admin token; scan.onStartup in
#      deploy/mediaserver.compose.yaml indexes the clip as it comes up;
#   4. run web/e2e/playback.e2e.ts, which waits for the scan, pairs, and asserts
#      that the clip's <video> element plays;
#   5. on any exit, print the server's log if something failed, then remove the
#      container and its volume.
#
# Compose runs under its own project name, mediaplayer-playback, so `down -v`
# never touches the `mediaplayer` project and volume a developer runs by hand.
# It does publish the same 127.0.0.1:8080, so that one must not be running.
#
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# The library compose mounts read-only at /media/library. Recreated on every
# run so a clip from an earlier one cannot stand in for this run's. 0755: the
# server walks it as root without DAC_OVERRIDE, and probes it as uid 2001.
library="$PWD/bin/playback-library"
rm -rf "$library"
mkdir -p -m 0755 "$library"

# Generated, never written down, and passed to compose and the test only
# through the environment. Assigned before it is exported, so a failing openssl
# stops the script under set -e instead of exporting an empty token.
MEDIAPLAYER_ADMIN_TOKEN="$(openssl rand -base64 32)"
export MEDIAPLAYER_ADMIN_TOKEN
# In GitHub Actions, have the runner redact the token from the job log should
# anything below ever print it, the failure-path compose log included.
if [ -n "${GITHUB_ACTIONS:-}" ]; then
  echo "::add-mask::$MEDIAPLAYER_ADMIN_TOKEN"
fi
# Exported for the whole script, not passed to up alone: the compose file's ${MEDIAPLAYER_LIBRARY:?}
# is interpolated by every subcommand, so the EXIT trap's logs and down -v need it too.
export MEDIAPLAYER_LIBRARY="$library"
export MEDIAPLAYER_URL="http://127.0.0.1:8080"

# $? is the script's exit status at the moment the trap fires, so the log is
# printed only for a failed run. Single-quoted so it is read then, not now.
trap 'if [ "$?" -ne 0 ]; then docker compose -p mediaplayer-playback -f deploy/docker-compose.yml logs --no-color || true; fi; docker compose -p mediaplayer-playback -f deploy/docker-compose.yml down -v' EXIT

docker compose -p mediaplayer-playback -f deploy/docker-compose.yml build

# The clip: a test pattern and a tone, H.264 yuv420p with AAC in an MP4 with
# its moov atom first, which is what the server direct-plays. The name parses
# as the movie "Playback Check" (2026), the title the test looks for. Written
# as the invoking user so cleanup never needs root, with no network: the
# lavfi sources are generated in-process and nothing is fetched.
# mediaplayer:dev is the image: tag deploy/docker-compose.yml gives the build above; the two move together.
docker run --rm --network none --user "$(id -u):$(id -g)" --entrypoint ffmpeg \
  -v "$library:/out" mediaplayer:dev \
  -hide_banner -loglevel error \
  -f lavfi -i testsrc2=size=320x240:rate=25 \
  -f lavfi -i sine=frequency=440:sample_rate=48000 \
  -t 10 -c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +faststart \
  "/out/Playback Check (2026).mp4"
# ffmpeg created it under the container's umask, not the caller's, and the
# image or daemon could make that restrictive (077), which would leave it
# unreadable to the server's uid 2001; the mode is pinned instead.
chmod 0644 "$library/Playback Check (2026).mp4"

docker compose -p mediaplayer-playback -f deploy/docker-compose.yml up -d

npm -w web run test:playback
