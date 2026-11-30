#!/usr/bin/env perl
#
# Reads a shell command on stdin and prints it with the bodies of its quoted heredocs removed and
# every line continuation outside them spliced, for guard-local-only-staging.sh (#1131).
#
# A `<<'EOF'` or `<<"EOF"` body is literal data: nothing in it runs, so a commit message that
# mentions `git add -A` must not be matched as if it did. The opener line stays
# (`git commit -F - <<'EOF'`), only the body and its terminator line go.
#
# Unlike strip-shell-text.pl, this is a fail-safe scanner, not a pattern pass: it tracks '…' and
# "…" quotes, so a `<<'EOF'` inside a string or after a `#` is never taken for an opener that would
# hide the lines after it. Whenever the command holds anything it does not model (an unquoted
# delimiter, a comment, a backtick, `$'…'`, any `(`, `${` or `$[`, a `$` before a backslash, a
# `$(`, `${`, `$[` or backtick inside "…", a newline inside a quote while a body is pending, a
# delimiter that is not one plain quoted word, a body that never ends, a quote still open at the
# end), it gives up and prints the input with every backslash-newline spliced, which is what the
# hook matched before. Giving up can only keep a deny, never lose one.
#
#   git commit -F - <<'EOF'⏎Mentions git add -A.⏎EOF   →  git commit -F - <<'EOF'⏎
#   git status "<<'EOF'"⏎git add -A⏎EOF                →  unchanged (opener is inside quotes)
#   git add -f foo \⏎.env                              →  git add -f foo .env
#
use strict;
use warnings;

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

# drop_bodies scans $text character by character in one of three states (shell, '…', "…") and
# returns it with quoted heredoc bodies and their terminators removed and continuations outside
# them spliced. It returns undef, so the caller falls back to splice_all, on any construct listed
# in the header that it does not model.
#
#   drop_bodies("git commit -F - <<'EOF'\nx\nEOF")   # → "git commit -F - <<'EOF'\n"
#   drop_bodies("cat <<EOF\nx\nEOF")                 # → undef (unquoted delimiter)
sub drop_bodies {
  my ($text) = @_;
  my $len   = length $text;
  my $i     = 0;
  my $out   = q{};
  my $state = 'shell';
  # Delimiters opened on the current line, in order: [name, strip-leading-tabs].
  my @queue;

  # INVARIANT: keep the checks in this order. The splice precedes the backslash-pair copy (or a
  # continued `git add` stays split), and the newline and `$\` refusals precede the state branches.
  while ($i < $len) {
    my $c    = substr $text, $i, 1;
    my $next = substr $text, $i + 1, 1;

    # A continuation is spliced in every state outside a body, as before this helper; inside '…'
    # bash keeps it, but joining two lines of a string only changes data.
    if ($c eq '\\' && $next eq "\n") {
      $i += 2;
      next;
    }
    # A newline inside a quote while a body is pending would move where bash starts the body.
    return undef if $c eq "\n" && @queue && $state ne 'shell';
    # Outside '…' a backslash quotes the next character, which is copied with it unread.
    if ($c eq '\\' && $state ne 'single') {
      $out .= substr $text, $i, 2;
      $i += 2;
      next;
    }
    # The `$` checks below read the raw next character, but bash splices `$\⏎'…'` into `$'…'`,
    # `$\⏎{` into `${` and `$\⏎(` into `$(`, so a `$` before a backslash is left to the fallback.
    return undef if $c eq '$' && $next eq '\\' && $state ne 'single';

    if ($state eq 'single') {
      $state = 'shell' if $c eq q{'};
      $out .= $c;
      $i++;
      next;
    }

    if ($state eq 'double') {
      # A substitution inside "…" can hold its own heredoc, which this scanner does not follow, and
      # "${x:-"…"}" nests quotes, so a `"` there does not close the string.
      return undef if $c eq '`' || ($c eq '$' && $next =~ /\A[({\[]\z/);
      $state = 'shell' if $c eq '"';
      $out .= $c;
      $i++;
      next;
    }

    # Shell state.
    # A comment can hold `<<'EOF'` that bash never reads; backticks and $'…' (whose \' does not
    # close it) quote by rules this scanner does not track.
    return undef if $c eq '#' || $c eq '`' || ($c eq '$' && $next eq q{'});
    # `<<` is a shift, not a heredoc, in `((…))`, `$((…))` and `$[…]`, and plain text in `${…}`; zsh
    # ends a heredoc opened in `$(…)` or `<(…)` at its `)`, so the next lines run. Every `(` (a
    # subshell, arithmetic or a substitution) and every `${` or `$[` is left to the fallback.
    return undef if $c eq '(' || ($c eq '$' && $next =~ /\A[{\[]\z/);
    if ($c eq q{'}) {
      $state = 'single';
    } elsif ($c eq '"') {
      $state = 'double';
    } elsif ($c eq '<' && $next eq '<') {
      # `<<<` is a here-string: no body follows.
      if (substr($text, $i + 2, 1) eq '<') {
        $out .= '<<<';
        $i += 3;
        next;
      }
      my $opener = quoted_opener($text, $i + 2);
      return undef unless $opener;
      push @queue, [ $opener->{name}, $opener->{dash} ];
      $out .= substr $text, $i, $opener->{end} - $i;
      $i = $opener->{end};
      next;
    } elsif ($c eq "\n" && @queue) {
      $out .= "\n";
      $i = skip_bodies($text, $i + 1, \@queue);
      return undef unless defined $i;
      @queue = ();
      next;
    }
    $out .= $c;
    $i++;
  }

  return undef if $state ne 'shell' || @queue;
  return $out;
}

# quoted_opener parses the rest of a heredoc operator in $text, starting just after `<<` at
# $start. It returns {name, dash, end} for `-?` then blanks then '…' or "…" (non-empty, one line;
# "…" without \, $ or `, which would make bash read it differently) ending at a word boundary (a
# blank, newline or operator: bash and zsh read a CR after `'EOF'` as part of the delimiter), and
# undef for anything else, unquoted delimiters included.
#
#   quoted_opener("<<-'EOF' x", 2)   # → { name => 'EOF', dash => 1, end => 8 }
#   quoted_opener("<<EOF", 2)        # → undef
sub quoted_opener {
  my ($text, $start) = @_;
  pos($text) = $start;
  return undef
    unless $text =~ /\G(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n\\\$`]+)")(?=[ \t\n;&|<>)]|\z)/gc;
  return { name => $2 // $3, dash => $1 eq '-', end => pos $text };
}

# skip_bodies consumes one body per queued delimiter, in order, starting at offset $i (the first
# body line), and returns the offset just past the last terminator line. A terminator is a line
# equal to the delimiter, after leading tabs are stripped for `<<-`. It returns undef when the
# input ends before every body has.
#
#   skip_bodies("a\nEOF\nls", 0, [['EOF', 0]])   # → 6
sub skip_bodies {
  my ($text, $i, $queue) = @_;
  my $len = length $text;
  for my $delimiter (@$queue) {
    my ($name, $dash) = @$delimiter;
    while (1) {
      return undef if $i >= $len;
      my $eol  = index $text, "\n", $i;
      my $line = $eol < 0 ? substr($text, $i) : substr($text, $i, $eol - $i);
      $i = $eol < 0 ? $len : $eol + 1;
      $line =~ s/\A\t+// if $dash;
      last if $line eq $name;
    }
  }
  return $i;
}
