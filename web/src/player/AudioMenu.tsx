import { type ChangeEvent, type ReactElement, useId } from "react";

import { type AudioTrack, audioLabel, isPlayable } from "./audioChoice";
import { isNonEmpty } from "./languageMatch";

/** Props for {@link AudioMenu}. */
export interface AudioMenuProps {
  /** The title's `mediaInfo.audioTracks`, in the contract's order. */
  tracks: readonly AudioTrack[];
  /** The chosen track's position in `tracks`, or null when none plays. */
  selected: number | null;
  /** Receives the viewer's choice: a position in `tracks`. */
  onSelect: (position: number) => void;
  /**
   * Whether the browser can switch audio tracks, and its list lines up with
   * `tracks`. The `Player` decides once the media's metadata loads.
   */
  supported: boolean;
}

/**
 * The text of a track that cannot be chosen, saying why, since nothing the
 * file holds is dropped silently. The server's reason is appended verbatim as
 * text.
 *
 * @param track - A track whose `playable` is false.
 * @returns E.g. `German — unavailable: unsupported audio codec: dts`.
 */
function unavailableLabel(track: AudioTrack): string {
  const reason = track.playabilityReason;
  return isNonEmpty(reason)
    ? `${audioLabel(track)} — unavailable: ${reason}`
    : `${audioLabel(track)} — unavailable`;
}

/**
 * The audio-language menu: every audio track of the title, by position.
 * Stateless, so the workshop shows each state from fixture data; the choice
 * is `useAudio`'s and the switching is the `Player`'s.
 *
 * Renders nothing where the browser cannot switch tracks (`supported` false)
 * or the title has fewer than two: there is nothing to choose. A track the
 * browser cannot direct-play is a disabled option that says why.
 *
 * Accessibility: a native `<select>` with a visible `<label>`, so keyboard and
 * screen-reader operation are the browser's own.
 *
 * @example
 * ```tsx
 * <AudioMenu tracks={mediaInfo.audioTracks} selected={selected} onSelect={select} supported />
 * ```
 */
export function AudioMenu({
  tracks,
  selected,
  onSelect,
  supported,
}: AudioMenuProps): ReactElement | null {
  const id = useId();
  if (!supported || tracks.length < 2) {
    return null;
  }

  /**
   * Reports the chosen option as a position.
   *
   * @param event - The select's `change` event.
   */
  function handleChange(event: ChangeEvent<HTMLSelectElement>): void {
    onSelect(Number(event.currentTarget.value));
  }

  return (
    <p>
      <label htmlFor={id}>Audio</label>{" "}
      <select
        id={id}
        // No option has the value "", which keeps the select controlled. useAudio
        // returns null only when no track is playable; every option is then
        // disabled and the first one shows. Were one enabled, React would show it
        // instead, so a null `selected` must mean nothing playable.
        value={selected === null ? "" : String(selected)}
        onChange={handleChange}
      >
        {tracks.map((track, position) => {
          const playable = isPlayable(track);
          return (
            // Position is the identity: it is what lines up with the browser's list.
            <option
              key={position}
              value={String(position)}
              disabled={!playable}
            >
              {playable ? audioLabel(track) : unavailableLabel(track)}
            </option>
          );
        })}
      </select>
    </p>
  );
}
