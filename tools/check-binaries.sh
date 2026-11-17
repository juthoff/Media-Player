#!/usr/bin/env bash
#
# Fails if git is tracking a compiled executable or archive, or a text file
# carrying a base64 payload in one of the two shapes described further down.
#
# Invoked by `make check-binaries`, which `make test` depends on. .gitignore
# only helps for the paths it anticipates, and a binary that slips past it is
# easy to miss in review and awkward to remove once it is in history — so this
# checks what is actually in the index rather than trusting the ignore rules.
#
set -euo pipefail

# The C locale makes the [A-Za-z0-9+/] ranges below mean exactly those ASCII
# bytes whatever locale the caller runs in, and leaves grep -I treating only a
# NUL byte as the mark of a binary file. (GNU grep 3.11 under C.UTF-8 already
# keeps a file with an invalid UTF-8 byte; this pins it for every grep.)
export LC_ALL=C

# Every check below tolerates a failing pipeline, so a `git ls-files` that
# errors (not a work tree, a dubious-ownership refusal) would feed them an
# empty list and pass. Let set -e stop on it here instead.
git ls-files >/dev/null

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
# This reads `git ls-files`, so it sees the index and not history. A payload
# smuggled inside a text file (a base64 blob in a shell script reports as
# text/x-shellscript) is caught by the encoded-payload heuristic further down.
offenders=$(
  git ls-files -z \
    | xargs -0 file --mime-type -- \
    | grep -E ':[[:space:]]*application/(x-(mach-binary|executable|pie-executable|sharedlib|dosexec|archive)|gzip|zip|wasm)$' \
    || true
)

# grep exits 1 when nothing matches, and nothing matching is the passing case,
# which is why the pipelines in this script tolerate a non-zero status.
status=0
if [ -n "$offenders" ]; then
  echo "compiled binaries must not be committed:" >&2
  echo "$offenders" >&2
  status=1
fi

# Encoded payloads in text files. Two shapes, each with a threshold measured
# against the tree rather than guessed: the longest base64-alphabet run tracked
# today is the 88-character sha512 `integrity` value in package-lock.json, and
# no tracked line is pure base64 of even 40 characters.
#
# unwrapped_min_run: one line holding a run this long — a single-line `base64`
# (the macOS default) of anything over ~90 bytes. Far enough above 88 that an
# SRI hash never trips it.
#
# wrapped_min_lines / wrapped_min_width: this many lines in one file that are
# nothing but base64 at least this wide — GNU `base64` wraps at 76, PEM at 64.
# The lines are counted per file, not required to be consecutive, which keeps
# the check to grep alone.
#
# `grep -I` skips any file holding a NUL byte, and `-s` silences files that are
# in the index but deleted from the working tree. Not covered: a file that is
# neither text to grep nor on the MIME list above (one NUL byte, UTF-16,
# application/octet-stream), hex and other encodings, base64 wrapped narrower
# than wrapped_min_width, and history. A file that legitimately needs a blob would
# need an exclusion added here; none does today.
unwrapped_min_run=120
wrapped_min_lines=4
wrapped_min_width=60

unwrapped=$(
  git ls-files -z \
    | xargs -0 grep -I -s -l -E -e "[A-Za-z0-9+/]{${unwrapped_min_run},}" -- \
    || true
)

# -H keeps the path prefix even when xargs hands grep a single file; the count
# is whatever follows the last colon. A line may be indented (a PEM block in
# YAML, a heredoc body) and end in ={0,2} padding; only the alphabet counts.
wrapped=$(
  git ls-files -z \
    | xargs -0 grep -I -s -H -c -E \
        -e "^[[:space:]]*[A-Za-z0-9+/]{${wrapped_min_width},}={0,2}[[:space:]]*$" -- \
    | while IFS= read -r line; do
        if [ "${line##*:}" -ge "$wrapped_min_lines" ]; then
          echo "${line%:*}"
        fi
      done \
    || true
)

if [ -n "$unwrapped" ]; then
  echo "text files must not carry an encoded payload (a base64 run of ${unwrapped_min_run}+ characters on one line):" >&2
  echo "$unwrapped" >&2
  status=1
fi
if [ -n "$wrapped" ]; then
  echo "text files must not carry an encoded payload (${wrapped_min_lines}+ lines of pure base64, ${wrapped_min_width}+ characters wide):" >&2
  echo "$wrapped" >&2
  status=1
fi

exit "$status"
