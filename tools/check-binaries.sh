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

# The C locale makes the [A-Za-z0-9+/] and [A-Za-z0-9_-] ranges below mean
# exactly those ASCII bytes whatever locale the caller runs in, and leaves
# grep -I treating only a NUL byte as the mark of a binary file. (GNU grep 3.11
# under C.UTF-8 already keeps a file with an invalid UTF-8 byte; this pins it
# for every grep.)
export LC_ALL=C

# Every pass below reads `git ls-files` inside a pipeline or a command
# substitution, where a git that errors (not a work tree, a dubious-ownership
# refusal) is easy to mistake for an empty list. Let set -e stop on it here,
# before any pass runs, so that failure gets git's own message.
git ls-files >/dev/null

# From here on every path is relative to the top level, where `git ls-files`
# and `git checkout-index` agree on them however the script was started.
cd "$(git rev-parse --show-toplevel)"

# Without file(1) this check would pass while inspecting nothing, which is worse
# than not having it — a guard that cannot run must say so rather than succeed.
if ! command -v file >/dev/null 2>&1; then
  echo "check-binaries: file(1) not found — cannot verify tracked files." >&2
  exit 1
fi

# The index is what a commit records, so the content passes read the index and
# never the working tree: a binary staged with `git add` and then deleted or
# overwritten with text on disk must still fail, and an unstaged edit must not
# (#845). file(1) and grep need real files, and one `git cat-file` per path
# would cost a process each, so checkout-index writes every stage-0 entry into
# a private snapshot once and the content passes run there. It writes regular
# files with their index mode and symlinks as symlinks, and skips gitlinks and
# unmerged (stage 1-3) entries; git refuses a commit while any entry is
# unmerged, and resolving one stages it at stage 0.
#
# --ignore-skip-worktree-bits writes skip-worktree entries too (a sparse
# checkout, or `git update-index --skip-worktree`), which checkout-index
# otherwise leaves out though a commit still records them. GIT_ATTR_SOURCE set
# to the empty tree turns off in-tree .gitattributes for the checkout, so an
# attribute the same commit adds (working-tree-encoding=UTF-16 putting NUL bytes
# in front of grep -I, a smudge filter) cannot rewrite what the passes read.
# $GIT_DIR/info/attributes, core.attributesFile and core.autocrlf still apply;
# git before 2.40 ignores the variable entirely.
#
# fail <what> ends the guard at status 1 with "check-binaries: <what> — cannot
# verify tracked files." on stderr. Every scan that cannot finish goes through
# it, so a scan that breaks partway stops the guard instead of passing as
# "nothing found". Each *_failure variable is one such <what>.
fail() {
  echo "check-binaries: $1 — cannot verify tracked files." >&2
  exit 1
}
snapshot_failure="could not snapshot the index"
# The snapshot is the mktemp directory itself, which exists even when
# checkout-index writes nothing (an empty index, or one of only gitlinks), so
# the `cd "$snapshot"` below cannot fail on a missing directory.
# The scrubbed-PATH tests in server/check_binaries_script_test.go link mktemp
# and rm for this block; any new program run before the passes must be linked
# there too.
snapshot=$(mktemp -d "${TMPDIR:-/tmp}/check-binaries.XXXXXX") || fail "$snapshot_failure"
trap 'rm -rf "$snapshot"' EXIT
empty_tree=$(git hash-object -t tree /dev/null) || fail "$snapshot_failure"
GIT_ATTR_SOURCE=$empty_tree git checkout-index -a --ignore-skip-worktree-bits --prefix="$snapshot/" || fail "$snapshot_failure"

# tracked_paths prints `git ls-files -z`, with a top-level path named "-"
# written as "./-": file(1) and grep both read stdin for a bare "-" operand,
# even after --, so that file would be inspected as empty and pass every check.
tracked_paths() {
  git ls-files -z | while IFS= read -r -d '' path; do
    if [ "$path" = - ]; then
      path=./-
    fi
    printf '%s\0' "$path"
  done
}

