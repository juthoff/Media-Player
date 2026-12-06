import "../ui/buttons.css";
import "./Billboard.css";

import { type ReactElement, useId } from "react";

import type { ApiClient } from "../api/client";
import type { LibraryTitle } from "../library/buildRows";
import { boundImageUrl, frameUrl } from "../library/cards";
import { primaryEpisode } from "../library/primaryEpisode";
import { type LoadedTitle, useTitle } from "../library/useTitle";
import { routeHash } from "../route";
import { countLabel, formatRuntime } from "../ui/format";
import { FrameImage } from "../ui/FrameImage";
import { InfoIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";

/** How many genres the billboard lists, at most. */
const MAX_GENRES = 3;

/** What the billboard learnt from the title's detail. */
interface Detail {
  /** The description, when the title has one. */
  description: string | undefined;
  /** For a series, the episode Play starts; undefined for a movie or an empty series. */
  episodeId: string | undefined;
}

/**
 * What the billboard draws from a fetched title: its description and, for a
 * series, the episode Play starts.
 *
 * @param loaded - The title's detail.
 * @returns The description and episode.
 */
function detailOf(loaded: LoadedTitle): Detail {
  return loaded.type === "movie"
    ? {
        description: loaded.movie.description ?? undefined,
        episodeId: undefined,
      }
    : {
        description: loaded.series.description ?? undefined,
        // With no progress given, the first regular episode, else the first at all.
        episodeId: primaryEpisode(loaded.series, [])?.episode.id,
      };
}

/** Props for {@link Billboard}. */
export interface BillboardProps {
  /** The featured title, from `pickBillboard`. */
  title: LibraryTitle;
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
 * until the detail names its first episode, then plays that.
 *
 * Accessibility: a region named by its level-2 heading, the title. The frame
 * is decorative (`alt=""`); Play and More info are links named by their text.
 *
 * @example
 * ```tsx
 * <Billboard title={pickBillboard(libraryTitles(data), seed)} client={client} />
 * ```
 */
export function Billboard({ title, client }: BillboardProps): ReactElement {
  const headingId = useId();
  const { summary } = title;
  // Loading or failed is simply no detail: a description is a nicety, and
  // without it the billboard still works.
  const { state } = useTitle(client, title.type, summary.id);
  const current = state.status === "ready" ? detailOf(state.title) : null;
  const titleRoute = routeHash({
    page: "title",
    type: title.type,
    id: summary.id,
  });
  const playRoute =
    title.type === "movie"
      ? routeHash({ page: "play", item: { type: "movie", id: summary.id } })
      : current?.episodeId === undefined
        ? titleRoute
        : routeHash({
            page: "play",
            item: { type: "episode", id: current.episodeId },
          });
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
          <a className="button button--primary" href={playRoute}>
            <PlayIcon />
            Play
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
