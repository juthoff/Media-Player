import type { components } from "@media-player/api-client";
import { type ReactElement, useId, useState } from "react";

import type { ApiClient } from "../api/client";
import { frameUrl } from "../library/cards";
import { useLibrary } from "../library/LibraryProvider";
import { routeHash } from "../route";
import { formatRuntime } from "../ui/format";
import { IsolatedText } from "../ui/IsolatedText";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];
/** One episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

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
  /** The series, seasons and episodes in order. */
  series: Series;
  /** The season shown until the viewer picks one: the primary episode's. */
  initialSeasonId: string | undefined;
  /** The titles in progress, for each episode's progress bar. */
  continueWatching: readonly ContinueWatchingItem[];
}

/**
 * A series' episodes (#1306): a season picker, then the picked season's
 * episodes, each a link to play it with its frame, number (and absolute
 * number where the season has one), title, runtime, description and, when in
 * progress, how much is watched.
 *
 * The season shown follows `initialSeasonId` until the viewer picks one, so
 * a listing that arrives after the series still opens on the episode to
 * resume.
 *
 * @param props - The series, the initial season and what is in progress.
 * @returns The section.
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
  const seasonId = chosen ?? initialSeasonId ?? series.seasons[0]?.id;
  const season = series.seasons.find((each) => each.id === seasonId);
  // Also undefined for a series with no seasons.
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
          {series.seasons.map((each) => (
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
            progress={progressById.get(episode.id)}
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
  /** Its continue-watching entry, when it is in progress. */
  progress: ContinueWatchingItem | undefined;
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
  const imageUrl = frameUrl(episode.imageId, (id) => client.imageUrl(id));
  const [failedImage, setFailedImage] = useState<string | null>(null);
  const runtime = formatRuntime(episode.durationSeconds);
  const watched =
    progress !== undefined && progress.durationSeconds > 0
      ? Math.round(
          Math.min(1, progress.positionSeconds / progress.durationSeconds) *
            100,
        )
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
          {imageUrl !== undefined && imageUrl !== failedImage ? (
            <img
              src={imageUrl}
              alt=""
              loading="lazy"
              decoding="async"
              onError={() => setFailedImage(imageUrl)}
            />
          ) : (
            <span className="detail__episode-placeholder" aria-hidden="true" />
          )}
          {watched !== null && (
            <span
              className="detail__episode-progress"
              role="progressbar"
              aria-label="Watched"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={watched}
            >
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
