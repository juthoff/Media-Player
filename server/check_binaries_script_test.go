// Tests for tools/check-binaries.sh, the guard behind `make check-binaries`
// that keeps compiled executables and archives out of the git index.
//
// Like generate_script_test.go, this sits at the root of the server module
// because its subject is a repository-level script and this module is the only
// thing `make test` runs. Every scenario builds a throwaway git repository in
// t.TempDir(), copies the real script into its tools/ directory, writes and
// stages fixture files, and runs the script there. Nothing touches the real
// working tree or index.
//
// The guard's contract, as issue #23 extends it: a tracked file fails the check
// when file(1) reports a binary MIME type, when one of its lines holds an
// unbroken run of at least 120 base64 alphabet characters (an unwrapped blob),
// or when at least four of its lines are pure base64 of at least 60 characters
// (a wrapped blob). Since #791 a non-empty tracked regular file that `grep -I`
// treats as binary (one NUL byte, UTF-16, an unlisted application/octet-stream)
// fails too, with no allowlist: such a file is neither on the MIME list nor
// readable as text, so no other pass can see inside it. An empty file is text.
// A failing run exits with status exactly 1 and names every
// offending path on stderr. Only the index is inspected: every pass reads a
// tracked file's staged content, never its working-tree copy, so deleting,
// overwriting or locking a staged file after `git add` changes nothing (#845).
//
// The base64 fixtures are encoded at run time from deterministic bytes. A
// literal blob in this file would make the real guard flag the file itself, so
// no literal here comes near either threshold.
//
// Scenarios:
//  1. plain text files only: exit status 0, stderr names no fixture
//  2. a 120-character base64 run inside a shell assignment: exit status 1,
//     stderr names the script and not the clean file beside it
//  3. a 119-character base64 run: exit status 0, stderr names no fixture
//  4. an 88-character sha512 SRI value in a package-lock-shaped JSON line:
//     exit status 0, stderr names no fixture
//  5. four wrapped 76-character base64 lines: exit status 1, stderr names the
//     file and not the clean file beside it
//  6. three wrapped 76-character base64 lines: exit status 0, stderr names no
//     fixture
//  7. the scenario 2 payload in an untracked file only: exit status 0, stderr
//     names no fixture
//  8. a tracked gzip stream (the existing MIME rule, a regression guard):
//     exit status 1, stderr names the file
//  9. the scenario 2 payload plus one invalid UTF-8 byte (0xFF, no NUL), run
//     with LANG and LC_ALL set to C.UTF-8: exit status 1, stderr names the
//     file. A stray byte must not hide a payload whatever locale the caller
//     runs in. GNU grep 3.11 (checked on ubuntu:24.04) and macOS BSD grep both
//     keep such a file under C.UTF-8, so this pins the outcome rather than
//     proving the script's LC_ALL=C is load-bearing on either.
//  10. the script run in a directory that is not a git repository: exit status
//     non-zero, stderr non-empty. A failing `git ls-files` must fail the guard
//     closed rather than feed every check an empty list.
//  11. a tracked plain-text file then deleted from the working tree: exit
//     status 0, stderr does not name the clean file (a regression guard).
//  12. a tracked plain-text file made unreadable (mode 000) in the working tree
//     after staging: exit status 0, stderr does not name the clean file. The
//     guard reads the staged content, which the working tree's mode cannot hide
//     (#845). Until #845 this failed closed on grep's read error (#792);
//     scenario 35 now guards that read-error path instead.
//  13. the script run with a PATH holding every program it needs except grep:
//     exit status exactly 1, stderr carrying the guard's own "check-binaries:
//     the MIME scan failed" reason, since the MIME pass is the first to run
//     grep (#830). A grep that cannot run must fail the guard closed too (#792).
//     The PATH is a temp dir of symlinks to the real bash, sh, git, file,
//     xargs, mktemp and rm and nothing else, so no grep is reachable through it.
//  14. one tree holding the scenario 8 gzip stream, the scenario 2 payload and
//     the scenario 5 wrapped lines, each in its own file: exit status 1, stderr
//     names all three files and not the clean file beside them. Every pass
//     reports its offenders before the script exits, so one offender never
//     hides another found by a different pass.
//  15. a tracked dangling symlink whose link text (the blob git stores for a
//     mode-120000 entry) is a 120-character base64 run: exit status 1, stderr
//     names the link. The link text is tracked content like any file's body, and a
//     dangling link is neither a regular file nor anything file(1) reads past
//     inode/symlink, so only a check of the stored text can see it (#829).
//  16. a tracked dangling symlink whose link text is a 119-character base64
//     run: exit status 0, stderr does not name the link.
//  17. a tracked symlink pointing at the clean file, live and with short link
//     text: exit status 0, stderr does not name the link (a regression guard).
//  18. a tracked dangling symlink whose link text is four wrapped 76-character
//     base64 lines (newlines inside the link text): exit status 1, stderr names
//     the link. Skipped where the host refuses a link text holding a newline.
//  19. the same with three wrapped lines: exit status 0, stderr does not name
//     the link.
//  20. a staged symlink whose 120-character link text is removed from the
//     working tree before the run: exit status 1, stderr names the link, so
//     the pass reads the index blob rather than the working tree.
//  21. the script run with a PATH like scenario 13's, grep included, whose
//     file(1) is a stub that prints one plausible text/plain line and exits 1:
//     exit status exactly 1, stderr carrying the guard's own "check-binaries:
//     the MIME scan failed" reason. A file(1) that fails must fail the MIME pass
//     closed rather than pass as "no binary found" (#830).
//  22. the same PATH whose xargs is a stub that exits 1 without running
//     anything: exit status exactly 1, stderr carrying the same MIME reason as
//     scenario 21. The base64 passes run xargs too and already fail with their
//     own reason, so only the MIME reason proves the MIME pass noticed (#830).
//  23. the scenario 8 gzip stream tracked at the top-level path "-": exit
//     status 1, stderr names "./-". file(1) and grep read stdin for a bare "-"
//     operand even after --, so without the script's rewrite to "./-" the file
//     would be inspected as empty and pass every check.
//  24. the scenario 2 payload tracked at the top-level path "-": exit status 1,
//     stderr names "./-", for the same reason, through the base64 pass.
//  25. a tar archive holding a minimal ELF64 executable header (application/
//     x-tar): exit status 1, stderr names the archive. Wrapping a binary in an
//     uncompressed tarball must not get it past the guard (#844).
//  26. an xz, a bzip2, a 7z and a zstd stream, each one magic number followed
//     by deterministic padding, one per scenario: exit status 1, stderr names
//     the file (#844).
//  27. a RAR archive (magic plus padding) and an ELF64 relocatable object
//     (e_type 1, application/x-object), one per scenario: exit status 1,
//     stderr names the file (#844).
//  28. a minimal 512-byte PE32+ image, which file-5.41 reports as
//     application/x-dosexec and file-5.47 as
//     application/vnd.microsoft.portable-executable: exit status 1, stderr
//     names the file whichever name the host's file(1) gives it (#844).
//  29. a stub file(1) on a scrubbed PATH that reports a tracked plain-text
//     file as each binary MIME name in the intended matrix, one subtest per
//     name (every Mach-O, ELF, PE, archive and compressed form, under both the
//     older and the newer file(1) spelling where they differ, plus lzma,
//     compress, lz4, lzip, Java class files, Firefox mozlz4 frames
//     (x-lz4+json), jars (java-archive) and pack200 streams, and the zip
//     containers file(1) names on their own: EPUB (epub+zip), OpenDocument
//     text and spreadsheet, a Word document and an Excel workbook (OOXML), an
//     Android package, StarOffice Writer and Calc, a Visio drawing, and a
//     container subtype carrying a digit
//     (vnd.oasis.opendocument.text-master-template2)):
//     exit status exactly 1, stderr names the file. This pins the matrix on
//     every host, whatever its file(1) version, including types no test here
//     builds (#844, #848, #852).
//  30. the same stub reporting a near miss (application/x-tarball-notes,
//     application/vnd.rarity, application/x-lzmatic,
//     application/x-java-applet-notes, application/x-lz4+jsonx,
//     application/java-archived, application/epub+zipx,
//     application/vnd.oasis.opendocument with no subtype,
//     application/vnd.android.package-archives, application/vnd.sun.xmlx,
//     application/vnd.sun.xml and
//     application/vnd.openxmlformats-officedocument with no subtype,
//     application/x-vnd.sun.xml.writer,
//     application/vnd.ms-visio.drawing.main+xmlx, text/plain): exit status 0,
//     stderr does not name the file. The match stays anchored to whole MIME
//     names, with the container family right after application/.
//  31. a staged gzip stream deleted from the working tree before the run: exit
//     status 1, stderr names the file. The MIME pass reads the index, so
//     removing the working-tree copy does not hide the staged binary (#845).
//  32. a staged gzip stream overwritten with plain text in the working tree
//     (the change left unstaged): exit status 1, stderr names the file (#845).
//  33. a staged scenario 2 payload deleted from the working tree before the
//     run: exit status 1, stderr names the file, through the base64 pass (#845).
//  34. a staged plain-text file overwritten in the working tree with the
//     scenario 2 payload (the change left unstaged): exit status 0, stderr does
//     not name the file. Only what would be committed is the guard's concern.
//  35. the script run with a PATH like scenario 13's whose grep is a stub that
//     exits 2 with a message whenever it is given -I (the base64 passes' flag)
//     and otherwise runs the real grep: exit status exactly 1, stderr carrying
//     the guard's own "check-binaries: the base64 scan failed" reason. A grep
//     that errors partway through the base64 scan must fail the guard closed
//     rather than report nothing found (#792), whatever tree the scan reads.
//  36. a staged gzip stream marked `git update-index --skip-worktree` and then
//     deleted from the working tree: exit status 1, stderr names the file. A
//     commit still records a skip-worktree entry, so the snapshot must hold it
//     too (#845); checkout-index leaves such entries out unless told otherwise.
//  37. the scenario 2 payload staged together with a .gitattributes giving it
//     working-tree-encoding=UTF-16: exit status 1, stderr names the file. An
//     attribute the same commit adds must not rewrite the bytes the passes read:
//     converted to UTF-16 the file holds NUL bytes, grep -I skips it and file(1)
//     reports text/plain (#845). Skipped on a git older than 2.40, which ignores
//     the GIT_ATTR_SOURCE the script relies on.
//  38. an index with nothing checkout-index writes, one subtest each for an
//     empty index and an index holding a single gitlink: exit status 0, stderr
//     empty. The snapshot directory must exist even when it stays empty, or the
//     passes that run inside it fail a tree with nothing to fail (#845). Only
//     the empty index pins that: checkout-index makes a gitlink's directory,
//     which creates the snapshot on the way. The gitlink subtest pins that a
//     tracked path with no file in the snapshot is not an offender.
//  39. an lzma stream (application/x-lzma), a compress stream (.Z,
//     application/x-compress), an lz4 frame (application/x-lz4), an lzip
//     member (application/x-lzip) and a Java class file
//     (application/x-java-applet), each a magic number plus whatever header
//     bytes file-5.41 needs to classify it, followed by deterministic padding,
//     one per scenario: exit status 1, stderr names the file (#848).
//  40. a Firefox mozlz4 frame (magic and size, application/x-lz4+json), a jar
//     built with archive/zip whose first entry is META-INF/ with the 0xCAFE
//     extra field (application/java-archive, not zip) and a pack200 stream
//     (magic CA FE D0 0D, application/x-java-pack200), one per scenario: exit
//     status 1, stderr names the file. Each holds NUL bytes, so the base64
//     passes skip it and only its own MIME name catches it (#848).
//  41. zips built with archive/zip, each followed by a stored member holding a
//     minimal ELF64 executable header, one per scenario: an EPUB-shaped zip
//     (first entry mimetype, stored, body application/epub+zip), an
//     OpenDocument-text-shaped zip (body
//     application/vnd.oasis.opendocument.text), a StarOffice-Writer-shaped zip
//     (body application/vnd.sun.xml.writer) and a Word-document-shaped zip
//     ([Content_Types].xml, _rels/.rels, word/document.xml). file-5.41 reports
//     them under those container names, not application/zip, so a binary
//     could hide inside one: exit status 1, stderr names the file (#852).
//  42. zips built with archive/zip, each followed by a stored member holding a
//     minimal ELF64 executable header, one per scenario: a
//     macro-enabled-Word-document-shaped zip (main part word/document.xml,
//     content type application/vnd.ms-word.document.macroEnabled.main+xml), a
//     macro-enabled-Excel-workbook-shaped zip (main part xl/workbook.xml,
//     content type application/vnd.ms-excel.sheet.macroEnabled.main+xml) and an
//     APK-shaped zip (AndroidManifest.xml, classes.dex). file-5.41 and
//     file-5.47 report the first two under the existing wordprocessingml.document
//     and spreadsheetml.sheet names, keyed on the part directory, and the APK as
//     application/zip on 5.41 and application/vnd.android.package-archive on
//     5.47, so these guard names already flagged: exit status 1, stderr names
//     the file (#856).
//  43. a tracked clean-bodied file whose top-level name is a 120-character
//     base64-alphabet run followed by .txt: exit status 1, stderr names the
//     path. A tracked path name is tracked content too, so the unwrapped shape
//     applies to it (#841). The . is outside the alphabet and ends the run.
//  44. the same with a 119-character run: exit status 0, stderr does not name
//     the path (a regression guard for the threshold).
//  45. a tracked clean-bodied file at <60-character run>/<60-character run>.txt:
//     exit status 1, stderr names the path. The / is in the base64 alphabet, so
//     the run crosses the directory boundary and is 121 characters long; the
//     match is over the whole path, not each component (#841).
//  46. four tracked clean-bodied top-level files, each named a distinct
//     76-character base64-alphabet run with no extension: exit status 1, stderr
//     names all four. Each path holds one base64 run at least 60 wide, and
//     four such runs across the tracked paths are the wrapped shape (#841).
//  47. the same with three such files: exit status 0, stderr names none of
//     them (a regression guard for the threshold).
//  48. the scenario 43 file staged and then deleted from the working tree:
//     exit status 1, stderr names the path, so the path-name pass reads the
//     index rather than the working tree (#841).
//  49. four tracked clean-bodied top-level files, each named a distinct
//     76-character base64-alphabet run followed by .txt: exit status 1, stderr
//     names all four. A wrapped run counts wherever it sits in the path, so an
//     extension does not hide it (#841).
//  50. the same with three such files: exit status 0, stderr names none of
//     them (a regression guard for the threshold).
//  51. four tracked clean-bodied files at my-dir/<76-character run>: exit
//     status 1, stderr names all four. The - breaks the whole-path run, leaving
//     an 80-character run under the unwrapped threshold, so only the wrapped
//     count catches them (#841).
//  52. two tracked clean-bodied files, each named <76-character run>, a
//     newline, <76-character run>.txt: exit status 1, stderr names both. Each
//     path holds two runs and the count is over runs, not paths, so two paths
//     reach four (#841). Skipped where the host refuses a newline in a name.
//  53. one scenario 52 file beside one file named a single 76-character run:
//     exit status 0, stderr names neither. Three runs between them stay under
//     the threshold (#841). Skipped where the host refuses a newline in a name.
//  54. two tracked clean-bodied files named the first two scenario 46 runs,
//     each then left unmerged (its stage-0 entry replaced by stages 1, 2 and 3
//     of the same blob): exit status 0, stderr names neither. git ls-files lists
//     an unmerged path once per stage, so counting every listed line would turn
//     two runs into six and reach the wrapped threshold of four (#870).
//  55. the scenario 43 file left unmerged the same way: exit status 1, stderr
//     names the path exactly once, not once per stage (#870).
//  56. a tracked dangling symlink with the scenario 15 link text, left unmerged
//     the same way: exit status 0, stderr does not name the link. The symlink
//     pass judges stage-0 entries only, as the checkout-index snapshot skips
//     unmerged entries; git refuses a commit until they are resolved, which
//     stages them at stage 0 again (#870).
//  57. a tracked dangling symlink with short, non-base64 link text, under a
//     scrubbed PATH whose grep fails as a read error would (status 2, a message
//     on stderr) on the symlink pass's count of unwrapped runs, and in a second
//     subtest on its count of wrapped lines: exit status 1, stderr carries the
//     guard's own base64-scan reason. Each count's grep status above 1 must fail
//     the guard on its own, not be read as zero matches (#842).
//  58. five tracked clean-bodied top-level files, each named a distinct
//     48-character mixed run (one holding an upper-case letter, a lower-case
//     letter and a digit) followed by .txt: exit status 1, stderr names all
//     five. No run reaches 60, so neither earlier path shape applies, but the
//     paths' alphabet characters, txt included, total 255 across the tracked
//     paths, past the 240 aggregate threshold (#869, #880).
//  59. four such 48-character files and one named a 32-character mixed run:
//     exit status 0, stderr names none of them. 4×51 + 35 = 239 characters
//     stay under the threshold (#869, #880).
//  60. two tracked clean-bodied files, each named sixteen distinct
//     12-character mixed runs joined by - and followed by .txt: exit status 1,
//     stderr names both. Every run is far under 60 and each component under the
//     255-byte limit, yet the 32 runs total 384 characters, so splitting a
//     payload into short pieces does not hide it (#869).
//  61. ten tracked clean-bodied files, each named a distinct 30-character run of
//     lower-case letters and digits only: exit status 0, stderr names none of
//     them. 300 characters, but no path holds an upper-case letter, so none
//     counts: ordinary lower-case names with numbers never do (#869, #880).
//  62. three tracked clean-bodied files named the first three scenario 58 runs
//     plus .txt, each left unmerged as in scenario 54: exit status 0, stderr
//     names none of them. Counted once each they total 153 characters; counted
//     once per stage they would reach 459 (#869, #870).
//  63. five tracked clean-bodied files at <24-character mixed run>/<24-character
//     mixed run>.txt: exit status 1, stderr names all five. Each path holds one
//     49-character run across the / and a txt, 52 characters, and the five
//     total 260 (#869).
//  64. a tracked dangling symlink with the scenario 15 link text at
//     assets/link<TAB>name<SPACE> (a tab inside, a trailing space): exit
//     status 1, and one line of stderr is exactly that path, tab and trailing
//     space included. The symlink pass splits each `git ls-files -s` entry with
//     read but takes the path after the tab itself, because read would strip a
//     trailing space from its last field (#872). Skipped where the host refuses
//     the name.
//  65. the scenario 2 payload followed by one NUL byte: exit status 1, and one
//     line of stderr is exactly the path. grep -I skips the file, so the
//     payload is invisible to the base64 passes, and file(1) does not report a
//     listed MIME type for it, so only the binary-to-grep pass can name it (#791).
//  66. the scenario 2 payload encoded as UTF-16LE behind an FF FE byte-order
//     mark, encoded at run time: exit status 1, and one line of stderr is
//     exactly the path. Every ASCII character carries a NUL byte, so grep -I
//     skips it (#791).
//  67. a #!/bin/sh script whose short text header is followed by a stored zip
//     holding a minimal ELF64 executable header, the shape of a self-extracting
//     installer: exit status 1, and one line of stderr is exactly the path. The
//     zip is not at offset 0, so file(1) does not name it as a zip (#791).
//  68. a zip whose first stored entry is mimetype with the body
//     application/vnd.oasis.opendocument.zzz, a subtype libmagic does not know,
//     followed by a stored ELF64 executable header: exit status 1, and one line
//     of stderr is exactly the path (#791).
//  69. a tracked empty file (web/dist/.gitkeep): exit status 0, stderr does not
//     name it. An empty file holds no NUL byte, and the NUL pass must not flag
//     a placeholder the repository itself tracks (a regression guard, #791).
//  70. four tracked files under interleave/ that sort text, binary, text,
//     binary: a.txt, b.bin (text with one NUL byte), c.txt, d.bin (UTF-16LE
//     text): exit status 1, b.bin and d.bin each fill one whole stderr line,
//     and stderr names neither a.txt nor c.txt. A binary between two text
//     files must not shift which names the NUL pass reports (#791, #967).
//  71. a tracked file holding one NUL byte whose name holds a newline
//     (assets/nul<LF>name.bin): exit status 1, the path fills whole
//     consecutive stderr lines. Skipped where the host refuses a newline in a
//     name (#791).
//  72. an index holding a single file with one NUL byte and nothing else (the
//     script itself unstaged), run under bash and, on macOS, /bin/bash 3.2:
//     exit status exactly 1, the path fills one whole stderr line, and stderr
//     does not carry the guard's base64-scan reason: an index with no text
//     file at all must not read as a failed scan (#791).
//     TestCheckBinariesScriptOnlyBinaryTracked runs it, since every
//     TestCheckBinariesScript row tracks two text files.
//  73. a tracked scripts/installer.sh: a #!/bin/sh line, then at least 1 MiB
//     of short numbered echo lines with no base64 run in them, then the
//     scenario 67 stored zip holding an ELF64 executable header: exit status
//     1, and one line of stderr is exactly the path. grep -I looks for a NUL
//     byte only in its first read buffer and -l stops at the first match, so
//     a NUL byte past the first megabyte must still fail the file (#967).
//  74. a tracked docs/latin1.txt holding Latin-1 and other high bytes
//     ("caf\xe9 na\xefve \x80\x81\xff") but no NUL byte: exit status 0, stderr
//     does not name it. A byte above 0x7F is not a NUL, so the NUL pass must
//     not flag such a file (a regression guard, #967).
//  75. a tracked symlink assets/host-link whose link text is the absolute path
//     of a file outside the repository holding the scenario 2 payload: exit
//     status 0, stderr does not name the link. The symlink pass judges only
//     the short link text, and the content passes must not follow a link into
//     a host file the repository does not track (#850).
//  76. a tracked tools/install.sh holding the scenario 2 payload and a tracked
//     live symlink tools/install-link.sh whose link text is install.sh: exit
//     status 1, one line of stderr is exactly tools/install.sh, and stderr
//     does not name the link. A target that is itself tracked is scanned under
//     its own path, and the link's short text does not trip the symlink pass
//     (#850).
//  77. the text of tools/check-binaries.sh itself: a binary_mime_types=( line
//     closed later by a line that is just ), every line between them blank, a
//     pure # comment, or exactly one non-empty single-quoted entry holding no |
//     and followed only by blanks and an optional # comment; no entry holds a
//     ( or ) not preceded by a backslash, and an error names the line of one
//     that does, since a bare paren would split the one grep group the entries
//     are joined into and quietly narrow the guard; at least one entry, and no
//     entry twice. One MIME name per line keeps a diff that adds or drops a
//     type to one line (#855). It does not assert that a literal . or + is
//     escaped; TestCheckBinariesScriptMIMENames covers that behaviourally.
//     TestCheckBinariesScriptMIMEListOneNamePerLine runs it, and
//     TestCheckBinariesScriptMIMEUnescapedParen proves the paren check on
//     accepted and refused entries without editing the script.
//
// Scenarios 78 to 88 cover base64url (RFC 4648 §5, the alphabet
// [A-Za-z0-9_-]), a second alphabet beside the standard one (#868). Each
// base64url fixture carries a - or a _ every eleventh character, so no
// standard-alphabet run in it reaches 60 and no standard shape sees it. Its
// standard runs are never mixed, but the path holds an upper-case letter and a
// digit, so the mixed pass counts its alphabet characters since #880; the
// path-name fixtures here stay under 240 except in scenarios 83 and 85, which
// fail anyway.
//  78. a 120-character base64url run inside a shell assignment: exit status 1,
//     stderr names the script.
//  79. a 119-character base64url run: exit status 0, stderr does not name the
//     script.
//  80. four wrapped 76-character base64url lines, unpadded: exit status 1,
//     stderr names the file.
//  81. three such lines: exit status 0, stderr does not name the file.
//  82. a tracked dangling symlink whose link text is a 120-character base64url
//     run: exit status 1, stderr names the link.
//  83. a tracked clean-bodied file named a 120-character base64url run plus
//     .txt: exit status 1, stderr names the path.
//  84. the same with a 119-character run: exit status 0, stderr does not name
//     the path.
//  85. four tracked clean-bodied files, each named a distinct 76-character
//     base64url run mixing upper case, lower case and digits: exit status 1,
//     stderr names all four. A mixed base64url run of 60 or more counts
//     towards the wrapped path shape as a standard one does.
//  86. the same with three such files: exit status 0, stderr names none of
//     them.
//  87. four tracked files under docs/decisions/, each named a 72-character
//     run of lower-case letters and digits joined by - (shaped like an ADR
//     file name) plus .md: exit status 0, stderr names none of them. A wide
//     base64url run that is not mixed does not count, or ordinary kebab-case
//     names would fail the tree.
//  88. two tracked files, each named a 70-character mixed standard run, a -,
//     and a 10-character mixed tail: exit status 0, stderr names neither. The
//     standard loop counts each 70-character run once; the 81-character
//     base64url run around it holds that 60+ standard run and must not be
//     counted again, which would reach four.
//
// Scenarios 89 to 92 cover the whole-path rule of #880: a path holding an
// upper-case letter and a digit anywhere counts every [A-Za-z0-9+/_-] character
// it holds towards the 240 threshold (the - and _ since #977), so cutting a
// payload with - _ . into runs that each miss a class no longer hides it.
//  89. five tracked clean-bodied files, each named a distinct 52-character
//     checkBinariesURLRun plus .txt: exit status 1, stderr names all five. No
//     standard run in any of them is mixed (the test checks), but each path
//     holds an upper-case letter and a digit and 55 counted characters, txt
//     included: 275 in all.
//  90. four such names of 45 characters and one of 44: exit status 0, stderr
//     names none of them. 4×48 + 47 = 239 counting the - and _, one under the
//     threshold; the test checks the exact total. A boundary guard.
//  91. ten tracked clean-bodied files, each named a distinct 30-character run
//     of upper- and lower-case letters with no digit, plus .txt: exit status
//     0, stderr names none of them. 330 characters, but a path with no digit
//     never counts, so CamelCase names stay clear. A boundary guard, which also
//     passes before #880.
//  92. five tracked clean-bodied files, each named a distinct 48-character run
//     of upper-case letters and digits only, plus .txt: exit status 1, stderr
//     names all five. No run holds a lower-case letter, so none is mixed under
//     #869, but each path holds an upper-case letter and a digit: 255
//     characters in all. No run reaches 60, so neither path_offenders shape
//     applies.
//  93. the first four names of scenario 58 (four 48-character mixed runs plus
//     .txt, 51 characters each) beside one tracked clean-bodied file at
//     <16-character run>/<16-character run>.txt: exit status 1, stderr names
//     all five. The / is in the alphabet, so the fifth path counts 16 + 1 + 16
//     + 3 = 36 and the total is exactly 240, the threshold; the test checks
//     that total and that the fixtures hold one / in all, so a count that left
//     the / out would reach 239 and pass.
//  94. a tracked clean file, under a scrubbed PATH whose grep is a stub that
//     always exits 1 and prints nothing, the way busybox grep answers the NUL
//     pass's pattern: exit status 1, stderr carries the guard's own
//     base64-scan reason. Before the NUL pass the guard greps a known NUL line
//     with that pass's flags, so a grep that cannot match a NUL fails the guard
//     instead of passing every file as NUL-free (#970).
//  95. five tracked clean-bodied files, each named a distinct 45-character
//     checkBinariesURLRun plus .txt: exit status 1, stderr names all five.
//     5×48 = 240 counting the - and _, exactly the threshold (the test checks
//     the exact total); without them the paths hold only their alphanumerics
//     and stay under it, so the - and _ must count (#977).
//
// Every scenario in TestCheckBinariesScript also asserts that stderr does not
// name the clean file staged beside the fixtures.
//
// Where a scenario of TestCheckBinariesScript says stderr names a path, it
// asserts the whole stderr line, not a substring (#883). The base64, symlink,
// path-name, mixed-run and binary-to-grep passes print the bare path, so that line is exactly
// the path (./- for a top-level -), and a path holding a newline fills whole
// consecutive lines. The MIME pass prints file(1)'s own line, so the line
// starts with the path and a colon and then, after any blanks, holds one
// application/<type> word to its end: the padding varies with the batch and
// the type with the libmagic version, so only that shape is pinned.
//
// The script promises bash 3.2, the /bin/bash macOS ships, so every scenario
// of TestCheckBinariesScript runs a second time, with identical assertions,
// under /bin/bash wherever it reports a 3.x BASH_VERSINFO (macOS), and that
// second run is skipped elsewhere (#884). The interpreter is passed to
// exitCodeWith explicitly because exec resolves the program against the test
// process's PATH and ignores cmd.Env's, so no scrubbed PATH could select it.
//
// Out of scope:
//   - Git history. The script reads the index by design; a blob removed from
//     the index but present in an old commit is not its concern.
//   - A real Mach-O fixture. Its load commands make a minimal header that
//     file(1) accepts more than the test is worth; scenario 29's stub covers
//     application/x-mach-binary. ELF and PE headers are small enough to build,
//     so scenarios 25, 27 and 28 run them through the real file(1).
//   - The missing-file(1) branch. Hiding file(1) would also hide git, which
//     the script needs before it gets that far in a scrubbed PATH.
//   - Other encodings (hex, base32). Issue #23 names base64 only, and #868
//     adds base64url (scenarios 78 to 88).
//   - A run mixing the two alphabets (a + and a _ in one run). Each alphabet
//     is matched on its own, as #868 specifies.
package server_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// checkBinariesFixture is one file a scenario writes into its throwaway
// repository before the script runs.
type checkBinariesFixture struct {
	// path is the file's location relative to the repository root, with
	// forward slashes, exactly as git ls-files and the script will print it.
	path string
	// body is the file's full contents.
	body []byte
	// tracked stages the file with `git add`. An untracked fixture exists on
	// disk only, which is what scenario 7 needs to prove the script reads the
	// index rather than the directory.
	tracked bool
	// linkTo, when non-empty, makes the fixture a symbolic link whose link
	// text is linkTo, written in place of body. The target need not exist, so
	// a scenario can stage a dangling link, which git stores at mode 120000
	// with the link text as its blob. A host that refuses a linkTo holding a
	// newline, or a link path holding a newline or tab or ending in a space,
	// skips the scenario rather than failing it.
	linkTo string
}

