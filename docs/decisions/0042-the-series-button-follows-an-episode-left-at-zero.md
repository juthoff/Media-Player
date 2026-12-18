# 0042. Follow an episode left at 0 on the series' button, and accept one same-second tie

## Status

Accepted 2026-12-18, for [#77](https://github.com/juthoff/Media-Player/issues/77). Extends
[0041](0041-continue-watching-offers-a-series-once-and-moves-on.md), which stands: the listing
moves a series on, and the row and the series' primary button are meant to offer the same episode.

## Context

0041 made the Continue watching row and a series' primary button (the detail page's and the
billboard's) follow one rule, written twice: in SQL for the listing and in `primaryEpisode` for the
button. One case was left where they disagreed.

The server lists every position with `completed = 0`, one stored at exactly 0 included, and takes
the position written last among a series' episodes as where the series was left. `primaryEpisode`
passed a position of 0 by, on both of its sources, because `resumePosition` does not resume from 0
(#1422). So with episode 1 finished, episode 2 half watched before that, and episode 5 opened and
left at 0 afterwards, the row's card was episode 5 and the button resumed episode 2.

The web player does not write such a record: it records nothing before the first second of
playback. It reaches the index from another client, or from an older build.

A smaller disagreement sits beside it. `updated_at` is stored to the second. For two positions of
one series written in the same second, the server ranks the later episode first, whatever its
state; `primaryEpisode` lets an episode in progress win a tie against a finish.

## Decision

**The button follows the listing.** An episode whose own progress is unfinished is where the series
was left at any position, 0 included, exactly as the server ranks it. `primaryEpisode` picks it by
the same recency rule as any other episode in progress. Because the player starts over from such a
position, the pick carries no progress: the button reads Play, not Resume, and offers no Start
over. `resumePosition` is unchanged.

A continue-watching entry at 0 is still passed by, and the episode judged by its own progress
(#1422). The listing's entry for an episode it has moved on to stands at 0 by design (0041), and
the episode's own progress is the record the player seeks by.

**The same-second tie is accepted.** One shape disagrees: an earlier episode left unfinished and a
later one finished, both written within one second. The server moves on from the finished one; the
button resumes the unfinished one. Nothing is changed for it.

## Alternatives considered and rejected

- **The server does not list an unfinished position of 0**, nor count it as where a series was
  left. It keeps `primaryEpisode` as it was, and it was the option the issue leaned to. The
  maintainer chose the client side instead. It leaves the listing, its contract and its SQL as
  0041 accepted them, a movie opened and left at 0 stays in the row, and the change is confined to
  the one function that disagreed.
- **Break the tie the same way on both sides.** It needs either a completion term in the SQL's
  ordering or the server's episode-number tie-break in the client, for a case that takes two
  writes for different episodes of one series inside one second. A household has one viewer per
  screen, and a finish and a new start are seconds apart at the least.

## Consequences

- The row and the button agree on the issue's case, pinned on both sides: by a row of
  `TestContinueWatchingNextEpisode` for the listing and by `primaryEpisode.test.ts` for the button.
- A series whose latest record is an episode at 0 offers that episode from the start, rather than
  resuming an older one. A viewer who opened an episode by mistake gets it offered again.
- A position that is no usable number (Infinity, negative) is treated like 0. The server refuses
  to store one, so this only decides what a malformed answer does: it is offered from the start.
- The accepted tie can show a different episode on the card than on the button until either
  episode is played again.
