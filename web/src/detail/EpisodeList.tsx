import type { components } from "@media-player/api-client";
import { type ReactElement, useId, useState } from "react";

import type { ApiClient } from "../api/client";
import { boundImageUrl, frameUrl } from "../library/cards";
import { useLibrary } from "../library/LibraryProvider";
import { orderedSeasons } from "../library/seasonOrder";
import { routeHash } from "../route";
import { formatRuntime, watchedPercent } from "../ui/format";
import { FrameImage } from "../ui/FrameImage";
import { IsolatedText } from "../ui/IsolatedText";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];
/** One episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];
/** An episode's own position, as `getSeries` carries it on each one. */
type Progress = components["schemas"]["Progress"];

/** U+2068 FIRST STRONG ISOLATE: opens an isolate in plain text, where no `<bdi>` can go. */
const FSI = "⁨";
/** U+2069 POP DIRECTIONAL ISOLATE: closes it. */
const PDI = "⁩";

/**
 * A season's name in the picker: `Season 2`, `Specials` for season 0, and
 * its title after a colon when it has one. An `<option>` holds plain text
 * only, so the untrusted title is isolated with FSI/PDI instead of a `<bdi>`,
 * and a right-to-left title cannot reorder the number before it.
 *
 * @param season - The season.
 * @returns The option's text.
 */
export function seasonName(season: Season): string {
  const base = season.number === 0 ? "Specials" : `Season ${season.number}`;
  const title = season.title?.trim();
  return title === undefined || title === ""
    ? base
    : `${base}: ${FSI}${title}${PDI}`;
}

/** Props for {@link EpisodeList}. */
export interface EpisodeListProps {
  /** The series, its seasons and episodes in any order. */
  series: Series;
  /** The season shown until the viewer picks one: the primary episode's. */
  initialSeasonId: string | undefined;
  /** The titles in progress, for each episode's progress bar. */
  continueWatching: readonly ContinueWatchingItem[];
}

/**
 * A series' episodes (#1306): a season picker, then the picked season's
 * episodes, each a link to play it with its frame, number (and absolute
 * number where the season has one), title, runtime, description and, when
 * started, how much is watched: a decorative bar on the frame, and the
 * percentage at the end of the link's name (`, 40% watched`, #1323). The
 * position is the episode's continue-watching entry, else its own `progress`
 * (#1329), so a finished episode, which continue-watching drops, shows a
 * full bar and `, 100% watched`.
 *
 * Seasons and episodes follow their numbers (`orderedSeasons`, #1340), not
 * the answer's order, and a season with no episodes is not offered (#1326);
 * a series with no episodes at all gets no section.
 *
 * The season shown follows `initialSeasonId` until the viewer picks one, so
 * a listing that arrives after the series still opens on the episode to
 * resume. Without one (or naming a season not offered) it opens on the first
 * regular season (number 1 and up), else the first offered — never on the
 * specials that sort first while a regular season has episodes.
 *
 * @param props - The series, the initial season and what is in progress.
 * @returns The section, or null when no season has an episode.
 *
 * @example
 * ```tsx
 * <EpisodeList series={series} initialSeasonId={pick?.season.id} continueWatching={items} />
 * ```
 */
