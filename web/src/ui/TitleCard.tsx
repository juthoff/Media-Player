import "./buttons.css";
import "./TitleCard.css";

import { type ReactElement, useState } from "react";

import { formatRuntime, initials, placeholderVariant } from "./format";
import { InfoIcon, PlayIcon } from "./icons";
import { IsolatedText } from "./IsolatedText";

/** How many genres the expanded card lists, at most. */
const MAX_GENRES = 3;

/** Props for {@link TitleCard}. */
export interface TitleCardProps {
  /** The title; untrusted, rendered through {@link IsolatedText}. */
  title: string;
  /** Where the card itself leads: the title's detail, or the player for a title to resume. */
  href: string;
  /** Where the Play action leads. */
  playHref: string;
  /** Where the More info action leads; without it the card has no More info action. */
  infoHref?: string | undefined;
  /** The frame's URL from `ApiClient.imageUrl`; without it, a placeholder is drawn. */
  imageUrl?: string | undefined;
  /** Picks the placeholder's look, so a title keeps one: its id. */
  placeholderSeed: string;
  /** The release or first-broadcast year. */
  year?: number | null | undefined;
  /** The runtime, in seconds. */
  durationSeconds?: number | null | undefined;
  /** The genres; untrusted. The first three are shown. */
  genres?: readonly string[] | undefined;
  /** How much has been watched, as a fraction from 0 to 1; without it, no bar. */
  progress?: number | undefined;
  /** An episode's label, such as `S2:E4`, shown above the title. */
  episodeLabel?: string | undefined;
  /** Draws the card expanded whatever the pointer does, for the workshop. */
  expanded?: boolean | undefined;
  /** The tab index of the card's own link; a row keeps one card at 0 (roving tabindex). */
  tabIndex?: 0 | -1 | undefined;
  /** Which end of a row the card sits at, so it grows inward and is not clipped. */
  edge?: "start" | "end" | undefined;
}

/**
 * Clamps a watched fraction to a whole percentage.
 *
 * @param progress - The fraction watched.
 * @returns 0 to 100, or null when there is nothing to show.
 */
function percent(progress: number | undefined): number | null {
  if (progress === undefined || Number.isNaN(progress)) {
    return null;
  }
  return Math.round(Math.min(1, Math.max(0, progress)) * 100);
}

/**
 * One title as a landscape 16:9 card (ADR 0036): the frame a scan cached, the
 * title drawn as text over a gradient, an optional episode label and progress
 * bar. A title with no frame, or one that fails to load, gets a generated
 * placeholder with its initials instead of a broken image.
 *
 * Hovering (after a short delay, pointer devices only) or focusing the card
 * enlarges it in place and shows Play, More info, the year, the runtime and
 * up to three genres; under `prefers-reduced-motion` it does not grow, but
 * the details still show. A tap on touch follows the card's own link, which
 * leads to More info. Styling is `TitleCard.css`.
 *
 * Accessibility: the card's link is named by its text (episode label and
 * title). Play and More info are links named after the title and kept out of
 * the tab order (`tabindex="-1"`), so a row stays one tab stop; a keyboard
 * reaches Play through the detail. The frame is decorative (`alt=""`). The
 * progress bar is a `progressbar` named "Watched".
 *
 * @example
 * ```tsx
 * <TitleCard
 *   title={movie.title}
 *   href={routeHash({ page: "title", type: "movie", id: movie.id })}
 *   playHref={routeHash({ page: "play", item: { type: "movie", id: movie.id } })}
 *   imageUrl={movie.imageId && client.imageUrl(movie.imageId)}
 *   placeholderSeed={movie.id}
 * />
 * ```
 */
export function TitleCard({
  title,
  href,
  playHref,
  infoHref,
  imageUrl,
  placeholderSeed,
  year,
  durationSeconds,
  genres,
  progress,
  episodeLabel,
  expanded = false,
  tabIndex = 0,
  edge,
}: TitleCardProps): ReactElement {
  // The URL that failed, not a flag, so a card handed a new URL tries it.
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  // Likewise the URL that loaded, so a new frame fades in afresh.
  const [loadedUrl, setLoadedUrl] = useState<string | null>(null);
  const showImage = imageUrl !== undefined && imageUrl !== failedUrl;
  const watched = percent(progress);
  const runtime = formatRuntime(durationSeconds);
  const shownGenres = (genres ?? []).slice(0, MAX_GENRES);
  const hasYear = year !== undefined && year !== null;

  return (
    <article
      className={[
        "title-card",
        expanded && "title-card--expanded",
        edge !== undefined && `title-card--edge-${edge}`,
      ]
        .filter(Boolean)
        .join(" ")}
    >
      <div className="title-card__body">
        <a className="title-card__frame" href={href} tabIndex={tabIndex}>
          {showImage ? (
            <img
              className={
                imageUrl === loadedUrl
                  ? "title-card__image title-card__image--loaded"
                  : "title-card__image"
              }
              src={imageUrl}
              alt=""
              loading="lazy"
              decoding="async"
              onLoad={() => setLoadedUrl(imageUrl)}
              onError={() => setFailedUrl(imageUrl)}
            />
          ) : (
            <span
              className={`title-card__placeholder title-card__placeholder--${placeholderVariant(placeholderSeed)}`}
              aria-hidden="true"
            >
              {initials(title)}
            </span>
          )}
          <span className="title-card__label">
            {episodeLabel !== undefined && (
              <span className="title-card__episode">{episodeLabel} </span>
            )}
            <span className="title-card__title">
              <IsolatedText text={title} />
            </span>
          </span>
          {watched !== null && (
            <span
              className="title-card__progress"
              role="progressbar"
              aria-label="Watched"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={watched}
            >
              <span
                className="title-card__progress-fill"
                // A width, not a colour: the CSSOM style prop the CSP admits.
                style={{ width: `${watched}%` }}
              />
            </span>
          )}
        </a>
        <div className="title-card__details">
          {/* The frame's label fades out when the card expands; this repeats
              the title for sight only, since the link already names it. */}
          <p className="title-card__details-title" aria-hidden="true">
            {episodeLabel !== undefined && `${episodeLabel} `}
            <IsolatedText text={title} />
          </p>
          <div className="title-card__actions">
            <a
              className="round-button round-button--primary"
              href={playHref}
              tabIndex={-1}
              aria-label={`Play ${title}`}
            >
              <PlayIcon />
            </a>
            {infoHref !== undefined && (
              <a
                className="round-button"
                href={infoHref}
                tabIndex={-1}
                aria-label={`More info about ${title}`}
              >
                <InfoIcon />
              </a>
            )}
          </div>
          {(hasYear || runtime !== null) && (
            <p className="title-card__meta">
              {hasYear && <span>{year}</span>}
              {runtime !== null && <span>{runtime}</span>}
            </p>
          )}
          {shownGenres.length > 0 && (
            <ul className="title-card__genres">
              {shownGenres.map((genre, index) => (
                // Genres are unique within a title (ADR 0023), but the index
                // keeps the key unique even for an off-contract list.
                <li key={`${index}:${genre}`}>
                  <IsolatedText text={genre} />
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </article>
  );
}
