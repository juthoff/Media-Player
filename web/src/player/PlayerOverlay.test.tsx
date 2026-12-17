/**
 * Tests for `PlayerOverlay`, the presentational layer of controls drawn over
 * the video: the heading, the back link, transport, seek, volume, full screen
 * and the audio-and-subtitles panel (#1308, ADR 0036). It holds no state, so
 * every test renders it from props and reads back markup and callback calls.
 *
 * Scenarios and the attributes each one checks:
 * 1. The overlay is one root that hides without leaving the DOM: the root
 *    `div.player-overlay`, its `player-overlay--hidden` class when visible and
 *    when not, and the Play button still present while hidden.
 * 2. The back link leads to the title's page: the link named `Back` and its
 *    `href`.
 * 3. A movie's heading is its name alone: the level-2 heading's class
 *    (`player-overlay__title`) and `textContent`.
 * 4. An episode's heading is series, label and name: the heading's
 *    `textContent`, and its `bdi` elements' count, `dir` and text.
 * 5. Markup in a name is shown literally: the heading's `textContent` and the
 *    number of `<b>` elements in it, for a movie and an episode.
 * 6. The play button names what it will do and reports a press: the button
 *    named `Play` while paused and `Pause` while playing, the other's
 *    absence, and `onTogglePlay`'s call count.
 * 7. The skip buttons report their step: `onSkip`'s call count and argument
 *    for `Back 10 seconds` (-10) and `Forward 10 seconds` (10).
 * 8. The seek slider shows the position and reports a seek: the slider named
 *    `Seek`, its `type`, `min`, `max`, `value` and `aria-valuetext`, and
 *    `onSeek`'s call count and argument after a change.
 * 9. Elapsed and remaining time are clocks: the text of
 *    `.player-overlay__elapsed` and `.player-overlay__remaining`, the latter
 *    never below zero.
 * 10. An unknown duration reads as zero: the seek slider's `max` and
 *     `aria-valuetext`, the remaining text and the buffered bar's width.
 * 11. The buffered bar follows the buffered end, capped at full: the inline
 *     `width` of `.player-overlay__buffered` at a quarter and past the end.
 * 12. The mute button names what it will do and reports a press: the button
 *     named `Mute` unmuted and `Unmute` muted, and `onToggleMute`'s call count.
 * 13. The volume slider shows the level, zero when muted, and reports a
 *     change: the slider named `Volume`, its `min`, `max`, `step`, `value`
 *     and `aria-valuetext`, and `onVolume`'s call count and argument.
 * 14. The full-screen button names what it will do and is absent where full
 *     screen is not available: the buttons named `Full screen` and
 *     `Exit full screen`, and `onToggleFullscreen`'s call count.
 * 15. The panel button reports a press and its state, and the open panel is a
 *     named group holding the panel content: the button named
 *     `Audio & subtitles`, its `aria-expanded` and `aria-controls`, the group
 *     named `Audio & subtitles`, its `id`, the content inside it, and
 *     `onTogglePanel`'s call count.
 * 16. Without a panel there is neither button nor group, even when told it is
 *     open: the button and the group named `Audio & subtitles`.
 * 17. The overlay keeps no state of its own: the button named `Play` after a
 *     press that the props never answered.
 * 18. Given `onNext`, a click on `Next episode` goes to it instead of the
 *     link's own navigation, and without it the link navigates as any link
 *     does (#1335): the link's `href` either way, the `fireEvent` return value
 *     (false: default prevented) and `onNext`'s call count.
 *
 * Presses and clicks on the bars (#1389, #1396): the overlay decides what is a
 * bar's empty part and hands `Player` only those. All of these render an
 * episode with the panel open, Next episode and full screen, so every kind of
 * bar content exists:
 * 19. A press and a click on a bar's empty part (the top and bottom bar
 *     themselves, and the timeline, scrubber, track, elapsed, remaining,
 *     controls, volume and end wrappers in the bottom bar) are each handed on
 *     once and are no press to forget: `onEmptyBarPointerDown`'s and
 *     `onEmptyBarClick`'s call counts, the handed event's `target` and, for
 *     the press, `pointerType`, and `onForgetBarPress`'s call count (zero).
 * 20. A press and a click on bar content are not, and each is handed on as a
 *     press to forget instead (#1396): the Back link, the title `<h2>`, the
 *     episode label and an isolated name inside it, the Mute button and the
 *     icon inside it, the Seek and Volume sliders, the Next episode link, the
 *     Audio & subtitles and Full screen buttons, and the open panel and a
 *     button inside it: `onEmptyBarPointerDown`'s and `onEmptyBarClick`'s call
 *     counts (zero), and `onForgetBarPress`'s after the press (one) and
 *     after the click (two).
 * 21. A cancelled press anywhere on a bar is handed on: `onForgetBarPress`'s
 *     call count after a `pointercancel` on each bar and on the Seek slider.
 * 22. The centre controls are not a bar: a press, a click and a cancel on the
 *     centre, its Play button and a skip button leave `onEmptyBarPointerDown`,
 *     `onEmptyBarClick` and `onForgetBarPress` uncalled.
 * 23. The three bar handlers are optional: with none of them given, a press,
 *     a click and a cancel on each bar's empty part and on bar content throw
 *     nothing: the `error` events the window reports (none), which is where
 *     React reports a throw from an event handler.
 *
 * Leaving the player without a history loop:
 * 24. Given `onBack`, a click on `Back` goes to it instead of the link's own
 *     navigation, and without it the link navigates as any link does: the
 *     link's `href` either way, the `fireEvent` return value (false: default
 *     prevented) and `onBack`'s call count.
 * 25. A Cmd, Ctrl, Shift or Alt click on `Back` or `Next episode` is left to
 *     the browser even with `onBack` or `onNext` given, so it can open a new
 *     tab or window: for each link and each modifier, the `fireEvent` return
 *     value (true: default not prevented) and the callback's call count
 *     (zero).
 *
 * Buffering (#61):
 * 26. While buffering, one decorative spinner sits beside the controls'
 *     root, not inside it, and without buffering there is none: the number
 *     of `.player-overlay__buffering` elements with `buffering` false and
 *     true, its `aria-hidden`, whether `div.player-overlay` contains it, and
 *     that both share a parent.
 * 27. The spinner shows while the controls are hidden: with `visible` false,
 *     the root's `player-overlay--hidden` class, the number of spinners and
 *     whether the hidden root contains it.
 * 28. The spinner takes nothing from Play and Pause: with `buffering`, the
 *     spinner, the button named `Pause` while playing and `Play` while
 *     paused, and `onTogglePlay`'s call count after each press.
 *
 * Out of scope: what the callbacks do to the video, auto-hide timing and the
 * keyboard (`Player.test.tsx`), the look (checked by eye in Storybook), and
 * the clock format itself (`ui/format.test.ts`).
 */
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import type { ComponentProps, MouseEvent, PointerEvent } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { flush } from "../testing/async";
import { PlayerOverlay } from "./PlayerOverlay";
import type { PlaybackContext } from "./usePlayback";