export function EpisodeList({
  series,
  initialSeasonId,
  continueWatching,
}: EpisodeListProps): ReactElement | null {
  const { client } = useLibrary();
  const headingId = useId();
  const selectId = useId();
  const [chosen, setChosen] = useState<string | null>(null);
  // By number (#1340), and only seasons with episodes (#1326): an empty one
  // is not offered, so the picker never lands on an empty list.
  const offered = orderedSeasons(series).filter(
    (each) => each.episodes.length > 0,
  );
  /**
   * The offered season with this id.
   *
   * @param id - A season id, or nothing.
   * @returns The season, or undefined when none is offered under that id.
   */
  const offeredById = (id: string | null | undefined): Season | undefined =>
    offered.find((each) => each.id === id);
  // The viewer's pick, else the primary episode's season, else the first
  // regular season, so the specials that sort first are not where it opens.
  const season =
    offeredById(chosen) ??
    offeredById(initialSeasonId) ??
    offered.find((each) => each.number >= 1) ??
    offered[0];
  // Undefined when no season has an episode: no section at all, not a heading
  // and a picker over nothing.
  if (season === undefined) {
    return null;
  }
  const progressById = new Map(
    continueWatching
      .filter((item) => item.itemType === "episode")
      .map((item) => [item.itemId, item]),
  );

  return (
    <section className="detail__episodes" aria-labelledby={headingId}>
      <div className="detail__episodes-header">
        <h3 id={headingId} className="detail__episodes-title">
          Episodes
        </h3>
        {/* Beside the select, not around it, so the options are not part of its name. */}
        <label className="visually-hidden" htmlFor={selectId}>
          Season
        </label>
        <select
          id={selectId}
          className="detail__season-picker"
          value={season.id}
          onChange={(event) => setChosen(event.target.value)}
        >
          {offered.map((each) => (
            <option key={each.id} value={each.id}>
              {seasonName(each)}
            </option>
          ))}
        </select>
      </div>
      {season.description !== undefined &&
        season.description !== null &&
        season.description.trim() !== "" && (
          <p className="detail__season-description" dir="auto">
            {season.description}
          </p>
        )}
      <ol className="detail__episode-list" aria-labelledby={headingId}>
        {season.episodes.map((episode) => (
          <EpisodeItem
            key={episode.id}
            episode={episode}
            progress={progressById.get(episode.id) ?? episode.progress}
            client={client}
          />
        ))}
      </ol>
    </section>
  );
}

/** Props for {@link EpisodeItem}. */
interface EpisodeItemProps {
  /** The episode. */
  episode: EpisodeSummary;
  /**
   * Its continue-watching entry, else its own `progress` (finished or not,
   * #1329); undefined when it has neither.
   */
  progress: ContinueWatchingItem | Progress | undefined;
  /** The client its frame URL comes from. */
  client: ApiClient;
}

/**
 * One episode in the list: a link that plays it, then its description.
 *
 * @param props - The episode, its progress and the client.
 * @returns The list item.
 */
function EpisodeItem({
  episode,
  progress,
  client,
}: EpisodeItemProps): ReactElement {
  const imageUrl = frameUrl(episode.imageId, boundImageUrl(client));
  const runtime = formatRuntime(episode.durationSeconds);
  // A finished episode is all watched, wherever it stopped (the server calls
  // 95% finished); a zero duration has no fraction to show, rather than a
  // division by zero. Only the episode's own Progress has `completed`: a
  // continue-watching entry lists an unfinished title and carries none.
  const watched =
    progress === undefined
      ? null
      : "completed" in progress && progress.completed
        ? 100
        : progress.durationSeconds > 0
          ? watchedPercent(progress.positionSeconds / progress.durationSeconds)
          : null;
  const hasAbsolute =
    episode.absoluteNumber !== undefined && episode.absoluteNumber !== null;
  return (
    <li className="detail__episode">
      <a
        className="detail__episode-link"
        href={routeHash({
          page: "play",
          item: { type: "episode", id: episode.id },
        })}
      >
        <span className="detail__episode-number">
          E{episode.episodeNumber}
          {hasAbsolute && (
            <span className="detail__absolute">#{episode.absoluteNumber}</span>
          )}
        </span>
        <span className="detail__episode-frame">
          <FrameImage
            src={imageUrl}
            className="detail__episode-image"
            placeholderClassName="detail__episode-placeholder"
            lazy
          />
          {watched !== null && (
            // Drawn only: the link's name carries the progress (#1323).
            <span className="detail__episode-progress" aria-hidden="true">
              <span
                className="detail__episode-progress-fill"
                // A width, not a colour: the CSSOM style prop the CSP admits.
                style={{ width: `${watched}%` }}
              />
            </span>
          )}
        </span>
        <span className="detail__episode-heading">
          <span className="detail__episode-title">
            <IsolatedText text={episode.title} />
          </span>
          {runtime !== null && (
            <span className="detail__episode-runtime">{runtime}</span>
          )}
          {/* Last in the link's name, so it reads "E3 Title 50 min, 40%
              watched"; no progressbar role belongs inside a link (#1323). */}
          {watched !== null && (
            <span className="visually-hidden">, {watched}% watched</span>
          )}
        </span>
      </a>
      {episode.description !== undefined &&
        episode.description !== null &&
        episode.description !== "" && (
          <p className="detail__episode-description" dir="auto">
            {episode.description}
          </p>
        )}
    </li>
  );
}