# The types below are a host matrix, not a guess. Removing one blinds the check
# on that platform: Mach-O covers a macOS developer build, the three ELF forms
# cover Linux CI and the Pi (Go emits x-executable or x-pie-executable depending
# on build mode) and x-object an unlinked .o, and dosexec covers a Windows
# cross-build, and x-java-applet is file(1)'s name for compiled JVM bytecode (a
# .class). The archive and compressed types (ar, tar, gzip, zip, xz, bzip2, 7z,
# zstd, rar, lzma, compress for .Z, lz4, lzip) are here because a binary wrapped
# in a tarball or a .a is the obvious way around a check that only looks for
# executables; a plain tar or a .class holds NUL bytes, so the base64 pass below
# skips it and this list names it for what it is.
#
# libmagic renamed two of these: a newer file(1) (5.47 on Alpine, measured)
# reports a PE as vnd.microsoft.portable-executable and a RAR as vnd.rar, where
# 5.41 (macOS) says x-dosexec and x-rar. Which release between them made the
# change was not measured, so both spellings stay, or one host goes blind. The
# lzma, compress, lz4, lzip and java-applet names are the same on both (#848).
# Three wrappers get their own name, again the same on both, and need it listed
# too: a Firefox mozlz4 frame is x-lz4+json, a zip whose first entry is
# META-INF/ with the 0xCAFE extra field (what jar(1) writes) is java-archive,
# not zip, and a pack200 stream (a compressed bundle of class files) is
# x-java-pack200.
#
# Zip containers that file(1) names after the document format they hold are
# flagged as well, on purpose (#852). A zip whose first stored entry is
# `mimetype` reports as epub+zip, vnd.oasis.opendocument.<subtype> or (for
# StarOffice) vnd.sun.xml.<subtype>; a zip laid out as an Office document
# ([Content_Types].xml, _rels/.rels, then the part) reports as
# vnd.openxmlformats-officedocument.<subtype> for Word, Excel and PowerPoint and
# as vnd.ms-visio.drawing.main+xml for Visio. Any later entry can be a native
# binary. 5.41 and 5.47 report every one of these shapes alike (#856), the
# macro-enabled ones included: libmagic names an Office zip by its part
# directory (word/, xl/, ppt/, visio/), not by the macroEnabled content type in
# [Content_Types].xml, so a .docm, .dotm, .xlsm, .xltm, .xlsb, .pptm, .potm,
# .ppsm or .vsdm reports under the same name as its macro-free sibling. An APK
# (AndroidManifest.xml, classes.dex) is the one that differs: 5.41 says plain
# zip, 5.47 vnd.android.package-archive, and both are listed. <subtype> is
# [a-z0-9.-]+ because every measured name in these families is lowercase with
# no "+"; a newer name that breaks that (a +xml suffix, mixed case such as
# macroEnabled) would pass, so widen the class rather than add a sibling.
# This also fails a legitimate .epub, .odt, .docx or .apk. None is tracked
# today, and one that needs to be would need an exclusion added here.
#
# This reads `git ls-files`, so it sees the index and not history. A payload
# smuggled inside a text file (a base64 blob in a shell script reports as
# text/x-shellscript) is caught by the encoded-payload heuristic further down.
#
# A file(1) or xargs that fails partway through must fail the guard instead of
# passing as "nothing found". pipefail reports a pipeline's rightmost non-zero
# status, so in one pipeline grep's no-match 1 would mask xargs' 123 exactly
# when the tree looks clean. The listing and the match are therefore two steps:
# the first carries any git, xargs or file(1) failure, and the second
# accepts grep's 1 (no match, the passing case) but nothing higher, so a grep
# that cannot run (126, 127) stops the guard here, the first pass to use it.
# file(1) runs inside the snapshot, so it reads each path's index content. A
# path the snapshot lacks (a gitlink, an unmerged entry) is not a failure:
# file(1) prints "cannot open" for it and exits 0, and no MIME type in that
# line matches. -r skips file(1) when nothing is tracked, since a file(1) with
# no operand is a usage error. -h keeps file(1) from following a tracked
# symlink, which it otherwise does when POSIXLY_CORRECT is set, out of the
# snapshot to a host file (#850).
mime_failure="the MIME scan failed (git, xargs, file(1) or grep exited non-zero)"
mime=$(tracked_paths | (cd "$snapshot" && xargs -0 -r file -h --mime-type --)) || fail "$mime_failure"
# binary_mime_types holds the names described above, one ERE fragment per line
# for what follows `application/` (#855), so a diff shows which name changed and
# each can carry its own comment. Escape every "." and "+" that is literal. The
# grep below joins them with "|" inside one group, between the
# `application/` prefix and the end-of-line anchor, so the order of the entries
# does not matter.
binary_mime_types=(
  'x-mach-binary'         # Mach-O (macOS)
  'x-executable'          # ELF executable
  'x-pie-executable'      # ELF position-independent executable
  'x-sharedlib'           # ELF shared library
  'x-object'              # ELF relocatable object (.o)
  'x-dosexec'             # PE, file-5.41 name
  'vnd\.microsoft\.portable-executable' # PE, file-5.47 name
  'x-archive'             # ar (.a)
  'x-tar'
  'x-xz'
  'x-bzip2'
  'x-7z-compressed'
  'x-rar'                 # RAR, file-5.41 name
  'vnd\.rar'              # RAR, file-5.47 name
  'x-lzma'
  'x-compress'            # .Z
  'x-lz4'
  'x-lz4\+json'           # Firefox mozlz4
  'x-lzip'
  'x-java-applet'         # JVM class file
  'x-java-pack200'
  'java-archive'          # jar: zip led by META-INF/ with the 0xCAFE extra field
  'gzip'
  'zip'
  'zstd'
  'wasm'
  'epub\+zip'
  'vnd\.oasis\.opendocument\.[a-z0-9.-]+'
  'vnd\.openxmlformats-officedocument\.[a-z0-9.-]+'
  'vnd\.sun\.xml\.[a-z0-9.-]+' # StarOffice
  'vnd\.android\.package-archive' # APK, file-5.47 name (5.41 says zip)
  'vnd\.ms-visio\.drawing\.main\+xml'
)
# The subshell keeps the IFS change from reaching the rest of the script.
binary_mime_pattern=$(IFS='|'; printf '%s' "${binary_mime_types[*]}")
# "$?" below is the substitution's status, which a bare assignment passes on; an
# `export` or `readonly` prefix would turn it into 0 and let a broken grep pass.
offenders=$(
  printf '%s\n' "$mime" \
    | grep -E ":[[:space:]]*application/(${binary_mime_pattern})\$"
) || [ "$?" -le 1 ] || fail "$mime_failure"