// checkBinariesOddName reports whether s holds a newline or a tab or ends in a
// space: the shapes a host filesystem may refuse in a symlink's path, so a
// scenario built on one is skipped there rather than failed.
func checkBinariesOddName(s string) bool {
	return strings.ContainsAny(s, "\n\t") || strings.HasSuffix(s, " ")
}

// checkBinariesCleanFile is the path of an ordinary prose file staged beside
// every offender, so a scenario can assert that the script named only the
// file at fault rather than every tracked file.
const checkBinariesCleanFile = "docs/notes.md"

// checkBinariesCleanBody is the prose staged at checkBinariesCleanFile. Its
// words are short and space-separated, so no heuristic has anything to find.
const checkBinariesCleanBody = "# Notes\n\nA plain file with nothing hidden in it.\n"

// checkBinariesBytes returns n deterministic, well-spread bytes. Encoding them
// gives a base64 string that exercises the whole alphabet, including + and /,
// without the test carrying a literal blob.
func checkBinariesBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		// 131 is odd, so any 256 consecutive values of i produce every byte
		// value exactly once.
		b[i] = byte(i*131 + 7)
	}
	return b
}

// checkBinariesRun returns an unpadded base64 run of exactly n characters,
// cut from the encoding of enough deterministic bytes to cover it.
func checkBinariesRun(n int) string {
	encoded := base64.StdEncoding.EncodeToString(checkBinariesBytes(n))
	return encoded[:n]
}

