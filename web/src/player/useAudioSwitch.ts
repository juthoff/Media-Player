import { useEffect, useState } from "react";

import {
  type AudioTrack,
  type BrowserAudioTrackList,
  browserAudioTracks,
  enableAudioTrack,
  enabledAudioTrack,
} from "./audioChoice";

/** The audio menu's state, as `useAudio` and the title's `mediaInfo` together provide it. */
export interface PlayerAudio {
  /** The title's `mediaInfo.audioTracks`. */
  tracks: readonly AudioTrack[];
  /** The chosen track's position in `tracks`, or null when none plays. */
  selected: number | null;
  /** Receives the viewer's choice from the menu. */
  onSelect: (position: number) => void;
}

/** What {@link useAudioSwitch} returns. */
export interface AudioSwitch {
  /**
   * Whether the browser's audio list, as the last metadata load found it, is
   * as long as the server's: only then do positions line up, the chosen track
   * is switched and the audio menu may show.
   */
  aligned: boolean;
  /**
   * Reads the audio list of a freshly loaded source, a renewed URL included,
   * and re-applies the choice of the render it was made in: a new `src` resets
   * the list to the file's default. Call it first thing on the element's
   * `loadedmetadata`.
   */
  onLoadedMetadata: (element: HTMLMediaElement) => void;
}

/**
 * Switches the browser's `audioTracks` to the chosen position (ADR 0019): on
 * every metadata load, on every new choice, and the other way round when the
 * browser's own picker switches the track. Which track is chosen is the
 * caller's (`useAudio`); this hook only makes the browser play it.
 *
 * The browser's list is kept from the last `onLoadedMetadata` call and
 * forgotten when `audio` is taken away, so giving `audio` back waits for the
 * next load. Tracks are matched by position, so a list that is not exactly as
 * long as `audio.tracks` is left alone and `aligned` stays false, as it does
 * in a browser without `audioTracks`, which is every browser but Safari.
 *
 * Two effects run at the position of the call: one enables the chosen entry
 * whenever the list or the choice changes, one listens for the list's
 * `change` event and reports a track enabled outside the menu through
 * `audio.onSelect`. Neither sets state.
 *
 * @param audio - The title's tracks, the choice and its setter; undefined
 *   for a player without an audio menu.
 * @returns Whether the lists line up, and the metadata handler.
 *
 * @example
 * ```tsx
 * const audioSwitch = useAudioSwitch(audio);
 * return (
 *   <video onLoadedMetadata={(event) => audioSwitch.onLoadedMetadata(event.currentTarget)} />
 * );
 * ```
 */
export function useAudioSwitch(audio: PlayerAudio | undefined): AudioSwitch {
  // The browser's audio list as the last metadata load found it; null before
  // a load, where the browser has none, or without `audio`.
  const [audioList, setAudioList] = useState<BrowserAudioTrackList | null>(
    null,
  );
  // Without `audio` the list is forgotten, so giving `audio` back waits for
  // the next load to show the menu. Adjusted during render, not in an effect.
  if (audio === undefined && audioList !== null) {
    setAudioList(null);
  }
  const audioTracks = audio?.tracks;
  const audioSelected = audio?.selected ?? null;
  const onAudioSelect = audio?.onSelect;
  // Tracks are matched by position, so only a list as long as the server's
  // lines up. Derived in render: whether the menu shows is not effect state
  // (#1272).
  const aligned =
    audioList !== null &&
    audioTracks !== undefined &&
    audioList.length === audioTracks.length;

  // A choice made in the menu is switched at once; one made before metadata
  // loaded waits for onLoadedMetadata.
  useEffect(() => {
    if (aligned && audioSelected !== null) {
      enableAudioTrack(audioList, audioSelected);
    }
  }, [aligned, audioList, audioSelected]);

  // Safari's native full-screen player (iPhone) carries its own audio picker.
  // A switch made there is reported back as the viewer's choice, so the menu
  // and the remembered language follow it and the next load does not undo it.
  useEffect(() => {
    if (!aligned || onAudioSelect === undefined) {
      return undefined;
    }
    /** Reports a track switched outside the menu. */
    const handleChange = (): void => {
      const playing = enabledAudioTrack(audioList);
      if (playing !== null && playing !== audioSelected) {
        onAudioSelect(playing);
      }
    };
    audioList.addEventListener?.("change", handleChange);
    return () => audioList.removeEventListener?.("change", handleChange);
  }, [aligned, audioList, audioSelected, onAudioSelect]);

  /**
   * Reads the browser's now-populated `audioTracks` and re-applies the audio
   * choice.
   *
   * @param element - The element whose metadata loaded.
   */
  function onLoadedMetadata(element: HTMLMediaElement): void {
    const list =
      audioTracks === undefined ? undefined : browserAudioTracks(element);
    setAudioList(list ?? null);
    if (
      list !== undefined &&
      audioTracks !== undefined &&
      list.length === audioTracks.length &&
      audioSelected !== null
    ) {
      enableAudioTrack(list, audioSelected);
    }
  }

  return { aligned, onLoadedMetadata };
}