status=0

# report prints the heading $1 and the offender list $2 to stderr and marks the
# run failed; with an empty list it does nothing. Every pass reports before the
# script exits, so one offender never hides another found by a different pass.
report() {
  # INVARIANT: keep the if-form. `[ -n ] && ...` would return 1 on an empty list,
  # and set -e would end the script at the first clean pass.
  if [ -n "$2" ]; then
    echo "$1" >&2
    echo "$2" >&2
    status=1
  fi
}

report "compiled binaries must not be committed:" "$offenders"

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
# `grep -I` skips a file it reads as binary (a NUL byte in the first buffer it
# reads); the grep_binary pass below fails every file holding a NUL byte
# instead, wherever in it the NUL sits (#791, #967). Not covered: a binary
# holding no NUL byte at all (XOR'd or otherwise re-encoded,
# application/octet-stream), hex and other encodings, a run alternating the
# standard and the base64url alphabet (a + and a _ in one run, which neither
# alphabet matches whole), base64 wrapped narrower than wrapped_min_width,
# fewer than mixed_min_total characters of path names split into
# sub-threshold runs, path names of any total spread so that no single path
# holds both an upper-case letter and a digit (upper and lower case in some
# paths, lower case and digits in others, or an alphabet lacking either class
# throughout, such as lower-case hex), and history. A file that
# legitimately needs a blob would need an exclusion added here; none does today.
unwrapped_min_run=120
wrapped_min_lines=4
wrapped_min_width=60

# mixed_min_total: the base64 and base64url characters, summed over every tracked
# path that holds an upper-case letter and a digit anywhere, at which every
# such path fails (#869). Random base64 almost always holds both (about 93% of
# random 16-character runs hold an upper-case letter and a digit), real names almost never do:
# measured against the tree, no tracked path holds both, so the total today is
# 0. Summing every alphabet character of every path instead would not separate
# the two, since the tree's own directory runs reach 47. The classes are judged
# over the whole path, not each run (#880): judged per run, an encoder that
# puts a - _ or . just before the character completing the third class keeps
# every run unmixed and the payload unbounded. Upper case with a digit, lower
# case not required, also catches an upper-case base32-like alphabet. The
# threshold is the payload the wrapped shape needs (4 x 60), spread over paths
# of any length; three 76-character names (228) stay under it, as the wrapped
# shape lets them.
mixed_min_total=$((wrapped_min_lines * wrapped_min_width))

