import { useCallback, useEffect, useState } from "react";

import type { ApiClient } from "../api/client";
import { isNonEmpty } from "./languageMatch";
import {
  initialSubtitle,
  isSelectable,
  SUBTITLES_OFF,
  type SubtitleTrack,
} from "./subtitleChoice";
import {
  readSubtitlePreference,
  writeSubtitlePreference,
} from "./subtitlePreference";

/** The media type the Blob is labelled with, so the `<track>` parses it as WebVTT. */
const VTT_TYPE = "text/vtt";

/** What {@link useSubtitle} returns. */
export interface SubtitleSelection {
  /** The chosen track's position in `tracks`, or null for off. */
  selected: number | null;
  /**
   * Chooses a track by position, or null for off, and remembers the choice as
   * the track's language or `"off"`. A track without a language is chosen but
   * not remembered.
   */
  select: (position: number | null) => void;
  /** The Blob URL of the chosen track's WebVTT, or null while none is loaded. */
  src: string | null;
  /** Whether fetching the chosen track failed. */
  failed: boolean;
}

/**
 * The outcome of one fetch, tagged with the choice it was made for, so a
 * render after a new choice never shows the previous choice's (revoked) URL.
 */
interface Loaded {
  /** The client the fetch went through; a new client's first render must not show it. */
  client: ApiClient;
  /** The position the fetch was made for. */
  selected: number;
  /** The id the fetch was made for. */
  id: string;
  /** The Blob URL, or null when the fetch failed. */
  src: string | null;
  /** Whether the fetch failed. */
  failed: boolean;
}

/**
 * Chooses a title's subtitle, remembers the viewer's choice for the next
 * title, and loads the chosen WebVTT as a Blob URL for a `<track>`.
 *
 * The file is fetched through `client.getSubtitle` with the device token,
 * because a `<track src>` cannot send it (ADR 0025). The Blob URL lives as
 * long as its choice: a new choice, a new title or unmounting revokes it and
 * aborts a fetch still on its way, whose late answer is then dropped.
 *
 * The first choice for each `tracks` array follows {@link initialSubtitle};
 * keep the array's identity stable for the same title (as `usePlayback` does
 * across a renewal), or the choice restarts. `select` remembers the chosen
 * track's language, or `"off"`; a track without a language leaves the
 * remembered choice alone.
 *
 * Needs no provider. The preference is read from `localStorage` during the
 * render that first sees a `tracks` array, and written by `select`. Storage
 * that refuses access means no preference, never a throw. `select` changes
 * identity only when `tracks` does. `src` changes when the chosen file
 * finishes loading, and goes back to null at once on a new choice.
 *
 * @param client - The API client.
 * @param tracks - The title's `mediaInfo.subtitleTracks`.
 * @returns The choice, its setter, and the loaded file.
 *
 * @example
 * ```tsx
 * const { selected, select, src, failed } = useSubtitle(client, tracks);
 * return (
 *   <Player
 *     title={title}
 *     streamUrl={url}
 *     subtitles={{ tracks, selected, onSelect: select, src, failed }}
 *   />
 * );
 * ```
 */
export function useSubtitle(
  client: ApiClient,
  tracks: readonly SubtitleTrack[],
): SubtitleSelection {
  const [choice, setChoice] = useState(() => ({
    tracks,
    selected: initialSubtitle(tracks, readSubtitlePreference()),
  }));
  const [loaded, setLoaded] = useState<Loaded | null>(null);

  // A new title's tracks restart the choice during render, React's documented
  // alternative to an effect, so the old title's track is never fetched again.
  let current = choice;
  if (choice.tracks !== tracks) {
    current = {
      tracks,
      selected: initialSubtitle(tracks, readSubtitlePreference()),
    };
    setChoice(current);
  }
  const { selected } = current;
  const track = selected === null ? undefined : tracks[selected];
  const id = track !== undefined && isSelectable(track) ? track.id : null;

  useEffect(() => {
    if (selected === null || id === null) {
      return undefined;
    }
    const controller = new AbortController();
    let url: string | null = null;
    client.getSubtitle(id, controller.signal).then(
      (text) => {
        if (!controller.signal.aborted) {
          url = URL.createObjectURL(new Blob([text], { type: VTT_TYPE }));
          setLoaded({ client, selected, id, src: url, failed: false });
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setLoaded({ client, selected, id, src: null, failed: true });
        }
      },
    );
    return () => {
      controller.abort();
      if (url !== null) {
        URL.revokeObjectURL(url);
      }
      // Forget the outcome too, a failure as much as a revoked URL: re-choosing
      // this same track later would otherwise match its tag and show the dead
      // blob: URL or the old failure until the new fetch answers.
      setLoaded(null);
    };
    // `selected` is a dependency so choosing another track with the same id
    // (ids are content-addressed and may repeat) still re-runs cleanly.
  }, [client, id, selected]);

  /**
   * Chooses a track, or off, and remembers the choice for the next title.
   *
   * @param position - A position in `tracks`, or null for off.
   */
  const select = useCallback(
    (position: number | null): void => {
      setChoice({ tracks, selected: position });
      if (position === null) {
        writeSubtitlePreference(SUBTITLES_OFF);
        return;
      }
      const language = tracks[position]?.language;
      if (isNonEmpty(language)) {
        writeSubtitlePreference(language);
      }
    },
    [tracks],
  );

  // Only the outcome of the current choice counts; anything else is stale.
  const outcome =
    loaded !== null &&
    loaded.client === client &&
    loaded.selected === selected &&
    loaded.id === id
      ? loaded
      : null;
  return {
    selected,
    select,
    src: outcome?.src ?? null,
    failed: outcome?.failed ?? false,
  };
}
