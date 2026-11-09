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
use strict;
use warnings;

my $keep_double = grep { $_ eq '--keep-double' } @ARGV;
# --heredoc-only: drop heredoc bodies but leave every quoted string intact (block-inline-code.sh
# tokenises the result itself, because it has to read awk and sed programs inside the quotes)
my $heredoc_only = grep { $_ eq '--heredoc-only' } @ARGV;
# --mark-unquoted-heredoc: a quoted delimiter (`<<'EOF'`, `<<"EOF"`) still collapses to `<<`, but
# an unquoted one keeps its name (`<<EOF`, `<<-EOF`), so block-prompt-shapes.sh can tell the two
# apart after the bodies are gone: an unquoted body undergoes expansion, and the permission
# checker prompts on it
my $mark_unquoted = grep { $_ eq '--mark-unquoted-heredoc' } @ARGV;

my @out;
my @pending;    # heredoc terminators opened on the current line, in order
my $in_body;    # terminator we are waiting for, if inside a heredoc body

while (my $line = <STDIN>) {
  if (defined $in_body) {
    (my $bare = $line) =~ s/^\t*|\s+$//g;
    if ($bare eq $in_body) {
      $in_body = shift @pending;
    }
    next;
  }
  # `(?<!<)` keeps a here-string (`<<< word`) from reading as a heredoc that never terminates
  while ($line =~ /(?<!<)<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\1/g) {
    push @pending, $2;
  }
  $line =~ s/(?<!<)<<(-?)\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\2/ $mark_unquoted && $2 eq '' ? "<<$1$3" : '<<' /ge;
  push @out, $line;
  $in_body = shift @pending if @pending;
}

my $text = join q{}, @out;
if ($heredoc_only) {
  print $text;
  exit 0;
}
# Quoted strings may span lines, so strip them on the joined text.
# One left-to-right pass, so an apostrophe inside "..." or a quote inside '...' is handled.
$text =~ s{'[^']*'|"((?:\\.|[^"\\])*)"}{ defined $1 && $keep_double ? $1 : q{} }ge;
print $text;
