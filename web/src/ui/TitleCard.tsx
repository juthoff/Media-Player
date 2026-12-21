import "./buttons.css";
import "./TitleCard.css";

import type { ReactElement } from "react";

import { openInFullscreen } from "../openInFullscreen";
import {
  formatRuntime,
  initials,
  placeholderVariant,
  watchedPercent,
} from "./format";
import { FrameImage } from "./FrameImage";
import { GenreList, MAX_GENRES } from "./GenreList";
import { InfoIcon, PlayIcon } from "./icons";
import { IsolatedText } from "./IsolatedText";

/**
 * A card's shape: the landscape 16:9 card of a title in progress, or the
 * portrait 2:3 cover every library title has in a row or grid (ADR 0047).
 */
export type CardShape = "landscape" | "portrait";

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
  /** The card's shape; landscape unless said otherwise. */
  shape?: CardShape | undefined;
  /**
   * Which part of the picture stays in view where the frame crops it: `top`
   * for a portrait poster in a landscape card, whose upper part says more
   * than its middle. Without it, the centre.
   */
  imageAnchor?: "top" | undefined;
}

/**
 * One title as a landscape 16:9 card (ADR 0036): the frame a scan cached, the
 * title drawn as text over a gradient, an optional episode label and progress
 * bar. A title with no frame, or one that fails to load, gets a generated
 * placeholder with its initials instead of a broken image. With
 * `shape="portrait"` the frame is 2:3 instead, for a title's poster shown
 * whole, or its frame cropped to fill (ADR 0047); nothing else about the
 * card changes.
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
 * progress bar is decorative too (`aria-hidden`): the link's name ends with
 * visually hidden text instead, such as `, 40% watched` (#1323), since a
 * `progressbar` inside a link would be a widget nested in a widget.
 *
 * @example
 * ```tsx
 * <TitleCard
 *   title={movie.title}
 *   href={routeHash({ page: "title", type: "movie", id: movie.id })}
 *   playHref={routeHash({ page: "play", item: { type: "movie", id: movie.id } })}
 *   imageUrl={frameUrl(movie.imageId, boundImageUrl(client))}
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
  shape = "landscape",
  imageAnchor,
}: TitleCardProps): ReactElement {
  const watched = watchedPercent(progress);
  const runtime = formatRuntime(durationSeconds);
  const hasYear = year !== undefined && year !== null;

  return (
    <article
      className={[
        "title-card",
        expanded && "title-card--expanded",
        edge !== undefined && `title-card--edge-${edge}`,
        shape === "portrait" && "title-card--portrait",
        imageAnchor !== undefined && `title-card--anchor-${imageAnchor}`,
      ]
        .filter(Boolean)
        .join(" ")}
    >
      <div className="title-card__body">
        {/* openInFullscreen acts only where the link leads to a play route,
            as a title in progress' frame does (#57). */}
        <a
          className="title-card__frame"
          href={href}
          tabIndex={tabIndex}
          onClick={openInFullscreen}
        >
          <FrameImage
            src={imageUrl}
            className="title-card__image"
            placeholderClassName={`title-card__placeholder title-card__placeholder--${placeholderVariant(placeholderSeed)}`}
            placeholderText={initials(title)}
            lazy
          />
          <span className="title-card__label">
            {episodeLabel !== undefined && (
              <span className="title-card__episode">{episodeLabel} </span>
            )}
            <span className="title-card__title">
              <IsolatedText text={title} />
            </span>
          </span>
          {watched !== null && (
            <>
              {/* The link's name carries the progress; the bar only draws it,
                  since no widget role belongs inside a link (#1323). */}
              <span className="visually-hidden">, {watched}% watched</span>
              <span className="title-card__progress" aria-hidden="true">
                <span
                  className="title-card__progress-fill"
                  // A width, not a colour: the CSSOM style prop the CSP admits.
                  style={{ width: `${watched}%` }}
                />
              </span>
            </>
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
              onClick={openInFullscreen}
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
          <GenreList
            genres={genres}
            max={MAX_GENRES}
            className="title-card__genres"
          />
        </div>
      </div>
    </article>
  );
}
