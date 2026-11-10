/**
 * Tests for `useAudio`, the hook that picks a title's first audio track and
 * remembers the viewer's choice for the next title.
 *
 * Scenarios and the attributes each one checks:
 * 1. The first choice follows the stored preference: `selected` with a
 *    remembered `de` over an English default.
 * 2. Without a preference the file's default track is chosen: `selected`.
 * 3. No tracks means no choice: `selected` for an empty list.
 * 4. Choosing remembers the track's language: `selected` and the stored
 *    preference after choosing the French track.
 * 5. A track without a language is chosen but not remembered: `selected` and
 *    the stored preference after choosing a track with no language and one
 *    with an empty language.
 * 6. The same tracks rerendered keep the choice and do not re-read the
 *    preference; new tracks choose afresh with the preference read again:
 *    `selected` after a manual choice and a same-array rerender (with the
 *    stored preference changed meanwhile), then after a new-array rerender.
 * 7. `select` keeps its identity while the tracks do: `select` before and
 *    after a same-array rerender.
 * 8. Choosing a position past the list remembers nothing: the stored
 *    preference after `select(9)` on five tracks.
 *
 * Out of scope: the selection rules themselves (`audioChoice.test.ts`),
 * storage errors (`audioPreference.test.ts`), and switching the browser's
 * track (`Player.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { useAudio } from "./useAudio";

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/**
 * The `localStorage` key the audio preference lives under, spelled out so the
 * test pins the key the hook writes, not whatever the module exports.
 */
const AUDIO_PREFERENCE_KEY = "media-player.audio-language";

/**
 * Builds a playable, non-default, non-forced track at stream 1, with
 * `overrides` applied on top.
 *
 * @param overrides - The fields that make this track the one a test needs.
 * @returns The track.
 */
function track(overrides: Partial<AudioTrack>): AudioTrack {
  return {
    index: 1,
    default: false,
    forced: false,
    playable: true,
    ...overrides,
  };
}

/** English (the file's default), German, French, and a language-less track. */
const TRACKS: AudioTrack[] = [
  track({ index: 1, language: "en", default: true }),
  track({ index: 2, language: "de" }),
  track({ index: 3, language: "fr" }),
  track({ index: 4 }),
  track({ index: 5, language: "" }),
];

afterEach(() => {
  localStorage.clear();
});

/**
 * Renders `useAudio` with `tracks` as a prop, so a rerender can change it.
 *
 * @param tracks - The first track list.
 * @returns The `renderHook` result.
 */
function renderAudio(tracks: readonly AudioTrack[]) {
  return renderHook(
    ({ current }: { current: readonly AudioTrack[] }) => useAudio(current),
    { initialProps: { current: tracks } },
  );
}

describe("useAudio", () => {
  it("chooses the remembered language's track first", () => {
    // Asserts: selected.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "de");

    const { result } = renderAudio(TRACKS);

    expect(result.current.selected).toBe(1);
  });

  it("chooses the file's default track when nothing is remembered", () => {
    // Asserts: selected.
    const { result } = renderAudio([
      track({ language: "fr" }),
      track({ language: "en", default: true }),
    ]);

    expect(result.current.selected).toBe(1);
  });

  it("chooses nothing for a title without audio tracks", () => {
    // Asserts: selected.
    const { result } = renderAudio([]);

    expect(result.current.selected).toBeNull();
  });

  it("remembers the chosen track's language", () => {
    // Asserts: selected and the stored preference after choosing French.
    const { result } = renderAudio(TRACKS);

    act(() => {
      result.current.select(2);
    });

    expect(result.current.selected).toBe(2);
    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("fr");
  });

  it("chooses but does not remember a track without a language", () => {
    // Asserts: selected and the stored preference after each of two choices.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "de");
    const { result } = renderAudio(TRACKS);

    act(() => {
      result.current.select(3);
    });
    expect(result.current.selected).toBe(3);
    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("de");

    act(() => {
      result.current.select(4);
    });
    expect(result.current.selected).toBe(4);
    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("de");
  });

  it("keeps the choice for the same tracks and chooses afresh, re-reading the preference, for new ones", () => {
    // Asserts: selected after a choice, a same-array rerender, and a new-array rerender.
    const { result, rerender } = renderAudio(TRACKS);
    act(() => {
      result.current.select(3);
    });
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "fr");

    rerender({ current: TRACKS });
    expect(result.current.selected).toBe(3);

    rerender({
      current: [
        track({ language: "en", default: true }),
        track({ language: "fr" }),
      ],
    });
    expect(result.current.selected).toBe(1);
  });

  it("keeps select's identity while the tracks stay the same array", () => {
    // Asserts: select identity across a same-array rerender.
    const { result, rerender } = renderAudio(TRACKS);
    const first = result.current.select;

    rerender({ current: TRACKS });

    expect(result.current.select).toBe(first);
  });

  it("remembers nothing for a position past the end of the tracks", () => {
    // Asserts: the stored preference after choosing position 9 of five.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "de");
    const { result } = renderAudio(TRACKS);

    act(() => {
      result.current.select(9);
    });

    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("de");
  });
});
