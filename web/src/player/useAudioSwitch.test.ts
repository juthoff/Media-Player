/**
 * Tests for `useAudioSwitch`, the hook that makes the browser play the chosen
 * audio track: on every metadata load, on every new choice, and the other way
 * round when the browser's own picker switches the track (ADR 0019).
 *
 * jsdom plays nothing, so the browser's `AudioTrackList` is a fake: an array
 * of `{ enabled }` entries defined as a `<video>` element's own `audioTracks`,
 * with `addEventListener` and `removeEventListener` where a scenario needs the
 * list's `change` event.
 *
 * Scenarios and the attributes each one checks:
 * 1. Before a metadata load nothing lines up: `aligned` on mount.
 * 2. A load whose list is as long as the server's lines up and enables the
 *    chosen entry alone: `aligned`, and every entry's `enabled`.
 * 3. A load whose list has another length is left alone: `aligned`, and every
 *    entry's `enabled`, for a longer and a shorter list.
 * 4. A browser without `audioTracks` neither lines up nor throws: `aligned`
 *    after a load on an element whose `audioTracks` is undefined.
 * 5. Without `audio` a load does not read the element's list: `aligned`, and
 *    the calls of the element's `audioTracks` getter.
 * 6. With no track chosen the list lines up but nothing is switched:
 *    `aligned`, and every entry's `enabled`.
 * 7. A new choice after the load is switched at once: every entry's `enabled`
 *    after a rerender with another `selected`.
 * 8. A choice made before the load waits for it: every entry's `enabled`
 *    before the load (after a rerender with another `selected`) and after it.
 * 9. A second load, as after a renewed URL, re-applies the choice to the new
 *    list and moves the `change` listener to it: the new list's `enabled`
 *    flags, the old list's `removeEventListener` call and listener count, the
 *    new list's listener count.
 * 10. A track enabled outside the menu is reported as the viewer's choice:
 *     `onSelect`'s calls after a `change` with another entry enabled.
 * 11. A `change` that leaves the chosen track enabled, or none at all, reports
 *     nothing: `onSelect`'s call count after each.
 * 12. One `change` listener is added once the list lines up and removed on
 *     unmount: `addEventListener`'s calls, `removeEventListener`'s listener,
 *     the listener count, and `onSelect`'s call count after a late `change`.
 * 13. A new choice replaces the listener, which then compares against that
 *     choice: the listener count, `removeEventListener`'s listener, and
 *     `onSelect`'s calls after a `change` on the new choice and on another.
 * 14. A list that does not line up gets no listener: `addEventListener`'s call
 *     count.
 * 15. A list without `addEventListener` and `removeEventListener` is switched
 *     all the same: every entry's `enabled` after a load and a new choice, and
 *     no throw on unmount.
 * 16. Taking `audio` away forgets the list, and giving it back waits for the
 *     next load: `aligned` after each rerender and after that load, the
 *     listener count once `audio` is gone, and every entry's `enabled`.
 * 17. A title without audio tracks lines up with an empty list and switches
 *     nothing: `aligned` after a load with both lists empty.
 *
 * Out of scope: which track is chosen and how it is remembered
 * (`useAudio.test.ts`), the list seam's own rules, a position outside the list
 * included (`audioChoice.test.ts`), and the assembled behaviour — the audio
 * menu shown or hidden, the load's seek and resume after the switch
 * (`Player.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { nth } from "../testing/async";
import type { BrowserAudioTrackList } from "./audioChoice";
import { type PlayerAudio, useAudioSwitch } from "./useAudioSwitch";

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/** A playable default English track and a playable German one. */
const TRACKS: AudioTrack[] = [
  { index: 1, language: "en", default: true, forced: false, playable: true },
  { index: 2, language: "de", default: false, forced: false, playable: true },
];

/** One entry of a fake browser list: only `enabled` matters to the hook. */
interface FakeBrowserTrack {
  /** Whether the browser plays this track. */
  enabled: boolean;
}

