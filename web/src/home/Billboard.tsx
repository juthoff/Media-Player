import "../ui/buttons.css";
import "./Billboard.css";

import type { components } from "@media-player/api-client";
import { type ReactElement, useId } from "react";

import type { ApiClient } from "../api/client";
import type { LibraryTitle } from "../library/buildRows";
import { boundImageUrl, frameUrl } from "../library/cards";
import { movieAction } from "../library/movieAction";
import { pickAction } from "../library/pickAction";
import { type EpisodePick, primaryEpisode } from "../library/primaryEpisode";
import { type LoadedTitle, useTitle } from "../library/useTitle";
import { routeHash } from "../route";
import { countLabel, formatClock, formatRuntime } from "../ui/format";
import { FrameImage } from "../ui/FrameImage";
import { InfoIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";

/** How many genres the billboard lists, at most. */
const MAX_GENRES = 3;

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A title's playback position as the API answers it. */
type Progress = components["schemas"]["Progress"];

/** What the billboard learnt from the title's detail. */
interface Detail {
  /** The description, when the title has one. */
  description: string | undefined;
  /** For a series, the episode Play or Resume starts; null for a movie or an empty series. */
  pick: EpisodePick | null;
  /** For a movie, its progress as `getMovie` answered it, if any; undefined for a series. */
  progress: Progress | undefined;
}

/**
 * What the billboard draws from a fetched title: its description and what
 * its primary button goes by, a series' episode or a movie's progress.
 *
 * @param loaded - The title's detail.
 * @param continueWatching - The titles in progress, most recent first.
 * @returns The description and the episode or progress.
 */
function detailOf(
  loaded: LoadedTitle,
  continueWatching: readonly ContinueWatchingItem[],
): Detail {
  return loaded.type === "movie"
    ? {
        description: loaded.movie.description ?? undefined,
        pick: null,
        progress: loaded.movie.progress,
      }
    : {
        description: loaded.series.description ?? undefined,
        // The detail's own rule (#1328): the episode in progress, else the
        // one after the last finished, else the first regular episode.
        pick: primaryEpisode(loaded.series, continueWatching),
        progress: undefined,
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
 * The billboard's primary button, routed and worded as the detail's. A movie
 * goes by `movieAction` (#1398): `Resume from 31:20` once the detail says it
 * is in progress, else `Play` from the start, which is also what it says
 * until the detail answers. A series goes by the pick's `pickAction`
 * (#1392), with a plain `Play` to its detail until the detail names an
 * episode or when it has none.
 *
 * @param title - The featured title.
 * @param detail - What the title's detail said, once it answered.
 * @param titleRoute - The title's detail route.
 * @returns The button's route and text.
 */
function primaryAction(
  title: LibraryTitle,
  detail: Detail | null,
  titleRoute: string,
): PrimaryAction {
  if (title.type === "movie") {
    const { href, resumeAt } = movieAction({
      id: title.summary.id,
      progress: detail?.progress,
    });
    // The words are built here and in TitleDetail's MovieActions separately;
    // only Billboard.test.tsx holds the two to the same text (#1398).
    return {
      href,
      label: resumeAt > 0 ? `Resume from ${formatClock(resumeAt)}` : "Play",
    };
  }
  const pick = detail?.pick ?? null;
  if (pick === null) {
    return { href: titleRoute, label: "Play" };
  }
  return pickAction(pick);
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
 * where it stopped for an episode in progress, otherwise `Play S1:E1`. A
 * movie's Play becomes `Resume from 31:20` once the detail says it is in
 * progress, as the detail's own button reads (`movieAction`, #1398).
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
  const primary = primaryAction(title, current, titleRoute);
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
