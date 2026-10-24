#!/usr/bin/env perl
#
# Used by deny-bare-parens.sh. Reads a shell command on stdin (heredoc bodies already removed by
# `strip-shell-text.pl --heredoc-only`) and prints a denial reason for two argument shapes that the
# quote and glob bans push the model into; prints nothing otherwise.
#
# Denied:
#   - a `(` that is not where the shell accepts one: `grep -e writeEscapes(` or `-e (foo`. With
#     deny-quotes.sh refusing `'foo('`, the model leaves the paren bare, the shell parser stops at
#     it, and blockReadsOutsideWorkingDirectories prompts for a line that is a syntax error anyway.
#     A `(` is accepted at command position (subshell, `((`), after `$`, `<` or `>` (command and
#     process substitution) and after a keyword that starts a command.
#   - a `)` with no open `(` before it (`-e foo)`). This also refuses `case` patterns, which are
#     only useful on a variable, and no-shell-variables.sh refuses those already.
#   - `--include=.go` / `--exclude .ts`: a glob with its `*` stripped to get past deny-globs.sh,
#     which matches only a file literally named `.go`.
# A paren that is backslash-escaped or quoted is part of a word and passes: `-e foo\(` is the
# literal grep wants. The tokenizer lives in ShellSegments.pm.
#
use strict;
use warnings;
use FindBin;
use lib $FindBin::Bin;
use ShellSegments qw(tokenize);

my $text = do { local $/; <STDIN> };
$text = '' unless defined $text;

sub deny { print $_[0]; exit 0 }

my $paren = 'A bare ( or ) in an argument is a shell syntax error, so the read block cannot parse the'
  . ' command and asks. In a grep pattern write . for the paren, or escape it as \\( (grep reads a'
  . ' plain ( as a literal).';
my $include = '--include and --exclude take a file name, not an extension: --include=.go matches only'
  . ' a file named .go. Search the directory with grep -r and no --include, or narrow by type with'
  . ' rg -t go.';

# Operators after which the next token is a command, so a `(` there opens a subshell. `<` and `>`
# make it process substitution.
my %opens_command = map { $_ => 1 } (';', '&&', '||', '|', '|&', '&', "\n", '(', '<', '>');
# Words after which the next token is a command.
my %keyword = map { $_ => 1 } qw(if then else elif do while until ! { time);

my @toks = tokenize($text);
my $depth = 0;
for (my $k = 0; $k < @toks; $k++) {
  my $tk = $toks[$k];
  my $prev = $k > 0 ? $toks[$k - 1] : undef;
  if ($tk->{t} eq 'word') {
    deny($include) if $tk->{v} =~ /^--(include|exclude)=\.\w+$/;
    deny($include) if $tk->{v} =~ /^--(include|exclude)$/
      && $k + 1 < @toks && $toks[$k + 1]{t} eq 'word' && $toks[$k + 1]{v} =~ /^\.\w+$/;
    next;
  }
  if ($tk->{v} eq '(') {
    my $ok = !defined $prev
      || ($prev->{t} eq 'op' && $opens_command{ $prev->{v} })
      || ($prev->{t} eq 'word' && ($keyword{ $prev->{v} } || $prev->{v} =~ /\$$/));
    deny($paren) unless $ok;
    $depth++;
    next;
  }
  if ($tk->{v} eq ')') {
    deny($paren) if $depth == 0;
    $depth--;
  }
}