/** A fake browser list that also carries the `change` event. */
interface ListeningList {
  /** The list, with mocked `addEventListener` and `removeEventListener`. */
  list: FakeBrowserTrack[] & BrowserAudioTrackList;
  /** The mock behind `list.addEventListener`. */
  add: ReturnType<typeof vi.fn<(type: "change", listener: () => void) => void>>;
  /** The mock behind `list.removeEventListener`. */
  remove: ReturnType<
    typeof vi.fn<(type: "change", listener: () => void) => void>
  >;
  /** The listeners subscribed right now. */
  listeners: Set<() => void>;
  /** Fires `change`, as Safari does when any track is switched. */
  emit: () => void;
}

/**
 * A fresh fake browser list with the first entry enabled, as a browser
 * starts out on the file's default track. It has no event methods.
 *
 * @param length - How many entries the list holds.
 * @returns The list.
 */
function browserList(length: number): FakeBrowserTrack[] {
  return Array.from({ length }, (_, position) => ({
    enabled: position === 0,
  }));
}

/**
 * A fresh fake browser list, first entry enabled, that records its `change`
 * listeners and can fire the event.
 *
 * @param length - How many entries the list holds.
 * @returns The list, its two mocks, its current listeners and `emit`.
 */
function listeningList(length: number): ListeningList {
  const listeners = new Set<() => void>();
  const add = vi.fn((_type: "change", listener: () => void): void => {
    listeners.add(listener);
  });
  const remove = vi.fn((_type: "change", listener: () => void): void => {
    listeners.delete(listener);
  });
  const list = Object.assign(browserList(length), {
    addEventListener: add,
    removeEventListener: remove,
  });
  return {
    list,
    add,
    remove,
    listeners,
    emit: () => listeners.forEach((listener) => listener()),
  };
}

/**
 * Reads every entry's `enabled` flag, so one `toEqual` checks them all.
 *
 * @param list - The fake list.
 * @returns The flags, in order.
 */
function enabledFlags(list: readonly FakeBrowserTrack[]): boolean[] {
  return list.map((entry) => entry.enabled);
}

/**
 * Enables exactly one entry behind the hook's back, as Safari's own audio
 * picker does, or none.
 *
 * @param list - The fake list.
 * @param position - The entry to enable; null turns every entry off.
 */
function playOnly(list: FakeBrowserTrack[], position: number | null): void {
  list.forEach((entry, index) => {
    entry.enabled = index === position;
  });
}

/**
 * A `<video>` whose own `audioTracks` is `list`, standing in for Safari's
 * `AudioTrackList`.
 *
 * @param list - The fake list, or undefined for a browser without one.
 * @returns The element; it is never attached to the document.
 */
function videoWith(list: FakeBrowserTrack[] | undefined): HTMLVideoElement {
  const video = document.createElement("video");
  Object.defineProperty(video, "audioTracks", {
    value: list,
    configurable: true,
  });
  return video;
}

/**
 * The `audio` argument for {@link TRACKS} with one position chosen.
 *
 * @param selected - The chosen position, or null for none.
 * @param onSelect - Receives a choice reported back; a fresh mock by default.
 * @returns The argument.
 */
function audioWith(
  selected: number | null,
  onSelect: (position: number) => void = vi.fn(),
): PlayerAudio {
  return { tracks: TRACKS, selected, onSelect };
}

/**
 * Renders `useAudioSwitch` with `audio` as a prop, so a rerender can change it.
 *
 * @param audio - The first argument.
 * @returns The `renderHook` result.
 */
function renderAudioSwitch(audio: PlayerAudio | undefined) {
  return renderHook(
    ({ current }: { current: PlayerAudio | undefined }) =>
      useAudioSwitch(current),
    { initialProps: { current: audio } },
  );
}

/**
 * Hands `video` to the hook's latest `onLoadedMetadata` inside `act`, as the
 * player does on the element's `loadedmetadata`.
 *
 * @param result - The rendered hook's `result`.
 * @param video - The element whose metadata loaded.
 */
function load(
  result: ReturnType<typeof renderAudioSwitch>["result"],
  video: HTMLVideoElement,
): void {
  act(() => {
    result.current.onLoadedMetadata(video);
  });
}

afterEach(() => {
  cleanup();
});

