/**
 * Tests for `Player`, the component that hands a signed stream URL to a
 * `<video>` element and shows the title beside it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The video gets the stream URL and the playback attributes: the number of
 *    `<video>` elements, its `src` attribute, and the `controls`,
 *    `playsinline` and `preload` attributes.
 * 2. The title is rendered as literal text: the container's `textContent`
 *    holds the markup verbatim and no `<b>` element exists.
 * 3. The stream URL is written nowhere else: `localStorage.length`,
 *    `sessionStorage.length`, and the arguments of every call to
 *    `console.log`, `info`, `warn`, `error` and `debug`.
 * 4. A media error reports where playback stopped: the number of calls to
 *    `onError` and its argument, the video's `currentTime`.
 * 5. Loaded metadata on a renewed URL seeks and resumes: the video's
 *    `currentTime`, the number of calls to `play` and the `currentTime` it saw,
 *    and the number of calls to `onLoaded`, made after `play`.
 * 6. Loaded metadata on a fresh URL neither seeks nor plays: `currentTime`, the
 *    number of calls to `play`, and the number of calls to `onLoaded`.
 * 7. A refused `play()` is swallowed quietly: the number of calls to `play`,
 *    `onLoaded`, and every `console` method (Vitest fails the run on an
 *    unhandled rejection, so a leaked rejection fails this test too).
 * 8. A media error reports the element's error code and that it was playing:
 *    the number of calls to `onError` and its arguments, for an element whose
 *    `error.code` is 2 and which is not paused.
 * 9. Without `subtitles` there is no menu and no track: the number of
 *    `<select>` and `<track>` elements.
 * 10. With `subtitles` the menu follows the video: the combobox named
 *     `Subtitles`, its `value`, and that it comes after the `<video>` in
 *     document order.
 * 11. A loaded subtitle is the video's one `<track>`: the number of `<track>`
 *     elements inside the `<video>`, and its `kind`, `src`, `default`,
 *     `srclang` and `label` attributes.
 * 12. A track without a language omits `srclang`: the presence of `srclang`
 *     and the `label` attribute.
 * 13. A selection whose file has not arrived yet has a menu but no `<track>`:
 *     the combobox named `Subtitles` and the number of `<track>` elements
 *     while `src` is null.
 * 14. A failed subtitle says so: the `status` role's text.
 * 15. The menu reports a choice: `onSelect`'s call count and argument.
 * 16. A mounted `<track>` is switched on: its `TextTrack`'s `mode` is
 *     `showing` after mount, and again after a new `src` remounts it.
 * 17. A `<track>` with no `TextTrack` (`null` or absent, as in jsdom) still
 *     renders: the number of `<track>` elements and its `src`, with no throw.
 * 18. A track whose language is an empty string omits `srclang`: the presence
 *     of `srclang` and the `label` attribute.
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Player } from "./Player";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

/** A selectable default French track and a selectable forced sidecar with no language. */
const SUBTITLE_TRACKS: SubtitleTrack[] = [
  {
    source: "embedded",
    id: "sb_fr",
    language: "fr",
    default: true,
    forced: false,
    hearingImpaired: false,
  },
  {
    source: "sidecar",
    id: "sb_none",
    default: false,
    forced: true,
    hearingImpaired: false,
  },
];

/** The Blob URL a test pretends `useSubtitle` made from the chosen file. */
const SUBTITLE_SRC = "blob:fixture/subtitle-1";

/**
 * A relative `/stream/{token}` URL standing in for what `createStreamUrl`
 * returns. Distinctive enough that a substring match on it in storage or
 * console output can only be a leak.
 */
const STREAM_URL = "/stream/abc.def";

/** The console methods a stray log of the stream URL could go through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the only `<video>` in `container`, failing the test if there is
 * not exactly one.
 *
 * @param container - The element `render` mounted the component into.
 * @returns The single video element.
 */
function onlyVideo(container: HTMLElement): HTMLVideoElement {
  const videos = container.querySelectorAll("video");
  expect(videos.length).toBe(1);
  const video = videos[0];
  if (video === undefined) {
    throw new Error("expected a <video> element");
  }
  return video;
}

/**
 * Whether one console argument carries the stream URL anywhere inside it.
 *
 * `String(arg)` alone turns an object into `[object Object]` and would miss a
 * URL nested in a logged object, so objects are serialised first. A value
 * JSON cannot serialise (a cycle, a BigInt) falls back to `String`.
 */
function mentionsStreamUrl(arg: unknown): boolean {
  if (typeof arg === "object" && arg !== null) {
    try {
      return JSON.stringify(arg).includes(STREAM_URL);
    } catch {
      return String(arg).includes(STREAM_URL);
    }
  }
  return String(arg).includes(STREAM_URL);
}

