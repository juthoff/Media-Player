#!/usr/bin/env perl
#
# Used by block-inline-code.sh. Reads a shell command on stdin (heredoc bodies already removed
# by `strip-shell-text.pl --heredoc-only`) and prints a denial reason when the command runs code
# that no hook can check; prints nothing otherwise. Code is only fine when it comes from a file.
#
# Denied:
#   - an interpreter given its eval flag (node -e, python3 -c, perl -e/-pie, bash -c, ...),
#     also behind wrappers (env, xargs, find -exec, npx, pnpm exec, ...)
#   - an interpreter reading its program from stdin: piped into, fed by < / << / <<<, or given
#     `-` / `-s` as its program
#   - eval, and source / . of anything (including ~/.nvm/nvm.sh: Node is already on PATH)
#   - awk programs that run commands or write files (system(, getline, | "cmd", print > file)
#   - sed scripts with the e command/flag or w/W writes
# Other awk and sed programs can't run arbitrary programs, so they pass here; prompt-shape-check.pl
# (block-prompt-shapes.sh) refuses them separately because they still trigger a permission prompt.
# The tokenizer and segment builder live in ShellSegments.pm.
#
use strict;
use warnings;
use FindBin;
use lib $FindBin::Bin;
use ShellSegments qw(segments program_index);

my $text = do { local $/; <STDIN> };
$text = '' unless defined $text;

my @segments = segments($text);

sub deny { print $_[0]; exit 0 }

my $how = 'Write the code to a file in a listed temp subdir (.claude/tmp-subdirs.allow) with the Write tool, then run it by its literal path.';

# interpreter basename → regex of its eval flags
my %eval_flag = (
  node     => qr/^(-[ep]|-pe|-ep|--eval|--print)(=|$)/,
  bun      => qr/^(-e|--eval|-p|--print)(=|$)/,
  python   => qr/^-[A-Za-z]*c$/,
  perl     => qr/^-[A-Za-z]*[eE]/,
  ruby     => qr/^-[A-Za-z]*e$/,
  lua      => qr/^-e$/,
  julia    => qr/^(-e|--eval|-E|--print)$/,
  Rscript  => qr/^-e$/,
  php      => qr/^-r$/,
  osascript => qr/^-e$/,
  tsx      => qr/^(-e|-p|--eval|--print)(=|$)/,
  'ts-node' => qr/^(-e|-p|--eval|--print)(=|$)/,
  pwsh     => qr/^-(c|Command|EncodedCommand|ec)$/i,
  shell    => qr/^-[A-Za-z]*c[A-Za-z]*$/,
  deno     => qr/^eval$/,
);

sub interp_kind {
  my ($w) = @_;
  (my $b = $w) =~ s{.*/}{};
  return 'python' if $b =~ /^python[0-9.]*$/;
  return 'shell' if $b =~ /^(ba|z|da|k|fi)?sh$/;
  return $b if exists $eval_flag{$b};
  return;
}

sub check_interpreter {
  my ($seg, $w, $p) = @_;
  my $kind = interp_kind($w->[$p]) or return;
  my $name = $w->[$p];
  my $has_program = 0;
  for (my $k = $p + 1; $k < @$w; $k++) {
    my $a = $w->[$k];
    if ($a =~ $eval_flag{$kind}) {
      deny("Refusing inline code: '$name $a …' runs code no hook can check. $how");
    }
    if ($a eq '-' || ($kind eq 'shell' && $a eq '-s')) {
      deny("Refusing inline code: '$name $a' reads its program from stdin. $how");
    }
    last if $kind eq 'python' && $a eq '-m';    # module run: code comes from an installed module
    next if $a =~ /^-/;
    $has_program = 1;
    last;
  }
  # no program file, no flag: the program would come from stdin if anything feeds it
  if (!$has_program && ($seg->{piped} || $seg->{stdin})) {
    my $via = $seg->{piped} ? 'a pipe' : 'a redirect or heredoc';
    deny("Refusing inline code: '$name' reads its program from $via. $how");
  }
}