describe("useAudioSwitch", () => {
  it("lines nothing up before a metadata load", () => {
    // Asserts: aligned on mount.
    const { result } = renderAudioSwitch(audioWith(1));

    expect(result.current.aligned).toBe(false);
  });

  it("lines up with a list as long as the server's and enables the chosen entry alone", () => {
    // Asserts: aligned; every entry's enabled.
    const list = browserList(2);
    const { result } = renderAudioSwitch(audioWith(1));

    load(result, videoWith(list));

    expect(result.current.aligned).toBe(true);
    expect(enabledFlags(list)).toEqual([false, true]);
  });

  it.each([
    { label: "longer", length: 3, flags: [true, false, false] },
    { label: "shorter", length: 1, flags: [true] },
  ])("leaves a $label list than the server's alone", ({ length, flags }) => {
    // Asserts: aligned; every entry's enabled.
    const list = browserList(length);
    const { result } = renderAudioSwitch(audioWith(1));

    load(result, videoWith(list));

    expect(result.current.aligned).toBe(false);
    expect(enabledFlags(list)).toEqual(flags);
  });

  it("neither lines up nor throws in a browser without audioTracks", () => {
    // Asserts: aligned after a load on an element whose audioTracks is undefined.
    const { result } = renderAudioSwitch(audioWith(1));

    expect(() => load(result, videoWith(undefined))).not.toThrow();

    expect(result.current.aligned).toBe(false);
  });

  it("does not read the element's list without audio", () => {
    // Asserts: aligned; the calls of the element's audioTracks getter.
    const read = vi.fn(() => browserList(2));
    const video = document.createElement("video");
    Object.defineProperty(video, "audioTracks", {
      get: read,
      configurable: true,
    });
    const { result } = renderAudioSwitch(undefined);

    load(result, video);

    expect(result.current.aligned).toBe(false);
    expect(read).not.toHaveBeenCalled();
  });

  it("lines up but switches nothing while no track is chosen", () => {
    // Asserts: aligned; every entry's enabled.
    const list: FakeBrowserTrack[] = [{ enabled: true }, { enabled: true }];
    const { result } = renderAudioSwitch(audioWith(null));

    load(result, videoWith(list));

    expect(result.current.aligned).toBe(true);
    expect(enabledFlags(list)).toEqual([true, true]);
  });

  it("switches a new choice at once after the load", () => {
    // Asserts: every entry's enabled after a rerender with another selected.
    const list = browserList(2);
    const { result, rerender } = renderAudioSwitch(audioWith(0));
    load(result, videoWith(list));
    expect(enabledFlags(list)).toEqual([true, false]);

    rerender({ current: audioWith(1) });

    expect(enabledFlags(list)).toEqual([false, true]);
  });

  it("holds a choice made before the load until it", () => {
    // Asserts: every entry's enabled before the load and after it.
    const list = browserList(2);
    const { result, rerender } = renderAudioSwitch(audioWith(0));

    rerender({ current: audioWith(1) });
    expect(enabledFlags(list)).toEqual([true, false]);

    load(result, videoWith(list));
    expect(enabledFlags(list)).toEqual([false, true]);
  });

  it("re-applies the choice to the list of a second load and listens to that one", () => {
    // Asserts: the new list's enabled flags; the old list's removeEventListener
    // call and listener count; the new list's listener count.
    const first = listeningList(2);
    const second = listeningList(2);
    const { result } = renderAudioSwitch(audioWith(1));
    load(result, videoWith(first.list));
    expect(first.listeners.size).toBe(1);

    load(result, videoWith(second.list));

    expect(result.current.aligned).toBe(true);
    expect(enabledFlags(second.list)).toEqual([false, true]);
    expect(first.remove).toHaveBeenCalledTimes(1);
    expect(first.listeners.size).toBe(0);
    expect(second.listeners.size).toBe(1);
  });

  it("reports a track enabled outside the menu as the viewer's choice", () => {
    // Asserts: onSelect's calls after a change with another entry enabled.
    const onSelect = vi.fn<(position: number) => void>();
    const browser = listeningList(2);
    const { result } = renderAudioSwitch(audioWith(0, onSelect));
    load(result, videoWith(browser.list));

    playOnly(browser.list, 1);
    browser.emit();

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(1);
  });

  it("reports nothing for a change that keeps the chosen track, or enables none", () => {
    // Asserts: onSelect's call count after each change.
    const onSelect = vi.fn<(position: number) => void>();
    const browser = listeningList(2);
    const { result } = renderAudioSwitch(audioWith(0, onSelect));
    load(result, videoWith(browser.list));

    browser.emit();
    expect(onSelect).not.toHaveBeenCalled();

    playOnly(browser.list, null);
    browser.emit();
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("adds one change listener once the list lines up and removes it on unmount", () => {
    // Asserts: addEventListener's calls; removeEventListener's listener; the
    // listener count; onSelect's call count after a late change.
    const onSelect = vi.fn<(position: number) => void>();
    const browser = listeningList(2);
    const { result, unmount } = renderAudioSwitch(audioWith(0, onSelect));
    expect(browser.add).not.toHaveBeenCalled();

    load(result, videoWith(browser.list));
    expect(browser.add).toHaveBeenCalledTimes(1);
    expect(nth(browser.add.mock.calls, 0)[0]).toBe("change");
    const listener = nth(browser.add.mock.calls, 0)[1];

    unmount();
    expect(browser.remove).toHaveBeenCalledTimes(1);
    expect(browser.remove).toHaveBeenCalledWith("change", listener);
    expect(browser.listeners.size).toBe(0);

    playOnly(browser.list, 1);
    browser.emit();
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("replaces the listener on a new choice and compares against that choice", () => {
    // Asserts: the listener count; removeEventListener's listener; onSelect's
    // calls after a change on the new choice and on another track.
    const onSelect = vi.fn<(position: number) => void>();
    const browser = listeningList(2);
    const { result, rerender } = renderAudioSwitch(audioWith(0, onSelect));
    load(result, videoWith(browser.list));
    const before = nth(browser.add.mock.calls, 0)[1];

    rerender({ current: audioWith(1, onSelect) });
    expect(browser.remove).toHaveBeenCalledWith("change", before);
    expect(browser.add).toHaveBeenCalledTimes(2);
    expect(browser.listeners.size).toBe(1);

    // The new choice is what plays: nothing to report.
    browser.emit();
    expect(onSelect).not.toHaveBeenCalled();

    playOnly(browser.list, 0);
    browser.emit();
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(0);
  });

  it("adds no listener to a list that does not line up", () => {
    // Asserts: addEventListener's call count.
    const browser = listeningList(3);
    const { result } = renderAudioSwitch(audioWith(1));

    load(result, videoWith(browser.list));

    expect(browser.add).not.toHaveBeenCalled();
  });

  it("switches a list that has no event methods, and unmounts without a throw", () => {
    // Asserts: every entry's enabled after a load and a new choice; no throw on unmount.
    const list = browserList(2);
    const { result, rerender, unmount } = renderAudioSwitch(audioWith(1));

    load(result, videoWith(list));
    expect(enabledFlags(list)).toEqual([false, true]);

    rerender({ current: audioWith(0) });
    expect(enabledFlags(list)).toEqual([true, false]);

    expect(() => unmount()).not.toThrow();
  });

  it("forgets the list when audio is taken away, and waits for the next load when it is back", () => {
    // Asserts: aligned after each rerender and after the next load; the
    // listener count once audio is gone; every entry's enabled.
    const browser = listeningList(2);
    const { result, rerender } = renderAudioSwitch(audioWith(0));
    load(result, videoWith(browser.list));
    expect(result.current.aligned).toBe(true);

    rerender({ current: undefined });
    expect(result.current.aligned).toBe(false);
    expect(browser.listeners.size).toBe(0);

    rerender({ current: audioWith(1) });
    expect(result.current.aligned).toBe(false);
    expect(enabledFlags(browser.list)).toEqual([true, false]);

    load(result, videoWith(browser.list));
    expect(result.current.aligned).toBe(true);
    expect(enabledFlags(browser.list)).toEqual([false, true]);
  });

  it("lines up with an empty list for a title without audio tracks", () => {
    // Asserts: aligned after a load with both lists empty.
    const { result } = renderAudioSwitch({
      tracks: [],
      selected: null,
      onSelect: vi.fn(),
    });

    load(result, videoWith([]));

    expect(result.current.aligned).toBe(true);
  });
});
