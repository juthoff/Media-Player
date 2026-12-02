#!/usr/bin/env perl
#
# Reads a shell command on stdin and prints it with the bodies of its quoted heredocs removed and
# every line continuation outside them spliced, for guard-local-only-staging.sh (#1131).
#
# A `<<'EOF'` or `<<"EOF"` body is literal data: nothing in it runs, so a commit message that
# mentions `git add -A` must not be matched as if it did. The opener line stays
# (`git commit -F - <<'EOF'`), only the body and its terminator line go.
#
# The scanner itself is HeredocScan.pm, shared with strip-shell-text.pl (#1140): a fail-safe scanner,
# not a pattern pass. It tracks '…' and "…" quotes, so a `<<'EOF'` inside a string or after a `#` is
# never taken for an opener that would hide the lines after it. Whenever the command holds anything
# it does not model (an unquoted delimiter, a comment, a backtick, `$'…'`, any `(`, `${` or `$[`, a
# `$` before a backslash, a `$(`, `${`, `$[` or backtick inside "…", a newline inside a quote while a
# body is pending, a delimiter that is not one plain quoted word, a body that never ends, a quote
# still open at the end), it gives up and this helper prints the input with every backslash-newline
# spliced, which is what the hook matched before. Giving up can only keep a deny, never lose one.
#
#   git commit -F - <<'EOF'⏎Mentions git add -A.⏎EOF   →  git commit -F - <<'EOF'⏎
#   git status "<<'EOF'"⏎git add -A⏎EOF                →  unchanged (opener is inside quotes)
#   git add -f foo \⏎.env                              →  git add -f foo .env
#
use strict;
use warnings;

use FindBin;
use lib $FindBin::Bin;
use HeredocScan qw(drop_bodies);

local $/;
my $input = <STDIN>;
$input = q{} unless defined $input;

my $dropped = drop_bodies($input);
print $dropped // splice_all($input);

# splice_all returns $text with every backslash-newline removed, as bash joins a continued line.
# It is the fallback output: the same text the hook matched before this helper existed.
#
#   splice_all("git add -f foo \\\n.env")   # → "git add -f foo .env"
sub splice_all {
  my ($text) = @_;
  $text =~ s/\\\n//g;
  return $text;
}
