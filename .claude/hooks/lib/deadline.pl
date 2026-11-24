#!/usr/bin/env perl
#
# Runs one PreToolUse hook under a deadline shorter than its settings.json timeout, so a hook that
# would run too long ends in a deny instead of being killed by Claude Code (#923).
#
# Why a trap alone cannot cover this, and how hooks reach this wrapper: lib/fail-closed.sh, which
# runs every hook again as a child of it. The wrapper finishes well inside the timeout either way:
#
#   - the hook exits 0 in time      → its stdout is forwarded unchanged and the wrapper exits 0
#   - the deadline passes           → the hook's whole process group (the hook and anything it
#                                      started, such as a hanging gh or sleep) is killed and a
#                                      PreToolUse deny is printed
#   - the hook exits non-zero or is killed by a signal, or the wrapper itself fails → deny
#
# Usage: deadline.pl <seconds> <hook path>   (seconds may be fractional)
#
# HOOK_DEADLINE_SECONDS, for the hook tests, replaces <seconds> only when it is not larger; a larger
# or malformed value is denied (#927). test/lint-deadlines.pl keeps <seconds> below the timeout.
#
# The hook runs with HOOK_DEADLINE_WRAPPER_PID set to this wrapper's pid, which lib/fail-closed.sh
# compares with its $PPID and, since the variable alone is not trusted (#929), with the parent's
# command line, so it does not wrap the hook a second time. It also sets HOOK_DEADLINE_WRAPPED, and refuses
# to run when that is already set, so a wrapped copy that fails the parent check is denied instead
# of wrapped again. Everything a hook starts inherits it too, so a hook that ran another
# fail-closed hook would see that one denied; none does. The hook inherits stdin (the hook input)
# and stderr; its stdout is buffered until it exits, so a hook cut off mid-write cannot leave half
# a decision behind.
#
use strict;
use warnings;
use POSIX ();
use Time::HiRes ();

my ($seconds, $hook) = @ARGV;
my $name = defined $hook ? ($hook =~ s{.*/}{}r) : 'a hook';

# Prints a PreToolUse deny naming the hook and why it is refused, then exits 0 so Claude Code
# reads it. Every way out of this wrapper that is not the hook's own exit-0 answer goes through it.
#
#   deny("did not finish within 4 s")   # → {"hookSpecificOutput":{…"deny"…}}
sub deny {
  my ($why) = @_;
  my $reason = "$name $why, so the call is refused rather than let through without its check.";
  $reason =~ s/(["\\])/\\$1/g;
  # ASCII only: a byte that is not valid UTF-8 would make the JSON unreadable, and a hook that
  # exits 0 with unreadable output passes the call.
  $reason =~ s/[^\x20-\x7e]/ /g;
  print STDOUT '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"'
    . $reason . '"}}';
  exit 0;
}

# True when the value is a decimal number of seconds, at least 1 ms. 0 is refused: alarm(0) cancels
# the alarm, so a zero deadline would mean no deadline at all. So is anything under a microsecond,
# which Time::HiRes truncates to 0 (0.0000001 cancels the alarm too); the floor is 1 ms for margin.
#
#   valid_seconds('0.5')   # → true;  valid_seconds('1e3'), valid_seconds('0'), valid_seconds('0.0000001')   # → false
sub valid_seconds {
  my ($value) = @_;
  # test/lint-deadlines.pl mirrors this pattern and floor ($SECONDS, 0.001); change both.
  return defined $value && $value =~ /\A[0-9]+(?:\.[0-9]+)?\z/ && $value >= 0.001;
}

eval {
  defined $hook or die "no hook given\n";
  # A wrapped copy whose parent check in lib/fail-closed.sh fails (ps showing the wrapper's argv in
  # some unexpected form) would start this wrapper again, and again: each level's deadline kills only
  # its own group, so the copies below it would nest on without end. Deny instead (#929).
  $ENV{HOOK_DEADLINE_WRAPPED}
    and die "is already running under lib/deadline.pl (HOOK_DEADLINE_WRAPPED is set), so it is not wrapped twice\n";
  valid_seconds($seconds) or die "bad deadline '$seconds'\n";
  # The tests' override may only lower the deadline: raising it could push it to the settings.json
  # timeout, where a kill passes the call (#927). A raise is denied rather than clamped, so a stray
  # export is noticed at once.
  my $override = $ENV{HOOK_DEADLINE_SECONDS} // '';
  if (length $override) {
    valid_seconds($override) or die "bad HOOK_DEADLINE_SECONDS '$override'\n";
    $override <= $seconds or die "HOOK_DEADLINE_SECONDS $override would raise its ${seconds} s deadline\n";
    $seconds = $override;
  }

  pipe(my $reader, my $writer) or die "pipe: $!\n";
  my $pid = fork;
  defined $pid or die "fork: $!\n";
  if ($pid == 0) {
    # Own process group, so the deadline can kill everything the hook started in one call.
    POSIX::setpgid(0, 0);
    close $reader;
    # _exit, never die: the child is still inside the enclosing eval, which would run the deny path here.
    open(STDOUT, '>&', $writer) or POSIX::_exit(127);
    $ENV{HOOK_DEADLINE_WRAPPER_PID} = getppid();
    $ENV{HOOK_DEADLINE_WRAPPED} = 1;
    exec {$hook} $hook or POSIX::_exit(127);
  }
  # Set the group from this side too: the alarm may fire before the child has run setpgid.
  POSIX::setpgid($pid, $pid);
  close $writer;

  my $out = '';
  my $finished = eval {
    local $SIG{ALRM} = sub { die "deadline\n" };
    Time::HiRes::alarm($seconds);
    local $/;
    $out = <$reader> // '';
    waitpid($pid, 0);
    Time::HiRes::alarm(0);
    1;
  };
  Time::HiRes::alarm(0);
  if (!$finished) {
    kill 'KILL', -$pid;
    # The pid as well: the group kill misses the hook if setpgid failed or the hook left the group.
    kill 'KILL', $pid;
    waitpid($pid, 0);
    deny("did not finish within its ${seconds} s deadline (the hook timeout would have let the call through)");
  }

  my $status = $?;
  deny('was killed by signal ' . ($status & 127)) if $status & 127;
  deny('exited ' . ($status >> 8)) if $status >> 8;
  print STDOUT $out;
  exit 0;
};
my $error = $@ || "unknown error\n";
chomp $error;
deny("could not be run under its deadline ($error)");
