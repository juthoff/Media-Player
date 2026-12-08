import { type ChangeEvent, type ReactElement, useId } from "react";

import { isNonEmpty } from "./languageMatch";
import {
  isSelectable,
  type SubtitleTrack,
  subtitleLabel,
} from "./subtitleChoice";

/** The `<option>` value of Off; a track's value is its position, so never empty. */
const OFF_VALUE = "";

/** Props for {@link SubtitleMenu}. */
export interface SubtitleMenuProps {
  /** The title's `mediaInfo.subtitleTracks`, in the contract's order. */
  tracks: readonly SubtitleTrack[];
  /** The chosen track's position in `tracks`, or null for Off. */
  selected: number | null;
  /** Receives the viewer's choice: a position in `tracks`, or null for Off. */
  onSelect: (position: number | null) => void;
}

/**
 * The text of a track that cannot be chosen, saying why, since nothing the
 * file holds is dropped silently. A track with an `unsupportedReason` will
 * never be shown, and the server's reason is appended verbatim as text. A
 * track without one is not converted yet, and a later scan may make it
 * selectable.
 *
 * @param track - A track without an `id`.
 * @returns E.g. `German — unavailable: unsupported subtitle codec: hdmv_pgs_subtitle`,
 *   or `Spanish — not available yet`.
 */
function unavailableLabel(track: SubtitleTrack): string {
  const reason = track.unsupportedReason;
  return isNonEmpty(reason)
    ? `${subtitleLabel(track)} — unavailable: ${reason}`
    : `${subtitleLabel(track)} — not available yet`;
}

/**
 * The subtitle menu: Off, then every track of the title. Stateless, so the
 * workshop shows each state from fixture data; the choice is `useSubtitle`'s.
 *
 * A track the server could not convert, or has not converted yet, is listed
 * as a disabled option that says why. Positions, not ids, identify tracks:
 * ids are content-addressed and two tracks may share one (the contract).
 *
 * Accessibility: a native `<select>` with a visible `<label>`, so keyboard and
 * screen-reader operation are the browser's own. Renders nothing for a title
 * without subtitle tracks.
 *
 * @example
 * ```tsx
 * <SubtitleMenu tracks={mediaInfo.subtitleTracks} selected={selected} onSelect={select} />
 * ```
 */
export function SubtitleMenu({
  tracks,
  selected,
  onSelect,
}: SubtitleMenuProps): ReactElement | null {
  const id = useId();
  if (tracks.length === 0) {
    return null;
  }

  /**
   * Reports the chosen option as a position, or null for Off.
   *
   * @param event - The select's `change` event.
   */
  function handleChange(event: ChangeEvent<HTMLSelectElement>): void {
    const { value } = event.currentTarget;
    onSelect(value === OFF_VALUE ? null : Number(value));
  }

  return (
    <p>
      <label htmlFor={id}>Subtitles</label>{" "}
      <select
        id={id}
        value={selected === null ? OFF_VALUE : String(selected)}
        onChange={handleChange}
      >
        <option value={OFF_VALUE}>Off</option>
        {tracks.map((track, position) => {
          const selectable = isSelectable(track);
          return (
            // Position is the identity: the list is fixed for a title and ids may repeat.
            <option
              key={position}
              value={String(position)}
              disabled={!selectable}
            >
              {selectable ? subtitleLabel(track) : unavailableLabel(track)}
            </option>
          );
        })}
      </select>
    </p>
  );
}