# ── awk / sed ────────────────────────────────────────────────────────────────────────────────
sub check_awk {
  my ($w, $p) = @_;
  my $prog;
  for (my $k = $p + 1; $k < @$w; $k++) {
    my $a = $w->[$k];
    if ($a eq '-f') { return }
    if ($a =~ /^-[Fv]$/) { $k++; next }
    next if $a =~ /^-/;
    $prog = $a;
    last;
  }
  return unless defined $prog;
  if ($prog =~ /system\s*\(|getline|\|\s*"|\|&|\bprintf?\b[^;}]*>/) {
    deny("Refusing awk program that runs commands or writes files (system, getline, pipes, print > file). $how");
  }
}

sub sed_script_bad {
  my ($s) = @_;
  my $i = 0;
  my $n = length $s;
  my $addr = qr{(?:\d+(?:~\d+)?|\$|/(?:\\.|[^/\\])*/[IM]*|\\(.)(?:\\.|(?!\g{-1}).)*\g{-1})};
  while ($i < $n) {
    my $rest = substr $s, $i;
    if ($rest =~ /^[\s;]+/) { $i += length $&; next }
    if ($rest =~ /^$addr(?:\s*,\s*$addr)?\s*!?\s*/) { $i += length $&; $rest = substr $s, $i }
    last if $rest eq '';
    my $c = substr $rest, 0, 1;
    if ($c =~ /[ewW]/) { return 1 }
    if ($c eq 's' || $c eq 'y') {
      my $d = substr $rest, 1, 1;
      my $j = 2;
      for my $part (1 .. 2) {
        while ($j < length $rest) {
          my $ch = substr $rest, $j, 1;
          if ($ch eq '\\') { $j += 2; next }
          last if $ch eq $d;
          $j++;
        }
        $j++;
      }
      my $after = substr $rest, $j;
      $after =~ /^([^;\n}]*)/;
      my $flags = $1;
      return 1 if $c eq 's' && $flags =~ /^[gpiImM0-9\s]*[ewW]/;
      $i += $j + length $flags;
      next;
    }
    if ($c =~ /[aicrRbtT:]/) {
      # text / file / label argument runs to the end of the line
      my $eol = index $rest, "\n";
      $i += $eol < 0 ? length $rest : $eol;
      next;
    }
    $i++;
  }
  return 0;
}

sub check_sed {
  my ($w, $p) = @_;
  my @scripts;
  my $explicit = 0;
  for (my $k = $p + 1; $k < @$w; $k++) {
    my $a = $w->[$k];
    if ($a eq '-e' || $a eq '--expression') { push @scripts, $w->[++$k] // ''; $explicit = 1; next }
    if ($a =~ /^--expression=(.*)$/s) { push @scripts, $1; $explicit = 1; next }
    if ($a eq '-f' || $a eq '--file') { $k++; $explicit = 1; next }
    if ($a eq '-i') {
      # BSD sed: -i takes a (possibly empty) backup suffix as the next word
      $k++ if $k + 1 < @$w && ($w->[$k + 1] eq '' || $w->[$k + 1] =~ /^\./);
      next;
    }
    next if $a =~ /^-/;
    push @scripts, $a unless $explicit;
    last;
  }
  for my $s (@scripts) {
    if (sed_script_bad($s)) {
      deny("Refusing sed script with the e command/flag or w/W writes: it runs commands or writes files. $how");
    }
  }
}

# ── walk the segments ────────────────────────────────────────────────────────────────────────
for my $seg (@segments) {
  my $w = $seg->{words};
  next unless @$w;

  # candidate program positions: the segment's command, and whatever find -exec runs
  my @starts = (program_index($w, 0));
  for my $k (0 .. $#$w) {
    push @starts, program_index($w, $k + 1) if $w->[$k] =~ /^-(exec|execdir|ok|okdir)$/;
  }

  for my $p (@starts) {
    next if $p >= @$w;
    my $prog = $w->[$p];
    (my $b = $prog) =~ s{.*/}{};
    my $is_cmd = $p == $starts[0];

    if ($b eq 'eval') {
      deny("Refusing eval: it runs code assembled at runtime that no hook can check. $how");
    }
    if ($b eq 'source' || ($b eq '.' && $is_cmd)) {
      my $t = $w->[$p + 1] // '';
      deny("Refusing '$prog $t': sourcing runs a script in the current shell, unchecked, and always triggers a permission prompt. Node is already on PATH, so 'source ~/.nvm/nvm.sh' / 'nvm use' are never needed. $how");
    }
    if ($b =~ /^g?awk$/) { check_awk($w, $p); next }
    if ($b =~ /^g?sed$/) { check_sed($w, $p); next }
    # the stdin rule only means something for the segment's own command
    my %view = %$seg;
    unless ($is_cmd) { $view{piped} = 0; $view{stdin} = 0 }
    check_interpreter(\%view, $w, $p);
  }
}

exit 0;