/** The overlay's props. */
type OverlayProps = ComponentProps<typeof PlayerOverlay>;

/** A movie's heading. */
const MOVIE_HEADING: PlaybackContext = {
  name: "The Third Man",
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/42",
};

/** An episode's heading. */
const EPISODE_HEADING: PlaybackContext = {
  name: "The Wench Is Dead",
  seriesTitle: "Inspector Morse",
  episodeLabel: "S2:E4",
  backHref: "#/title/series/series-1",
};

/** The name of the panel button and of the panel group. */
const PANEL = "Audio & subtitles";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Renders the overlay paused, an hour and a half long, one minute five in,
 * at half volume, not buffering, with full screen and a closed panel
 * available, over `overrides`.
 *
 * @param overrides - The props a test changes.
 * @returns The `render` result and every callback mock.
 */
function renderOverlay(overrides: Partial<OverlayProps> = {}) {
  const callbacks = {
    onTogglePlay: vi.fn<() => void>(),
    onSkip: vi.fn<(by: number) => void>(),
    onSeek: vi.fn<(to: number) => void>(),
    onVolume: vi.fn<(value: number) => void>(),
    onToggleMute: vi.fn<() => void>(),
    onToggleFullscreen: vi.fn<() => void>(),
    onTogglePanel: vi.fn<() => void>(),
  };
  const props: OverlayProps = {
    heading: MOVIE_HEADING,
    playing: false,
    currentTime: 65,
    duration: 5400,
    bufferedEnd: 1350,
    volume: 0.5,
    muted: false,
    fullscreen: false,
    canFullscreen: true,
    visible: true,
    panelOpen: false,
    hasPanel: true,
    buffering: false,
    panel: <p>Panel body</p>,
    ...callbacks,
    ...overrides,
  };
  return { ...render(<PlayerOverlay {...props} />), ...callbacks };
}

