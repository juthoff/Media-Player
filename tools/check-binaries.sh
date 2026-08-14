#!/usr/bin/env bash
#
# Fails if git is tracking a compiled executable.
#
# Invoked by `make check-binaries`, which `make test` depends on. .gitignore
# only helps for the paths it anticipates, and a binary that slips past it is
# easy to miss in review and awkward to remove once it is in history — so this
# checks what is actually in the index rather than trusting the ignore rules.
#
set -euo pipefail

# Without file(1) this check would pass while inspecting nothing, which is worse
# than not having it — a guard that cannot run must say so rather than succeed.
if ! command -v file >/dev/null 2>&1; then
  echo "check-binaries: file(1) not found — cannot verify tracked files." >&2
  exit 1
fi

# The types below are a host matrix, not a guess. Removing one blinds the check
# on that platform: Mach-O covers a macOS developer build, the three ELF forms
# cover Linux CI and the Pi (Go emits x-executable or x-pie-executable depending
# on build mode), and dosexec covers a Windows cross-build. The archive and
# compressed types are here because a binary wrapped in a tarball or a .a is the
# obvious way around a check that only looks for executables.
#
# Two boundaries worth knowing: this reads `git ls-files`, so it sees the index
# and not history, and it cannot detect a payload smuggled inside a text file
# (a base64 blob in a shell script reports as text/x-shellscript).
offenders=$(
  git ls-files -z \
    | xargs -0 file --mime-type -- \
    | grep -E ':[[:space:]]*application/(x-(mach-binary|executable|pie-executable|sharedlib|dosexec|archive)|gzip|zip|wasm)$' \
    || true
)

# grep exits 1 when nothing matches, and nothing matching is the passing case,
# which is why the pipeline above tolerates a non-zero status.
if [ -n "$offenders" ]; then
  echo "compiled binaries must not be committed:" >&2
  echo "$offenders" >&2
  exit 1
fi