// checkBinariesNameRun returns a run of exactly n base64-alphabet characters,
// starting skip characters in, with + and / left out, so it can stand as one
// path component of a fixture name. It is cut from checkBinariesRun's output,
// so it is deterministic, and distinct skips give distinct runs.
func checkBinariesNameRun(n, skip int) string {
	// + and / are 2 of the 64 symbols, so twice the length leaves ample room.
	encoded := checkBinariesRun(2 * (n + skip))
	name := strings.NewReplacer("+", "", "/", "").Replace(encoded)
	return name[skip : skip+n]
}

// checkBinariesUpper, checkBinariesLower and checkBinariesDigits are the three
// character classes a mixed run must each draw on at least once.
const (
	// checkBinariesUpper is every upper-case letter of the base64 alphabet.
	checkBinariesUpper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	// checkBinariesLower is every lower-case letter of the base64 alphabet.
	checkBinariesLower = "abcdefghijklmnopqrstuvwxyz"
	// checkBinariesDigits is every digit of the base64 alphabet.
	checkBinariesDigits = "0123456789"
)

// checkBinariesMustBeMixed fails the test unless run holds at least one
// upper-case letter, one lower-case letter and one digit, the classes that
// make a path-name run mixed (#869). It returns run, so a fixture can be
// checked where it is built and can never silently lose a class.
func checkBinariesMustBeMixed(t *testing.T, run string) string {
	t.Helper()

	if !strings.ContainsAny(run, checkBinariesUpper) || !strings.ContainsAny(run, checkBinariesLower) || !strings.ContainsAny(run, checkBinariesDigits) {
		t.Fatalf("fixture run %q is not mixed: want an upper-case letter, a lower-case letter and a digit", run)
	}
	return run
}

// checkBinariesMustBeLowerDigit fails the test unless run holds at least one
// digit and no upper-case letter, so it can never count as mixed whatever its
// length (#869). It returns run.
func checkBinariesMustBeLowerDigit(t *testing.T, run string) string {
	t.Helper()

	if strings.ContainsAny(run, checkBinariesUpper) || !strings.ContainsAny(run, checkBinariesDigits) {
		t.Fatalf("fixture run %q: want a digit and no upper-case letter", run)
	}
	return run
}

// checkBinariesMixedRuns returns one checkBinariesNameRun of n characters per
// skip, each checked by checkBinariesMustBeMixed, and fails the test if any two
// are equal: a repeated run would stage one path where a scenario counts two.
func checkBinariesMixedRuns(t *testing.T, n int, skips ...int) []string {
	t.Helper()

	return checkBinariesDistinct(t, checkBinariesNameRunsAt(n, skips, func(run string) string {
		return checkBinariesMustBeMixed(t, run)
	}))
}

// checkBinariesNameRunsAt returns check applied to one checkBinariesNameRun of
// n characters per skip, in the order of skips.
func checkBinariesNameRunsAt(n int, skips []int, check func(string) string) []string {
	out := make([]string, 0, len(skips))
	for _, skip := range skips {
		out = append(out, check(checkBinariesNameRun(n, skip)))
	}
	return out
}

// checkBinariesDistinct fails the test if any two of runs are equal ignoring
// case, and otherwise returns runs unchanged. Case is ignored because a
// case-insensitive file system (the macOS default) would write two such names
// to one file.
func checkBinariesDistinct(t *testing.T, runs []string) []string {
	t.Helper()

	seen := make(map[string]bool, len(runs))
	for _, run := range runs {
		key := strings.ToLower(run)
		if seen[key] {
			t.Fatalf("fixture run %q appears twice ignoring case, want distinct runs", run)
		}
		seen[key] = true
	}
	return runs
}

// checkBinariesWrapped returns lines of pure base64 wrapped at 76 characters,
// the MIME line length. Two bytes short of a whole number of lines, so the
// last line ends in == padding as a real wrapped payload usually does.
func checkBinariesWrapped(lines int) string {
	// 57 bytes encode to exactly one 76-character line.
	encoded := base64.StdEncoding.EncodeToString(checkBinariesBytes(lines*57 - 2))
	var out strings.Builder
	for i := 0; i < len(encoded); i += 76 {
		out.WriteString(encoded[i:min(i+76, len(encoded))])
		out.WriteString("\n")
	}
	return out.String()
}

// checkBinariesURLSegment is how many characters of a checkBinariesURLRun lie
// between two separators: ten alphanumerics, then a - or a _.
const checkBinariesURLSegment = 11

// checkBinariesURLRun returns a run of exactly n base64url-alphabet characters
// ([A-Za-z0-9_-], RFC 4648 §5), starting skip characters into
// checkBinariesNameRun's output, so distinct skips give distinct runs (#868).
// Every eleventh character is a separator, - and _ in turn, so no run of the
// standard alphabet [A-Za-z0-9+/] inside it reaches 11, far below the 60 the
// standard shapes need: only a check over the base64url alphabet can see it.
// The ten alphanumerics between separators are folded to lower case and to
// upper case in turn, so no standard-alphabet run inside it is mixed, while the
// whole run still mixes upper case, lower case and digits, which the test
// checks. That is the shape that slipped past the per-run mixed pass of #869
// and that the per-path rule of #880 counts.
func checkBinariesURLRun(t *testing.T, n, skip int) string {
	t.Helper()

	source := checkBinariesNameRun(n, skip)
	var out strings.Builder
	for i, c := range source {
		separator := i%checkBinariesURLSegment == checkBinariesURLSegment-1
		even := (i/checkBinariesURLSegment)%2 == 0
		switch {
		case separator && even:
			out.WriteByte('-')
		case separator:
			out.WriteByte('_')
		case even:
			out.WriteString(strings.ToLower(string(c)))
		default:
			out.WriteString(strings.ToUpper(string(c)))
		}
	}
	run := out.String()
	if !strings.Contains(run, "-") || !strings.Contains(run, "_") {
		t.Fatalf("fixture run %q: want both - and _ in a base64url run", run)
	}
	return checkBinariesMustBeMixed(t, run)
}

// checkBinariesURLWrapped returns lines distinct 76-character
// checkBinariesURLRun lines, each followed by a newline and none padded: the
// wrapped shape over the base64url alphabet (#868).
func checkBinariesURLWrapped(t *testing.T, lines int) string {
	t.Helper()

	var out strings.Builder
	for i := range lines {
		out.WriteString(checkBinariesURLRun(t, 76, i*76))
		out.WriteString("\n")
	}
	return out.String()
}

// checkBinariesStdAlphabet is the standard base64 alphabet [A-Za-z0-9+/].
const checkBinariesStdAlphabet = checkBinariesUpper + checkBinariesLower + checkBinariesDigits + "+/"

// checkBinariesCountedAlphabet is every character mixed_offenders counts: the
// standard alphabet and base64url's - and _ (#977).
const checkBinariesCountedAlphabet = checkBinariesStdAlphabet + "-_"

// checkBinariesAlphabetChars returns how many characters of path lie in
// checkBinariesCountedAlphabet: the length of all its base64 and base64url
// runs added together, which is what a path counts towards the aggregate
// path-name threshold once it holds an upper-case letter and a digit (#880,
// #977).
func checkBinariesAlphabetChars(path string) int {
	n := 0
	for _, c := range path {
		if strings.ContainsRune(checkBinariesCountedAlphabet, c) {
			n++
		}
	}
	return n
}

// checkBinariesAlphabetTotal fails the test unless the sum of
// checkBinariesAlphabetChars over paths equals want when exact is set, or is at
// least want otherwise, so a fixture can never drift off the boundary it is
// built to sit on (#880).
func checkBinariesAlphabetTotal(t *testing.T, paths []string, want int, exact bool) {
	t.Helper()

	total := 0
	for _, p := range paths {
		total += checkBinariesAlphabetChars(p)
	}
	if exact && total != want {
		t.Fatalf("fixture paths %q hold %d base64 or base64url characters, want exactly %d", paths, total, want)
	}
	if !exact && total < want {
		t.Fatalf("fixture paths %q hold %d base64 or base64url characters, want at least %d", paths, total, want)
	}
}

// checkBinariesMustHaveNoMixedRun fails the test if any standard-alphabet run
// of path holds an upper-case letter, a lower-case letter and a digit, so the
// per-run rule of #869 can never count it and only a whole-path rule (#880)
// can. It returns path.
func checkBinariesMustHaveNoMixedRun(t *testing.T, path string) string {
	t.Helper()

	runs := strings.FieldsFunc(path, func(c rune) bool { return !strings.ContainsRune(checkBinariesStdAlphabet, c) })
	for _, run := range runs {
		if strings.ContainsAny(run, checkBinariesUpper) && strings.ContainsAny(run, checkBinariesLower) && strings.ContainsAny(run, checkBinariesDigits) {
			t.Fatalf("fixture path %q holds the mixed run %q, want no mixed standard-alphabet run", path, run)
		}
	}
	return path
}

// checkBinariesMustHaveUpperDigit fails the test unless path holds at least
// one upper-case letter and one digit anywhere, the classes that make a whole
// path count towards the aggregate path-name threshold (#880). It returns
// path.
func checkBinariesMustHaveUpperDigit(t *testing.T, path string) string {
	t.Helper()

	if !strings.ContainsAny(path, checkBinariesUpper) || !strings.ContainsAny(path, checkBinariesDigits) {
		t.Fatalf("fixture path %q: want an upper-case letter and a digit", path)
	}
	return path
}

// checkBinariesLongScript returns a #!/bin/sh line followed by at least n
// bytes of short, numbered echo lines. Every line is under 60 characters and
// breaks its words with spaces, a colon and punctuation, so no base64 pass
// sees a run in it; the length pushes whatever follows past the first buffer
// grep -I reads for a NUL byte (#967).
func checkBinariesLongScript(n int) []byte {
	var out bytes.Buffer
	out.WriteString("#!/bin/sh\n")
	for i := 0; out.Len() < n+len("#!/bin/sh\n"); i++ {
		fmt.Fprintf(&out, "echo step %d: unpack, verify; done.\n", i)
	}
	return out.Bytes()
}

// checkBinariesGzip returns a gzip stream compressing a short text, which
// file(1) reports as application/gzip.
func checkBinariesGzip(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte("an archive is still a binary\n")); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

// checkBinariesELF returns a minimal 64-byte ELF64 little-endian header for
// x86-64 with the given e_type: 1 (relocatable), which file(1) reports as
// application/x-object, or 2 (executable), application/x-executable. No
// program or section headers follow; file(1) needs only the header.
func checkBinariesELF(etype uint16) []byte {
	b := make([]byte, 64)
	copy(b, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1}) // magic, ELFCLASS64, little-endian, EV_CURRENT
	binary.LittleEndian.PutUint16(b[16:], etype)  // e_type
	binary.LittleEndian.PutUint16(b[18:], 62)     // e_machine: EM_X86_64
	binary.LittleEndian.PutUint32(b[20:], 1)      // e_version
	return b
}

// checkBinariesPE returns a minimal 512-byte PE32+ console image for x86-64:
// an MZ stub pointing at a PE header that claims one section (its section
// header left zero) and a PE32+ optional header, otherwise zero. file-5.41 reports it as application/x-dosexec and
// file-5.47 as application/vnd.microsoft.portable-executable.
func checkBinariesPE() []byte {
	b := make([]byte, 512)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80) // e_lfanew: offset of the PE header
	copy(b[0x80:], "PE\x00\x00")                  // PE signature
	// The offsets below follow e_lfanew: the 20-byte COFF header at 0x84, the optional header at 0x98.
	binary.LittleEndian.PutUint16(b[0x84:], 0x8664) // Machine: AMD64
	binary.LittleEndian.PutUint16(b[0x86:], 1)      // NumberOfSections
	binary.LittleEndian.PutUint16(b[0x94:], 0xf0)   // SizeOfOptionalHeader
	binary.LittleEndian.PutUint16(b[0x96:], 0x22)   // Characteristics: executable, large-address-aware
	binary.LittleEndian.PutUint16(b[0x98:], 0x20b)  // optional header magic: PE32+
	binary.LittleEndian.PutUint16(b[0x98+68:], 3)   // Subsystem: Windows console
	return b
}

// checkBinariesTar returns an uncompressed tar archive holding one member, a
// minimal ELF64 executable header, which file(1) reports as application/x-tar.
func checkBinariesTar(t *testing.T) []byte {
	t.Helper()

	elf := checkBinariesELF(2)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "tool", Mode: 0o755, Size: int64(len(elf))}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(elf); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	return buf.Bytes()
}

// checkBinariesClassHeader is the first eight bytes of a Java class file: the
// magic 0xCAFEBABE, minor version 0 and major version 0x34 (Java 8). A major
// above 30 is what tells file(1) it is not a Mach-O universal binary, which
// shares the magic. Pass it through checkBinariesMagic, which copies it, so
// the shared slice is never written through.
var checkBinariesClassHeader = []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34}