/**
 * Returns the one element matching `selector` in `container`, failing the
 * test if there is none.
 *
 * @param container - Where to look.
 * @param selector - A CSS selector.
 * @returns The element.
 */
function only(container: HTMLElement, selector: string): HTMLElement {
  const matches = container.querySelectorAll<HTMLElement>(selector);
  expect(matches.length, selector).toBe(1);
  const element = matches[0];
  if (element === undefined) {
    throw new Error(`expected ${selector}`);
  }
  return element;
}

/**
 * Returns the slider with the given accessible name.
 *
 * @param name - `Seek` or `Volume`.
 * @returns The range input.
 */
function slider(name: string): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("slider", { name });
}

describe("PlayerOverlay", () => {
  it("is one root that takes the hidden class without leaving the DOM", () => {
    // Asserts: div.player-overlay; its player-overlay--hidden class when visible and not; Play button while hidden.
    const shown = renderOverlay({ visible: true });
    expect(
      only(shown.container, "div.player-overlay").classList.contains(
        "player-overlay--hidden",
      ),
    ).toBe(false);
    cleanup();

    const hidden = renderOverlay({ visible: false });

    expect(
      only(hidden.container, "div.player-overlay").classList.contains(
        "player-overlay--hidden",
      ),
    ).toBe(true);
    expect(screen.getByRole("button", { name: "Play" })).toBeDefined();
  });

  it("links Back to the title's page", () => {
    // Asserts: the link named Back and its href.
    renderOverlay({ heading: EPISODE_HEADING });

    expect(
      screen.getByRole("link", { name: "Back" }).getAttribute("href"),
    ).toBe("#/title/series/series-1");
  });

  it("heads a movie with its name alone", () => {
    // Asserts: the level-2 heading's class and textContent.
    renderOverlay();

    const heading = screen.getByRole("heading", { level: 2 });
    expect(heading.classList.contains("player-overlay__title")).toBe(true);
    expect(heading.textContent).toBe("The Third Man");
  });

  it("heads an episode with its series, label and name, each name isolated", () => {
    // Asserts: the heading's textContent; its bdi count, dir and text.
    renderOverlay({ heading: EPISODE_HEADING });

    const heading = screen.getByRole("heading", { level: 2 });
    expect(heading.textContent).toBe(
      "Inspector Morse · S2:E4 · The Wench Is Dead",
    );
    const isolates = Array.from(heading.querySelectorAll("bdi"));
    expect(isolates.map((bdi) => bdi.textContent)).toEqual([
      "Inspector Morse",
      "The Wench Is Dead",
    ]);
    expect(isolates.map((bdi) => bdi.getAttribute("dir"))).toEqual([
      "auto",
      "auto",
    ]);
  });

  it.each([
    {
      label: "movie",
      heading: { ...MOVIE_HEADING, name: "<b>x</b>" },
      text: "<b>x</b>",
    },
    {
      label: "episode",
      heading: {
        ...EPISODE_HEADING,
        seriesTitle: "<b>s</b>",
        name: "<b>x</b>",
      },
      text: "<b>s</b> · S2:E4 · <b>x</b>",
    },
  ])("shows markup in a $label's names literally", ({ heading, text }) => {
    // Asserts: the heading's textContent; the number of <b> elements in it.
    renderOverlay({ heading });

    const element = screen.getByRole("heading", { level: 2 });
    expect(element.textContent).toBe(text);
    expect(element.querySelectorAll("b").length).toBe(0);
  });

  it("offers Play while paused and Pause while playing, reporting a press", () => {
    // Asserts: buttons named Play / Pause and the other's absence; onTogglePlay call count.
    const paused = renderOverlay({ playing: false });
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(paused.onTogglePlay).toHaveBeenCalledTimes(1);
    cleanup();

    const playing = renderOverlay({ playing: true });
    expect(screen.queryByRole("button", { name: "Play" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    expect(playing.onTogglePlay).toHaveBeenCalledTimes(1);
  });

  it("reports a ten-second skip back and forward", () => {
    // Asserts: onSkip call count and argument per button.
    const { onSkip } = renderOverlay();

    fireEvent.click(screen.getByRole("button", { name: "Back 10 seconds" }));
    expect(onSkip).toHaveBeenCalledTimes(1);
    expect(onSkip).toHaveBeenLastCalledWith(-10);

    fireEvent.click(screen.getByRole("button", { name: "Forward 10 seconds" }));
    expect(onSkip).toHaveBeenCalledTimes(2);
    expect(onSkip).toHaveBeenLastCalledWith(10);
  });

  it("shows the position on the Seek slider and reports a seek", () => {
    // Asserts: Seek slider type, min, max, value, aria-valuetext; onSeek call count and argument.
    const { onSeek } = renderOverlay();

    const seek = slider("Seek");
    expect(seek.type).toBe("range");
    expect(seek.min).toBe("0");
    expect(seek.max).toBe("5400");
    expect(seek.value).toBe("65");
    expect(seek.getAttribute("aria-valuetext")).toBe("1:05 of 1:30:00");

    fireEvent.change(seek, { target: { value: "300" } });

    expect(onSeek).toHaveBeenCalledTimes(1);
    expect(onSeek).toHaveBeenCalledWith(300);
  });

  it("shows elapsed and remaining time as clocks, remaining never below zero", () => {
    // Asserts: text of .player-overlay__elapsed and .player-overlay__remaining.
    const { container } = renderOverlay();
    expect(only(container, ".player-overlay__elapsed").textContent).toBe(
      "1:05",
    );
    expect(only(container, ".player-overlay__remaining").textContent).toBe(
      "-1:28:55",
    );
    cleanup();

    const past = renderOverlay({ currentTime: 100, duration: 90 });
    expect(only(past.container, ".player-overlay__elapsed").textContent).toBe(
      "1:40",
    );
    expect(only(past.container, ".player-overlay__remaining").textContent).toBe(
      "-0:00",
    );
  });

  it("reads an unknown duration as zero", () => {
    // Asserts: Seek max and aria-valuetext; remaining text; buffered width.
    const { container } = renderOverlay({
      currentTime: 0,
      duration: 0,
      bufferedEnd: 0,
    });

    const seek = slider("Seek");
    expect(seek.max).toBe("0");
    expect(seek.getAttribute("aria-valuetext")).toBe("0:00 of 0:00");
    expect(only(container, ".player-overlay__remaining").textContent).toBe(
      "-0:00",
    );
    expect(only(container, ".player-overlay__buffered").style.width).toBe("0%");
  });

  it("draws the buffered bar to the buffered end, capped at full", () => {
    // Asserts: the inline width of .player-overlay__buffered at a quarter and past the end.
    const quarter = renderOverlay({ bufferedEnd: 1350, duration: 5400 });
    expect(
      only(quarter.container, ".player-overlay__buffered").style.width,
    ).toBe("25%");
    cleanup();

    const beyond = renderOverlay({ bufferedEnd: 6000, duration: 5400 });
    expect(
      only(beyond.container, ".player-overlay__buffered").style.width,
    ).toBe("100%");
  });

  it("offers Mute unmuted and Unmute muted, reporting a press", () => {
    // Asserts: buttons named Mute / Unmute; onToggleMute call count.
    const unmuted = renderOverlay({ muted: false });
    expect(screen.queryByRole("button", { name: "Unmute" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Mute" }));
    expect(unmuted.onToggleMute).toHaveBeenCalledTimes(1);
    cleanup();

    const muted = renderOverlay({ muted: true });
    expect(screen.queryByRole("button", { name: "Mute" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Unmute" }));
    expect(muted.onToggleMute).toHaveBeenCalledTimes(1);
  });

  it("shows the level on the Volume slider, zero when muted, and reports a change", () => {
    // Asserts: Volume slider min, max, step, value, aria-valuetext; onVolume call count and argument.
    const { onVolume } = renderOverlay({ volume: 0.5, muted: false });

    const volume = slider("Volume");
    expect(volume.min).toBe("0");
    expect(volume.max).toBe("1");
    expect(volume.step).toBe("0.05");
    expect(Number(volume.value)).toBeCloseTo(0.5, 5);
    expect(volume.getAttribute("aria-valuetext")).toBe("50%");

    fireEvent.change(volume, { target: { value: "0.25" } });

    expect(onVolume).toHaveBeenCalledTimes(1);
    expect(onVolume).toHaveBeenCalledWith(expect.closeTo(0.25, 5));
    cleanup();

    renderOverlay({ volume: 0.5, muted: true });
    expect(Number(slider("Volume").value)).toBe(0);
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("0%");
    cleanup();

    renderOverlay({ volume: 0.337, muted: false });
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("34%");
  });

  it("offers Full screen or Exit full screen where available, and nothing elsewhere", () => {
    // Asserts: buttons named Full screen / Exit full screen; onToggleFullscreen call count.
    const windowed = renderOverlay({ canFullscreen: true, fullscreen: false });
    expect(
      screen.queryByRole("button", { name: "Exit full screen" }),
    ).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
    expect(windowed.onToggleFullscreen).toHaveBeenCalledTimes(1);
    cleanup();

    const full = renderOverlay({ canFullscreen: true, fullscreen: true });
    expect(screen.queryByRole("button", { name: "Full screen" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Exit full screen" }));
    expect(full.onToggleFullscreen).toHaveBeenCalledTimes(1);
    cleanup();

    renderOverlay({ canFullscreen: false });
    expect(screen.queryByRole("button", { name: "Full screen" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Exit full screen" }),
    ).toBeNull();
  });

  it("reports a press of the panel button and opens the panel as a named group", () => {
    // Asserts: the panel button's aria-expanded and aria-controls; the group, its id and content; onTogglePanel call count.
    const closed = renderOverlay({ hasPanel: true, panelOpen: false });
    const toggle = screen.getByRole("button", { name: PANEL });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(screen.queryByText("Panel body")).toBeNull();
    fireEvent.click(toggle);
    expect(closed.onTogglePanel).toHaveBeenCalledTimes(1);
    cleanup();

    renderOverlay({ hasPanel: true, panelOpen: true });
    const open = screen.getByRole("button", { name: PANEL });
    expect(open.getAttribute("aria-expanded")).toBe("true");
    const group = screen.getByRole("group", { name: PANEL });
    expect(group.id).not.toBe("");
    expect(open.getAttribute("aria-controls")).toBe(group.id);
    expect(within(group).getByText("Panel body")).toBeDefined();
  });

  it("has neither panel button nor group without a panel, even when told it is open", () => {
    // Asserts: the button and the group named Audio & subtitles are absent.
    renderOverlay({ hasPanel: false, panelOpen: true });

    expect(screen.queryByRole("button", { name: PANEL })).toBeNull();
    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(screen.queryByText("Panel body")).toBeNull();
  });

  it("keeps no state of its own: a press the props never answer changes nothing", () => {
    // Asserts: the button named Play after a press.
    renderOverlay({ playing: false });

    fireEvent.click(screen.getByRole("button", { name: "Play" }));

    expect(screen.getByRole("button", { name: "Play" })).toBeDefined();
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull();
  });

  it("hands a Next episode click to onNext instead of navigating, and leaves it a plain link without one", () => {
    // Asserts: the link's href with and without onNext; the fireEvent return value (false: default prevented) and onNext's call count.
    const onNext = vi.fn<() => void>();
    renderOverlay({ nextHref: "#/play/episode/e-22", onNext });
    const link = screen.getByRole("link", { name: "Next episode" });
    expect(link.getAttribute("href")).toBe("#/play/episode/e-22");

    expect(fireEvent.click(link)).toBe(false);
    expect(onNext).toHaveBeenCalledTimes(1);
    cleanup();

    renderOverlay({ nextHref: "#/play/episode/e-22" });
    const plain = screen.getByRole("link", { name: "Next episode" });
    expect(plain.getAttribute("href")).toBe("#/play/episode/e-22");
    expect(fireEvent.click(plain)).toBe(true);
  });

  it("hands a Back click to onBack instead of navigating, and leaves it a plain link without one", () => {
    // Asserts: the Back link's href with and without onBack; the fireEvent return value (false: default prevented) and onBack's call count.
    const onBack = vi.fn<() => void>();
    renderOverlay({ onBack });
    const link = screen.getByRole("link", { name: "Back" });
    expect(link.getAttribute("href")).toBe("#/title/movie/42");

    expect(fireEvent.click(link)).toBe(false);
    expect(onBack).toHaveBeenCalledTimes(1);
    cleanup();

    renderOverlay();
    const plain = screen.getByRole("link", { name: "Back" });
    expect(plain.getAttribute("href")).toBe("#/title/movie/42");
    expect(fireEvent.click(plain)).toBe(true);
  });

  describe("leaves a modified click to the browser", () => {
    afterEach(() => {
      // An unprevented link click navigates; drop it so no test inherits it.
      window.location.hash = "";
    });

    it.each([
      { key: "Cmd", init: { metaKey: true } },
      { key: "Ctrl", init: { ctrlKey: true } },
      { key: "Shift", init: { shiftKey: true } },
      { key: "Alt", init: { altKey: true } },
    ])(
      "leaves a $key click on Back to the link despite onBack",
      async ({ init }) => {
        // Asserts: the fireEvent return value (true: default not prevented); onBack's call count (0).
        const onBack = vi.fn<() => void>();
        renderOverlay({ onBack });

        const notPrevented = fireEvent.click(
          screen.getByRole("link", { name: "Back" }),
          init,
        );
        // jsdom follows the unprevented link in a queued task; let it run here.
        await flush();

        expect(notPrevented).toBe(true);
        expect(onBack).not.toHaveBeenCalled();
      },
    );

    it.each([
      { key: "Cmd", init: { metaKey: true } },
      { key: "Ctrl", init: { ctrlKey: true } },
      { key: "Shift", init: { shiftKey: true } },
      { key: "Alt", init: { altKey: true } },
    ])(
      "leaves a $key click on Next episode to the link despite onNext",
      async ({ init }) => {
        // Asserts: the fireEvent return value (true: default not prevented); onNext's call count (0).
        const onNext = vi.fn<() => void>();
        renderOverlay({ nextHref: "#/play/episode/e-22", onNext });

        const notPrevented = fireEvent.click(
          screen.getByRole("link", { name: "Next episode" }),
          init,
        );
        // jsdom follows the unprevented link in a queued task; let it run here.
        await flush();

        expect(notPrevented).toBe(true);
        expect(onNext).not.toHaveBeenCalled();
      },
    );
  });
});

describe("PlayerOverlay buffering (#61)", () => {
  /** The class of the buffering spinner. */
  const SPINNER = ".player-overlay__buffering";

  it("draws one decorative spinner beside the controls while buffering, and none otherwise", () => {
    // Asserts: the spinner count without and with buffering; its aria-hidden; whether div.player-overlay contains it; their shared parent.
    const idle = renderOverlay({ buffering: false });
    expect(idle.container.querySelectorAll(SPINNER).length).toBe(0);
    cleanup();

    const { container } = renderOverlay({ buffering: true });

    const spinner = only(container, SPINNER);
    expect(spinner.getAttribute("aria-hidden")).toBe("true");
    const overlay = only(container, "div.player-overlay");
    expect(overlay.contains(spinner)).toBe(false);
    expect(spinner.parentElement).toBe(overlay.parentElement);
  });

  it("keeps the spinner in sight while the controls are hidden", () => {
    // Asserts: the root's player-overlay--hidden class; the spinner count; whether the hidden root contains it.
    const { container } = renderOverlay({ buffering: true, visible: false });

    const overlay = only(container, "div.player-overlay");
    expect(overlay.classList.contains("player-overlay--hidden")).toBe(true);
    const spinner = only(container, SPINNER);
    expect(overlay.contains(spinner)).toBe(false);
  });

  it("leaves Play and Pause their names and presses while buffering", () => {
    // Asserts: the spinner; the button named Pause while playing and Play while paused; onTogglePlay's call count after each press.
    const playing = renderOverlay({ buffering: true, playing: true });
    only(playing.container, SPINNER);
    fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    expect(playing.onTogglePlay).toHaveBeenCalledTimes(1);
    cleanup();

    const paused = renderOverlay({ buffering: true, playing: false });
    only(paused.container, SPINNER);
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(paused.onTogglePlay).toHaveBeenCalledTimes(1);
  });
});

describe("PlayerOverlay presses and clicks on the bars", () => {
  /** Finds one target of a press inside the rendered overlay. */
  type FindTarget = (container: HTMLElement) => Element;

  /**
   * Renders an episode with every kind of bar content present (the panel
   * open with a button in it, Next episode, full screen) and the three bar
   * handlers as mocks.
   *
   * @returns The `render` result and the bar handlers.
   */
  function renderBars() {
    const bar = {
      onEmptyBarPointerDown:
        vi.fn<(event: PointerEvent<HTMLDivElement>) => void>(),
      onEmptyBarClick: vi.fn<(event: MouseEvent<HTMLDivElement>) => void>(),
      onForgetBarPress: vi.fn<() => void>(),
    };
    const rendered = renderOverlay({
      heading: EPISODE_HEADING,
      hasPanel: true,
      panelOpen: true,
      panel: <button type="button">English</button>,
      nextHref: "#/play/episode/e-22",
      // Keeps the Next episode link from navigating when it is clicked.
      onNext: vi.fn<() => void>(),
      canFullscreen: true,
      ...bar,
    });
    return { ...rendered, ...bar };
  }

  /**
   * Returns the first element matching `selector` inside `parent`, failing
   * the test if there is none.
   *
   * @param parent - Where to look.
   * @param selector - A CSS selector.
   * @returns The element.
   */
  function inside(parent: Element, selector: string): Element {
    const element = parent.querySelector(selector);
    if (element === null) {
      throw new Error(`expected ${selector}`);
    }
    return element;
  }

  it.each<{ label: string; find: FindTarget }>([
    { label: "the top bar", find: (c) => only(c, ".player-overlay__top") },
    {
      label: "the bottom bar",
      find: (c) => only(c, ".player-overlay__bottom"),
    },
    {
      label: "the timeline",
      find: (c) => only(c, ".player-overlay__timeline"),
    },
    {
      label: "the scrubber",
      find: (c) => only(c, ".player-overlay__scrubber"),
    },
    { label: "the track", find: (c) => only(c, ".player-overlay__track") },
    {
      label: "the elapsed time",
      find: (c) => only(c, ".player-overlay__elapsed"),
    },
    {
      label: "the remaining time",
      find: (c) => only(c, ".player-overlay__remaining"),
    },
    {
      label: "the controls row",
      find: (c) => only(c, ".player-overlay__controls"),
    },
    {
      label: "the volume group",
      find: (c) => only(c, ".player-overlay__volume"),
    },
    { label: "the end group", find: (c) => only(c, ".player-overlay__end") },
  ])(
    "hands on a press and a click on $label as the bar's empty part",
    ({ find }) => {
      // Asserts: onEmptyBarPointerDown and onEmptyBarClick call counts (1 each); the handed events' target and the press's pointerType; onForgetBarPress call count (0).
      const {
        container,
        onEmptyBarPointerDown,
        onEmptyBarClick,
        onForgetBarPress,
      } = renderBars();
      const target = find(container);

      fireEvent.pointerDown(target, { pointerType: "touch" });
      fireEvent.click(target);

      expect(onEmptyBarPointerDown).toHaveBeenCalledTimes(1);
      expect(onEmptyBarClick).toHaveBeenCalledTimes(1);
      const press = onEmptyBarPointerDown.mock.calls[0]?.[0];
      expect(press?.target).toBe(target);
      expect(press?.pointerType).toBe("touch");
      expect(onEmptyBarClick.mock.calls[0]?.[0].target).toBe(target);
      expect(onForgetBarPress).not.toHaveBeenCalled();
    },
  );

  it.each<{ label: string; find: FindTarget }>([
    {
      label: "the Back link",
      find: () => screen.getByRole("link", { name: "Back" }),
    },
    {
      label: "the title",
      find: () => screen.getByRole("heading", { level: 2 }),
    },
    {
      label: "the episode label in the title",
      find: (c) => only(c, ".player-overlay__label"),
    },
    {
      label: "an isolated name in the title",
      find: () => inside(screen.getByRole("heading", { level: 2 }), "bdi"),
    },
    {
      label: "the Mute button",
      find: () => screen.getByRole("button", { name: "Mute" }),
    },
    {
      label: "the icon inside the Mute button",
      find: () => inside(screen.getByRole("button", { name: "Mute" }), "svg"),
    },
    { label: "the Seek slider", find: () => slider("Seek") },
    { label: "the Volume slider", find: () => slider("Volume") },
    {
      label: "the Next episode link",
      find: () => screen.getByRole("link", { name: "Next episode" }),
    },
    {
      label: "the Audio & subtitles button",
      find: () => screen.getByRole("button", { name: PANEL }),
    },
    {
      label: "the Full screen button",
      find: () => screen.getByRole("button", { name: "Full screen" }),
    },
    {
      label: "the open panel",
      find: () => screen.getByRole("group", { name: PANEL }),
    },
    {
      label: "a button inside the open panel",
      find: () => screen.getByRole("button", { name: "English" }),
    },
  ])(
    "hands on a press and a click on $label only as a press to forget",
    ({ find }) => {
      // Asserts: onEmptyBarPointerDown and onEmptyBarClick call counts (0 each); onForgetBarPress call count after the press (1) and after the click (2).
      const {
        container,
        onEmptyBarPointerDown,
        onEmptyBarClick,
        onForgetBarPress,
      } = renderBars();
      const target = find(container);

      fireEvent.pointerDown(target, { pointerType: "touch" });
      expect(onForgetBarPress).toHaveBeenCalledTimes(1);
      fireEvent.click(target);
      expect(onForgetBarPress).toHaveBeenCalledTimes(2);

      expect(onEmptyBarPointerDown).not.toHaveBeenCalled();
      expect(onEmptyBarClick).not.toHaveBeenCalled();
    },
  );

  it("hands on a cancelled press anywhere on a bar", () => {
    // Asserts: onForgetBarPress call count after a pointercancel on the top bar, the bottom bar and the Seek slider.
    const { container, onForgetBarPress } = renderBars();

    fireEvent.pointerCancel(only(container, ".player-overlay__top"));
    expect(onForgetBarPress).toHaveBeenCalledTimes(1);

    fireEvent.pointerCancel(only(container, ".player-overlay__bottom"));
    expect(onForgetBarPress).toHaveBeenCalledTimes(2);

    fireEvent.pointerCancel(slider("Seek"));
    expect(onForgetBarPress).toHaveBeenCalledTimes(3);
  });

  it.each<{ label: string; find: FindTarget }>([
    { label: "the centre", find: (c) => only(c, ".player-overlay__centre") },
    {
      label: "the Play button",
      find: () => screen.getByRole("button", { name: "Play" }),
    },
    {
      label: "a skip button",
      find: () => screen.getByRole("button", { name: "Back 10 seconds" }),
    },
  ])(
    "hands on nothing for a press, a click or a cancel on $label",
    ({ find }) => {
      // Asserts: onEmptyBarPointerDown, onEmptyBarClick and onForgetBarPress call counts (0 each).
      const {
        container,
        onEmptyBarPointerDown,
        onEmptyBarClick,
        onForgetBarPress,
      } = renderBars();
      const target = find(container);

      fireEvent.pointerDown(target, { pointerType: "touch" });
      fireEvent.click(target);
      fireEvent.pointerCancel(target);

      expect(onEmptyBarPointerDown).not.toHaveBeenCalled();
      expect(onEmptyBarClick).not.toHaveBeenCalled();
      expect(onForgetBarPress).not.toHaveBeenCalled();
    },
  );

  it.each<{ label: string; find: FindTarget }>([
    { label: "the top bar", find: (c) => only(c, ".player-overlay__top") },
    {
      label: "the bottom bar",
      find: (c) => only(c, ".player-overlay__bottom"),
    },
    {
      label: "the controls row",
      find: (c) => only(c, ".player-overlay__controls"),
    },
    {
      label: "the Back link",
      find: () => screen.getByRole("link", { name: "Back" }),
    },
    {
      label: "the title",
      find: () => screen.getByRole("heading", { level: 2 }),
    },
    {
      label: "the Mute button",
      find: () => screen.getByRole("button", { name: "Mute" }),
    },
    { label: "the Seek slider", find: () => slider("Seek") },
    {
      label: "a button inside the open panel",
      find: () => screen.getByRole("button", { name: "English" }),
    },
  ])(
    "throws nothing on a press, a click or a cancel on $label without the bar handlers",
    ({ find }) => {
      // Asserts: the window's error events after a pointerdown, a click and a pointercancel (none).
      // React reports a handler's throw as a window error event, not out of fireEvent.
      const errors = vi.fn<(event: ErrorEvent) => void>();
      window.addEventListener("error", errors);
      try {
        const { container } = renderOverlay({
          heading: EPISODE_HEADING,
          hasPanel: true,
          panelOpen: true,
          panel: <button type="button">English</button>,
          nextHref: "#/play/episode/e-22",
          onNext: vi.fn<() => void>(),
          canFullscreen: true,
        });
        const target = find(container);

        fireEvent.pointerDown(target, { pointerType: "touch" });
        fireEvent.click(target);
        fireEvent.pointerCancel(target);

        expect(errors).not.toHaveBeenCalled();
      } finally {
        window.removeEventListener("error", errors);
      }
    },
  );
});