# unwrapped_re matches a line holding an unwrapped run; wrapped_re matches one
# line of a wrapped payload. The text-file and the symlink passes use both; the
# path-name pass uses unwrapped_re and wide_run_re, a wrapped-width run anywhere.
# A wrapped line may be indented (a PEM block in YAML, a heredoc body) and end in
# ={0,2} padding; only the alphabet counts towards the width.
#
# Each shape takes base64url (RFC 4648 section 5, - and _ in place of + and /)
# too, as a second alphabet beside the standard one rather than one merged
# class (#868). A payload is written in one alphabet or the other, and a merged
# class would join the hyphenated paths and URLs in prose into runs of 120 and
# make every tracked path one run from its first directory to its extension.
# Measured against the tree, the longest base64url run in any tracked file is a
# package-lock.json integrity value with its sha512- prefix (about 93), and no
# tracked line is pure base64url of even 40 characters, so the thresholds stand.
# In path names a base64url run stops at "/" and so measures one component, and
# the long ADR file names in docs/decisions are kebab runs of up to 72; four
# reach wrapped_min_width today, wrapped_min_lines on their own. wide_b64url_run_re
# therefore counts towards the wrapped path shape only when the run mixes upper
# case, lower case and digits, as random base64url of that width almost always
# does and no kebab or snake name does (see path_offenders).
unwrapped_re="[A-Za-z0-9+/]{${unwrapped_min_run},}|[A-Za-z0-9_-]{${unwrapped_min_run},}"
wide_run_re="[A-Za-z0-9+/]{${wrapped_min_width},}"
wide_b64url_run_re="[A-Za-z0-9_-]{${wrapped_min_width},}"
wrapped_re="^[[:space:]]*(${wide_run_re}|${wide_b64url_run_re})={0,2}[[:space:]]*$"
# any_run_re matches a run of any length over the base64 and base64url
# alphabets together, which mixed_offenders sums. Merged here, unlike in the
# shapes above, because mixed_offenders counts only the paths holding an
# upper-case letter and a digit, which no tracked path does, so the kebab and
# snake names a merged class would join never reach the sum; and a base64url
# payload's own - and _ count towards it (#977). upper_re, lower_re and
# digit_re match one character of each class. mixed_offenders judges a path by
# upper_re and digit_re; path_offenders judges a wide base64url run by all
# three.
any_run_re="[A-Za-z0-9+/_-]+"
upper_re="[A-Z]"
lower_re="[a-z]"
digit_re="[0-9]"
# nul_re matches a NUL byte, which no command-line argument can hold. Under
# LC_ALL=C the bracket's range is every byte from 0x01 to 0xFF, so its
# complement is NUL alone (a newline never sits inside a line); a byte above
# 0x7F in a Latin-1 text is still text (#967). Measured on macOS BSD grep 2.6.0
# and GNU grep 3.11, with -a, anywhere in a file of 2 MB.
nul_re=$'[^\001-\377]'

# A grep that cannot read a tracked file, or cannot run at all, must fail the
# guard rather than pass as "nothing found". xargs folds every grep status from
# 1 to 125 into 123, so a no-match (1) and a read error (2) look alike through
# it. Two steps keep them apart without giving up xargs' batching:
#
#   - tracked_files passes on only the tracked paths that are regular files in
#     the snapshot. A symlink, a submodule and an unmerged entry are not text to
#     grep, and leaving them out is what lets grep run without -s, so its own
#     read errors reach stderr. Every symlink is dropped, live or dangling: its
#     link text is judged by the symlink pass below, and a target that is itself
#     tracked is scanned under its own path. Following a link instead would let
#     an absolute or ../-escaping one hand grep a host file outside the
#     snapshot (#850).
#   - grep_batch runs grep on one xargs batch and turns its 0 and 1 into
#     success and anything higher (2 for a read error, 126 and 127 for a grep
#     that cannot run) into failure, which xargs then reports as non-zero.
tracked_files() {
  tracked_paths | while IFS= read -r -d '' path; do
    # INVARIANT: keep the if-form. `[ -f ] && printf` leaves the loop at status 1 when
    # the last path is not a regular file, and pipefail turns that into a scan failure.
    if [ -f "$snapshot/$path" ] && [ ! -L "$snapshot/$path" ]; then
      printf '%s\0' "$path"
    fi
  done
}
# Single-quoted so $@ and $? expand in the inner sh. In each `sh -c "$grep_batch" grep ...`
# call the bare `grep` is that shell's $0, not a second command; the flags start after it.
grep_batch='grep "$@"; [ "$?" -le 1 ]'
base64_failure="the base64 scan failed (grep could not read a tracked file or could not run, or git could not read a symlink's link text or list the tracked paths)"
# snapshot_grep <grep arguments> runs grep with those arguments over every
# tracked regular file, inside the snapshot, in xargs batches, and prints what
# grep prints. Its status is non-zero when listing the paths, the `cd` or xargs
# fails, or a batch's grep exits above 1. -r keeps xargs from running a grep with no file operand,
# which would read stdin, when no regular file is tracked.
snapshot_grep() {
  tracked_files | (cd "$snapshot" && xargs -0 -r sh -c "$grep_batch" grep "$@" --)
}
# count_matches <regex> <text> prints how many lines of text match the ERE
# regex. grep -c still prints 0 when it exits 1 on no match, so the count is
# always a number; only a grep status of 2 or higher (a read error, or a grep
# that cannot run) makes it fail.
count_matches() {
  printf '%s\n' "$2" | grep -c -E -e "$1" || [ "$?" -le 1 ]
}