// checkBinariesJar returns a zip laid out as jar(1) writes one: a first entry
// META-INF/ carrying the 0xCAFE extra field (its 2-byte id, then a zero data
// length), then a class file. file(1) reports it as application/java-archive
// rather than application/zip because of that first entry.
func checkBinariesJar(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: "META-INF/", Extra: []byte{0xfe, 0xca, 0x00, 0x00}}); err != nil {
		t.Fatalf("zip META-INF/ header: %v", err)
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "Tool.class", Method: zip.Store})
	if err != nil {
		t.Fatalf("zip class header: %v", err)
	}
	if _, err := w.Write(checkBinariesMagic(checkBinariesClassHeader...)); err != nil {
		t.Fatalf("zip class write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// checkBinariesStoredZip returns a zip whose entries, each a name and body
// pair, are stored uncompressed in the order given, with their CRC and sizes in
// the local header rather than in a trailing data descriptor. That is how
// office suites and EPUB tools lay out a zip container, and file-5.41 needs it:
// its OOXML rule skips from one local header to the next by the sizes recorded
// there, which archive/zip's streaming writer leaves zero.
func checkBinariesStoredZip(t *testing.T, entries ...[2]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		name, body := e[0], []byte(e[1])
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               name,
			Method:             zip.Store,
			CRC32:              crc32.ChecksumIEEE(body),
			CompressedSize64:   uint64(len(body)),
			UncompressedSize64: uint64(len(body)),
		})
		if err != nil {
			t.Fatalf("zip %s header: %v", name, err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("zip %s write: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// checkBinariesMimetypeZip returns a zip laid out as an EPUB or an
// OpenDocument file is: a first entry named mimetype, stored, whose body is
// mimetype, then a stored member holding a minimal ELF64 executable header.
// file(1) reports such a zip by the name in that first entry (on file-5.41,
// application/epub+zip or application/vnd.oasis.opendocument.text) rather than
// as application/zip, which is how a binary could ride inside one (#852).
func checkBinariesMimetypeZip(t *testing.T, mimetype string) []byte {
	t.Helper()

	return checkBinariesStoredZip(t, [2]string{"mimetype", mimetype}, [2]string{"tool", string(checkBinariesELF(2))})
}

// checkBinariesOOXMLZip returns a zip laid out as an Office Open XML document
// is: [Content_Types].xml first, a Types document whose one Override gives the
// main part its contentType, then _rels/.rels, then the main part itself named
// part (word/document.xml, xl/workbook.xml), then a stored member holding a
// minimal ELF64 executable header. file(1) names such a zip by the directory
// of its main part, not by contentType: on file-5.41 and file-5.47 a word/ zip
// is application/vnd.openxmlformats-officedocument.wordprocessingml.document
// and an xl/ zip ...spreadsheetml.sheet, macro-enabled or not, never
// application/zip; without the _rels/.rels entry it falls back to
// application/zip (#852, #856).
func checkBinariesOOXMLZip(t *testing.T, contentType, part string) []byte {
	t.Helper()

	types := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Override PartName="/` + part + `" ContentType="` + contentType + `"/>` +
		`</Types>`
	return checkBinariesStoredZip(t,
		[2]string{"[Content_Types].xml", types},
		[2]string{"_rels/.rels", "<Relationships/>"},
		[2]string{part, "<root/>"},
		[2]string{"tool", string(checkBinariesELF(2))},
	)
}

// checkBinariesAPKZip returns a zip laid out as an Android package is:
// AndroidManifest.xml, then classes.dex opening with the dex magic, then a
// stored member holding a minimal ELF64 executable header. file-5.41 reports it
// as application/zip and file-5.47 as application/vnd.android.package-archive;
// both are names check-binaries.sh already flags (#856).
func checkBinariesAPKZip(t *testing.T) []byte {
	t.Helper()

	return checkBinariesStoredZip(t,
		[2]string{"AndroidManifest.xml", "x"},
		[2]string{"classes.dex", "dex\n035\x00"},
		[2]string{"tool", string(checkBinariesELF(2))},
	)
}

// checkBinariesUTF16LE returns text encoded as UTF-16LE behind the FF FE
// byte-order mark, as a Windows editor saves "Unicode" text. Every ASCII
// character becomes itself and a NUL byte, which is what makes grep -I skip
// the file (#791).
func checkBinariesUTF16LE(text []byte) []byte {
	out := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(string(text))) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}

// checkBinariesMagic returns magic followed by 256 deterministic padding
// bytes, enough for file(1) to recognise a compressed stream or archive by its
// magic number without the test carrying a real one.
func checkBinariesMagic(magic ...byte) []byte {
	// A fresh slice, so a caller's spread slice with spare capacity is never written through.
	return append(append([]byte(nil), magic...), checkBinariesBytes(256)...)
}

// checkBinariesGit runs one git command against the throwaway repository at
// dir and fails the test with git's own output if it does not succeed.
func checkBinariesGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// checkBinariesUnmerge replaces the stage-0 index entry of path in the
// throwaway repository at dir with stages 1, 2 and 3 of the same blob and
// mode, the shape a conflicted merge leaves behind. It reads the entry with
// `git ls-files -s` and rewrites it through `git update-index --index-info`:
// a mode-0 line removes the stage-0 entry, then one line per stage adds it
// back unmerged. Both commands run NUL-terminated, so any path name survives.
func checkBinariesUnmerge(t *testing.T, dir, path string) {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "ls-files", "-s", "-z", "--", path).Output()
	if err != nil {
		t.Fatalf("git ls-files -s %s: %v", path, err)
	}
	// One entry: "<mode> <object> 0\t<path>\x00".
	meta, _, ok := strings.Cut(string(out), "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 3 || fields[2] != "0" {
		t.Fatalf("git ls-files -s %s printed %q, want one stage-0 entry", path, out)
	}
	mode, object := fields[0], fields[1]

	var info strings.Builder
	// The null object id must match the repository's hash length (40 hex
	// digits for SHA-1, 64 for SHA-256), so it is sized from the real id.
	fmt.Fprintf(&info, "0 %s\t%s\x00", strings.Repeat("0", len(object)), path)
	for stage := 1; stage <= 3; stage++ {
		fmt.Fprintf(&info, "%s %s %d\t%s\x00", mode, object, stage, path)
	}
	cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "update-index", "-z", "--index-info")
	cmd.Stdin = strings.NewReader(info.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git update-index --index-info for %s: %v\n%s", path, err, out)
	}
}

// checkBinariesNeedTools skips the test unless every program the script runs
// is on PATH.
func checkBinariesNeedTools(t *testing.T) {
	t.Helper()

	for _, tool := range []string{"bash", "git", "file"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping: %s not found on PATH; tools/check-binaries.sh needs it", tool)
		}
	}
}

// checkBinariesNeedGit skips the test unless the host git is at least
// major.minor. It reads `git version`, whose third field is the dotted release
// on every build seen (an Apple build appends " (Apple Git-NNN)" after it).
func checkBinariesNeedGit(t *testing.T, major, minor int) {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", "version").Output()
	if err != nil {
		t.Fatalf("git version: %v", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 3 {
		t.Fatalf("git version printed %q, want \"git version X.Y...\"", out)
	}
	// Sscanf stops at the first non-digit after the minor, so a release
	// candidate such as "2.40-rc0" still yields 2 and 40.
	var gotMajor, gotMinor int
	if _, err := fmt.Sscanf(fields[2], "%d.%d", &gotMajor, &gotMinor); err != nil {
		t.Fatalf("git version printed %q, want a numeric major.minor: %v", out, err)
	}
	if gotMajor < major || (gotMajor == major && gotMinor < minor) {
		t.Skipf("skipping: git %d.%d is older than %d.%d, which this scenario needs", gotMajor, gotMinor, major, minor)
	}
}

// checkBinariesCopyScript writes a copy of the real tools/check-binaries.sh
// into root's tools/ directory, without staging it.
func checkBinariesCopyScript(t *testing.T, root string) {
	t.Helper()

	source := filepath.Join(repoRoot(t), "tools", "check-binaries.sh")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	checkBinariesWrite(t, root, checkBinariesFixture{
		path: "tools/check-binaries.sh",
		body: body,
	})
}

// checkBinariesRepo creates a git repository in a fresh temp dir holding a
// copy of the real tools/check-binaries.sh, staged as it is in the real
// repository, and returns its root.
func checkBinariesRepo(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	checkBinariesGit(t, root, "init", "-q")
	checkBinariesGit(t, root, "config", "user.name", "check-binaries test")
	checkBinariesGit(t, root, "config", "user.email", "check-binaries@example.invalid")
	checkBinariesCopyScript(t, root)
	checkBinariesGit(t, root, "add", "--", "tools/check-binaries.sh")
	return root
}

// checkBinariesWrite writes one fixture under root, creating its parent
// directories as needed. A fixture with linkTo set becomes a symbolic link
// to linkTo rather than a file holding body. A host that refuses a fixture
// path holding a newline, or a symlink whose link text holds a newline or
// whose path checkBinariesOddName flags, skips the scenario rather than
// failing it.
func checkBinariesWrite(t *testing.T, root string, f checkBinariesFixture) {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(f.path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", f.path, err)
	}
	if f.linkTo != "" {
		if err := os.Symlink(f.linkTo, path); err != nil {
			if strings.Contains(f.linkTo, "\n") {
				t.Skipf("skipping: the host refuses a symlink whose link text holds a newline: %v", err)
			}
			if checkBinariesOddName(f.path) {
				t.Skipf("skipping: the host refuses a symlink named %q: %v", f.path, err)
			}
			t.Fatalf("symlink %s -> %s: %v", f.path, f.linkTo, err)
		}
		return
	}
	if err := os.WriteFile(path, f.body, 0o644); err != nil {
		if strings.Contains(f.path, "\n") {
			t.Skipf("skipping: the host refuses a file name holding a newline: %v", err)
		}
		t.Fatalf("write %s: %v", f.path, err)
	}
}

// TestCheckBinariesScript runs tools/check-binaries.sh against throwaway
// repositories holding one kind of fixture each. See the file header for the
// scenario list and what lies outside it.
func TestCheckBinariesScript(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	clean := checkBinariesFixture{
		path:    checkBinariesCleanFile,
		body:    []byte(checkBinariesCleanBody),
		tracked: true,
	}
	payload := func(n int) []byte {
		return []byte("#!/usr/bin/env bash\nPAYLOAD=\"" + checkBinariesRun(n) + "\"\necho done\n")
	}
	wrapped := func(lines int) []byte {
		return []byte("Release notes follow.\n\n" + checkBinariesWrapped(lines) + "\nEnd of notes.\n")
	}
	// The integrity value is the base64 of a 64-byte digest: 86 alphabet
	// characters and == padding, behind a hyphen that breaks the run.
	sri := base64.StdEncoding.EncodeToString(checkBinariesBytes(64))
	lockfile := []byte("{\n  \"packages\": {\n    \"node_modules/left-pad\": {\n" +
		"      \"version\": \"1.3.0\",\n" +
		"      \"resolved\": \"https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz\",\n" +
		"      \"integrity\": \"sha512-" + sri + "\"\n" +
		"    }\n  }\n}\n")
	// The payload with one byte that is not valid UTF-8 and is not NUL, so
	// a grep that judged binaries by encoding under a UTF-8 locale would skip it.
	invalidUTF8 := append(payload(120), 0xFF, '\n')
	// A UTF-8 locale for the run, as a developer's shell or a CI runner sets it.
	utf8Env := append(os.Environ(), "LANG=C.UTF-8", "LC_ALL=C.UTF-8")
	// nameBody is the clean text staged under every encoded path name, so only
	// the name itself can trip the guard.
	nameBody := []byte("Plain text.\n")
	// The . in .txt is outside the base64 alphabet, so it ends the run in the name.
	name120 := checkBinariesNameRun(120, 0) + ".txt"
	name119 := checkBinariesNameRun(119, 0) + ".txt"
	// Two 60-character components joined by /, itself in the alphabet: a
	// 121-character run over the whole path, though no component reaches 120.
	nameAcross := checkBinariesNameRun(60, 0) + "/" + checkBinariesNameRun(60, 60) + ".txt"
	// Four distinct 76-character names, each a pure-base64 line when listed.
	wrappedNames := []string{
		checkBinariesNameRun(76, 0),
		checkBinariesNameRun(76, 76),
		checkBinariesNameRun(76, 152),
		checkBinariesNameRun(76, 228),
	}
	// withTxt returns each of runs followed by .txt, whose . ends the run.
	withTxt := func(runs ...string) []string {
		out := make([]string, 0, len(runs))
		for _, r := range runs {
			out = append(out, r+".txt")
		}
		return out
	}
	// The wrapped names behind an extension: the . ends each run, which still
	// counts towards the wrapped shape wherever it sits in the path.
	wrappedTxtNames := withTxt(wrappedNames...)
	// The wrapped names under a hyphenated directory. The - breaks the
	// whole-path run, so the longest run is dir/ plus 76, 80 characters, and
	// only the wrapped count can catch these.
	hyphenDirNames := []string{
		"my-dir/" + wrappedNames[0],
		"my-dir/" + wrappedNames[1],
		"my-dir/" + wrappedNames[2],
		"my-dir/" + wrappedNames[3],
	}
	// Two names each holding two 76-character runs split by a newline, so
	// four runs between them though only two paths. Each is one 157-byte
	// component, under the 255-byte limit.
	newlineNames := []string{
		wrappedNames[0] + "\n" + wrappedNames[1] + ".txt",
		wrappedNames[2] + "\n" + wrappedNames[3] + ".txt",
	}
	// Five distinct 48-character mixed runs: 255 characters between them with
	// each txt (#880), past the aggregate threshold, though none comes near 60.
	mixed48 := checkBinariesMixedRuns(t, 48, 0, 48, 96, 144, 192)
	mixedNames := withTxt(mixed48...)
	checkBinariesAlphabetTotal(t, mixedNames, 240, false)
	// The first four of those beside a 32-character mixed run: 4*51 + 35 = 239.
	mixed32Name := checkBinariesMustBeMixed(t, checkBinariesNameRun(32, 240)) + ".txt"
	// Copied: mixedNames[:4] shares mixedNames' backing array, so appending to
	// it would overwrite mixedNames[4] and change scenario 58's fixtures.
	underNames := append(append([]string(nil), mixedNames[:4]...), mixed32Name)
	checkBinariesAlphabetTotal(t, underNames, 239, true)
	// Thirty-two distinct 12-character mixed runs, sixteen per name joined by
	// the -, which is outside the alphabet: 384 characters in two
	// 211-byte components, every run far below 60. The skips step by 12 from 0
	// but leave out 60 and 276, whose runs are not mixed.
	mixed12 := checkBinariesMixedRuns(t, 12,
		0, 12, 24, 36, 48, 72, 84, 96, 108, 120, 132, 144, 156, 168, 180, 192,
		204, 216, 228, 240, 252, 264, 288, 300, 312, 324, 336, 348, 360, 372, 384, 396)
	splitNames := []string{
		strings.Join(mixed12[:16], "-") + ".txt",
		strings.Join(mixed12[16:], "-") + ".txt",
	}
	// Ten distinct 30-character runs of lower-case letters and digits only:
	// 300 characters, none of them mixed.
	lowerDigitNames := withTxt(checkBinariesDistinct(t, checkBinariesNameRunsAt(30,
		[]int{0, 30, 60, 90, 120, 150, 180, 210, 240, 270},
		func(run string) string { return checkBinariesMustBeLowerDigit(t, strings.ToLower(run)) }))...)
	// Five paths <24-character mixed run>/<24-character mixed run>.txt: the /
	// is in the alphabet, so each holds one 49-character run, 245 in all.
	mixed24 := checkBinariesMixedRuns(t, 24, 0, 24, 48, 72, 96, 120, 144, 168, 192, 216)
	acrossNames := make([]string, 0, 5)
	for i := 0; i < len(mixed24); i += 2 {
		acrossNames = append(acrossNames, checkBinariesMustBeMixed(t, mixed24[i]+"/"+mixed24[i+1])+".txt")
	}
	// The base64url fixtures (#868): every run is a checkBinariesURLRun, whose
	// standard-alphabet runs stay under 11 characters and are never mixed, so
	// only a check over the base64url alphabet can catch it.
	urlPayload := func(n int) []byte {
		return []byte("#!/usr/bin/env bash\nTOKEN=\"" + checkBinariesURLRun(t, n, 0) + "\"\necho done\n")
	}
	urlWrapped := func(lines int) []byte {
		return []byte("Release notes follow.\n\n" + checkBinariesURLWrapped(t, lines) + "\nEnd of notes.\n")
	}
	urlName120 := checkBinariesURLRun(t, 120, 0) + ".txt"
	urlName119 := checkBinariesURLRun(t, 119, 0) + ".txt"
	// Four distinct 76-character base64url names, each a mixed wide run.
	urlWrappedNames := checkBinariesDistinct(t, []string{
		checkBinariesURLRun(t, 76, 0),
		checkBinariesURLRun(t, 76, 76),
		checkBinariesURLRun(t, 76, 152),
		checkBinariesURLRun(t, 76, 228),
	})
	// Four 72-character kebab names shaped like an ADR file name: lower-case
	// letters and digits joined by -, a wide base64url run that is not mixed.
	kebabNames := []string{
		"docs/decisions/0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md",
		"docs/decisions/0020-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md",
		"docs/decisions/0021-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md",
		"docs/decisions/0022-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md",
	}
	// Two names, each a 70-character mixed standard run, a -, and a
	// 10-character mixed tail: the standard loop counts one wide run per name,
	// and the 81-character base64url run around it holds that 60+ standard
	// run, so counting it as well would reach four. Their mixed runs total 160.
	mixed70 := checkBinariesMixedRuns(t, 70, 0, 80)
	mixed10 := checkBinariesMixedRuns(t, 10, 70, 150)
	stdInURLNames := []string{
		mixed70[0] + "-" + mixed10[0],
		mixed70[1] + "-" + mixed10[1],
	}
	// The whole-path fixtures (#880). wholePathName names one
	// checkBinariesURLRun plus .txt, checked to hold an upper-case letter and a
	// digit but no mixed standard run: the - and _ cut it into 10-character
	// runs, each all lower or all upper case. Since #977 the - and _ count too,
	// so an n-character run counts n + 3 with its txt.
	wholePathName := func(n, skip int) string {
		return checkBinariesMustHaveNoMixedRun(t, checkBinariesMustHaveUpperDigit(t, checkBinariesURLRun(t, n, skip)+".txt"))
	}
	// Five 52-character names: 5*55 = 275 characters, past the 240 threshold.
	splitURLNames := checkBinariesDistinct(t, []string{
		wholePathName(52, 0),
		wholePathName(52, 52),
		wholePathName(52, 104),
		wholePathName(52, 156),
		wholePathName(52, 208),
	})
	checkBinariesAlphabetTotal(t, splitURLNames, 240, false)
	// Four 45-character names and one 44-character one: 4*48 + 47 = 239.
	splitURLUnderNames := checkBinariesDistinct(t, []string{
		wholePathName(45, 300),
		wholePathName(45, 348),
		wholePathName(45, 396),
		wholePathName(45, 444),
		wholePathName(44, 492),
	})
	checkBinariesAlphabetTotal(t, splitURLUnderNames, 239, true)
	// Five 45-character names: 5*48 = 240 exactly, the threshold, reached only
	// because the - and _ count (#977); their standard runs alone stay below it,
	// which the test checks.
	splitURLAtNames := checkBinariesDistinct(t, []string{
		wholePathName(45, 600),
		wholePathName(45, 648),
		wholePathName(45, 696),
		wholePathName(45, 744),
		wholePathName(45, 792),
	})
	checkBinariesAlphabetTotal(t, splitURLAtNames, 240, true)
	if joined := strings.Join(splitURLAtNames, ""); !strings.ContainsAny(joined, "-_") {
		t.Fatalf("fixture paths %q hold no - or _, want some: without them the scenario tests nothing new", splitURLAtNames)
	}
	// Ten 30-character CamelCase-shaped runs of upper- and lower-case letters
	// only: 330 characters with txt, none of them a digit.
	letterNames := withTxt(checkBinariesDistinct(t, checkBinariesNameRunsAt(60,
		[]int{0, 60, 120, 180, 240, 300, 360, 420, 480, 540},
		func(run string) string {
			letters := strings.Map(func(c rune) rune {
				if strings.ContainsRune(checkBinariesDigits, c) {
					return -1
				}
				return c
			}, run)
			if len(letters) < 30 || !strings.ContainsAny(letters[:30], checkBinariesUpper) || !strings.ContainsAny(letters[:30], checkBinariesLower) {
				t.Fatalf("fixture run %q: want 30 letters of both cases once digits are dropped", run)
			}
			return letters[:30]
		}))...)
	checkBinariesAlphabetTotal(t, letterNames, 240, false)
	// Five 48-character runs of upper-case letters and digits only: 255
	// characters with txt, no run mixed, as none holds a lower-case letter.
	upperDigitNames := withTxt(checkBinariesDistinct(t, checkBinariesNameRunsAt(48,
		[]int{0, 48, 96, 144, 192},
		func(run string) string { return strings.ToUpper(run) }))...)
	for _, p := range upperDigitNames {
		checkBinariesMustHaveNoMixedRun(t, checkBinariesMustHaveUpperDigit(t, p))
	}
	checkBinariesAlphabetTotal(t, upperDigitNames, 240, false)
	// The first four scenario 58 names beside <16-character run>/<16-character
	// run>.txt, which counts 36 with its / and txt: 4*51 + 36 = 240 exactly,
	// and the one / in all is what lifts it from 239 to the threshold. Copied,
	// as underNames is, so mixedNames[4] is left alone.
	slashName := checkBinariesMustHaveUpperDigit(t,
		checkBinariesNameRun(16, 240)+"/"+checkBinariesNameRun(16, 256)+".txt")
	slashNames := checkBinariesDistinct(t, append(append([]string(nil), mixedNames[:4]...), slashName))
	checkBinariesAlphabetTotal(t, slashNames, 240, true)
	if got := strings.Count(strings.Join(slashNames, ""), "/"); got != 1 {
		t.Fatalf("fixture paths %q hold %d slashes, want exactly 1", slashNames, got)
	}
	// nameFixtures stages nameBody at each path.
	nameFixtures := func(paths ...string) []checkBinariesFixture {
		var out []checkBinariesFixture
		for _, p := range paths {
			out = append(out, checkBinariesFixture{path: p, body: nameBody, tracked: true})
		}
		return out
	}
	// hostPayload is an absolute path outside every fixture repository, holding
	// a 120-character base64 run: the target of a tracked symlink the content
	// passes must not follow.
	hostPayload := filepath.Join(t.TempDir(), "host-payload.sh")
	if err := os.WriteFile(hostPayload, payload(120), 0o644); err != nil {
		t.Fatalf("write host payload: %v", err)
	}

	// testCase is one scenario of the table, run once per interpreter.
	type testCase struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// files are written into the repository beside the staged script and
		// the clean file, which every scenario has.
		files []checkBinariesFixture
		// env is the script's environment; nil inherits the test's own.
		env []string
		// gitAfterStaging are git commands, one argument list each, run in the
		// repository once every fixture is staged and before removeAfterStaging
		// and replaceAfterStaging apply.
		gitAfterStaging [][]string
		// minGit is the oldest host git, as {major, minor}, the scenario means
		// anything on; an older git skips it. The zero value runs everywhere.
		minGit [2]int
		// removeAfterStaging are fixture paths deleted from the working tree
		// once every fixture is staged, leaving only their index entries.
		removeAfterStaging []string
		// replaceAfterStaging maps fixture paths to the bytes that overwrite
		// their working-tree copy once every fixture is staged, the change left
		// unstaged so the index still holds the original body.
		replaceAfterStaging map[string][]byte
		// unmergeAfterStaging are fixture paths whose stage-0 index entry is
		// replaced by stages 1, 2 and 3 of the same blob once every fixture is
		// staged and gitAfterStaging has run, leaving them unmerged as a
		// conflicted merge would.
		unmergeAfterStaging []string
		// wantExit is the exact exit status the script must return.
		wantExit int
		// wantNotNamed are paths stderr must not mention, beyond the clean file
		// every scenario checks: a guard that names every tracked file sends a
		// developer looking in the wrong place.
		wantNotNamed []string
		// wantNamedOnce are paths stderr must mention exactly once: an
		// offender listed once per index stage would repeat.
		wantNamedOnce []string
		// wantLines are paths a pass prints bare, each of which must fill
		// whole consecutive lines of stderr, byte for byte: a path holding a
		// newline spans several. A substring match would still pass a path
		// that lost a trailing space or gained a prefix.
		wantLines []string
		// wantMIMELines are paths the MIME pass flags, each of which must
		// start a stderr line shaped like file(1)'s own output, as
		// checkBinariesHasMIMELine reads it.
		wantMIMELines []string
	}

	tests := []testCase{
		{
			name:         "plain text files only pass",
			files:        []checkBinariesFixture{{path: "README.md", body: []byte("# Title\n\nProse.\n"), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"README.md"},
		},
		{
			name:      "a 120-character base64 run in a shell line fails naming the script",
			files:     []checkBinariesFixture{{path: "tools/install.sh", body: payload(120), tracked: true}},
			wantExit:  1,
			wantLines: []string{"tools/install.sh"},
		},
		{
			name:         "a 119-character base64 run passes",
			files:        []checkBinariesFixture{{path: "tools/install.sh", body: payload(119), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"tools/install.sh"},
		},
		{
			name:         "an 88-character sha512 integrity value in a lockfile passes",
			files:        []checkBinariesFixture{{path: "package-lock.json", body: lockfile, tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"package-lock.json"},
		},
		{
			name:      "four wrapped 76-character base64 lines fail naming the file",
			files:     []checkBinariesFixture{{path: "docs/release.txt", body: wrapped(4), tracked: true}},
			wantExit:  1,
			wantLines: []string{"docs/release.txt"},
		},
		{
			name:         "three wrapped 76-character base64 lines pass",
			files:        []checkBinariesFixture{{path: "docs/release.txt", body: wrapped(3), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/release.txt"},
		},
		{
			name:         "a base64 payload in an untracked file passes",
			files:        []checkBinariesFixture{{path: "scratch.sh", body: payload(120), tracked: false}},
			wantExit:     0,
			wantNotNamed: []string{"scratch.sh"},
		},
		{
			name:          "a tracked gzip archive fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.gz"},
		},
		{
			name:      "a base64 run beside an invalid UTF-8 byte fails under a UTF-8 locale",
			files:     []checkBinariesFixture{{path: "tools/stray.sh", body: invalidUTF8, tracked: true}},
			env:       utf8Env,
			wantExit:  1,
			wantLines: []string{"tools/stray.sh"},
		},
		{
			name: "an archive, an unwrapped run and wrapped lines in one tree fail naming all three",
			files: []checkBinariesFixture{
				{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true},
				{path: "tools/install.sh", body: payload(120), tracked: true},
				{path: "docs/release.txt", body: wrapped(4), tracked: true},
			},
			wantExit:      1,
			wantLines:     []string{"tools/install.sh", "docs/release.txt"},
			wantMIMELines: []string{"assets/bundle.gz"},
		},
		{
			name:      "a tracked dangling symlink whose link text is a 120-character base64 run fails naming the link",
			files:     []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(120), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/link"},
		},
		{
			name:         "a tracked dangling symlink whose link text is a 119-character base64 run passes",
			files:        []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(119), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"assets/link"},
		},
		{
			name: "a tracked symlink to the clean file passes",
			// linkTo is relative to docs/, so it resolves to checkBinariesCleanFile
			// and the link is live; keep the two in step.
			files:        []checkBinariesFixture{{path: "docs/notes-link.md", linkTo: "notes.md", tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/notes-link.md"},
		},
		{
			name: "a tracked symlink to a tracked file holding a 120-character base64 run fails naming only the target",
			// linkTo is relative to tools/, so the link is live and resolves to
			// tools/install.sh. The content passes skip the link but scan the
			// tracked target under its own path; the short link text does not
			// trip the symlink pass (#850).
			files: []checkBinariesFixture{
				{path: "tools/install.sh", body: payload(120), tracked: true},
				{path: "tools/install-link.sh", linkTo: "install.sh", tracked: true},
			},
			wantExit:     1,
			wantLines:    []string{"tools/install.sh"},
			wantNotNamed: []string{"tools/install-link.sh"},
		},
		{
			name: "a tracked symlink to an absolute host file holding a 120-character base64 run passes",
			// The symlink pass judges a link by its link text, which here is a
			// short path; the content passes must not follow the link and read a
			// host file the repository does not track (#850).
			files:        []checkBinariesFixture{{path: "assets/host-link", linkTo: hostPayload, tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"assets/host-link"},
		},
		{
			name:      "a tracked dangling symlink whose link text is four wrapped base64 lines fails naming the link",
			files:     []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesWrapped(4), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/link"},
		},
		{
			name:         "a tracked dangling symlink whose link text is three wrapped base64 lines passes",
			files:        []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesWrapped(3), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"assets/link"},
		},
		{
			name:               "a staged symlink with a 120-character run removed from the working tree fails naming it",
			files:              []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(120), tracked: true}},
			removeAfterStaging: []string{"assets/link"},
			wantExit:           1,
			wantLines:          []string{"assets/link"},
		},
		{
			name:      "a tracked file named with a 120-character base64 run fails naming the path",
			files:     nameFixtures(name120),
			wantExit:  1,
			wantLines: []string{name120},
		},
		{
			name:         "a tracked file named with a 119-character base64 run passes",
			files:        nameFixtures(name119),
			wantExit:     0,
			wantNotNamed: []string{name119},
		},
		{
			name:      "a tracked path whose base64 run crosses a directory boundary fails naming the path",
			files:     nameFixtures(nameAcross),
			wantExit:  1,
			wantLines: []string{nameAcross},
		},
		{
			name:      "four tracked files each named a 76-character base64 run fail naming all four",
			files:     nameFixtures(wrappedNames...),
			wantExit:  1,
			wantLines: wrappedNames,
		},
		{
			name:         "three tracked files each named a 76-character base64 run pass",
			files:        nameFixtures(wrappedNames[:3]...),
			wantExit:     0,
			wantNotNamed: wrappedNames[:3],
		},
		{
			name:               "a staged file named with a 120-character base64 run removed from the working tree fails naming it",
			files:              nameFixtures(name120),
			removeAfterStaging: []string{name120},
			wantExit:           1,
			wantLines:          []string{name120},
		},
		{
			name:      "four tracked files each named a 76-character base64 run plus .txt fail naming all four",
			files:     nameFixtures(wrappedTxtNames...),
			wantExit:  1,
			wantLines: wrappedTxtNames,
		},
		{
			name:         "three tracked files each named a 76-character base64 run plus .txt pass",
			files:        nameFixtures(wrappedTxtNames[:3]...),
			wantExit:     0,
			wantNotNamed: wrappedTxtNames[:3],
		},
		{
			name:      "four tracked files each a 76-character base64 run under a hyphenated directory fail naming all four",
			files:     nameFixtures(hyphenDirNames...),
			wantExit:  1,
			wantLines: hyphenDirNames,
		},
		{
			name:      "two tracked files each named two newline-separated 76-character base64 runs fail naming both",
			files:     nameFixtures(newlineNames...),
			wantExit:  1,
			wantLines: newlineNames,
		},
		{
			name:         "one file named two newline-separated 76-character runs beside one named a single run passes",
			files:        nameFixtures(newlineNames[0], wrappedNames[2]),
			wantExit:     0,
			wantNotNamed: []string{newlineNames[0], wrappedNames[2]},
		},
		{
			name:                "two unmerged files each named a 76-character base64 run pass, each counted once",
			files:               nameFixtures(wrappedNames[:2]...),
			unmergeAfterStaging: wrappedNames[:2],
			wantExit:            0,
			wantNotNamed:        wrappedNames[:2],
		},
		{
			name:                "an unmerged file named with a 120-character base64 run fails naming it once",
			files:               nameFixtures(name120),
			unmergeAfterStaging: []string{name120},
			wantExit:            1,
			wantNamedOnce:       []string{name120},
			wantLines:           []string{name120},
		},
		{
			name:                "an unmerged dangling symlink whose link text is a 120-character base64 run passes",
			files:               []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesRun(120), tracked: true}},
			unmergeAfterStaging: []string{"assets/link"},
			wantExit:            0,
			wantNotNamed:        []string{"assets/link"},
		},
		{
			name:      "five tracked files named 48-character mixed runs, 255 characters in all, fail naming all five",
			files:     nameFixtures(mixedNames...),
			wantExit:  1,
			wantLines: mixedNames,
		},
		{
			name:         "four 48-character and one 32-character mixed-run names, 239 characters in all, pass",
			files:        nameFixtures(underNames...),
			wantExit:     0,
			wantNotNamed: underNames,
		},
		{
			name:      "two tracked files each named sixteen hyphen-joined 12-character mixed runs fail naming both",
			files:     nameFixtures(splitNames...),
			wantExit:  1,
			wantLines: splitNames,
		},
		{
			name:         "ten tracked files named 30-character lower-case-and-digit runs pass, as none is mixed",
			files:        nameFixtures(lowerDigitNames...),
			wantExit:     0,
			wantNotNamed: lowerDigitNames,
		},
		{
			name:                "three unmerged files named 48-character mixed runs pass, each counted once",
			files:               nameFixtures(mixedNames[:3]...),
			unmergeAfterStaging: mixedNames[:3],
			wantExit:            0,
			wantNotNamed:        mixedNames[:3],
		},
		{
			name:      "five tracked paths each one 49-character mixed run across a / fail naming all five",
			files:     nameFixtures(acrossNames...),
			wantExit:  1,
			wantLines: acrossNames,
		},
		{
			name:      "a 120-character base64url run in a shell line fails naming the script",
			files:     []checkBinariesFixture{{path: "tools/token.sh", body: urlPayload(120), tracked: true}},
			wantExit:  1,
			wantLines: []string{"tools/token.sh"},
		},
		{
			name:         "a 119-character base64url run passes",
			files:        []checkBinariesFixture{{path: "tools/token.sh", body: urlPayload(119), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"tools/token.sh"},
		},
		{
			name:      "four wrapped 76-character base64url lines fail naming the file",
			files:     []checkBinariesFixture{{path: "docs/release.txt", body: urlWrapped(4), tracked: true}},
			wantExit:  1,
			wantLines: []string{"docs/release.txt"},
		},
		{
			name:         "three wrapped 76-character base64url lines pass",
			files:        []checkBinariesFixture{{path: "docs/release.txt", body: urlWrapped(3), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/release.txt"},
		},
		{
			name:      "a tracked dangling symlink whose link text is a 120-character base64url run fails naming the link",
			files:     []checkBinariesFixture{{path: "assets/link", linkTo: checkBinariesURLRun(t, 120, 0), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/link"},
		},
		{
			name:      "a tracked file named with a 120-character base64url run fails naming the path",
			files:     nameFixtures(urlName120),
			wantExit:  1,
			wantLines: []string{urlName120},
		},
		{
			name:         "a tracked file named with a 119-character base64url run passes",
			files:        nameFixtures(urlName119),
			wantExit:     0,
			wantNotNamed: []string{urlName119},
		},
		{
			name:      "four tracked files each named a 76-character mixed base64url run fail naming all four",
			files:     nameFixtures(urlWrappedNames...),
			wantExit:  1,
			wantLines: urlWrappedNames,
		},
		{
			name:         "three tracked files each named a 76-character mixed base64url run pass",
			files:        nameFixtures(urlWrappedNames[:3]...),
			wantExit:     0,
			wantNotNamed: urlWrappedNames[:3],
		},
		{
			name:         "four tracked files each named a 72-character lower-case-and-digit kebab run pass, as none is mixed",
			files:        nameFixtures(kebabNames...),
			wantExit:     0,
			wantNotNamed: kebabNames,
		},
		{
			name:         "two tracked files each named a 70-character mixed run, a - and a mixed tail pass, each wide run counted once",
			files:        nameFixtures(stdInURLNames...),
			wantExit:     0,
			wantNotNamed: stdInURLNames,
		},
		{
			name:      "five tracked files named 52-character runs cut by - and _ into unmixed pieces, 275 characters in all, fail naming all five",
			files:     nameFixtures(splitURLNames...),
			wantExit:  1,
			wantLines: splitURLNames,
		},
		{
			name:         "four 45-character and one 44-character names cut by - and _, 239 characters in all, pass",
			files:        nameFixtures(splitURLUnderNames...),
			wantExit:     0,
			wantNotNamed: splitURLUnderNames,
		},
		{
			name:      "five 45-character names cut by - and _, 240 characters in all counting the - and _, fail naming all five",
			files:     nameFixtures(splitURLAtNames...),
			wantExit:  1,
			wantLines: splitURLAtNames,
		},
		{
			name:         "ten tracked files named 30-character runs of letters with no digit pass, as CamelCase names never count",
			files:        nameFixtures(letterNames...),
			wantExit:     0,
			wantNotNamed: letterNames,
		},
		{
			name:      "five tracked files named 48-character upper-case-and-digit runs fail naming all five",
			files:     nameFixtures(upperDigitNames...),
			wantExit:  1,
			wantLines: upperDigitNames,
		},
		{
			name:      "four 48-character mixed names and one of two 16-character runs joined by a slash, 240 characters only with the slash counted, fail naming all five",
			files:     nameFixtures(slashNames...),
			wantExit:  1,
			wantLines: slashNames,
		},
		{
			name:      "a tracked dangling symlink named with a tab inside and a trailing space fails naming its full path",
			files:     []checkBinariesFixture{{path: "assets/link\tname ", linkTo: checkBinariesRun(120), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/link\tname "},
		},
		{
			name:          "a gzip stream tracked at the top-level path - fails naming ./-",
			files:         []checkBinariesFixture{{path: "-", body: checkBinariesGzip(t), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"./-"},
		},
		{
			name:      "a 120-character base64 run tracked at the top-level path - fails naming ./-",
			files:     []checkBinariesFixture{{path: "-", body: payload(120), tracked: true}},
			wantExit:  1,
			wantLines: []string{"./-"},
		},
		{
			name:          "a tar archive holding an ELF executable fails naming the archive",
			files:         []checkBinariesFixture{{path: "assets/tool.tar", body: checkBinariesTar(t), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/tool.tar"},
		},
		{
			// The 6-byte xz magic, then a real stream header: flags 00 04 (CRC64 check) and their CRC32.
			name:          "an xz stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.xz", body: checkBinariesMagic(0xfd, '7', 'z', 'X', 'Z', 0x00, 0x00, 0x04, 0xe6, 0xd6, 0xb4, 0x46), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.xz"},
		},
		{
			// "BZh" plus block size '9', then the first block's magic 0x314159265359 (the digits of pi).
			name:          "a bzip2 stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.bz2", body: checkBinariesMagic([]byte("BZh91AY&SY")...), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.bz2"},
		},
		{
			// The 6-byte 7z signature, then format version 0.4.
			name:          "a 7z archive fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.7z", body: checkBinariesMagic('7', 'z', 0xbc, 0xaf, 0x27, 0x1c, 0x00, 0x04), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.7z"},
		},
		{
			// The zstd frame magic 0xFD2FB528, stored little-endian.
			name:          "a zstd stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.zst", body: checkBinariesMagic(0x28, 0xb5, 0x2f, 0xfd), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.zst"},
		},
		{
			// The RAR 1.5-4.x signature; RAR5 appends 0x01 0x00 instead of the final 0x00.
			name:          "a RAR archive fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.rar", body: checkBinariesMagic('R', 'a', 'r', '!', 0x1a, 0x07, 0x00), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.rar"},
		},
		{
			name:          "an ELF relocatable object fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/tool.o", body: checkBinariesELF(1), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/tool.o"},
		},
		{
			name:          "a PE32+ executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/tool.exe", body: checkBinariesPE(), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/tool.exe"},
		},
		{
			// Properties byte 0x5d, an 8 MiB dictionary (00 00 80 00 little-endian),
			// an unknown size (eight 0xff), then 0x00: file(1) wants the short at
			// offset 12 to read 0x00ff, which the padding would not give it.
			name:          "an lzma stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.lzma", body: checkBinariesMagic(0x5d, 0x00, 0x00, 0x80, 0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.lzma"},
		},
		{
			// The compress(1) magic 1f 9d, then flags 0x90: block mode, 16-bit maximum code size.
			name:          "a compress stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.Z", body: checkBinariesMagic(0x1f, 0x9d, 0x90), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.Z"},
		},
		{
			// The lz4 frame magic 0x184D2204, stored little-endian, then a valid
			// frame descriptor: FLG 0x64 (version 01, independent blocks, content
			// checksum), BD 0x40 (64 KiB blocks) and its header checksum 0xa7.
			name:          "an lz4 frame fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.lz4", body: checkBinariesMagic(0x04, 0x22, 0x4d, 0x18, 0x64, 0x40, 0xa7), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.lz4"},
		},
		{
			// "LZIP", member version 1, then the coded dictionary size 0x0c (2^12 bytes).
			name:          "an lzip member fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/bundle.lz", body: checkBinariesMagic('L', 'Z', 'I', 'P', 0x01, 0x0c), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/bundle.lz"},
		},
		{
			// checkBinariesClassHeader explains why file(1) reads this as a class
			// file rather than a Mach-O universal binary.
			name:          "a Java class file fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/Tool.class", body: checkBinariesMagic(checkBinariesClassHeader...), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/Tool.class"},
		},
		{
			// Firefox's "mozLz40\0" magic, then the uncompressed size as a 32-bit
			// little-endian value (256, the padding's length), where an lz4 block
			// would follow.
			name:          "a Firefox mozlz4 frame fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/session.jsonlz4", body: checkBinariesMagic('m', 'o', 'z', 'L', 'z', '4', '0', 0x00, 0x00, 0x01, 0x00, 0x00), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/session.jsonlz4"},
		},
		{
			name:          "a jar archive fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/tool.jar", body: checkBinariesJar(t), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/tool.jar"},
		},
		{
			// The pack200 magic 0xCAFED00D, which file(1) tells apart from the
			// class-file and Mach-O universal magic 0xCAFEBABE.
			name:          "a pack200 stream fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/tool.pack", body: checkBinariesMagic(0xca, 0xfe, 0xd0, 0x0d), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/tool.pack"},
		},
		{
			name:          "an EPUB-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/book.epub", body: checkBinariesMimetypeZip(t, "application/epub+zip"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/book.epub"},
		},
		{
			name:          "an OpenDocument-text-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/report.odt", body: checkBinariesMimetypeZip(t, "application/vnd.oasis.opendocument.text"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/report.odt"},
		},
		{
			name:          "a Word-document-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/report.docx", body: checkBinariesOOXMLZip(t, "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", "word/document.xml"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/report.docx"},
		},
		{
			name:          "a macro-enabled-Word-document-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/report.docm", body: checkBinariesOOXMLZip(t, "application/vnd.ms-word.document.macroEnabled.main+xml", "word/document.xml"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/report.docm"},
		},
		{
			name:          "a macro-enabled-Excel-workbook-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/report.xlsm", body: checkBinariesOOXMLZip(t, "application/vnd.ms-excel.sheet.macroEnabled.main+xml", "xl/workbook.xml"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/report.xlsm"},
		},
		{
			name:          "an APK-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/app.apk", body: checkBinariesAPKZip(t), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/app.apk"},
		},
		{
			name:          "a StarOffice-Writer-shaped zip holding an ELF executable fails naming the file",
			files:         []checkBinariesFixture{{path: "assets/report.sxw", body: checkBinariesMimetypeZip(t, "application/vnd.sun.xml.writer"), tracked: true}},
			wantExit:      1,
			wantMIMELines: []string{"assets/report.sxw"},
		},
		{
			name:               "a staged gzip stream deleted from the working tree fails naming it",
			files:              []checkBinariesFixture{{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true}},
			removeAfterStaging: []string{"assets/bundle.gz"},
			wantExit:           1,
			wantMIMELines:      []string{"assets/bundle.gz"},
		},
		{
			name:                "a staged gzip stream overwritten with text in the working tree fails naming it",
			files:               []checkBinariesFixture{{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true}},
			replaceAfterStaging: map[string][]byte{"assets/bundle.gz": []byte("Only prose here now.\n")},
			wantExit:            1,
			wantMIMELines:       []string{"assets/bundle.gz"},
		},
		{
			name:               "a staged 120-character base64 run deleted from the working tree fails naming it",
			files:              []checkBinariesFixture{{path: "tools/install.sh", body: payload(120), tracked: true}},
			removeAfterStaging: []string{"tools/install.sh"},
			wantExit:           1,
			wantLines:          []string{"tools/install.sh"},
		},
		{
			name:                "a staged clean file overwritten with a base64 run in the working tree passes",
			files:               []checkBinariesFixture{{path: "tools/install.sh", body: []byte("#!/usr/bin/env bash\necho done\n"), tracked: true}},
			replaceAfterStaging: map[string][]byte{"tools/install.sh": payload(120)},
			wantExit:            0,
			wantNotNamed:        []string{"tools/install.sh"},
		},
		{
			name:               "a staged gzip stream marked skip-worktree and deleted from the working tree fails naming it",
			files:              []checkBinariesFixture{{path: "assets/bundle.gz", body: checkBinariesGzip(t), tracked: true}},
			gitAfterStaging:    [][]string{{"update-index", "--skip-worktree", "--", "assets/bundle.gz"}},
			removeAfterStaging: []string{"assets/bundle.gz"},
			wantExit:           1,
			wantMIMELines:      []string{"assets/bundle.gz"},
		},
		{
			// The payload is staged before the attribute exists, so `git add`
			// stores its UTF-8 bytes; only a checkout that honours the staged
			// .gitattributes would turn them into UTF-16.
			name: "a staged base64 run given working-tree-encoding=UTF-16 by a staged .gitattributes fails naming it",
			files: []checkBinariesFixture{
				{path: "tools/install.sh", body: payload(120), tracked: true},
				{path: ".gitattributes", body: []byte("tools/install.sh working-tree-encoding=UTF-16\n"), tracked: true},
			},
			minGit:    [2]int{2, 40},
			wantExit:  1,
			wantLines: []string{"tools/install.sh"},
		},
		{
			name:      "a base64 run followed by one NUL byte fails naming the file",
			files:     []checkBinariesFixture{{path: "assets/nul-payload.sh", body: append(payload(120), 0x00), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/nul-payload.sh"},
		},
		{
			name:      "a base64 run encoded as UTF-16LE with a byte-order mark fails naming the file",
			files:     []checkBinariesFixture{{path: "assets/utf16-payload.sh", body: checkBinariesUTF16LE(payload(120)), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/utf16-payload.sh"},
		},
		{
			name: "a shell script with a zip holding an ELF executable appended fails naming the script",
			files: []checkBinariesFixture{{
				path:    "tools/self-extract.sh",
				body:    append([]byte("#!/bin/sh\necho unpacking\nexit 0\n"), checkBinariesStoredZip(t, [2]string{"tool", string(checkBinariesELF(2))})...),
				tracked: true,
			}},
			wantExit:  1,
			wantLines: []string{"tools/self-extract.sh"},
		},
		{
			name:      "a zip whose mimetype entry names an unknown OpenDocument subtype fails naming the file",
			files:     []checkBinariesFixture{{path: "assets/report.odz", body: checkBinariesMimetypeZip(t, "application/vnd.oasis.opendocument.zzz"), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/report.odz"},
		},
		{
			name:         "a tracked empty file passes",
			files:        []checkBinariesFixture{{path: "web/dist/.gitkeep", body: []byte{}, tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"web/dist/.gitkeep"},
		},
		{
			name: "binary files sorted between text files fail naming only the binaries",
			files: []checkBinariesFixture{
				{path: "interleave/a.txt", body: []byte("First text file.\n"), tracked: true},
				{path: "interleave/b.bin", body: []byte("One NUL byte \x00 inside.\n"), tracked: true},
				{path: "interleave/c.txt", body: []byte("Second text file.\n"), tracked: true},
				{path: "interleave/d.bin", body: checkBinariesUTF16LE([]byte("UTF-16 text.\n")), tracked: true},
			},
			wantExit:     1,
			wantLines:    []string{"interleave/b.bin", "interleave/d.bin"},
			wantNotNamed: []string{"interleave/a.txt", "interleave/c.txt"},
		},
		{
			name:      "a file with one NUL byte whose name holds a newline fails naming its full path",
			files:     []checkBinariesFixture{{path: "assets/nul\nname.bin", body: []byte("One NUL byte \x00 inside.\n"), tracked: true}},
			wantExit:  1,
			wantLines: []string{"assets/nul\nname.bin"},
		},
		{
			name: "a shell script with a zip holding an ELF executable appended after 1 MiB of text fails naming the script",
			files: []checkBinariesFixture{{
				path:    "scripts/installer.sh",
				body:    append(checkBinariesLongScript(1<<20), checkBinariesStoredZip(t, [2]string{"tool", string(checkBinariesELF(2))})...),
				tracked: true,
			}},
			wantExit:  1,
			wantLines: []string{"scripts/installer.sh"},
		},
		{
			name:         "a text file with high bytes and no NUL byte passes",
			files:        []checkBinariesFixture{{path: "docs/latin1.txt", body: []byte("caf\xe9 na\xefve \x80\x81\xff\n"), tracked: true}},
			wantExit:     0,
			wantNotNamed: []string{"docs/latin1.txt"},
		},
	}

	// run builds tc's repository and runs the script there under the
	// interpreter bash, a name exec looks up on PATH or an absolute path.
	run := func(t *testing.T, tc testCase, bash string) {
		// Attributes checked: process exit status, which whole stderr
		// lines each offending path fills (bare, or file(1)'s
		// "<path>: application/<type>" for the MIME pass), how often an
		// unmerged offender is named, and which fixture paths stderr does
		// not name.
		t.Helper()

		if tc.minGit != [2]int{} {
			checkBinariesNeedGit(t, tc.minGit[0], tc.minGit[1])
		}

		root := checkBinariesRepo(t)
		for _, f := range append([]checkBinariesFixture{clean}, tc.files...) {
			checkBinariesWrite(t, root, f)
			if f.tracked {
				checkBinariesGit(t, root, "add", "--", f.path)
			}
		}
		for _, args := range tc.gitAfterStaging {
			checkBinariesGit(t, root, args...)
		}
		for _, p := range tc.unmergeAfterStaging {
			checkBinariesUnmerge(t, root, p)
		}
		for _, p := range tc.removeAfterStaging {
			if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
				t.Fatalf("remove %s: %v", p, err)
			}
		}
		for p, body := range tc.replaceAfterStaging {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), body, 0o644); err != nil {
				t.Fatalf("overwrite %s: %v", p, err)
			}
		}

		code, stdout, stderr := exitCodeWith(t, bash, filepath.Join("tools", "check-binaries.sh"), root, tc.env)

		if code != tc.wantExit {
			t.Errorf("exit status = %d, want %d (stdout: %q, stderr: %q)", code, tc.wantExit, stdout, stderr)
		}
		for _, want := range tc.wantNamedOnce {
			if n := strings.Count(stderr, want); n != 1 {
				t.Errorf("stderr = %q, names %s %d times, want exactly once", stderr, want, n)
			}
		}
		for _, want := range tc.wantLines {
			if !strings.Contains("\n"+stderr, "\n"+want+"\n") {
				t.Errorf("stderr = %q, want whole lines that are exactly %q", stderr, want)
			}
		}
		for _, want := range tc.wantMIMELines {
			if !checkBinariesHasMIMELine(stderr, want) {
				t.Errorf("stderr = %q, want a line starting %q, then blanks and one application/<type> to its end", stderr, want+":")
			}
		}
		for _, unwanted := range append([]string{checkBinariesCleanFile}, tc.wantNotNamed...) {
			if strings.Contains(stderr, unwanted) {
				t.Errorf("stderr = %q, want it not to name %s: that file holds no payload", stderr, unwanted)
			}
		}
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run(t, tc, "bash")
		})
	}

	t.Run("under /bin/bash 3.2", func(t *testing.T) {
		// Attributes checked: the same as every scenario above, with the
		// script run by /bin/bash rather than the bash first on PATH.
		t.Parallel()

		if !checkBinariesBash32(t) {
			t.Skip("skipping: /bin/bash is missing or does not report bash 3.x; the 3.2 run needs macOS's /bin/bash")
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				run(t, tc, "/bin/bash")
			})
		}
	})
}

// checkBinariesBash32 reports whether /bin/bash exists and reports major
// version 3 in BASH_VERSINFO, as the bash 3.2 macOS ships does. Any failure to
// run it, a missing /bin/bash included, reports false, so the caller skips.
func checkBinariesBash32(t *testing.T) bool {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "/bin/bash", "-c", `echo "${BASH_VERSINFO[0]}"`).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "3"
}

// checkBinariesHasMIMELine reports whether some line of stderr is the MIME
// pass's report of path: the line starts with path and a colon, and the rest,
// after any leading spaces and tabs, is application/ followed by a non-empty
// type holding no space or tab, up to the end of the line. file(1) pads after
// the colon to align a batch and names some types differently by libmagic
// version, so the padding and the type are matched by shape alone. The path
// is compared as plain bytes, so a path holding regexp syntax matches only
// itself.
func checkBinariesHasMIMELine(stderr, path string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		rest, ok := strings.CutPrefix(line, path+":")
		if !ok {
			continue
		}
		mimeType, ok := strings.CutPrefix(strings.TrimLeft(rest, " \t"), "application/")
		if ok && mimeType != "" && !strings.ContainsAny(mimeType, " \t") {
			return true
		}
	}
	return false
}

// TestCheckBinariesScriptNothingCheckedOut runs tools/check-binaries.sh against
// an index from which checkout-index writes no file, so the script's snapshot
// directory stays empty. These are scenario 38 in the file header.
func TestCheckBinariesScriptNothingCheckedOut(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// gitAfterUnstaging are git commands, one argument list each, run once
		// the script itself has left the index.
		gitAfterUnstaging [][]string
	}{
		{
			name: "an empty index passes",
		},
		{
			// A gitlink needs no object behind it; checkout-index skips it.
			name: "an index holding only a gitlink passes",
			gitAfterUnstaging: [][]string{
				{"update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,vendor/sub"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr is empty.
			t.Parallel()

			root := checkBinariesRepo(t)
			// The script stays on disk to run, but leaves the index, so nothing
			// in it is a file checkout-index would write.
			checkBinariesGit(t, root, "rm", "-q", "--cached", "--", "tools/check-binaries.sh")
			for _, args := range tc.gitAfterUnstaging {
				checkBinariesGit(t, root, args...)
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, nil)

			if code != 0 {
				t.Errorf("exit status = %d, want 0: nothing staged holds a binary or a payload (stdout: %q, stderr: %q)", code, stdout, stderr)
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want it empty: a passing run reports nothing", stderr)
			}
		})
	}
}

// TestCheckBinariesScriptOnlyBinaryTracked runs tools/check-binaries.sh against
// an index whose only entry is a file holding one NUL byte, so the
// binary-to-grep pass gets an empty list of text files. It runs under the bash
// first on PATH and, where it reports bash 3.x, under /bin/bash. This is
// scenario 72 in the file header.
func TestCheckBinariesScriptOnlyBinaryTracked(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	// onlyBinary is the one tracked path; its body is text but for the NUL.
	const onlyBinary = "assets/only.bin"

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// bash is the interpreter exitCodeWith runs the script under.
		bash string
		// needBash32 skips the subtest unless /bin/bash reports bash 3.x.
		needBash32 bool
	}{
		{name: "a lone file with a NUL byte fails naming it", bash: "bash"},
		{name: "a lone file with a NUL byte fails naming it under /bin/bash 3.2", bash: "/bin/bash", needBash32: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, whether one whole stderr
			// line is the path, and whether stderr carries the base64-scan reason.
			t.Parallel()

			if tc.needBash32 && !checkBinariesBash32(t) {
				t.Skip("skipping: /bin/bash is missing or does not report bash 3.x; the 3.2 run needs macOS's /bin/bash")
			}

			root := checkBinariesRepo(t)
			// The script stays on disk to run, but leaves the index, so no tracked
			// file is text and grep lists none.
			checkBinariesGit(t, root, "rm", "-q", "--cached", "--", "tools/check-binaries.sh")
			checkBinariesWrite(t, root, checkBinariesFixture{path: onlyBinary, body: []byte("One NUL byte \x00 inside.\n")})
			checkBinariesGit(t, root, "add", "--", onlyBinary)

			code, stdout, stderr := exitCodeWith(t, tc.bash, filepath.Join("tools", "check-binaries.sh"), root, nil)

			if code != 1 {
				t.Errorf("exit status = %d, want 1: the only tracked file holds a NUL byte (stdout: %q, stderr: %q)", code, stdout, stderr)
			}
			if !strings.Contains("\n"+stderr, "\n"+onlyBinary+"\n") {
				t.Errorf("stderr = %q, want a whole line that is exactly %q", stderr, onlyBinary)
			}
			if strings.Contains(stderr, checkBinariesBase64Reason) {
				t.Errorf("stderr = %q, want no %q: an index with no text file is a result, not a scan failure", stderr, checkBinariesBase64Reason)
			}
		})
	}
}

// TestCheckBinariesScriptOutsideRepo runs tools/check-binaries.sh in a
// directory that is not a git repository, so `git ls-files` fails. This is
// scenario 10 in the file header.
func TestCheckBinariesScriptOutsideRepo(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr is empty.
	t.Parallel()
	checkBinariesNeedTools(t)

	root := t.TempDir()
	checkBinariesCopyScript(t, root)

	// The ceiling stops git from discovering a repository that happens to
	// enclose the temp dir, and dropping GIT_DIR and GIT_WORK_TREE stops an
	// inherited one from being used, so git sees no repository at all.
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			env = append(env, kv)
		}
	}
	// Last, because exec keeps the last value of a repeated key.
	env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(root))

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	checkBinariesWantFailClosed(t, code, stdout, stderr, "a failing git ls-files must fail the guard")
}

// checkBinariesWantFailClosed fails the test unless a run of the script failed
// closed: a non-zero exit status and a non-empty stderr saying why. why names
// the condition that should have stopped the guard, for the failure message.
// Scenarios that pin the exact status or the guard's own wording assert those
// on top of this.
func checkBinariesWantFailClosed(t *testing.T, code int, stdout, stderr, why string) {
	t.Helper()

	if code == 0 {
		t.Errorf("exit status = 0, want non-zero: %s (stdout: %q, stderr: %q)", why, stdout, stderr)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Errorf("stderr is empty, want the reason the guard could not run (exit status %d, stdout: %q)", code, stdout)
	}
}

// checkBinariesBase64Reason is the start of the script's own message for a
// base64 scan whose grep could not read a file or could not run, as opposed to
// a message grep printed on its own behalf or the guard's other reasons (a
// missing file(1) also starts "check-binaries:").
const checkBinariesBase64Reason = "check-binaries: the base64 scan failed"

// checkBinariesMIMEReason is the start of the script's own message for a MIME
// pass whose file(1) or xargs failed, as opposed to the base64 passes' reason
// in checkBinariesBase64Reason, which an xargs failure would also produce.
const checkBinariesMIMEReason = "check-binaries: the MIME scan failed"

// checkBinariesWantGuardFailure fails the test unless a run failed closed with
// exit status exactly 1 and stderr carrying reason, the guard's own message
// for the pass that should have stopped it. why names the condition, for the
// failure message.
func checkBinariesWantGuardFailure(t *testing.T, code int, stdout, stderr, reason, why string) {
	t.Helper()

	checkBinariesWantFailClosed(t, code, stdout, stderr, why)
	if code != 1 {
		t.Errorf("exit status = %d, want exactly 1 (stdout: %q, stderr: %q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, reason) {
		t.Errorf("stderr = %q, want the guard's own %q reason, not only the failing tool's message: %s", stderr, reason, why)
	}
}

// checkBinariesScrubbedEnv returns a bin dir holding a symlink to each of the
// real tools, found on the test's PATH, and the test's environment with PATH
// replaced by that dir alone. It skips the test when a tool is missing.
// Symlinks keep each program's own name as argv[0], which a multi-call binary
// such as busybox dispatches on. The script's own shebang is not used: exitCode
// starts bash from the test's PATH and hands it the script, so env(1) is not
// needed in the bin dir. mktemp and rm, which create and remove the script's
// index snapshot, are always linked: no scenario stubs or hides them, and
// without them every run would stop at the snapshot before reaching the pass
// it means to exercise.
func checkBinariesScrubbedEnv(t *testing.T, tools []string) (bin string, env []string) {
	t.Helper()

	bin = t.TempDir()
	for _, tool := range append([]string{"mktemp", "rm"}, tools...) {
		target, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("skipping: %s not found on PATH; tools/check-binaries.sh needs it", tool)
		}
		if err := os.Symlink(target, filepath.Join(bin, tool)); err != nil {
			t.Fatalf("symlink %s: %v", tool, err)
		}
	}

	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	env = append(env, "PATH="+bin)
	return bin, env
}

// TestCheckBinariesScriptUnreadable runs tools/check-binaries.sh against a
// repository where one tracked plain-text file cannot be read from the working
// tree after staging. Its staged content is clean, and the guard reads only
// that, so both pass. These are scenarios 11 and 12 in the file header.
func TestCheckBinariesScriptUnreadable(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	// checkBinariesBrokenFile is the tracked fixture each scenario breaks.
	const checkBinariesBrokenFile = "docs/broken.md"

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// breakFile damages the staged fixture at path in the working tree.
		breakFile func(t *testing.T, path string)
	}{
		{
			name: "a tracked file deleted from the working tree passes",
			breakFile: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove %s: %v", path, err)
				}
			},
		},
		{
			// As root the mode stops nothing, and the scenario passes for that
			// reason too; it runs either way since the outcome is the same.
			name: "a tracked file unreadable in the working tree passes on its staged content",
			breakFile: func(t *testing.T, path string) {
				t.Helper()
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatalf("chmod %s: %v", path, err)
				}
				// Restore the mode so t.TempDir's removal is not refused.
				t.Cleanup(func() {
					if err := os.Chmod(path, 0o644); err != nil {
						t.Errorf("restore mode of %s: %v", path, err)
					}
				})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr names
			// the clean file.
			t.Parallel()

			root := checkBinariesRepo(t)
			for _, f := range []checkBinariesFixture{
				{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody), tracked: true},
				{path: checkBinariesBrokenFile, body: []byte("# Broken\n\nPlain prose.\n"), tracked: true},
			} {
				checkBinariesWrite(t, root, f)
				checkBinariesGit(t, root, "add", "--", f.path)
			}
			tc.breakFile(t, filepath.Join(root, filepath.FromSlash(checkBinariesBrokenFile)))

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, nil)

			if code != 0 {
				t.Errorf("exit status = %d, want 0: the staged content is clean (stdout: %q, stderr: %q)", code, stdout, stderr)
			}
			if strings.Contains(stderr, checkBinariesCleanFile) {
				t.Errorf("stderr = %q, want it not to name %s: that file holds no payload", stderr, checkBinariesCleanFile)
			}
		})
	}
}

// TestCheckBinariesScriptGrepReadError runs tools/check-binaries.sh with a
// scrubbed PATH whose grep is a stub that fails as a read error would (status
// 2, a message on stderr) whenever the base64 passes call it, and otherwise
// runs the real grep. This is scenario 35 in the file header.
func TestCheckBinariesScriptGrepReadError(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr carries the
	// guard's own base64-scan reason.
	t.Parallel()
	checkBinariesNeedTools(t)

	realGrep, err := exec.LookPath("grep")
	if err != nil {
		t.Skipf("skipping: grep not found on PATH; tools/check-binaries.sh needs it: %v", err)
	}

	root := checkBinariesRepo(t)
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
	checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

	bin, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "file", "xargs"})
	// Only the base64 passes give grep -I, so the MIME and symlink passes still
	// run the real grep and the failure can only come from a base64 pass.
	stub := "#!/bin/sh\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = -I ]; then\n" +
		"    echo 'grep: stub: simulated read error' >&2\n" +
		"    exit 2\n" +
		"  fi\n" +
		"done\n" +
		"exec '" + realGrep + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "grep"), []byte(stub), 0o755); err != nil {
		t.Fatalf("write grep stub: %v", err)
	}

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesBase64Reason, "a grep that errors in the base64 scan must fail the guard")
}

// TestCheckBinariesScriptGrepMatchesNoNUL runs tools/check-binaries.sh with a
// scrubbed PATH whose grep is a stub that always exits 1 and prints nothing:
// a grep that never matches, as busybox grep never matches the NUL pass's
// pattern. This is scenario 94 in the file header.
func TestCheckBinariesScriptGrepMatchesNoNUL(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr carries the
	// guard's own base64-scan reason.
	t.Parallel()
	checkBinariesNeedTools(t)

	root := checkBinariesRepo(t)
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
	checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

	bin, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "file", "xargs"})
	if err := os.WriteFile(filepath.Join(bin, "grep"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write grep stub: %v", err)
	}

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesBase64Reason,
		"a grep that cannot match a NUL byte must fail the guard, not pass every file as NUL-free (#970)")
}

// TestCheckBinariesScriptSymlinkGrepError runs tools/check-binaries.sh against
// a repository tracking a dangling symlink, with a scrubbed PATH whose grep is
// a stub that fails as a read error would (status 2, a message on stderr) on
// one of the symlink pass's two counts, and otherwise runs the real grep. This
// is scenario 57 in the file header.
func TestCheckBinariesScriptSymlinkGrepError(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	realGrep, err := exec.LookPath("grep")
	if err != nil {
		t.Skipf("skipping: grep not found on PATH; tools/check-binaries.sh needs it: %v", err)
	}

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// failWrapped selects the count the stub fails, as the stub's own
		// yes/no flag: "yes" fails the wrapped-lines count, whose pattern starts
		// with ^, and "no" the unwrapped-runs count, whose pattern does not.
		failWrapped string
	}{
		{name: "a grep that errors counting a symlink's unwrapped runs fails the guard", failWrapped: "no"},
		{name: "a grep that errors counting a symlink's wrapped lines fails the guard", failWrapped: "yes"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr carries
			// the guard's own base64-scan reason.
			t.Parallel()

			root := checkBinariesRepo(t)
			for _, f := range []checkBinariesFixture{
				{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody), tracked: true},
				{path: "assets/link", linkTo: "missing-target", tracked: true},
			} {
				checkBinariesWrite(t, root, f)
				checkBinariesGit(t, root, "add", "--", f.path)
			}

			bin, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "file", "xargs"})
			// Only the symlink pass gives grep -c without -H (the wrapped base64
			// pass gives both), and of its two calls only the wrapped-lines
			// pattern starts with ^, so the failure comes from the one count the
			// subtest names.
			stub := "#!/bin/sh\n" +
				"count=no\n" +
				"named=no\n" +
				"wrapped=no\n" +
				"for arg in \"$@\"; do\n" +
				"  case $arg in\n" +
				"    -c) count=yes ;;\n" +
				"    -H) named=yes ;;\n" +
				"    ^*) wrapped=yes ;;\n" +
				"  esac\n" +
				"done\n" +
				"if [ $count = yes ] && [ $named = no ] && [ $wrapped = " + tc.failWrapped + " ]; then\n" +
				"  echo 'grep: stub: simulated read error' >&2\n" +
				"  exit 2\n" +
				"fi\n" +
				"exec '" + realGrep + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "grep"), []byte(stub), 0o755); err != nil {
				t.Fatalf("write grep stub: %v", err)
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

			checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesBase64Reason, "a grep that errors in the symlink pass must fail the guard")
		})
	}
}

// TestCheckBinariesScriptNoGrep runs tools/check-binaries.sh with a PATH that
// holds every program the script runs except grep. This is scenario 13 in the
// file header.
func TestCheckBinariesScriptNoGrep(t *testing.T) {
	// Attributes checked: process exit status, and whether stderr carries the
	// guard's own reason.
	t.Parallel()
	checkBinariesNeedTools(t)

	root := checkBinariesRepo(t)
	checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
	checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

	_, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "file", "xargs"})

	code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

	checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesMIMEReason, "a grep that cannot run must fail the guard")
}

// TestCheckBinariesScriptMIMEFailure runs tools/check-binaries.sh with a
// scrubbed PATH in which one tool the MIME pass pipes through is a stub that
// exits 1. These are scenarios 21 and 22 in the file header.
func TestCheckBinariesScriptMIMEFailure(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// stub is the tool replaced in the bin dir; every other tool the script
		// runs stays a symlink to the real one.
		stub string
		// body is the stub's full contents, a #!/bin/sh script.
		body string
		// why names the failure the guard must notice, for the failure message.
		why string
	}{
		{
			name: "a file(1) that exits 1 after printing a text line fails the MIME pass closed",
			stub: "file",
			body: "#!/bin/sh\necho 'tools/check-binaries.sh: text/plain'\nexit 1\n",
			why:  "a failing file(1) must fail the MIME pass",
		},
		{
			name: "an xargs that exits 1 fails the MIME pass closed",
			stub: "xargs",
			body: "#!/bin/sh\nexit 1\n",
			why:  "a failing xargs must fail the MIME pass",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr carries
			// the guard's own MIME-scan reason.
			t.Parallel()

			root := checkBinariesRepo(t)
			checkBinariesWrite(t, root, checkBinariesFixture{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody)})
			checkBinariesGit(t, root, "add", "--", checkBinariesCleanFile)

			var tools []string
			for _, tool := range []string{"bash", "sh", "git", "grep", "file", "xargs"} {
				if tool != tc.stub {
					tools = append(tools, tool)
				}
			}
			bin, env := checkBinariesScrubbedEnv(t, tools)
			if err := os.WriteFile(filepath.Join(bin, tc.stub), []byte(tc.body), 0o755); err != nil {
				t.Fatalf("write %s stub: %v", tc.stub, err)
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

			checkBinariesWantGuardFailure(t, code, stdout, stderr, checkBinariesMIMEReason, tc.why)
		})
	}
}

// TestCheckBinariesScriptMIMENames runs tools/check-binaries.sh with a
// scrubbed PATH whose file(1) is a stub reporting one tracked plain-text file
// as a given MIME type, so the script's match is pinned for every name in its
// matrix whatever file(1) version the host carries. These are scenarios 29 and
// 30 in the file header.
func TestCheckBinariesScriptMIMENames(t *testing.T) {
	t.Parallel()
	checkBinariesNeedTools(t)

	// checkBinariesBlobFile is the tracked file the stub reports. Its body is
	// short prose, so the base64 passes, which read it with the real grep,
	// find nothing and only the stub's MIME line can name it.
	const checkBinariesBlobFile = "assets/blob"

	tests := []struct {
		// name is the subtest title, read as a plain-English scenario.
		name string
		// mime is the full type the stub prints for checkBinariesBlobFile.
		mime string
		// wantFail is true when the script must exit 1 naming the file, and
		// false when it must exit 0 without naming it.
		wantFail bool
	}{
		{name: "a Mach-O binary fails", mime: "application/x-mach-binary", wantFail: true},
		{name: "an ELF executable fails", mime: "application/x-executable", wantFail: true},
		{name: "an ELF position-independent executable fails", mime: "application/x-pie-executable", wantFail: true},
		{name: "an ELF shared library fails", mime: "application/x-sharedlib", wantFail: true},
		{name: "an ELF relocatable object fails", mime: "application/x-object", wantFail: true},
		{name: "a PE executable under the older file(1) name fails", mime: "application/x-dosexec", wantFail: true},
		{name: "a PE executable under the newer file(1) name fails", mime: "application/vnd.microsoft.portable-executable", wantFail: true},
		{name: "an ar archive fails", mime: "application/x-archive", wantFail: true},
		{name: "a tar archive fails", mime: "application/x-tar", wantFail: true},
		{name: "an xz stream fails", mime: "application/x-xz", wantFail: true},
		{name: "a bzip2 stream fails", mime: "application/x-bzip2", wantFail: true},
		{name: "a 7z archive fails", mime: "application/x-7z-compressed", wantFail: true},
		{name: "a RAR archive under the older file(1) name fails", mime: "application/x-rar", wantFail: true},
		{name: "a RAR archive under the newer file(1) name fails", mime: "application/vnd.rar", wantFail: true},
		{name: "a gzip stream fails", mime: "application/gzip", wantFail: true},
		{name: "a zip archive fails", mime: "application/zip", wantFail: true},
		{name: "a zstd stream fails", mime: "application/zstd", wantFail: true},
		{name: "a WebAssembly module fails", mime: "application/wasm", wantFail: true},
		{name: "an lzma stream fails", mime: "application/x-lzma", wantFail: true},
		{name: "a compress stream fails", mime: "application/x-compress", wantFail: true},
		{name: "an lz4 frame fails", mime: "application/x-lz4", wantFail: true},
		{name: "an lzip member fails", mime: "application/x-lzip", wantFail: true},
		{name: "a Java class file fails", mime: "application/x-java-applet", wantFail: true},
		{name: "a Firefox mozlz4 frame fails", mime: "application/x-lz4+json", wantFail: true},
		{name: "a jar archive fails", mime: "application/java-archive", wantFail: true},
		{name: "a pack200 stream fails", mime: "application/x-java-pack200", wantFail: true},
		{name: "an EPUB fails", mime: "application/epub+zip", wantFail: true},
		{name: "an OpenDocument text file fails", mime: "application/vnd.oasis.opendocument.text", wantFail: true},
		{name: "an OpenDocument spreadsheet fails", mime: "application/vnd.oasis.opendocument.spreadsheet", wantFail: true},
		{name: "a Word document fails", mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", wantFail: true},
		{name: "an Android package fails", mime: "application/vnd.android.package-archive", wantFail: true},
		{name: "a StarOffice Writer file fails", mime: "application/vnd.sun.xml.writer", wantFail: true},
		{name: "a StarOffice Calc file fails", mime: "application/vnd.sun.xml.calc", wantFail: true},
		{name: "a Visio drawing fails", mime: "application/vnd.ms-visio.drawing.main+xml", wantFail: true},
		{name: "an Excel workbook (OOXML) fails", mime: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", wantFail: true},
		{name: "a container subtype with a digit in it fails", mime: "application/vnd.oasis.opendocument.text-master-template2", wantFail: true},
		{name: "a name that only starts like x-tar passes", mime: "application/x-tarball-notes", wantFail: false},
		{name: "a name that only starts like vnd.rar passes", mime: "application/vnd.rarity", wantFail: false},
		{name: "a name that only starts like x-lzma passes", mime: "application/x-lzmatic", wantFail: false},
		{name: "a name that only starts like x-java-applet passes", mime: "application/x-java-applet-notes", wantFail: false},
		{name: "a name that only starts like x-lz4+json passes", mime: "application/x-lz4+jsonx", wantFail: false},
		{name: "a name that only starts like java-archive passes", mime: "application/java-archived", wantFail: false},
		{name: "a name that only starts like epub+zip passes", mime: "application/epub+zipx", wantFail: false},
		{name: "the OpenDocument prefix without a subtype passes", mime: "application/vnd.oasis.opendocument", wantFail: false},
		{name: "a name that only starts like vnd.android.package-archive passes", mime: "application/vnd.android.package-archives", wantFail: false},
		{name: "a name that only starts like vnd.sun.xml passes", mime: "application/vnd.sun.xmlx", wantFail: false},
		{name: "the StarOffice prefix without a subtype passes", mime: "application/vnd.sun.xml", wantFail: false},
		{name: "the OOXML prefix without a subtype passes", mime: "application/vnd.openxmlformats-officedocument", wantFail: false},
		{name: "a container family not right after application/ passes", mime: "application/x-vnd.sun.xml.writer", wantFail: false},
		{name: "a name that only starts like the Visio drawing passes", mime: "application/vnd.ms-visio.drawing.main+xmlx", wantFail: false},
		{name: "plain text passes", mime: "text/plain", wantFail: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: process exit status, and whether stderr names
			// the stubbed file and the clean file.
			t.Parallel()

			root := checkBinariesRepo(t)
			for _, f := range []checkBinariesFixture{
				{path: checkBinariesCleanFile, body: []byte(checkBinariesCleanBody), tracked: true},
				{path: checkBinariesBlobFile, body: []byte("short prose\n"), tracked: true},
			} {
				checkBinariesWrite(t, root, f)
				checkBinariesGit(t, root, "add", "--", f.path)
			}

			bin, env := checkBinariesScrubbedEnv(t, []string{"bash", "sh", "git", "grep", "xargs"})
			stub := "#!/bin/sh\necho '" + checkBinariesBlobFile + ": " + tc.mime + "'\nexit 0\n"
			if err := os.WriteFile(filepath.Join(bin, "file"), []byte(stub), 0o755); err != nil {
				t.Fatalf("write file stub: %v", err)
			}

			code, stdout, stderr := exitCode(t, filepath.Join("tools", "check-binaries.sh"), root, env)

			wantExit := 0
			if tc.wantFail {
				wantExit = 1
			}
			if code != wantExit {
				t.Errorf("exit status = %d, want %d for %s (stdout: %q, stderr: %q)", code, wantExit, tc.mime, stdout, stderr)
			}
			if named := strings.Contains(stderr, checkBinariesBlobFile); named != tc.wantFail {
				t.Errorf("stderr = %q, names %s = %v, want %v for %s", stderr, checkBinariesBlobFile, named, tc.wantFail, tc.mime)
			}
			if strings.Contains(stderr, checkBinariesCleanFile) {
				t.Errorf("stderr = %q, want it not to name %s: that file holds no payload", stderr, checkBinariesCleanFile)
			}
		})
	}
}

// TestCheckBinariesScriptMIMEListOneNamePerLine reads tools/check-binaries.sh
// as text and pins the shape of its binary_mime_types array: one
// single-quoted ERE fragment per line, so adding or dropping a MIME type is a
// one-line diff, with no unescaped ( or ) that would split the grep group the
// entries are joined into. It is scenario 77 in the file header; the MIME
// matching itself, including whether a literal . or + is escaped, is
// TestCheckBinariesScriptMIMENames's concern.
func TestCheckBinariesScriptMIMEListOneNamePerLine(t *testing.T) {
	// Attributes checked: presence of the opening and closing lines, and for
	// every line between them its entry count, entry text (including any
	// unescaped paren) and trailer, plus
	// the number and uniqueness of the entries.
	t.Parallel()

	// checkBinariesMIMEOpen is the line, trimmed, that opens the array.
	const checkBinariesMIMEOpen = "binary_mime_types=("

	path := filepath.Join(repoRoot(t), "tools", "check-binaries.sh")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := strings.Split(string(source), "\n")

	open := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == checkBinariesMIMEOpen {
			open = i
			break
		}
	}
	if open < 0 {
		t.Fatalf("%s has no line %q: the MIME names must live in a bash array, one per line (#855)", path, checkBinariesMIMEOpen)
	}

	closing := -1
	for i := open + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == ")" {
			closing = i
			break
		}
	}
	if closing < 0 {
		t.Fatalf("%s line %d opens %q but no later line is just ) to close it", path, open+1, checkBinariesMIMEOpen)
	}

	// seen maps each entry to the 1-based line that first held it.
	seen := map[string]int{}
	for i := open + 1; i < closing; i++ {
		lineNo := i + 1
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		rest, ok := strings.CutPrefix(trimmed, "'")
		if !ok {
			t.Errorf("line %d = %q, want it to start with a single-quoted entry", lineNo, lines[i])
			continue
		}
		entry, trailer, ok := strings.Cut(rest, "'")
		if !ok {
			t.Errorf("line %d = %q, want its single-quoted entry closed on the same line", lineNo, lines[i])
			continue
		}
		if entry == "" {
			t.Errorf("line %d = %q, want a non-empty entry", lineNo, lines[i])
		}
		if strings.Contains(entry, "|") {
			t.Errorf("line %d = %q, entry %q holds |, want one name per line joined in bash", lineNo, lines[i], entry)
		}
		if at := firstUnescapedParen(entry); at >= 0 {
			t.Errorf("line %d = %q, entry %q holds an unescaped %q at byte %d, want \\( or \\): a bare paren splits the one grep group the entries are joined into", lineNo, lines[i], entry, entry[at], at)
		}
		if trailer = strings.TrimSpace(trailer); trailer != "" && !strings.HasPrefix(trailer, "#") {
			t.Errorf("line %d = %q, trailer %q after the entry, want only blanks and an optional # comment", lineNo, lines[i], trailer)
		}
		if first, dup := seen[entry]; dup {
			t.Errorf("line %d = %q, entry %q already on line %d, want each entry once", lineNo, lines[i], entry, first)
			continue
		}
		seen[entry] = lineNo
	}
	if len(seen) == 0 {
		t.Errorf("%s lines %d to %d hold no entry, want at least one MIME name", path, open+1, closing+1)
	}
}

// firstUnescapedParen returns the byte index of the first ( or ) in entry
// that is not immediately preceded by a backslash, or -1 when there is none.
// TestCheckBinariesScriptMIMEListOneNamePerLine uses it to refuse an entry
// that would open or close a group inside the single ERE group the entries
// are joined into.
func firstUnescapedParen(entry string) int {
	for i := 0; i < len(entry); i++ {
		if (entry[i] == '(' || entry[i] == ')') && (i == 0 || entry[i-1] != '\\') {
			return i
		}
	}
	return -1
}

// TestCheckBinariesScriptMIMEUnescapedParen feeds firstUnescapedParen the
// entries scenario 77 must accept and refuse, so the paren check in
// TestCheckBinariesScriptMIMEListOneNamePerLine is proven to fire without
// mutating tools/check-binaries.sh.
func TestCheckBinariesScriptMIMEUnescapedParen(t *testing.T) {
	// Attributes checked: the index firstUnescapedParen returns.
	t.Parallel()

	tests := []struct {
		name  string
		entry string
		want  int
	}{
		{name: "plain name has none", entry: `application/x-executable`, want: -1},
		{name: "escaped dot and plus are not parens", entry: `application/x-mach-binary\.x\+y`, want: -1},
		{name: "escaped pair is accepted", entry: `application/x-\(foo\)`, want: -1},
		{name: "bare open paren is refused", entry: `application/(x-foo`, want: 12},
		{name: "bare close paren is refused", entry: `application/x-foo)`, want: 17},
		{name: "paren at the start is refused", entry: `(application/x-foo`, want: 0},
		{name: "first bare paren after an escaped one", entry: `a\(b)`, want: 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := firstUnescapedParen(tc.entry); got != tc.want {
				t.Errorf("firstUnescapedParen(%q) = %d, want %d", tc.entry, got, tc.want)
			}
		})
	}
}
