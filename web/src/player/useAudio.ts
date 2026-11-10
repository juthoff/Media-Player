import { useCallback, useState } from "react";

import { type AudioTrack, initialAudio } from "./audioChoice";
import { readAudioPreference, writeAudioPreference } from "./audioPreference";
import { isNonEmpty } from "./languageMatch";

/** What {@link useAudio} returns. */
export interface AudioSelection {
  /** The chosen track's position in `tracks`, or null when no track plays. */
  selected: number | null;
  /**
   * Chooses a track by position and remembers its language for the next
   * title. A track without a language is chosen but not remembered.
   */
  select: (position: number) => void;
}

/**
 * Chooses a title's audio track and remembers the viewer's choice for the
 * next title. Switching the browser's track is the `Player`'s job; this hook
 * only decides which.
 *
 * The first choice for each `tracks` array follows {@link initialAudio}; keep
 * the array's identity stable for the same title (as `usePlayback` does across
 * a renewal), or the choice restarts. Needs no provider. The preference is
 * read during the render that first sees a `tracks` array and written by
 * `select`; storage that refuses access means no preference, never a throw.
 * `select` changes identity only when `tracks` does.
 *
 * @param tracks - The title's `mediaInfo.audioTracks`.
 * @returns The choice and its setter.
 *
 * @example
 * ```tsx
 * const { selected, select } = useAudio(tracks);
 * return <Player title={title} streamUrl={url} audio={{ tracks, selected, onSelect: select }} />;
 * ```
 */
export function useAudio(tracks: readonly AudioTrack[]): AudioSelection {
  const [choice, setChoice] = useState(() => ({
    tracks,
    selected: initialAudio(tracks, readAudioPreference()),
  }));

  // A new title's tracks restart the choice during render, React's documented
  // alternative to an effect, as useSubtitle does.
  let current = choice;
  if (choice.tracks !== tracks) {
    current = {
      tracks,
      selected: initialAudio(tracks, readAudioPreference()),
    };
    setChoice(current);
  }

  /**
   * Chooses a track and remembers its language for the next title.
   *
   * @param position - A position in `tracks`.
   */
  const select = useCallback(
    (position: number): void => {
      setChoice({ tracks, selected: position });
      const language = tracks[position]?.language;
      if (isNonEmpty(language)) {
        writeAudioPreference(language);
      }
    },
    [tracks],
  );

  return { selected: current.selected, select };
}
