#!/bin/sh
# Copies the add-on onto a Home Assistant host as a local add-on, so the Supervisor builds and
# installs it from /addons/mediaplayer. Run from the repository root, usually as
# `make addon-push HOST=root@homeassistant.local`.
#
# The Supervisor uses the add-on folder as the Docker build context. `make addon-context` assembles
# exactly that folder, flat, in bin/addon/, so it is copied to the host as it is.
#
# All ssh and scp calls share one multiplexed connection, so a password is asked for once (or not
# at all with a key). scp runs with -O, the legacy protocol, because the SSH add-on may not offer
# the SFTP subsystem that macOS scp otherwise needs.
#
# With --measure first (`make addon-push-measure HOST=…`) it copies the media package's test binary
# instead, for the memory-ceiling harness to run on the Pi itself (#742). It goes to a sibling
# folder with no config.yaml, which the Supervisor does not take for an add-on, and the add-on's own
# folder is left alone. deploy/addon/README.md, "The ffmpeg build", has the commands that run it.
#
# With --release first (`make addon-push-release HOST=…`) it is a release install (#956): it builds
# nothing and copies deploy/addon/config.yaml as it is, `image:` line included, so the Supervisor
# pulls the published image. It then removes the build inputs an earlier development push left in
# the add-on folder, which the Supervisor would otherwise ignore as stale. The manifest is copied
# before anything is removed, so a failed copy never leaves the folder without one.
#
# At most one flag is accepted, and only as the first argument.
set -eu

usage() {
  echo "usage: deploy/addon/push.sh [--measure | --release] [user@]host [port]   (e.g. root@homeassistant.local)" >&2
  exit 2
}

measure=false
release=false
case "${1:-}" in
  --measure) measure=true; shift ;;
  --release) release=true; shift ;;
esac
if [ $# -lt 1 ] || [ $# -gt 2 ]; then
  usage
fi
# The only reject for an unknown or second flag (the case above leaves it in $1) and for a host
# ssh would parse as an option (-oProxyCommand=…). It must follow the count check: under set -u an
# unset $1 would abort before usage is printed.
case "$1" in
  -*) usage ;;
esac
host=$1
port=${2:-22}
dest=/addons/mediaplayer

if [ ! -f deploy/addon/config.yaml ]; then
  echo "push.sh: run from the repository root (deploy/addon/config.yaml not found)" >&2
  exit 1
fi

# Build before connecting, so a failed build never asks for a password.
if $measure; then
  dest=/addons/mediaplayer-measure
  mkdir -p bin/addon-measure
  env GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server test -c -o ../bin/addon-measure/media.test ./internal/media/
elif ! $release; then
  make addon-context
fi

# The control socket lives in a private directory removed on exit; closing the master connection
# there too means no ssh process outlives the script, whether it succeeds or fails.
ctl=$(mktemp -d)
cleanup() {
  ssh -o ControlPath="$ctl/cm" -O exit -p "$port" "$host" 2>/dev/null || true
  rm -rf "$ctl"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

mux="-o ControlMaster=auto -o ControlPath=$ctl/cm -o ControlPersist=60"

# The first call opens the master connection, and with it the only password prompt. It also
# removes bin/ and deploy/, what an earlier push left under the old repository-root layout (#714).
# shellcheck disable=SC2086 # $mux is a list of options and must split.
ssh $mux -p "$port" "$host" "mkdir -p $dest && rm -rf $dest/bin $dest/deploy"
if $measure; then
  # shellcheck disable=SC2086
  scp -O $mux -P "$port" bin/addon-measure/media.test "$host:$dest/"
  echo "Copied to $host:$dest/media.test."
  echo "Next: run it inside the installed add-on, as deploy/addon/README.md (\"The ffmpeg build\") says."
  exit 0
fi
if $release; then
  # shellcheck disable=SC2086
  scp -O $mux -P "$port" deploy/addon/config.yaml "$host:$dest/"
  # The development push's files below, config.yaml aside; keep in step with addon-context's cp.
  # shellcheck disable=SC2086
  ssh $mux -p "$port" "$host" \
    "rm -f $dest/Dockerfile $dest/run.sh $dest/options-to-config.jq $dest/mediaserver-linux-arm64"
  echo "Copied the release manifest to $host:$dest."
  echo "Next: Settings > Add-ons > Add-on Store > ⋮ > Check for updates, then install or Update"
  echo "\"Media Player\" under Local add-ons. The Supervisor pulls the published image."
  exit 0
fi
# shellcheck disable=SC2086
scp -O $mux -P "$port" bin/addon/config.yaml bin/addon/Dockerfile bin/addon/run.sh \
  bin/addon/options-to-config.jq bin/addon/mediaserver-linux-arm64 "$host:$dest/"

echo "Copied to $host:$dest."
echo "Next: Settings > Add-ons > Add-on Store > ⋮ > Check for updates, then install \"Media Player\""
echo "under Local add-ons (already installed: Rebuild it from its page)."
