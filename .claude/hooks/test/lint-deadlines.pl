#!/usr/bin/env perl
#
# Checks that every fail-closed PreToolUse hook in a settings file has a deadline below its timeout
# (#927). lib/fail-closed.sh runs such a hook under lib/deadline.pl, which denies at the deadline;
# if Claude Code's timeout comes first, it kills the hook and the call goes through unchecked.
#
# For each command hook under hooks.PreToolUse, `${CLAUDE_PROJECT_DIR}` is resolved to the
# repository root. A script that sources lib/fail-closed.sh has the deadline written as the source
# line's argument (`. "$(dirname "$0")/lib/fail-closed.sh" 25`), or 4 s without one. The hook is an
# offender when it has no timeout or a timeout that is not a number, when the argument is not a
# number of at least 0.001 s (the floor lib/deadline.pl enforces), when a code line names
# fail-closed.sh in any other form, or when the deadline is at or above the timeout. Hooks that do
# not name fail-closed.sh on a code line are not checked.
#
# Usage: lint-deadlines.pl <settings.json>
# Exit:  0 all clear · 1 one line per offender on stdout · other (die) the file could not be read
#
# run-cases.sh runs it against .claude/settings.json and against the fixtures that must fail.
#
use strict;
use warnings;
use Cwd ();
use File::Basename ();
use JSON::PP ();

# The deadline fail-closed.sh uses when a hook sources it without an argument.
my $DEFAULT_DEADLINE = 4;

# A plain decimal number of seconds, as lib/deadline.pl accepts it (no sign, no exponent).
my $SECONDS = qr/\A[0-9]+(?:\.[0-9]+)?\z/;

my ($settings_path) = @ARGV;
defined $settings_path or die "usage: lint-deadlines.pl <settings.json>\n";

# This script lives in .claude/hooks/test/, three levels below the repository root.
my $project_dir = $ENV{CLAUDE_PROJECT_DIR}
  // Cwd::abs_path(File::Basename::dirname(__FILE__) . '/../../..');

# Returns the whole content of a file, or dies naming it.
#
#   slurp('.claude/settings.json')   # → "{\n  \"permissions\": …"
sub slurp {
  my ($path) = @_;
  open(my $fh, '<', $path) or die "cannot read $path: $!\n";
  local $/;
  return scalar <$fh>;
}

# Returns the deadline a hook script runs under, or undef when it does not source fail-closed.sh.
# A source argument that is not a valid number, or a non-canonical line, is returned as is, so the
# caller reports it.
#
#   hook_deadline("…\n. \"\$(dirname \"\$0\")/lib/fail-closed.sh\" 25\n")   # → 25
#   hook_deadline("…\n. \"\$(dirname \"\$0\")/lib/fail-closed.sh\"\n")      # → 4
#   hook_deadline("…\n. \"\$(dirname \"\$0\")/lib/fail-closed.sh\" 25 # x\n") # → the line, reported
sub hook_deadline {
  my ($source) = @_;
  return $1 // $DEFAULT_DEADLINE
    if $source =~ m{^[ \t]*\.[ \t]+"\$\(dirname "\$0"\)/lib/fail-closed\.sh"(?:[ \t]+(\S+))?[ \t]*$}m;
  # Any other code line naming fail-closed.sh (a trailing comment, a second argument, another way
  # to source it) still runs under a deadline this lint cannot read, so it is reported, not skipped.
  # Only a line whose first non-blank is `#` counts as a comment: a `#` later on a code line (in a
  # string, say) must not hide the source behind it.
  return $1 if $source =~ m{^[ \t]*([^#\s].*lib/fail-closed\.sh.*)$}m;
  return undef;
}

my $settings = JSON::PP->new->decode(slurp($settings_path));
my @offenders;
for my $group (@{ $settings->{hooks}{PreToolUse} // [] }) {
  for my $hook (@{ $group->{hooks} // [] }) {
    next unless ($hook->{type} // '') eq 'command' && defined $hook->{command};
    # Assumes the command is a bare script path, as every settings.json hook is today; arguments or
    # an unbraced $CLAUDE_PROJECT_DIR make slurp die, so the lint fails loudly instead of skipping.
    (my $script = $hook->{command}) =~ s/\$\{CLAUDE_PROJECT_DIR\}/$project_dir/g;
    my $deadline = hook_deadline(slurp($script));
    next unless defined $deadline;

    my $name = File::Basename::basename($script);
    my $timeout = $hook->{timeout};
    if (!defined $timeout) {
      push @offenders, "$name: no timeout in settings, so its $deadline s deadline is unchecked";
    } elsif ($deadline !~ $SECONDS || $deadline < 0.001) {
      # The same floor lib/deadline.pl enforces: under a microsecond the alarm is cancelled.
      push @offenders, "$name: deadline '$deadline' on its fail-closed.sh source line is not a number of at least 0.001 s";
    } elsif ($timeout !~ $SECONDS) {
      push @offenders, "$name: timeout '$timeout' in settings is not a number";
    } elsif ($deadline >= $timeout) {
      push @offenders, "$name: deadline $deadline s is not below its $timeout s timeout";
    }
  }
}

print "$_\n" for @offenders;
exit(@offenders ? 1 : 0);
