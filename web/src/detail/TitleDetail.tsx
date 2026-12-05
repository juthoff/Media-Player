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
  useState,
} from "react";

import { ApiError } from "../api/client";
import { frameUrl } from "../library/cards";
import { useLibrary } from "../library/LibraryProvider";
import { primaryEpisode } from "../library/primaryEpisode";
import { routeHash } from "../route";
import { episodeLabel, formatClock, formatRuntime } from "../ui/format";
import { CloseIcon, PlayIcon } from "../ui/icons";
import { IsolatedText } from "../ui/IsolatedText";
import { Notice } from "../ui/Notice";
import { DetailSkeleton } from "../ui/Skeleton";
import { EpisodeList } from "./EpisodeList";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];
/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** The title the detail fetched, tagged with what it is. */
type Loaded =
  { type: "movie"; movie: Movie } | { type: "series"; series: Series };

/** Where the detail's request is, for the title it was made for. */
type Fetch =
  | { key: string; status: "ready"; title: Loaded }
  | { key: string; status: "error"; error: unknown };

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
 * It fetches the title (`getMovie` or `getSeries`) and shows its frame as a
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
  const [attempt, setAttempt] = useState(0);
  const [fetched, setFetched] = useState<Fetch | null>(null);
  const key = `${type}/${id}/${attempt}`;

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const request: Promise<Loaded> =
      type === "movie"
        ? client.getMovie(id, signal).then((movie) => ({ type, movie }))
        : client.getSeries(id, signal).then((series) => ({ type, series }));
    request.then(
      (title) => {
        if (!signal.aborted) {
          setFetched({ key, status: "ready", title });
        }
      },
      (error: unknown) => {
        if (!signal.aborted) {
          setFetched({ key, status: "error", error });
        }
      },
    );
    return () => controller.abort();
  }, [client, type, id, key]);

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

  const current = fetched?.key === key ? fetched : null;
  let name: { "aria-labelledby": string } | { "aria-label": string };
  let content: ReactNode;
  if (current === null) {
    name = { "aria-label": "Loading title" };
    content = (
      <>
        <p className="visually-hidden" role="status">
          Loading…
        </p>
        <DetailSkeleton />
      </>
    );
  } else if (current.status === "error") {
    const { error } = current;
    if (error instanceof ApiError && error.status === 404) {
      name = { "aria-label": "Title not found" };
      content = (
        <Notice tone="info" title="This title is not in the library.">
          <p>It may have been removed or renamed since the last scan.</p>
        </Notice>
      );
    } else if (error instanceof ApiError && error.status === 401) {
      name = { "aria-label": "Title details" };
      content = (
        <Notice
          tone="error"
          title="This browser is not paired with the server yet."
        />
      );
    } else {
      name = { "aria-label": "Title details" };
      content = (
        <Notice
          tone="error"
          title="The title could not be loaded."
          action={{
            label: "Try again",
            onClick: () => setAttempt((previous) => previous + 1),
          }}
        >
          <p>Check that the server is running, then try again.</p>
        </Notice>
      );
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
        {content}
      </div>
    </div>
  );
}

/** Props for {@link LoadedDetail}. */
interface LoadedDetailProps {
  /** The fetched title. */
  title: Loaded;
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
  const imageUrl = frameUrl(summary.imageId, (imageId) =>
    client.imageUrl(imageId),
  );
  const [failedImage, setFailedImage] = useState<string | null>(null);
  const [loadedImage, setLoadedImage] = useState<string | null>(null);
  const showImage = imageUrl !== undefined && imageUrl !== failedImage;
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
    facts.push(`${seasonCount} ${seasonCount === 1 ? "season" : "seasons"}`);
    facts.push(
      `${episodeCount} ${episodeCount === 1 ? "episode" : "episodes"}`,
    );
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
          {showImage ? (
            <img
              className={
                imageUrl === loadedImage
                  ? "detail__backdrop-image detail__backdrop-image--loaded"
                  : "detail__backdrop-image"
              }
              src={imageUrl}
              alt=""
              decoding="async"
              onLoad={() => setLoadedImage(imageUrl)}
              onError={() => setFailedImage(imageUrl)}
            />
          ) : (
            <div className="detail__backdrop-placeholder" aria-hidden="true" />
          )}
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
              <PlayActions
                item={{ type: "episode", id: pick.episode.id }}
                label={episodeLabel(
                  pick.episode.seasonNumber,
                  pick.episode.episodeNumber,
                )}
                resumeAt={pick.progress?.positionSeconds ?? null}
              />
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
 * progress, otherwise Play.
 *
 * @param props - The movie.
 * @returns The buttons.
 */
function MovieActions({ movie }: MovieActionsProps): ReactElement {
  const { progress } = movie;
  const started =
    progress !== undefined &&
    !progress.completed &&
    progress.positionSeconds > 0;
  return (
    <PlayActions
      item={{ type: "movie", id: movie.id }}
      label={null}
      resumeAt={started ? progress.positionSeconds : null}
    />
  );
}

/** Props for {@link PlayActions}. */
interface PlayActionsProps {
  /** What the buttons play. */
  item: { type: "movie" | "episode"; id: string };
  /** An episode's `S2:E4`, named on the button; null for a movie. */
  label: string | null;
  /** Where it was left off, in seconds; null when it is not in progress. */
  resumeAt: number | null;
}

/**
 * The primary button, Play or Resume, and Start over beside a Resume.
 *
 * @param props - The item, its label and its position.
 * @returns The buttons.
 */
function PlayActions({
  item,
  label,
  resumeAt,
}: PlayActionsProps): ReactElement {
  if (resumeAt === null) {
    return (
      <a
        className="button button--primary"
        href={routeHash({ page: "play", item })}
      >
        <PlayIcon />
        {label === null ? "Play" : `Play ${label}`}
      </a>
    );
  }
  return (
    <>
      <a
        className="button button--primary"
        href={routeHash({ page: "play", item, start: "resume" })}
      >
        <PlayIcon />
        {label === null ? (
          <>
            Resume{" "}
            <span className="detail__resume-at">
              from {formatClock(resumeAt)}
            </span>
          </>
        ) : (
          `Resume ${label}`
        )}
      </a>
      <a
        className="button button--secondary"
        href={routeHash({ page: "play", item, start: "begin" })}
      >
        Start over
      </a>
    </>
  );
}
