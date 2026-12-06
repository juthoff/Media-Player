import "../ui/buttons.css";
import "./Billboard.css";

import type { components } from "@media-player/api-client";
import { type ReactElement, useId } from "react";

import type { ApiClient } from "../api/client";
import type { LibraryTitle } from "../library/buildRows";
import { boundImageUrl, frameUrl } from "../library/cards";
import { type EpisodePick, primaryEpisode } from "../library/primaryEpisode";
import { type LoadedTitle, useTitle } from "../library/useTitle";
import { routeHash } from "../route";
import { countLabel, episodeLabel, formatRuntime } from "../ui/format";
import { FrameImage } from "../ui/FrameImage";
import { InfoIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";

/** How many genres the billboard lists, at most. */
const MAX_GENRES = 3;

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** What the billboard learnt from the title's detail. */
interface Detail {
  /** The description, when the title has one. */
  description: string | undefined;
  /** For a series, the episode Play or Resume starts; null for a movie or an empty series. */
  pick: EpisodePick | null;
}

/**
 * What the billboard draws from a fetched title: its description and, for a
 * series, the episode its primary button starts.
 *
 * @param loaded - The title's detail.
 * @param continueWatching - The titles in progress, most recent first.
 * @returns The description and episode.
 */
function detailOf(
  loaded: LoadedTitle,
  continueWatching: readonly ContinueWatchingItem[],
): Detail {
  return loaded.type === "movie"
    ? { description: loaded.movie.description ?? undefined, pick: null }
    : {
        description: loaded.series.description ?? undefined,
        // The detail's own rule (#1328): the episode in progress, else the
        // one after the last finished, else the first regular episode.
        pick: primaryEpisode(loaded.series, continueWatching),
      };
}

/** The billboard's primary button: where it leads and what it says. */
interface PrimaryAction {
  /** The route it opens. */
  href: string;
  /** Its text, which is also its accessible name. */
  label: string;
}

/**
 * The billboard's primary button, worded as the detail's (`TitleDetail`):
 * a movie's `Play`; a series' `Resume S1:E3` (resuming) for an episode in
 * progress, `Play S1:E1` for any other pick, and a plain `Play` to its
 * detail until the detail names an episode or when it has none.
 *
 * @param title - The featured title.
 * @param pick - A series' episode from `primaryEpisode`, once known.
 * @param titleRoute - The title's detail route.
 * @returns The button's route and text.
 */
function primaryAction(
  title: LibraryTitle,
  pick: EpisodePick | null,
  titleRoute: string,
): PrimaryAction {
  if (title.type === "movie") {
    return {
      href: routeHash({
        page: "play",
        item: { type: "movie", id: title.summary.id },
      }),
      label: "Play",
    };
  }
  if (pick === null) {
    return { href: titleRoute, label: "Play" };
  }
  const item = { type: "episode", id: pick.episode.id } as const;
  const episode = episodeLabel(
    pick.episode.seasonNumber,
    pick.episode.episodeNumber,
  );
  return pick.progress === null
    ? { href: routeHash({ page: "play", item }), label: `Play ${episode}` }
    : {
        href: routeHash({ page: "play", item, start: "resume" }),
        label: `Resume ${episode}`,
      };
}

/** Props for {@link Billboard}. */
export interface BillboardProps {
  /** The featured title, from `pickBillboard`. */
  title: LibraryTitle;
  /**
   * The library's titles in progress, most recent first, so a series'
   * button resumes the episode the viewer left off in (#1328).
   */
  continueWatching: readonly ContinueWatchingItem[];
  /** The client its frame URL and its detail come from. */
  client: ApiClient;
}

/**
 * The home page's hero (ADR 0036, #1305): one featured title drawn large on
 * its own frame, faded into the page from the left and the bottom, with its
 * name, year, runtime, genres, a clamped description, and Play (the accent)
 * and More info.
 *
 * The listings carry no description, so the billboard fetches the title's
 * detail once (`getMovie` or `getSeries`, through `useTitle`); until it answers, or if it fails,
 * the billboard simply has no description. A series' Play opens its detail
 * until the detail answers, then picks its episode as the detail's own Play
 * does (`primaryEpisode` with `continueWatching`, #1328): `Resume S1:E3` from
 * where it stopped for an episode in progress, otherwise `Play S1:E1`.
 * Start over is left to the detail, which More info opens.
 *
 * Accessibility: a region named by its level-2 heading, the title. The frame
 * is decorative (`alt=""`); the primary button and More info are links named
 * by their text.
 *
 * @example
 * ```tsx
 * <Billboard
 *   title={pickBillboard(libraryTitles(data), seed)}
 *   continueWatching={data.continueWatching}
 *   client={client}
 * />
 * ```
 */
export function Billboard({
  title,
  continueWatching,
  client,
}: BillboardProps): ReactElement {
  const headingId = useId();
  const { summary } = title;
  // Loading or failed is simply no detail: a description is a nicety, and
  // without it the billboard still works.
  const { state } = useTitle(client, title.type, summary.id);
  const current =
    state.status === "ready" ? detailOf(state.title, continueWatching) : null;
  const titleRoute = routeHash({
    page: "title",
    type: title.type,
    id: summary.id,
  });
  const primary = primaryAction(title, current?.pick ?? null, titleRoute);
  const imageUrl = frameUrl(summary.imageId, boundImageUrl(client));
  const runtime =
    title.type === "movie"
      ? formatRuntime(title.summary.durationSeconds)
      : null;
  const seasons =
    title.type === "series"
      ? countLabel(title.summary.seasonCount, "season", "seasons")
      : null;
  const genres = (summary.genres ?? []).slice(0, MAX_GENRES);
  const hasYear = summary.year !== undefined && summary.year !== null;

  return (
    <section className="billboard" aria-labelledby={headingId}>
      <div className="billboard__backdrop">
        <FrameImage
          src={imageUrl}
          className="billboard__image"
          placeholderClassName="billboard__placeholder"
        />
      </div>
      <div className="billboard__content">
        <h2 id={headingId} className="billboard__title">
          <IsolatedText text={summary.title} />
        </h2>
        {(hasYear || runtime !== null || seasons !== null) && (
          <p className="billboard__meta">
            {hasYear && <span>{summary.year}</span>}
            {runtime !== null && <span>{runtime}</span>}
            {seasons !== null && <span>{seasons}</span>}
          </p>
        )}
        {genres.length > 0 && (
          <ul className="billboard__genres">
            {genres.map((genre, index) => (
              <li key={`${index}:${genre}`}>
                <IsolatedText text={genre} />
              </li>
            ))}
          </ul>
        )}
        {current?.description !== undefined && current.description !== "" && (
          <p className="billboard__description" dir="auto">
            {current.description}
          </p>
        )}
        <div className="billboard__actions">
          <a className="button button--primary" href={primary.href}>
            <PlayIcon />
            {primary.label}
          </a>
          <a className="button button--secondary" href={titleRoute}>
            <InfoIcon />
            More info
          </a>
        </div>
      </div>
    </section>
  );
}