unwrapped=$(snapshot_grep -I -l -E -e "$unwrapped_re") || fail "$base64_failure"

# -H keeps the path prefix even when xargs hands grep a single file; the count
# is whatever follows the last colon.
wrapped=$(
  snapshot_grep -I -H -c -E -e "$wrapped_re" \
    | while IFS= read -r line; do
        # INVARIANT: keep the if-form, as in tracked_files: a status-1 last iteration
        # would reach `|| fail "$base64_failure"` through pipefail and fail a clean tree.
        if [ "${line##*:}" -ge "$wrapped_min_lines" ]; then
          echo "${line%:*}"
        fi
      done
) || fail "$base64_failure"

# Files holding a NUL byte. `grep -I` skips such a file when the NUL is early
# enough for it to notice, so the two passes above never see it, and file(1)
# names many such files with a type the MIME list leaves out: a text file with
# one NUL (octet-stream), a UTF-16 copy of a text file (text/plain), a script
# with a zip or an executable appended (text/x-shellscript), a zip whose
# mimetype entry names an unknown subtype (octet-stream). Every tracked regular
# file holding a NUL byte anywhere therefore fails, whatever file(1) calls it
# (#791). There is no allowlist: no such file is tracked today, and an image or
# font that has to be would need an exclusion added here. A binary the MIME pass
# already flagged is named here as well.
#
# The NUL is matched, not inferred from `grep -I`: grep looks for a NUL only in
# its first read buffer when deciding a file is binary, so a script with ~40 KB
# of text before an appended payload read as text (#967). -a reads every file as
# text, so nul_re sees a NUL wherever it sits, and -l stops at the first one. An
# empty file holds no line and is never listed. Without --null a name holding a
# newline prints as consecutive lines, as in the other passes.
#
# A grep that cannot match a NUL at all passes every file as NUL-free: busybox
# grep cuts each line at the NUL, matches nothing and exits 1, which grep_batch
# reads as "no match" (#970). So grep is first asked about a line that holds a
# NUL, with the same flags, and a grep that does not find it fails the guard.
# The probe is stdin from the builtin printf: no file to collide with a tracked
# path, and nothing new for the scrubbed-PATH tests to link.
if ! printf 'probe\000line\n' | grep -a -q -e "$nul_re"; then
  fail "$base64_failure"
fi
grep_binary=$(snapshot_grep -a -l -e "$nul_re") || fail "$base64_failure"

