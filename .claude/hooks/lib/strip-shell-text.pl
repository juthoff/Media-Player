#!/usr/bin/env perl
#
# Reads a shell command on stdin and prints it with its free text removed, so the lexical Bash
# hooks (block-cd.sh, no-shell-variables.sh, tmp-dir-guard.sh) only look at shell syntax and not
# at commit messages, PR bodies or echo strings.
#
#   strip-shell-text.pl          heredoc bodies, '...' and "..." strings are all removed
#   strip-shell-text.pl --keep-double
#                                heredoc bodies and '...' strings are removed; "..." strings keep
#                                their content (quotes dropped) because the shell expands $VAR
#                                inside them
#
# The heredoc marker line itself stays (`cat <<'EOF'` → `cat <<`), only the body and the
# terminator line go.
#
# Bodies are found by HeredocScan.pm, the fail-safe scanner drop-quoted-heredoc-bodies.pl shares
# (#1140). When it is not sure where a body starts or ends it drops nothing and quotes are then
# stripped line by line, so no hook loses a line the shell runs; see the comment at the call below.
#
use strict;
use warnings;

use FindBin;
use lib $FindBin::Bin;
use HeredocScan qw(drop_bodies);

my $keep_double = grep { $_ eq '--keep-double' } @ARGV;
# --heredoc-only: drop heredoc bodies but leave every quoted string intact (block-inline-code.sh
# tokenises the result itself, because it has to read awk and sed programs inside the quotes)
my $heredoc_only = grep { $_ eq '--heredoc-only' } @ARGV;
# --mark-unquoted-heredoc: a quoted delimiter (`<<'EOF'`, `<<"EOF"`) still collapses to `<<`, but
# an unquoted one keeps its name (`<<EOF`, `<<-EOF`), so block-prompt-shapes.sh can tell the two
# apart after the bodies are gone: an unquoted body undergoes expansion, and the permission
# checker prompts on it
my $mark_unquoted = grep { $_ eq '--mark-unquoted-heredoc' } @ARGV;

local $/;
my $input = <STDIN>;
$input = q{} unless defined $input;

# The bodies go through HeredocScan, the fail-safe scanner shared with drop-quoted-heredoc-bodies.pl
# (#1140). It returns undef whenever it is not sure where a body starts or ends (an opener inside
# quotes or after a `#`, arithmetic, `${…}`, a `(`, an unterminated body, a CR after the delimiter,
# `$'…'`); then nothing is dropped and the hooks see every line, as they would see a command with no
# heredoc. Bare delimiters are dropped as they always were, because block-prompt-shapes.sh denies
# every unquoted heredoc. Continuations stay for the hooks to splice.
#
# Keeping a body is not enough on its own: the quote stripper below runs over the joined text, so an
# apostrophe in a body the scanner could not place would pair with a quote in a later real command
# and delete the executed text between them. Hence $unsure: when the scanner gave up and the text
# holds a heredoc opener, quotes are stripped one line at a time (a pair never spans a newline), so
# every later line keeps its own commands visible and can be denied (#1140).
my $text   = drop_bodies($input, unquoted => 1, keep_continuations => 1);
my $unsure = !defined $text && $input =~ /(?<!<)<<(?!<)/;
$text = $input unless defined $text;
# What is left of an opener collapses to `<<`. `(?<!<)` keeps a here-string (`<<< word`) alone.
$text =~ s/(?<!<)<<(-?)\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\2/ $mark_unquoted && $2 eq '' ? "<<$1$3" : '<<' /ge;
if ($heredoc_only) {
  print $text;
  exit 0;
}
# Quoted strings may span lines, so strip them on the joined text, except after a give-up with a
# heredoc in the text ($unsure above), where each line is stripped alone.
# One left-to-right pass, so an apostrophe inside "..." or a quote inside '...' is handled.
my $quoted = qr{'[^']*'|"((?:\\.|[^"\\])*)"};
if ($unsure) {
  $text =~ s{([^\n]*)(\n?)}{ my ($l, $nl) = ($1, $2); $l =~ s{$quoted}{ defined $1 && $keep_double ? $1 : q{} }ge; $l . $nl }ge;
} else {
  $text =~ s{$quoted}{ defined $1 && $keep_double ? $1 : q{} }ge;
}
print $text;
