import type { components } from "@media-player/api-client";

import { nextEpisode } from "./episodeChain";
import { parseInstant } from "./parseInstant";
import { resumePosition } from "./resumePosition";
import { orderedSeasons } from "./seasonOrder";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];
/** One episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];
/** A viewer's position in an episode, as `getSeries` carries it on each one. */
type Progress = components["schemas"]["Progress"];

/** The episode a series' primary button plays, where it sits, and how far it got. */
export interface EpisodePick {
  /** The episode. */
  episode: EpisodeSummary;
  /** The season it belongs to. */
  season: Season;
  /**
   * Where it was left off when it is in progress: its continue-watching
   * entry, or else its own `progress`; null otherwise.
   */
  progress: ContinueWatchingItem | Progress | null;
}

/** An episode with a position, and when that position was written. */
interface Played {
  /** The episode and its season. */
  found: { episode: EpisodeSummary; season: Season };
  /** The position: a continue-watching entry or the episode's own progress. */
  record: ContinueWatchingItem | Progress;
  /**
   * When the position was written: its `updatedAt` through `parseInstant`, so
   * epoch milliseconds, or -Infinity (the oldest) if unreadable.
   */
  at: number;
}

/**
 * The most recently written of `played`; on a tie, the first listed.
 *
 * @param played - The candidates.
 * @returns The newest, or undefined for none.
 */
function newest(played: readonly Played[]): Played | undefined {
  let best: Played | undefined;
  for (const each of played) {
    if (best === undefined || each.at > best.at) {
      best = each;
    }
  }
  return best;
}

/**
 * Picks the episode a series' Play or Resume button starts (#1306, #1329):
 *
 * 1. the series' episode most recently played and not finished — listed in
 *    continue-watching, or carrying its own unfinished `progress` — at a
 *    position `resumePosition` would resume from (finite and past 0; #1394
 *    for its own progress, #1422 for a listed entry);
 *    the newest `updatedAt` wins, and the listing's order breaks a tie.
 *    Where an episode has both, the newer of the two records stands for it
 *    (#1432) — own progress finished since, or back at 0, leaves it out of
 *    this rule — and a tie keeps the entry. The rule yields to 2 when an
 *    episode was finished after that position was written and an episode
 *    follows it (#54): the series has moved on, as the continue-watching
 *    listing does (ADR 0041), so the row and this button agree;
 * 2. otherwise the episode after the one most recently finished (its
 *    `progress.completed`), by the `nextEpisode` rule of `episodeChain`, so it
 *    is the episode the player's Up next would have offered: the next by
 *    number, crossing into the next regular season, specials chaining only
 *    among themselves. Nothing comes after the last regular episode or the
 *    last special, and that falls through to 3;
 * 3. otherwise the first episode of the first numbered season (1 and up)
 *    that has one, so a specials season is not where a newcomer starts;
 * 4. otherwise the first episode of any season.
 *
 * In 2, episodes after it that were finished too (watched out of order) are
 * walked past along the same chain to the first unfinished one (#1386); when
 * every later one is finished, the pick is the one directly after, to be
 * played from the start. An episode picked by 2 that is in progress itself
 * carries that position, and is resumed.
 *
 * "First" is by number (`orderedSeasons`, the order `nextEpisode` follows
 * too), never the answer's own order; the returned season is that ordered
 * copy, with its episodes sorted.
 *
 * Pure: the same series and listing give the same pick.
 *
 * @param series - The series with its seasons and episodes, in any order,
 *   each episode carrying its `progress` where `getSeries` recorded one.
 * @param continueWatching - The titles in progress, most recent first.
 * @returns The pick, or null for a series with no episodes.
 *
 * @example
 * ```ts
 * const pick = primaryEpisode(series, data.continueWatching);
 * pick?.progress === null ? "Play" : "Resume";
 * ```
 */
