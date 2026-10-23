#!/usr/bin/env perl
#
# Used by block-prompt-shapes.sh. Reads a shell command on stdin (heredoc bodies already removed
# by `strip-shell-text.pl --heredoc-only`) and prints a denial reason when the command has a shape
# that Claude Code's permission checker can't analyse under blockReadsOutsideWorkingDirectories,
# so it would stop for a human; prints nothing otherwise. Denying instead lets the model retry
# with the right tool straight away.
#
# Denied:
#   - a redirect (> >> &>) into a file, except /dev/null|stdout|stderr and the Claude Code temp
#     root /(private/)tmp/claude-<uid>/ (tmp-dir-guard.sh checks those); fd duplication like 2>&1
#     is fine
#   - tee into a file outside the same places
#   - sed, except `sed -n` with a pure print script (5,10p  /re/p  $p)
#   - awk programs
#   - find -exec / -execdir / -ok / -okdir / -delete
#   - nvm
#
use strict;
use warnings;
use FindBin;
use lib $FindBin::Bin;
use ShellSegments qw(segments program_index);

my $text = do { local $/; <STDIN> };
$text = '' unless defined $text;

sub deny { print $_[0]; exit 0 }

my $edit = 'Change files with the Edit or Write tool instead: they show the exact path and diff, so no prompt is needed.';
my $read = 'To read or filter, use the Read tool (offset/limit), the Grep tool, or rg (incl. --replace), cut, head, tail, jq.';

# targets a redirect or tee may write to without a prompt
sub harmless_target {
  my ($t) = @_;
  return 1 if $t =~ m{^/dev/(null|stdout|stderr)$};
  return 1 if $t =~ m{^/(private/)?tmp/claude-\d+/};
  return 0;
}

# a sed script that only prints lines: addresses (N, $, /re/, ranges) followed by p, separated by ;
sub sed_print_only {
  my ($s) = @_;
  my $addr = qr{(?:\d+|\$|/(?:\\.|[^/\\])*/)};
  return $s =~ /^\s*$addr?(?:\s*,\s*$addr)?\s*p\s*(?:;\s*$addr?(?:\s*,\s*$addr)?\s*p\s*)*;?\s*$/;
}

sub check_sed {
  my ($w, $p) = @_;
  my $quiet = 0;
  my @scripts;
  my $explicit = 0;
  for (my $k = $p + 1; $k < @$w; $k++) {
    my $a = $w->[$k];
    if ($a eq '-n' || $a eq '--quiet' || $a eq '--silent') { $quiet = 1; next }
    if ($a eq '-e' || $a eq '--expression') { push @scripts, $w->[++$k] // ''; $explicit = 1; next }
    if ($a eq '-i' || $a =~ /^-i/ || $a eq '-f' || $a =~ /^--(in-place|file)/) {
      deny("Refusing '$w->[$p] $a': sed -i edits and sed -f scripts are opaque to the permission checker and always prompt. $edit");
    }
    next if $a =~ /^-/;
    push @scripts, $a unless $explicit;
    last;
  }
  return if $quiet && @scripts && !grep { !sed_print_only($_) } @scripts;
  deny("Refusing sed script: the permission checker can't tell what it reads or writes, so it always prompts. Only `sed -n 'N,Mp'` / `sed -n '/re/p'` pass. $read $edit");
}

for my $seg (segments($text)) {
  my $w = $seg->{words};

  for my $r (@{ $seg->{redirects} }) {
    # >&1 / 2>&1 / >&- duplicate or close a descriptor, they write no file
    next if $r->{op} eq '>&' && $r->{target} =~ /^(\d+|-)$/;
    next if harmless_target($r->{target});
    deny("Refusing redirect '$r->{op} $r->{target}': writing a file through the shell always prompts. $edit Output for later reading may go to a listed temp subdir of this repo's project tmp dir (see .claude/tmp-subdirs.allow).");
  }

  next unless @$w;
  my $p = program_index($w, 0);
  next if $p >= @$w;
  (my $b = $w->[$p]) =~ s{.*/}{};

  if ($b =~ /^g?sed$/) { check_sed($w, $p); next }
  if ($b =~ /^[gnm]?awk$/) {
    deny("Refusing awk: an awk program can read and write any file, so it always prompts. $read");
  }
  if ($b eq 'nvm') {
    deny("Refusing 'nvm': Node is already on PATH, and nvm needs `source`, which always prompts. Run the command without it.");
  }
  if ($b eq 'tee') {
    for my $a (@$w[$p + 1 .. $#$w]) {
      next if $a =~ /^-/;
      next if harmless_target($a);
      deny("Refusing 'tee $a': writing a file through the shell always prompts. $edit");
    }
  }
  if ($b eq 'find') {
    for my $a (@$w[$p + 1 .. $#$w]) {
      if ($a =~ /^-(exec|execdir|ok|okdir|delete)$/) {
        deny("Refusing 'find $a': find runs a command or deletes files per match, which always prompts. List the files with the Glob tool or `rg --files`, then run each step as its own command (or add a case to .claude/hooks/test/run-cases.sh to exercise a hook).");
      }
    }
  }
}

exit 0;