/**
 * Gives `video` a plain, writable `currentTime` starting at `seconds`. jsdom
 * does not play media, so its own `currentTime` cannot be relied on to hold a
 * position; an own property lets the test set where playback "is" and read
 * back where the component seeked to.
 *
 * @param video - The element under test.
 * @param seconds - The position to start from.
 */
function stubCurrentTime(video: HTMLVideoElement, seconds: number): void {
  Object.defineProperty(video, "currentTime", {
    value: seconds,
    writable: true,
    configurable: true,
  });
}

describe("Player", () => {
  it("gives exactly one video the stream URL with controls, inline playback and metadata preload", () => {
    // Asserts: video count, src, controls, playsinline, preload attributes.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    const video = onlyVideo(container);
    expect(video.getAttribute("src")).toBe(STREAM_URL);
    expect(video.hasAttribute("controls")).toBe(true);
    expect(video.hasAttribute("playsinline")).toBe(true);
    expect(video.getAttribute("preload")).toBe("metadata");
  });

  it("renders an untrusted title as literal text rather than markup", () => {
    // Asserts: container textContent contains the raw markup; no <b> element.
    const title = "<b>x</b>";
    const { container } = render(
      <Player title={title} streamUrl={STREAM_URL} />,
    );

    expect(container.textContent).toContain(title);
    expect(container.querySelector("b")).toBeNull();
  });

  it("does not persist or log the stream URL while rendering", () => {
    // Asserts: storage lengths are zero; no console call mentions the URL.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );

    render(<Player title="Film" streamUrl={STREAM_URL} />);

    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    const leakingCalls = spies
      .flatMap((spy) => spy.mock.calls)
      .filter((args) => args.some((arg) => mentionsStreamUrl(arg)));
    expect(leakingCalls).toEqual([]);
  });

  it("reports a media error with the position playback stopped at", () => {
    // Asserts: onError call count and its argument (video.currentTime).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 33.5);

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    // jsdom exposes no MediaError and starts paused, hence no code and not playing.
    expect(onError).toHaveBeenCalledWith(33.5, {
      code: undefined,
      playing: false,
    });
  });

  it("seeks to startAt and resumes playback once metadata loads, then reports it loaded", () => {
    // Asserts: video.currentTime; play call count and the currentTime it saw; onLoaded count and order.
    const seenAtPlay: number[] = [];
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(function (this: HTMLMediaElement) {
        seenAtPlay.push(this.currentTime);
        return Promise.resolve();
      });
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={40}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(40);
    expect(play).toHaveBeenCalledTimes(1);
    expect(seenAtPlay).toEqual([40]);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    const playOrder =
      play.mock.invocationCallOrder[0] ?? Number.POSITIVE_INFINITY;
    const loadedOrder =
      onLoaded.mock.invocationCallOrder[0] ?? Number.NEGATIVE_INFINITY;
    expect(playOrder).toBeLessThan(loadedOrder);
  });

  it("neither seeks nor plays on a fresh URL but still reports it loaded", () => {
    // Asserts: video.currentTime unchanged; play call count zero; onLoaded call count.
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() => Promise.resolve());
    const onLoaded = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onLoaded={onLoaded} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(0);
    expect(play).not.toHaveBeenCalled();
    expect(onLoaded).toHaveBeenCalledTimes(1);
  });

  it("swallows a refused play() without an unhandled rejection or a console message", async () => {
    // Asserts: play call count; onLoaded call count; no console calls of any method.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() =>
        Promise.reject(new DOMException("autoplay refused", "NotAllowedError")),
      );
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={10}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    await act(async () => {
      fireEvent.loadedMetadata(video);
      // Let the rejected promise's handlers run before asserting.
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    expect(play).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("reports the element's error code and that it was playing", () => {
    // Asserts: onError call count and its arguments (currentTime, code, playing).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 21);
    // jsdom has no MediaError and never plays, so both are stubbed as own properties.
    Object.defineProperty(video, "error", {
      value: { code: 2 },
      configurable: true,
    });
    Object.defineProperty(video, "paused", {
      value: false,
      configurable: true,
    });

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(21, { code: 2, playing: true });
  });
});

describe("Player subtitles", () => {
  it("shows no subtitle menu and no track without the subtitles prop", () => {
    // Asserts: select count; track count.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    expect(container.querySelectorAll("select").length).toBe(0);
    expect(container.querySelectorAll("track").length).toBe(0);
  });

  it("puts the Subtitles menu after the video, showing the selection", () => {
    // Asserts: the combobox named Subtitles; its value; document order after the video.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: false,
        }}
      />,
    );

    const select = screen.getByRole("combobox", {
      name: "Subtitles",
    }) as HTMLSelectElement;
    expect(select.value).toBe("0");
    const video = onlyVideo(container);
    expect(
      video.compareDocumentPosition(select) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("gives the video one default subtitles track on the loaded Blob URL", () => {
    // Asserts: track count inside the video; kind, src, default, srclang, label attributes.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    expect(container.querySelectorAll("track").length).toBe(1);
    const element = tracks[0];
    expect(element?.getAttribute("kind")).toBe("subtitles");
    expect(element?.getAttribute("src")).toBe(SUBTITLE_SRC);
    expect(element?.hasAttribute("default")).toBe(true);
    expect(element?.getAttribute("srclang")).toBe("fr");
    expect(element?.getAttribute("label")).toBe("French");
  });

  it("omits srclang for a selected track without a language", () => {
    // Asserts: srclang presence; label attribute.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 1,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    const element = tracks[0];
    expect(element?.hasAttribute("srclang")).toBe(false);
    expect(element?.getAttribute("label")).toBe("Unknown language (forced)");
  });

  it("offers the menu but no track while the selected subtitle has not loaded", () => {
    // Asserts: the combobox named Subtitles; track count.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: false,
        }}
      />,
    );

    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();
    expect(container.querySelectorAll("track").length).toBe(0);
  });

  it("says when the subtitle could not be loaded", () => {
    // Asserts: status role text.
    render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: true,
        }}
      />,
    );

    expect(screen.getByRole("status").textContent).toBe(
      "Subtitles couldn't be loaded.",
    );
  });

  it("reports the viewer's choice from the menu", () => {
    // Asserts: onSelect call count and argument.
    const onSelect = vi.fn();
    render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect,
          src: null,
          failed: false,
        }}
      />,
    );

    fireEvent.change(screen.getByRole("combobox", { name: "Subtitles" }), {
      target: { value: "" },
    });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(null);
  });

  it("omits srclang for a selected track whose language is an empty string", () => {
    // Asserts: srclang presence; label attribute.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: [
            {
              source: "embedded",
              id: "sb_blank",
              language: "",
              default: true,
              forced: false,
              hearingImpaired: false,
            },
          ],
          selected: 0,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const element = onlyVideo(container).querySelector("track");
    expect(element?.hasAttribute("srclang")).toBe(false);
    expect(element?.getAttribute("label")).toBe("Unknown language");
  });
});

