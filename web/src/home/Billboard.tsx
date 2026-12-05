import "../ui/buttons.css";
import "./Billboard.css";

import type { components } from "@media-player/api-client";
import { type ReactElement, useEffect, useId, useState } from "react";

import type { ApiClient } from "../api/client";
import type { LibraryTitle } from "../library/buildRows";
import { frameUrl } from "../library/cards";
import { routeHash } from "../route";
import { formatRuntime } from "../ui/format";
import { InfoIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";

/** A series as `getSeries` answers it, seasons and episodes in order. */
type Series = components["schemas"]["Series"];

/** How many genres the billboard lists, at most. */
const MAX_GENRES = 3;

/** What the billboard learnt from the title's detail. */
interface Detail {
  /** `type/id` of the title it belongs to, so a new title never shows an old one's. */
  key: string;
  /** The description, when the title has one. */
  description: string | undefined;
  /** For a series, the episode Play starts; undefined for a movie or an empty series. */
  episodeId: string | undefined;
}

/**
 * The episode a series' Play starts on the billboard: the first episode of
 * the first numbered season that has one, so a specials season (0) is not
 * what a newcomer starts with; failing that, the first episode at all.
 *
 * @param series - The series with its seasons, in order.
 * @returns The episode's id, or undefined when the series has none.
 */
function firstEpisodeId(series: Series): string | undefined {
  const regular = series.seasons.find(
    (season) => season.number >= 1 && season.episodes.length > 0,
  );
  const season =
    regular ?? series.seasons.find((each) => each.episodes.length > 0);
  return season?.episodes[0]?.id;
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
 * detail once (`getMovie` or `getSeries`); until it answers, or if it fails,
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
  const key = `${title.type}/${summary.id}`;
  const [detail, setDetail] = useState<Detail | null>(null);
  // The URLs that failed and that loaded, not flags, so a new frame starts over.
  const [failedImage, setFailedImage] = useState<string | null>(null);
  const [loadedImage, setLoadedImage] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const request =
      title.type === "movie"
        ? client.getMovie(summary.id, signal).then((movie) => ({
            description: movie.description ?? undefined,
            episodeId: undefined,
          }))
        : client.getSeries(summary.id, signal).then((series) => ({
            description: series.description ?? undefined,
            episodeId: firstEpisodeId(series),
          }));
    request.then(
      (found) => {
        if (!signal.aborted) {
          setDetail({ key, ...found });
        }
      },
      () => {
        // A description is a nicety: without it the billboard still works.
      },
    );
    return () => controller.abort();
  }, [client, title.type, summary.id, key]);

  const current = detail?.key === key ? detail : null;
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
  const imageUrl = frameUrl(summary.imageId, (id) => client.imageUrl(id));
  const showImage = imageUrl !== undefined && imageUrl !== failedImage;
  const runtime =
    title.type === "movie"
      ? formatRuntime(title.summary.durationSeconds)
      : null;
  const seasons =
    title.type === "series"
      ? `${title.summary.seasonCount} ${title.summary.seasonCount === 1 ? "season" : "seasons"}`
      : null;
  const genres = (summary.genres ?? []).slice(0, MAX_GENRES);
  const hasYear = summary.year !== undefined && summary.year !== null;

  return (
    <section className="billboard" aria-labelledby={headingId}>
      <div className="billboard__backdrop">
        {showImage ? (
          <img
            className={
              imageUrl === loadedImage
                ? "billboard__image billboard__image--loaded"
                : "billboard__image"
            }
            src={imageUrl}
            alt=""
            decoding="async"
            onLoad={() => setLoadedImage(imageUrl)}
            onError={() => setFailedImage(imageUrl)}
          />
        ) : (
          <div className="billboard__placeholder" aria-hidden="true" />
        )}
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
