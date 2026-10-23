package ShellSegments;
#
# Shared shell-command parser for the Bash hook checkers (inline-code-check.pl,
# prompt-shape-check.pl). Input is a command whose heredoc bodies were already removed by
# `strip-shell-text.pl --heredoc-only`.
#
#   segments($text)        → list of { words, piped, stdin, redirects }
#       words      program + args, redirect targets removed
#       piped      fed by | or |&
#       stdin      fed by < / << / <<<
#       redirects  [{ op => '>' | '>>' | '>&' | '&>', target => word }] in order
#   program_index($w, $i)  → index of the real program word in @$w from $i on, skipping wrappers
#                            (env, xargs, npx, npm exec, pnpm exec, ...)
#
use strict;
use warnings;
use Exporter 'import';
our @EXPORT_OK = qw(tokenize segments program_index);

# Words keep their unquoted value; operators and redirects are separate tokens.
sub tokenize {
  my ($s) = @_;
  my @toks;
  my $word;
  my $flush = sub { if (defined $word) { push @toks, { t => 'word', v => $word }; undef $word } };
  my $i = 0;
  my $n = length $s;
  while ($i < $n) {
    my $c = substr $s, $i, 1;
    if ($c eq "'") {
      my $j = index $s, "'", $i + 1;
      $j = $n if $j < 0;
      $word = (defined $word ? $word : '') . substr($s, $i + 1, $j - $i - 1);
      $i = $j + 1;
      next;
    }
    if ($c eq '"') {
      my $buf = '';
      $i++;
      while ($i < $n) {
        my $d = substr $s, $i, 1;
        if ($d eq '\\' && $i + 1 < $n) { $buf .= substr $s, $i + 1, 1; $i += 2; next }
        last if $d eq '"';
        $buf .= $d;
        $i++;
      }
      $word = (defined $word ? $word : '') . $buf;
      $i++;
      next;
    }
    if ($c eq '\\' && $i + 1 < $n) {
      $word = (defined $word ? $word : '') . substr($s, $i + 1, 1);
      $i += 2;
      next;
    }
    if ($c =~ /\s/ && $c ne "\n") { $flush->(); $i++; next }
    my $rest = substr $s, $i, 3;
    if ($rest =~ /^(<<<|<<|&&|\|\||\|&|>>|>&|&>|[<>|;&()\n])/) {
      my $op = $1;
      # `2>` / `2>&1`: the fd digit belongs to the redirect, not to the previous word
      if ($op =~ /^[<>]/ && defined $word && $word =~ /^\d+$/) { undef $word }
      $flush->();
      push @toks, { t => 'op', v => $op };
      $i += length $op;
      next;
    }
    $word = (defined $word ? $word : '') . $c;
    $i++;
  }
  $flush->();
  return @toks;
}

sub segments {
  my ($text) = @_;
  my @segments;
  my $cur = { words => [], piped => 0, stdin => 0, redirects => [] };
  my @toks = tokenize($text);
  for (my $k = 0; $k < @toks; $k++) {
    my $tk = $toks[$k];
    if ($tk->{t} eq 'word') { push @{ $cur->{words} }, $tk->{v}; next }
    my $op = $tk->{v};
    if ($op =~ /^(<|<<|<<<)$/) {
      $cur->{stdin} = 1;
      # `<<` keeps no marker word: strip-shell-text.pl already reduced `<<'EOF'` to `<<`
      $k++ if $op ne '<<' && $k + 1 < @toks && $toks[$k + 1]{t} eq 'word';
      next;
    }
    if ($op =~ /^(>|>>|>&|&>)$/) {
      my $target = '';
      if ($k + 1 < @toks && $toks[$k + 1]{t} eq 'word') { $target = $toks[++$k]{v} }
      push @{ $cur->{redirects} }, { op => $op, target => $target };
      next;
    }
    push @segments, $cur;
    $cur = { words => [], piped => ($op eq '|' || $op eq '|&') ? 1 : 0, stdin => 0, redirects => [] };
  }
  push @segments, $cur;
  return @segments;
}

sub program_index {
  my ($w, $i) = @_;
  while ($i < @$w) {
    my $x = $w->[$i];
    if ($x =~ /^[A-Za-z_][A-Za-z0-9_]*=/) { $i++; next }
    (my $b = $x) =~ s{.*/}{};
    if ($b =~ /^(env|command|builtin|exec|nice|nohup|time|sudo|caffeinate)$/) {
      $i++;
      $i++ while $i < @$w && ($w->[$i] =~ /^-/ || $w->[$i] =~ /^[A-Za-z_][A-Za-z0-9_]*=/);
      next;
    }
    if ($b eq 'xargs') {
      $i++;
      while ($i < @$w && $w->[$i] =~ /^-/) {
        my $o = $w->[$i++];
        $i++ if $o =~ /^-[IJLnPsdE]$/;
      }
      next;
    }
    if ($b eq 'npx') {
      $i++;
      while ($i < @$w && $w->[$i] =~ /^-/) {
        my $o = $w->[$i++];
        $i++ if $o =~ /^(-p|--package|--prefix)$/;
      }
      next;
    }
    if ($b =~ /^(pnpm|yarn)$/) {
      my $j = $i + 1;
      while ($j < @$w && $w->[$j] =~ /^-/) {
        my $o = $w->[$j++];
        $j++ if $o =~ /^(--dir|-C|--filter|-F)$/;
      }
      if ($j < @$w && $w->[$j] =~ /^(exec|dlx)$/) { $i = $j + 1; next }
      return $i;
    }
    # npm workspaces: `npm exec <prog>`, `npm -w <ws> exec <prog>`, `npm exec -- <prog>`
    if ($b eq 'npm') {
      my $j = $i + 1;
      while ($j < @$w && $w->[$j] =~ /^-/) {
        my $o = $w->[$j++];
        $j++ if $o =~ /^(-w|--workspace|-C|--prefix)$/;
      }
      if ($j < @$w && $w->[$j] eq 'exec') {
        $j++;
        while ($j < @$w && $w->[$j] =~ /^-/) {
          my $o = $w->[$j++];
          last if $o eq '--';
          $j++ if $o =~ /^(-w|--workspace|-c|--call|--package)$/;
        }
        $i = $j;
        next;
      }
      return $i;
    }
    return $i;
  }
  return $i;
}

1;