describe("Player subtitle track mode", () => {
  /** What `HTMLTrackElement.prototype` held for `track` before a test replaced it. */
  const originalTrack = Object.getOwnPropertyDescriptor(
    HTMLTrackElement.prototype,
    "track",
  );

  afterEach(() => {
    if (originalTrack === undefined) {
      Reflect.deleteProperty(HTMLTrackElement.prototype, "track");
    } else {
      Object.defineProperty(HTMLTrackElement.prototype, "track", originalTrack);
    }
  });

  /**
   * Makes every `<track>` element expose `textTrack` as its `track`, standing
   * in for the `TextTrack` jsdom does not implement.
   *
   * @param textTrack - What `element.track` returns; undefined as in jsdom.
   */
  function stubTextTrack(textTrack: { mode: string } | null | undefined): void {
    Object.defineProperty(HTMLTrackElement.prototype, "track", {
      configurable: true,
      get: () => textTrack,
    });
  }

  /**
   * The subtitles prop for a loaded French track at `src`.
   *
   * @param src - The Blob URL of the loaded file.
   * @returns The prop.
   */
  function loaded(src: string) {
    return {
      tracks: SUBTITLE_TRACKS,
      selected: 0,
      onSelect: vi.fn(),
      src,
      failed: false,
    };
  }

  it("switches the mounted track's TextTrack to showing, and again after a new src remounts it", () => {
    // Asserts: TextTrack.mode after mount and after a rerender with another src.
    const textTrack = { mode: "disabled" };
    stubTextTrack(textTrack);

    const { rerender } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded(SUBTITLE_SRC)}
      />,
    );
    expect(textTrack.mode).toBe("showing");

    textTrack.mode = "disabled";
    rerender(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded("blob:fixture/subtitle-2")}
      />,
    );
    expect(textTrack.mode).toBe("showing");
  });

  it.each([
    { label: "a null TextTrack", textTrack: null },
    { label: "no TextTrack at all", textTrack: undefined },
  ])("still renders the track with $label", ({ textTrack }) => {
    // Asserts: no throw on mount and unmount; track count and src.
    stubTextTrack(textTrack);

    const { container, unmount } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded(SUBTITLE_SRC)}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    expect(tracks[0]?.getAttribute("src")).toBe(SUBTITLE_SRC);
    expect(() => unmount()).not.toThrow();
  });
});