export function primaryEpisode(
  series: Series,
  continueWatching: readonly ContinueWatchingItem[],
): EpisodePick | null {
  const seasons = orderedSeasons(series);
  const located = new Map<
    string,
    { episode: EpisodeSummary; season: Season }
  >();
  for (const season of seasons) {
    for (const episode of season.episodes) {
      located.set(episode.id, { episode, season });
    }
  }

  // Continue-watching first, so its entry is the one kept for an episode both
  // sources name, and its order breaks a tie. `taken` holds the episodes whose
  // entry was accepted. An entry is passed by, and the episode's own progress
  // judged below instead, when the player would start over from it (the server
  // lists a position of 0; #1422) or when the episode's own progress was
  // written after it: the newer record wins, so a pick agrees with the own
  // progress the player resumes from (#1432). A tie, or an own `updatedAt`
  // that cannot be read, keeps the entry.
  const watching: Played[] = [];
  const taken = new Set<string>();
  for (const item of continueWatching) {
    const found =
      item.itemType === "episode" ? located.get(item.itemId) : undefined;
    if (
      found === undefined ||
      taken.has(item.itemId) ||
      resumePosition(item) <= 0
    ) {
      continue;
    }
    const at = parseInstant(item.updatedAt);
    const own = found.episode.progress;
    if (own !== undefined && parseInstant(own.updatedAt) > at) {
      continue;
    }
    taken.add(item.itemId);
    watching.push({ found, record: item, at });
  }
  const finished: Played[] = [];
  for (const found of located.values()) {
    const own = found.episode.progress;
    if (own === undefined || taken.has(found.episode.id)) {
      continue;
    }
    const played = { found, record: own, at: parseInstant(own.updatedAt) };
    if (own.completed) {
      finished.push(played);
    } else if (resumePosition(own) > 0) {
      // The player's own resume rule (#1394), so a position it would start
      // over from (Infinity, negative) is never labelled Resume.
      watching.push(played);
    }
  }

  /**
   * The episode the player's Up next chain offers after `episodeId`, walked
   * past episodes already finished (#1386); when every later one is finished,
   * the one directly after, to be played from the start. Undefined when
   * nothing comes after.
   *
   * @param episodeId - The most recently finished episode.
   * @returns The episode and its season, or undefined.
   */
  const unfinishedAfter = (
    episodeId: string,
  ): { episode: EpisodeSummary; season: Season } | undefined => {
    const directly = nextEpisode(series, episodeId);
    const first = directly === null ? undefined : located.get(directly.id);
    let candidate = first;
    // Bounded by the episode count, so a chain that loops cannot hang.
    for (let step = 0; step < located.size && candidate !== undefined; step++) {
      if (candidate.episode.progress?.completed !== true) {
        return candidate;
      }
      const following = nextEpisode(series, candidate.episode.id);
      candidate = following === null ? undefined : located.get(following.id);
    }
    return first;
  };

  const resume = newest(watching);
  const last = newest(finished);
  const next =
    last === undefined ? undefined : unfinishedAfter(last.found.episode.id);
  // Rule 1 stands unless an episode was finished since and something follows
  // it: the series has then moved on, as the continue-watching listing does
  // (ADR 0041), and the row and this button offer the same episode.
  if (
    resume !== undefined &&
    (last === undefined || next === undefined || resume.at >= last.at)
  ) {
    return { ...resume.found, progress: resume.record };
  }
  if (next !== undefined) {
    // The episode moved on to may be in progress itself, older than the
    // finish; it is then resumed, not started over.
    const own = watching.find(
      (played) => played.found.episode.id === next.episode.id,
    );
    return { ...next, progress: own?.record ?? null };
  }

  const season =
    seasons.find((each) => each.number >= 1 && each.episodes.length > 0) ??
    seasons.find((each) => each.episodes.length > 0);
  const episode = season?.episodes[0];
  return season === undefined || episode === undefined
    ? null
    : { episode, season, progress: null };
}
