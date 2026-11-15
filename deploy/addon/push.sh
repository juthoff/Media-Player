#!/bin/sh
# Copies the add-on onto a Home Assistant host as a local add-on, so the Supervisor builds and
# installs it from /addons/mediaplayer. Run from the repository root, usually as
# `make addon-push HOST=root@homeassistant.local`.
#
# The Supervisor uses the add-on folder as the Docker build context, and the Dockerfile COPYs from
# repository-root paths (bin/…, deploy/addon/…), so the folder on the host repeats that layout.
#
# All ssh and scp calls share one multiplexed connection, so a password is asked for once (or not
# at all with a key). scp runs with -O, the legacy protocol, because the SSH add-on may not offer
# the SFTP subsystem that macOS scp otherwise needs.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
  echo "usage: deploy/addon/push.sh [user@]host [port]   (e.g. root@homeassistant.local)" >&2
  exit 2
fi
host=$1
port=${2:-22}
dest=/addons/mediaplayer

if [ ! -f deploy/addon/config.yaml ]; then
  echo "push.sh: run from the repository root (deploy/addon/config.yaml not found)" >&2
  exit 1
fi

# Build before connecting, so a failed build never asks for a password.
make build-linux-arm64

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

# The first call opens the master connection, and with it the only password prompt.
# shellcheck disable=SC2086 # $mux is a list of options and must split.
ssh $mux -p "$port" "$host" mkdir -p "$dest/bin" "$dest/deploy/addon"
# shellcheck disable=SC2086
scp -O $mux -P "$port" deploy/addon/config.yaml deploy/addon/Dockerfile "$host:$dest/"
# shellcheck disable=SC2086
scp -O $mux -P "$port" bin/mediaserver-linux-arm64 "$host:$dest/bin/"
# shellcheck disable=SC2086
scp -O $mux -P "$port" deploy/addon/run.sh deploy/addon/options-to-config.jq "$host:$dest/deploy/addon/"

echo "Copied to $host:$dest."
echo "Next: Settings > Add-ons > Add-on Store > ⋮ > Check for updates, then install \"Media Player\""
echo "under Local add-ons (already installed: Rebuild it from its page)."
