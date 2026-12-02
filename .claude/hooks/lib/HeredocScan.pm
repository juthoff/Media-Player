package HeredocScan;
#
# The fail-safe heredoc scanner shared by drop-quoted-heredoc-bodies.pl (guard-local-only-staging.sh,
# #1131) and strip-shell-text.pl (the nine lexical hooks, #1140).
#
# drop_bodies reads a shell command and returns it with the bodies of its heredocs removed, or undef
# when the command holds anything the scanner does not model. The caller then keeps every line, so a
# hook can only see more text than the shell runs, never less: giving up can keep a deny, never lose
# one. The scanner tracks '…' and "…" quotes, so a `<<'EOF'` inside a string or after a `#` is never
# taken for an opener that would hide the lines after it. It gives up on a comment, a backtick,
# `$'…'`, any `(`, `${` or `$[`, a `$` before a backslash, a `$(`, `${`, `$[` or backtick inside
# "…", a newline inside a quote while a body is pending, a delimiter that is not one plain word
# (a CR after it is part of the delimiter in bash and zsh), a body that never ends, and a quote still
# open at the end.
#
# Why the older line-by-line pattern pass it replaces was not safe: it matched `<<NAME` anywhere, so
# it dropped the lines the shell runs after an opener it should not have taken (inside a string,
# after a `#`, in arithmetic or `${…}`, in a zsh `$(cat <<'E')` whose body ends at the `)`, after a
# `$'…\'…'` string).
#
# Options (a hash, both off by default):
#   unquoted            a bare delimiter (`<<EOF`, `<<-EOF`) opens a body too. guard-local-only-
#                       staging.sh gives up on one; the lexical hooks drop it as they always did,
#                       because block-prompt-shapes.sh denies every unquoted heredoc anyway.
#   keep_continuations  leave backslash-newline in place instead of splicing it, as the lexical
#                       hooks splice it themselves later.
#
#   drop_bodies("git commit -F - <<'EOF'\nx\nEOF")   # → "git commit -F - <<'EOF'\n"
#   drop_bodies("cat <<'EOF'\nx")                    # → undef (the body never ends)
#
use strict;
use warnings;

use Exporter 'import';
our @EXPORT_OK = qw(drop_bodies);

# drop_bodies scans $text character by character in one of three states (shell, '…', "…") and
# returns it with heredoc bodies and their terminators removed (and continuations outside them
# spliced unless keep_continuations is set). It returns undef on any construct listed in the header.
#
#   drop_bodies("git commit -F - <<'EOF'\nx\nEOF")             # → "git commit -F - <<'EOF'\n"
#   drop_bodies("cat <<EOF\nx\nEOF")                           # → undef
#   drop_bodies("cat <<EOF\nx\nEOF", unquoted => 1)            # → "cat <<EOF\n"
sub drop_bodies {
  my ($text, %opt) = @_;
  my $len   = length $text;
  my $i     = 0;
  my $out   = q{};
  my $state = 'shell';
  # Delimiters opened on the current line, in order, as opener returned them.
  my @queue;

  # INVARIANT: keep the checks in this order. The continuation handling precedes the backslash-pair
  # copy (or a continued `git add` stays split), and the newline and `$\` refusals precede the state
  # branches.
  while ($i < $len) {
    my $c    = substr $text, $i, 1;
    my $next = substr $text, $i + 1, 1;

    # A continuation is handled in every state outside a body; inside '…' bash keeps it, but joining
    # two lines of a string only changes data.
    if ($c eq '\\' && $next eq "\n") {
      $out .= "\\\n" if $opt{keep_continuations};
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
      my $opener = opener($text, $i + 2, $opt{unquoted});
      return undef unless $opener;
      push @queue, $opener;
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

# opener parses the rest of a heredoc operator in $text, starting just after `<<` at $start. It
# returns {name, dash, end} for `-?` then blanks then '…' or "…" (non-empty, one line; "…" without
# \, $ or `, which would make bash read it differently) or, when $unquoted is true, a bare word, each
# ending at a word boundary (a blank, newline or operator: bash and zsh read a CR after `'EOF'` as
# part of the delimiter), and undef for anything else.
#
#   opener("<<-'EOF' x", 2, 0)   # → { name => 'EOF', dash => 1, end => 8 }
#   opener("<<EOF", 2, 0)        # → undef
#   opener("<<EOF", 2, 1)        # → { name => 'EOF', dash => 0, end => 5 }
sub opener {
  my ($text, $start, $unquoted) = @_;
  pos($text) = $start;
  my $boundary = qr/(?=[ \t\n;&|<>)]|\z)/;
  if ($text =~ /\G(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n\\\$`]+)")$boundary/gc) {
    return { name => $2 // $3, dash => $1 eq '-', end => pos $text };
  }
  pos($text) = $start;
  if ($unquoted && $text =~ /\G(-?)[ \t]*([A-Za-z_][A-Za-z0-9_]*)$boundary/gc) {
    return { name => $2, dash => $1 eq '-', end => pos $text };
  }
  return undef;
}

# skip_bodies consumes one body per queued delimiter, in order, starting at offset $i (the first
# body line), and returns the offset just past the last terminator line. A terminator is a line
# equal to the delimiter, after leading tabs are stripped for `<<-`. It returns undef when the
# input ends before every body has.
#
#   skip_bodies("a\nEOF\nls", 0, [{ name => 'EOF', dash => 0 }])   # → 6
sub skip_bodies {
  my ($text, $i, $queue) = @_;
  my $len = length $text;
  for my $delimiter (@$queue) {
    while (1) {
      return undef if $i >= $len;
      my $eol  = index $text, "\n", $i;
      my $line = $eol < 0 ? substr($text, $i) : substr($text, $i, $eol - $i);
      $i = $eol < 0 ? $len : $eol + 1;
      $line =~ s/\A\t+// if $delimiter->{dash};
      last if $line eq $delimiter->{name};
    }
  }
  return $i;
}

1;
