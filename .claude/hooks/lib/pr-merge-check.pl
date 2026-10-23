#!/usr/bin/env perl
#
# Used by guard-pr-merge.sh. Reads a shell command on stdin (heredoc bodies already removed by
# `strip-shell-text.pl --heredoc-only`) and prints one tab-separated line per merge it finds:
#
#   DENY  <reason>         a merge no human can confirm through the hook: `gh pr merge --auto/--admin`,
#                          or a merge through `gh api` (REST pulls/N/merge, the branch-merge endpoint
#                          repos/O/R/merges, the GraphQL mergePullRequest / enablePullRequestAutoMerge /
#                          mergeBranch mutations)
#   MERGE <pr> <repo>      a plain `gh pr merge`; the hook checks that PR's CI. `-` stands for "not
#                          given" (the current branch's PR, the current repo).
#
# The program is found through ShellSegments::program_index, so `env gh`, `command gh` and
# `GH_REPO=o/r gh` are seen as gh. Quoted words keep their content, so a query or path in quotes is
# still read, while a quoted "gh pr merge" in a commit message is a single argument and no command.
#
use strict;
use warnings;
use FindBin;
use lib $FindBin::Bin;
use ShellSegments qw(segments program_index);

my $text = do { local $/; <STDIN> };
$text = '' unless defined $text;

# gh flags that take the next word as their value; `--flag=value` needs no entry.
my %takes_value = map { $_ => 1 } qw(
  -R --repo --hostname
  -X --method -f --raw-field -F --field -H --header --input -q --jq -t --template --cache -p --preview
  -s --subject -b --body --body-file --match-head-commit -A --author-email
);

for my $seg (segments($text)) {
  my @w = @{ $seg->{words} };
  my $i = program_index(\@w, 0);
  next unless $i < @w;
  (my $prog = $w[$i]) =~ s{.*/}{};
  next unless $prog eq 'gh';

  my $repo = '-';
  for my $x (@w[0 .. $i - 1]) { $repo = $1 if $x =~ /^GH_REPO=(.+)$/ }

  my @args = @w[$i + 1 .. $#w];
  my @positional;
  my @flags;
  for (my $k = 0; $k < @args; $k++) {
    my $a = $args[$k];
    if ($a =~ /^-/) {
      push @flags, $a;
      if ($a =~ /^(-R|--repo)$/ && $k + 1 < @args) { $repo = $args[$k + 1] }
      if ($a =~ /^--repo=(.+)$/) { $repo = $1 }
      $k++ if $takes_value{$a};
      next;
    }
    push @positional, $a;
  }
  next unless @positional;

  if ($positional[0] eq 'api') {
    for my $a (@args) {
      next unless $a =~ m{pulls/[^/\s]+/merge\b|(?:^|/)merges(?:\?|$)|\b(?:mergePullRequest|enablePullRequestAutoMerge|mergeBranch)\b};
      print "DENY\tRefusing a merge through 'gh api': it bypasses the merge guard. Merge with 'gh pr merge <n>' once the checks are green, so a human confirms it; to read merge state use 'gh pr view <n> --json mergedAt,mergeable'.\n";
      exit 0;
    }
    next;
  }

  next unless @positional >= 2 && $positional[0] eq 'pr' && $positional[1] eq 'merge';
  for my $f (@flags) {
    next unless $f =~ /^(--auto|--admin)(=.*)?$/;
    print "DENY\tRefusing 'gh pr merge $1': no auto-merge and no admin bypass. Merge only after the checks are green, with a human confirming this specific merge.\n";
    exit 0;
  }
  my $pr = @positional >= 3 ? $positional[2] : '-';
  print "MERGE\t$pr\t$repo\n";
}