# A symlink's own link text is never read by the passes above: tracked_files
# drops every symlink, and file(1) reports inode/symlink. Git stores that text
# as the blob of a mode-120000 index entry, so this reads it from there —
# whatever the working tree holds — and applies both shapes to it.
#
# symlink_offenders prints the path of every tracked symlink whose link text
# holds an unwrapped run or wrapped_min_lines wrapped lines. Each entry of
# `git ls-files -s -z` reads "<mode> <object> <stage><TAB><path>". Only
# stage-0 entries are judged, as in the snapshot: an unmerged symlink is listed
# once per stage 1-3 and would be reported up to three times, and git refuses a
# commit until it is resolved, which stages it at stage 0 for this pass (#870).
# A grep status of 0 or 1 is a result; anything higher, a cat-file that fails,
# or a here-string bash cannot create ends the loop at status 1 so the caller's
# `|| fail "$base64_failure"` stops the guard.
symlink_offenders() {
  # The tab sits in a variable because bash 3.2 (macOS /bin/bash) does not
  # expand $'\t' inside a double-quoted ${...%%...} or ${...#...} pattern.
  # On macOS, TestCheckBinariesScript runs every scenario under /bin/bash 3.2
  # too, so a construct 3.2 lacks fails there (#884).
  tab=$'\t'
  git ls-files -s -z | while IFS= read -r -d '' entry; do
    # Split once: read takes the three fields before the tab, and the path is
    # everything after it, kept out of read, which strips trailing whitespace
    # from its last field. Before bash 5.1 the here-string is a temp file; if
    # bash cannot create it, read never runs and the fields keep the previous
    # entry's values. errexit is off under the caller's ||, so exit here.
    IFS=' ' read -r mode object stage <<<"${entry%%"$tab"*}" || exit 1
    path=${entry#*"$tab"}
    # INVARIANT: keep the if-forms, as in tracked_files.
    if [ "$mode" = 120000 ] && [ "$stage" = 0 ]; then
      text=$(git cat-file blob "$object") || exit 1
      runs=$(count_matches "$unwrapped_re" "$text") || exit 1
      lines=$(count_matches "$wrapped_re" "$text") || exit 1
      if [ "$runs" -ge 1 ] || [ "$lines" -ge "$wrapped_min_lines" ]; then
        printf '%s\n' "$path"
      fi
    fi
  done
}

symlinks=$(symlink_offenders) || fail "$base64_failure"

# distinct_tracked_paths prints `git ls-files -z` with adjacent repeats of a
# path removed, for the two path-name passes below. An unmerged path is listed
# once per stage 1-3. Its name is still what a resolved commit records, so it is
# judged, but once: counted three times, two conflicted paths of one wide run
# each would reach wrapped_min_lines (#870), and three copies of one counted path
# would triple its share of mixed_min_total. ls-files sorts by path and then by
# stage, so the copies are adjacent and skipping a repeat of the previous path
# is enough. `--deduplicate` would do the same but needs git 2.31, and an older
# git would fail the guard closed. Under pipefail a git that fails ends this
# pipeline, and so each caller's, non-zero.
distinct_tracked_paths() {
  git ls-files -z | {
    previous=
    while IFS= read -r -d '' path; do
      # INVARIANT: keep the if-form and previous=$path last: the body's last
      # command is the loop's status, so a false `[ ] &&` there would read as a
      # failed scan. No path is empty, so the first never matches the initial
      # previous.
      if [ "$path" != "$previous" ]; then
        printf '%s\0' "$path"
      fi
      previous=$path
    done
  }
}

# Path names are tracked content too, and no pass above reads them: a name holds
# up to 255 bytes per component (#841). path_offenders applies both shapes to
# every path in the index: a path holding an unwrapped run is an offender, and
# when the paths hold wrapped_min_lines or more runs of wrapped_min_width or
# more between them, every path holding one is. A wrapped run counts wherever it
# sits in the path, not only when the path is nothing but base64, so an
# extension, a hyphenated directory or a newline in the name cannot hide it, and
# a name split by newlines into several runs counts each. The whole path is
# matched, not each component, because "/" is in the base64 alphabet: a run that
# crosses a directory is still one run, so this is the stricter of the two.
# Measured against the tree, the longest run in any tracked path is under 50.
# A base64url run has no "/" and so stays inside one component; it counts
# towards the wrapped shape only when mixed (see wide_b64url_run_re).
#
# Bash's own =~ does the matching, so a name holding a newline stays one unit
# and no program beyond git runs. distinct_tracked_paths feeds a pipeline rather
# than a process substitution, whose status bash drops, so under pipefail a git
# that fails ends the function non-zero and the caller's `|| fail "$base64_failure"`
# stops the guard. The wrapped list is printed inside the same braces because
# the loop's variables live in the pipeline's subshell. An unmerged path is
# judged once (see distinct_tracked_paths).
path_offenders() {
  distinct_tracked_paths | {
    wrapped_paths=
    count=0
    while IFS= read -r -d '' path; do
      # INVARIANT: keep the if-forms, as in tracked_files.
      if [[ $path =~ $unwrapped_re ]]; then
        printf '%s\n' "$path"
      else
        # ERE matching is leftmost-longest, so no earlier copy of the match exists
        # and the character after it is outside the alphabet: cutting through the
        # match never splits or recounts a run. Each match is non-empty, so rest
        # shrinks and the loop ends.
        rest=$path
        runs=0
        while [[ $rest =~ $wide_run_re ]]; do
          runs=$((runs + 1))
          rest=${rest#*"${BASH_REMATCH[0]}"}
        done
        # The base64url runs, cut the same way. A run counts only when it is
        # mixed (see wide_b64url_run_re) and holds no standard wide run, which the
        # loop above has already counted: a 70-character alphanumeric name with
        # a -suffix is one run in each alphabet and must count once. A standard
        # run that crosses a / can still share characters with a base64url run
        # in the next component and both count; that errs towards failing, never
        # towards letting a payload through.
        rest=$path
        while [[ $rest =~ $wide_b64url_run_re ]]; do
          # Copied out first: each test below overwrites BASH_REMATCH.
          run=${BASH_REMATCH[0]}
          rest=${rest#*"$run"}
          if [[ $run =~ $upper_re ]] && [[ $run =~ $lower_re ]] && [[ $run =~ $digit_re ]] \
            && ! [[ $run =~ $wide_run_re ]]; then
            runs=$((runs + 1))
          fi
        done
        if [ "$runs" -ge 1 ]; then
          wrapped_paths=$wrapped_paths$path$'\n'
          count=$((count + runs))
        fi
      fi
    done
    # INVARIANT: an if-form here too: this is the pipeline's last command, so its
    # status is the function's, and a false `[ ] &&` would read as a failed scan.
    if [ "$count" -ge "$wrapped_min_lines" ]; then
      printf '%s' "$wrapped_paths"
    fi
  }
}

paths=$(path_offenders) || fail "$base64_failure"

# mixed_offenders prints every tracked path holding an upper-case letter and a
# digit (see mixed_min_total) when the base64 and base64url characters of those
# paths add up to mixed_min_total or more; otherwise it prints nothing. It
# catches a payload chopped into runs too short for either shape path_offenders
# applies. A counted path's characters are its runs' lengths added together,
# cut by any_run_re. Not ${path//[!A-Za-z0-9+\/_-]/}: bash 3.2
# runs that in time quadratic in the path's length, about 0.6s for one
# 4096-byte name, where this loop takes 0.02s. An unmerged path is judged
# once, read from the same distinct_tracked_paths.
mixed_offenders() {
  distinct_tracked_paths | {
    mixed_paths=
    total=0
    while IFS= read -r -d '' path; do
      # INVARIANT: keep the if-form, as in tracked_files: it is the loop body's
      # last command, so a false `[[ ]] &&` would read as a failed scan.
      if [[ $path =~ $upper_re ]] && [[ $path =~ $digit_re ]]; then
        rest=$path
        while [[ $rest =~ $any_run_re ]]; do
          total=$((total + ${#BASH_REMATCH[0]}))
          rest=${rest#*"${BASH_REMATCH[0]}"}
        done
        mixed_paths=$mixed_paths$path$'\n'
      fi
    done
    # INVARIANT: an if-form here too, as in path_offenders.
    if [ "$total" -ge "$mixed_min_total" ]; then
      printf '%s' "$mixed_paths"
    fi
  }
}

mixed=$(mixed_offenders) || fail "$base64_failure"

report "text files must not carry an encoded payload (a base64 or base64url run of ${unwrapped_min_run}+ characters on one line):" "$unwrapped"
report "text files must not carry an encoded payload (${wrapped_min_lines}+ lines of pure base64 or base64url, ${wrapped_min_width}+ characters wide):" "$wrapped"
report "files holding a NUL byte (UTF-16 text, a payload appended to a script, an unnamed zip) must not be committed:" "$grep_binary"
report "tracked symlinks must not carry an encoded payload in their link text (either shape above):" "$symlinks"
report "tracked path names must not carry an encoded payload (a base64 or base64url run of ${unwrapped_min_run}+ characters in one path, or ${wrapped_min_lines}+ runs of ${wrapped_min_width}+ across all paths, a base64url one counted only when it mixes upper case, lower case and digits):" "$paths"
report "tracked path names must not carry an encoded payload (${mixed_min_total}+ base64 or base64url characters across all paths holding an upper-case letter and a digit):" "$mixed"

exit "$status"
