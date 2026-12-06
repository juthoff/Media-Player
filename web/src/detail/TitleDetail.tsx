import "../ui/buttons.css";
import "./TitleDetail.css";

import type { components } from "@media-player/api-client";
import {
  type ReactElement,
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
} from "react";

import { ApiError } from "../api/client";
import { boundImageUrl, frameUrl } from "../library/cards";
import { useLibrary } from "../library/LibraryProvider";
import { pickAction } from "../library/pickAction";
import { type EpisodePick, primaryEpisode } from "../library/primaryEpisode";
import { resumePosition } from "../library/resumePosition";
import { type LoadedTitle, useTitle } from "../library/useTitle";
import { routeHash } from "../route";
import { countLabel, formatClock, formatRuntime } from "../ui/format";
import { FrameImage } from "../ui/FrameImage";
import { CloseIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";
import { LoadFailure } from "../ui/LoadFailure";
import { Notice } from "../ui/Notice";
import { DetailSkeleton } from "../ui/Skeleton";
import { useAfterFirstFrame } from "../ui/useAfterFirstFrame";
import { EpisodeList } from "./EpisodeList";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** What the detail's status says while the title loads. */
const LOADING_TEXT = "Loading…";

/** Props for {@link TitleDetail}. */
export interface TitleDetailProps {
  /** Whether `id` names a movie or a series. */
  type: "movie" | "series";
  /** The title's id, decoded. */
  id: string;
  /** Leaves the detail: back to the page it was opened over. */
  onClose: () => void;
}

/**
 * A title's More info view (ADR 0036, #1306): a modal dialog drawn over the
 * page it was opened from, at `#/title/{movie|series}/{id}`.
 *
 * It fetches the title (`getMovie` or `getSeries`, through `useTitle`) and shows its frame as a
 * backdrop, its name, facts, genres and description, and the button that
 * plays it: Play, or Resume with the position plus Start over for a title in
 * progress. A series adds a season picker and the selected season's episodes;
 * its button plays the episode `primaryEpisode` picks. While loading it shows
 * the detail's skeleton; a title not in the library, a failure (with Try
 * again) and an unpaired browser each get a notice.
 *
 * Accessibility: a `dialog` with `aria-modal`, named by the title once known.
 * Focus moves to Close on open and back to whatever had it on close; Escape
 * and a click on the dimmed page close it. Its siblings — in the app, the top
 * bar and the page — are made inert while it is open, and the document gets
 * `has-modal` so it does not scroll behind.
 *
 * @example
 * ```tsx
 * {route.page === "title" && (
 *   <TitleDetail type={route.type} id={route.id} onClose={closeDetail} />
 * )}
 * ```
 */
export function TitleDetail({
  type,
  id,
  onClose,
}: TitleDetailProps): ReactElement {
  const { client } = useLibrary();
  const headingId = useId();
  const closeButton = useRef<HTMLButtonElement>(null);
  const overlay = useRef<HTMLDivElement>(null);
  const { state: current, retry } = useTitle(client, type, id);
  const announcing = useAfterFirstFrame();

  // While open, everything beside the dialog — the top bar and the page — is
  // inert, so Tab, clicks and assistive technology stay inside it. Focus moves
  // in before paint, and on close goes back to the opener (the card). One
  // effect does both, in this order on the way out: a browser refuses focus
  // inside an inert subtree, so inert must be lifted before focus returns.
  useLayoutEffect(() => {
    const opener = document.activeElement;
    const root = overlay.current;
    // Only siblings this dialog made inert are released again.
    const madeInert = Array.from(root?.parentElement?.children ?? []).filter(
      (sibling) => sibling !== root && !sibling.hasAttribute("inert"),
    );
    // An attribute, since React 18 does not know `inert` as a prop.
    for (const sibling of madeInert) {
      sibling.setAttribute("inert", "");
    }
    closeButton.current?.focus();
    return () => {
      for (const sibling of madeInert) {
        sibling.removeAttribute("inert");
      }
      if (opener instanceof HTMLElement && opener.isConnected) {
        opener.focus();
      }
    };
  }, []);

  useEffect(() => {
    /**
     * Closes on Escape. A held key's auto-repeats are ignored: each close may
     * be a `history.back()`, and a repeat landing before the `hashchange`
     * would step back a second entry, out of the app.
     *
     * @param event - Any keydown in the document.
     */
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape" && !event.repeat) {
        onClose();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  useEffect(() => {
    const root = document.documentElement;
    root.classList.add("has-modal");
    return () => root.classList.remove("has-modal");
  }, []);

  let name: { "aria-labelledby": string } | { "aria-label": string };
  let content: ReactNode;
  if (current.status === "loading") {
    name = { "aria-label": "Loading title" };
    content = <DetailSkeleton />;
  } else if (current.status === "error") {
    const { error } = current;
    if (error instanceof ApiError && error.status === 404) {
      name = { "aria-label": "Title not found" };
      content = (
        <Notice tone="info" title="This title is not in the library.">
          <p>It may have been removed or renamed since the last scan.</p>
        </Notice>
      );
    } else {
      name = { "aria-label": "Title details" };
      content = <LoadFailure error={error} what="title" onRetry={retry} />;
    }
  } else {
    name = { "aria-labelledby": headingId };
    content = <LoadedDetail title={current.title} headingId={headingId} />;
  }

  return (
    <div ref={overlay} className="detail">
      {/* The dimmed page: a click on it closes, like Escape. */}
      <div className="detail__scrim" aria-hidden="true" onClick={onClose} />
      <div className="detail__dialog" role="dialog" aria-modal="true" {...name}>
        <button
          ref={closeButton}
          type="button"
          className="round-button detail__close"
          aria-label="Close"
          onClick={onClose}
        >
          <CloseIcon />
        </button>
        {/* One status through loading, loaded and failure alike, empty
            first, so "Loading…" arrives as a change a screen reader
            announces (#1385), as library/LibraryGate's does (#1321). */}
        <p className="visually-hidden" role="status">
          {announcing && current.status === "loading" ? LOADING_TEXT : ""}
        </p>
        {content}
      </div>
    </div>
  );
}

/** Props for {@link LoadedDetail}. */
interface LoadedDetailProps {
  /** The fetched title. */
  title: LoadedTitle;
  /** The id the title's heading carries, which names the dialog. */
  headingId: string;
}

/**
 * The detail of a fetched title: the hero with its actions, the facts and
 * description, and for a series its episodes.
 *
 * @param props - The title and its heading's id.
 * @returns The detail's content.
 */
function LoadedDetail({ title, headingId }: LoadedDetailProps): ReactElement {
  const { client, state } = useLibrary();
  const continueWatching =
    state.status === "ready" ? state.data.continueWatching : [];
  const summary = title.type === "movie" ? title.movie : title.series;
  const imageUrl = frameUrl(summary.imageId, boundImageUrl(client));
  const pick =
    title.type === "series"
      ? primaryEpisode(title.series, continueWatching)
      : null;

  const facts: string[] = [];
  if (summary.year !== undefined && summary.year !== null) {
    facts.push(String(summary.year));
  }
  if (title.type === "movie") {
    const runtime = formatRuntime(
      title.movie.durationSeconds ?? title.movie.mediaInfo.durationSeconds,
    );
    if (runtime !== null) {
      facts.push(runtime);
    }
  } else {
    const { seasonCount, episodeCount } = title.series;
    facts.push(countLabel(seasonCount, "season", "seasons"));
    facts.push(countLabel(episodeCount, "episode", "episodes"));
  }
  const paragraphs = (summary.description ?? "")
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
  const genres = summary.genres ?? [];

  return (
    <>
      <div className="detail__hero">
        <div className="detail__backdrop">
          <FrameImage
            src={imageUrl}
            className="detail__backdrop-image"
            placeholderClassName="detail__backdrop-placeholder"
          />
        </div>
        <div className="detail__hero-content">
          <h2 id={headingId} className="detail__title">
            <IsolatedText text={summary.title} />
          </h2>
          <div className="detail__actions">
            {title.type === "movie" ? (
              <MovieActions movie={title.movie} />
            ) : pick === null ? (
              <p className="detail__no-episodes">No episodes yet.</p>
            ) : (
              <SeriesActions pick={pick} />
            )}
          </div>
        </div>
      </div>
      <div className="detail__body">
        <div className="detail__info">
          {facts.length > 0 && (
            <p className="detail__meta">
              {facts.map((fact) => (
                <span key={fact}>{fact}</span>
              ))}
            </p>
          )}
          {paragraphs.map((paragraph, index) => (
            // Paragraphs have no identity beyond their place.
            <p key={index} className="detail__paragraph" dir="auto">
              {paragraph}
            </p>
          ))}
        </div>
        {genres.length > 0 && (
          <div className="detail__aside">
            <span className="detail__aside-label">Genres</span>
            <ul className="detail__genres">
              {genres.map((genre, index) => (
                <li key={`${index}:${genre}`}>
                  <IsolatedText text={genre} />
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
      {title.type === "series" && (
        <EpisodeList
          series={title.series}
          initialSeasonId={pick?.season.id}
          continueWatching={continueWatching}
        />
      )}
    </>
  );
}

/** Props for {@link MovieActions}. */
interface MovieActionsProps {
  /** The movie, with its progress if any. */
  movie: Movie;
}

/**
 * A movie's buttons: Resume from its position and Start over when it is in
 * progress by the player's own rule (`resumePosition`), otherwise Play.
 *
 * @param props - The movie.
 * @returns The buttons.
 */
function MovieActions({ movie }: MovieActionsProps): ReactElement {
  const position = resumePosition(movie.progress);
  const item = { type: "movie", id: movie.id } as const;
  return position > 0 ? (
    <PlayActions
      href={routeHash({ page: "play", item, start: "resume" })}
      label={
        <>
          Resume{" "}
          <span className="detail__resume-at">
            from {formatClock(position)}
          </span>
        </>
      }
      startOverHref={routeHash({ page: "play", item, start: "begin" })}
    />
  ) : (
    <PlayActions
      href={routeHash({ page: "play", item })}
      label="Play"
      startOverHref={null}
    />
  );
}

/** Props for {@link SeriesActions}. */
interface SeriesActionsProps {
  /** The episode the series' button starts, from `primaryEpisode`. */
  pick: EpisodePick;
}

/**
 * A series' buttons, worded and routed by `pickAction` exactly as the home
 * billboard's (#1392): `Resume S2:E3` and Start over for a pick in progress,
 * otherwise `Play S1:E1`.
 *
 * @param props - The pick.
 * @returns The buttons.
 */
function SeriesActions({ pick }: SeriesActionsProps): ReactElement {
  const { href, label, startOverHref } = pickAction(pick);
  return (
    <PlayActions href={href} label={label} startOverHref={startOverHref} />
  );
}

/** Props for {@link PlayActions}. */
interface PlayActionsProps {
  /** The primary button's route. */
  href: string;
  /** The primary button's text, which is also its accessible name. */
  label: ReactNode;
  /** The Start over route beside a Resume; null for a plain Play. */
  startOverHref: string | null;
}

/**
 * The primary button, Play or Resume, and Start over beside a Resume.
 *
 * @param props - The routes and the primary button's text.
 * @returns The buttons.
 */
function PlayActions({
  href,
  label,
  startOverHref,
}: PlayActionsProps): ReactElement {
  return (
    <>
      <a className="button button--primary" href={href}>
        <PlayIcon />
        {label}
      </a>
      {startOverHref !== null && (
        <a className="button button--secondary" href={startOverHref}>
          Start over
        </a>
      )}
    </>
  );
}
