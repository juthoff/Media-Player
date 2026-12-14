/**
 * Tests for `NextEpisodeCard`, the "Up next" card the player shows near the
 * end of an episode, counting down to the next one (#1310, ADR 0036).
 *
 * Every test runs on fake timers with `document.visibilityState` set to
 * `visible` unless it says otherwise.
 *
 * Scenarios and the attributes each one checks:
 * 1. The card is a region named `Up next` showing the frame and the next
 *    episode: the region, its one `<img>`'s `src` and `alt` (""), and that its
 *    text holds `Up next`, the episode label and the title.
 * 2. Without `imageUrl` there is no frame: the number of `<img>` elements.
 * 3. An untrusted title is shown as text: the region's text holds the markup
 *    verbatim, and the number of `<b>`, `<script>` and `<img>` elements.
 * 4. The countdown starts at ten and falls by one each second:
 *    `NEXT_EPISODE_COUNTDOWN_SECONDS`, the number in the `Playing in {n}`
 *    text at 0, 999 and 1000 ms and after nine seconds, and `onPlay`'s calls
 *    until then (none).
 * 5. At zero it plays the next episode exactly once: `onPlay`'s call count at
 *    9999 ms, 10 000 ms and 15 s.
 * 6. Not running freezes the countdown and running again resumes it: the
 *    number after 5 s not running, then 1 s after a rerender with `running`,
 *    and `onPlay`'s call count.
 * 7. A hidden tab freezes the countdown and a visible one resumes it: the
 *    number after 2 s, after 5 s hidden, and 1 s after `visibilitychange` back
 *    to `visible`; and a card mounted while hidden stays at ten.
 * 8. `Play now` is a link to the next episode that plays it in place: its
 *    `href`, `onPlay`'s call count after a click, and the click's
 *    `defaultPrevented` (the `fireEvent` return value).
 * 9. The dismiss button is `Watch credits` before the end and `Cancel` after
 *    it, and calls `onDismiss`: the buttons named each way for `ended` false
 *    and true, `onDismiss`'s and `onPlay`'s call counts after a click.
 * 10. Unmounting leaves no timer and plays nothing: `vi.getTimerCount()` after
 *     unmounting and `onPlay`'s call count 20 s later.
 * 11. The hand-over happens once however it is asked for: `onPlay`'s call
 *     count after two clicks on `Play now` and the countdown running out.
 * 12. The progress bar shrinks with the countdown: the inline `width` of
 *     `.next-episode__progress` at the start and after 3 s.
 * 13. The countdown hands over through the latest `onPlay`: after a rerender
 *     with a new callback, each callback's call count once it runs out.
 * 14. A `hidden` card stays mounted out of sight and keeps counting (#1336):
 *     the region (absent from the accessibility tree), the hidden region's
 *     `hidden` attribute, the number after 4 s, `onPlay`'s call count once it
 *     runs out, and the `hidden` attribute after a rerender without it.
 * 15. A Cmd, Ctrl, Shift or Alt click on `Play now` is left to the browser,
 *     so it can open a new tab or window: for each modifier, the `fireEvent`
 *     return value (true: default not prevented) and `onPlay`'s call count
 *     (zero).
 *
 * Out of scope: when the player shows the card and what playing means there
 * (`Player.test.tsx`), and the look (checked by eye in the workshop).
 */
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { flush } from "../testing/async";
import {
  NEXT_EPISODE_COUNTDOWN_SECONDS,
  NextEpisodeCard,
} from "./NextEpisodeCard";
import type { NextUp } from "./nextEpisode";

/** The episode after the one playing, with a frame. */
const NEXT: NextUp = {
  id: "e-22",
  title: "Last Bus to Woodstock",
  episodeLabel: "S2:E2",
  href: "#/play/episode/e-22",
  imageUrl: "/img/img-e-22",
};

/** {@link NEXT} without a frame. */
const NEXT_WITHOUT_FRAME: NextUp = {
  id: "e-22",
  title: "Last Bus to Woodstock",
  episodeLabel: "S2:E2",
  href: "#/play/episode/e-22",
};

/**
 * Sets `document.visibilityState`, firing `visibilitychange` when asked, as a
 * browser does when the tab is hidden or shown again.
 *
 * @param state - The new visibility.
 * @param fire - Whether to fire the event.
 */
function setVisibility(state: DocumentVisibilityState, fire: boolean): void {
  Object.defineProperty(document, "visibilityState", {
    value: state,
    configurable: true,
  });
  if (fire) {
    act(() => {
      fireEvent(document, new Event("visibilitychange"));
    });
  }
}

/**
 * Moves the fake clock on inside `act`.
 *
 * @param ms - How far.
 */
function advance(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

/**
 * Returns the region named `Up next`.
 *
 * @returns The card.
 */
function card(): HTMLElement {
  return screen.getByRole("region", { name: "Up next" });
}

/**
 * Reads the number the card's `Playing in {n}` text shows.
 *
 * @returns The number, or null when the text is absent.
 */
function countdown(): number | null {
  const match = /Playing in (\d+)/.exec(card().textContent ?? "");
  return match?.[1] === undefined ? null : Number(match[1]);
}

/** The props every render starts from: counting, before the end. */
interface CardProps {
  /** The next episode. */
  next: NextUp;
  /** Whether the countdown runs. */
  running: boolean;
  /** Whether the episode has ended. */
  ended: boolean;
  /** Receives the hand-over. */
  onPlay: () => void;
  /** Receives the dismissal. */
  onDismiss: () => void;
  /** Whether the card is out of sight. */
  hidden?: boolean;
}

/**
 * Renders the card with `props` over running, not ended, {@link NEXT} and
 * fresh mocks.
 *
 * @param props - Props over the defaults.
 * @returns The `render` result and the props used.
 */
function renderCard(props: Partial<CardProps> = {}) {
  const used: CardProps = {
    next: NEXT,
    running: true,
    ended: false,
    onPlay: vi.fn(),
    onDismiss: vi.fn(),
    ...props,
  };
  const rendered = render(<NextEpisodeCard {...used} />);
  return { ...rendered, props: used };
}

beforeEach(() => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
  });
  setVisibility("visible", false);
});

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  // Drops the own property setVisibility defined, uncovering jsdom's own.
  Reflect.deleteProperty(document, "visibilityState");
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("NextEpisodeCard", () => {
  it("is a region named Up next showing the frame, the label and the title", () => {
    // Asserts: the region; its img's src and alt; its text holds Up next, the label and the title.
    renderCard();

    const region = card();
    const images = region.querySelectorAll("img");
    expect(images.length).toBe(1);
    expect(images[0]?.getAttribute("src")).toBe("/img/img-e-22");
    expect(images[0]?.getAttribute("alt")).toBe("");
    const text = region.textContent ?? "";
    expect(text).toContain("Up next");
    expect(text).toContain("S2:E2");
    expect(text).toContain("Last Bus to Woodstock");
  });

  it("shows no frame for an episode without one", () => {
    // Asserts: the number of img elements.
    const { container } = renderCard({ next: NEXT_WITHOUT_FRAME });

    expect(card()).toBeDefined();
    expect(container.querySelectorAll("img").length).toBe(0);
  });

  it("shows an untrusted title as text", () => {
    // Asserts: the region's text holds the markup; b, script and img counts.
    const title = '<b>Bold</b><script>alert(1)</script><img src="x">';
    const { container } = renderCard({
      next: { ...NEXT_WITHOUT_FRAME, title },
    });

    expect(card().textContent).toContain(title);
    expect(container.querySelectorAll("b").length).toBe(0);
    expect(container.querySelectorAll("script").length).toBe(0);
    expect(container.querySelectorAll("img").length).toBe(0);
  });

  it("counts down from ten, one a second", () => {
    // Asserts: the constant; the shown number at 0, 999, 1000 ms and 9 s; onPlay calls.
    const { props } = renderCard();

    expect(NEXT_EPISODE_COUNTDOWN_SECONDS).toBe(10);
    expect(countdown()).toBe(10);
    advance(999);
    expect(countdown()).toBe(10);
    advance(1);
    expect(countdown()).toBe(9);
    advance(8_000);
    expect(countdown()).toBe(1);
    expect(props.onPlay).not.toHaveBeenCalled();
  });

  it("plays the next episode exactly once when the countdown reaches zero", () => {
    // Asserts: onPlay call count at 9999 ms, 10 000 ms and 15 s.
    const { props } = renderCard();

    advance(9_999);
    expect(props.onPlay).not.toHaveBeenCalled();
    advance(1);
    expect(props.onPlay).toHaveBeenCalledTimes(1);
    advance(5_000);
    expect(props.onPlay).toHaveBeenCalledTimes(1);
  });

  it("holds the countdown while not running and resumes it when running again", () => {
    // Asserts: the shown number after 5 s not running and 1 s after running; onPlay calls.
    const { props, rerender } = renderCard({ running: false });

    advance(5_000);
    expect(countdown()).toBe(10);

    rerender(<NextEpisodeCard {...props} running />);
    advance(1_000);
    expect(countdown()).toBe(9);

    rerender(<NextEpisodeCard {...props} running={false} />);
    advance(30_000);
    expect(countdown()).toBe(9);
    expect(props.onPlay).not.toHaveBeenCalled();
  });

  it("holds the countdown while the tab is hidden and resumes it when visible", () => {
    // Asserts: the shown number after 2 s, after 5 s hidden, and 1 s after visible again.
    const { props } = renderCard();

    advance(2_000);
    expect(countdown()).toBe(8);

    setVisibility("hidden", true);
    advance(5_000);
    expect(countdown()).toBe(8);

    setVisibility("visible", true);
    advance(1_000);
    expect(countdown()).toBe(7);
    expect(props.onPlay).not.toHaveBeenCalled();
  });

  it("does not count when mounted in a hidden tab", () => {
    // Asserts: the shown number after 20 s hidden; onPlay call count.
    setVisibility("hidden", false);
    const { props } = renderCard();

    advance(20_000);

    expect(countdown()).toBe(10);
    expect(props.onPlay).not.toHaveBeenCalled();
  });

  it("offers Play now as a link to the next episode that plays it in place", () => {
    // Asserts: the link's href; onPlay call count; the click's defaultPrevented.
    const { props } = renderCard({ running: false });
    const link = within(card()).getByRole("link", { name: "Play now" });

    expect(link.getAttribute("href")).toBe(NEXT.href);
    const notPrevented = fireEvent.click(link);

    expect(notPrevented).toBe(false);
    expect(props.onPlay).toHaveBeenCalledTimes(1);
  });

  it.each([
    { ended: false, shown: "Watch credits", absent: "Cancel" },
    { ended: true, shown: "Cancel", absent: "Watch credits" },
  ])(
    "offers $shown when ended is $ended, which dismisses the card",
    ({ ended, shown, absent }) => {
      // Asserts: the buttons named each way; onDismiss and onPlay call counts after a click.
      const { props } = renderCard({ ended });

      expect(screen.queryByRole("button", { name: absent })).toBeNull();
      fireEvent.click(within(card()).getByRole("button", { name: shown }));

      expect(props.onDismiss).toHaveBeenCalledTimes(1);
      expect(props.onPlay).not.toHaveBeenCalled();
    },
  );

  it("leaves no timer behind and plays nothing once unmounted", () => {
    // Asserts: vi.getTimerCount() after unmount; onPlay call count 20 s later.
    const { props, unmount } = renderCard();
    advance(3_000);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
    advance(20_000);
    expect(props.onPlay).not.toHaveBeenCalled();
  });

  it("hands over once, after Play now twice and the countdown running out", () => {
    // Asserts: onPlay call count after two Play now clicks and after 10 s more.
    const { props } = renderCard();
    const link = within(card()).getByRole("link", { name: "Play now" });

    fireEvent.click(link);
    fireEvent.click(link);
    expect(props.onPlay).toHaveBeenCalledTimes(1);

    advance(10_000);
    expect(props.onPlay).toHaveBeenCalledTimes(1);
  });

  it("shrinks the progress bar as the countdown runs", () => {
    // Asserts: the inline width of .next-episode__progress at 0 s and 3 s.
    /**
     * The progress bar's inline width.
     *
     * @param container - The rendered card's container.
     * @returns The width.
     */
    const width = (container: HTMLElement): string | undefined =>
      container.querySelector<HTMLElement>(".next-episode__progress")?.style
        .width;
    const ten = renderCard();
    expect(width(ten.container)).toBe("100%");
    advance(3_000);
    expect(width(ten.container)).toBe("70%");
  });

  it("hands over through the onPlay of the latest render", () => {
    // Asserts: the first and the second onPlay's call counts once the countdown runs out.
    const { props, rerender } = renderCard();
    const latest = vi.fn<() => void>();

    rerender(<NextEpisodeCard {...props} onPlay={latest} />);
    advance(10_000);

    expect(props.onPlay).not.toHaveBeenCalled();
    expect(latest).toHaveBeenCalledTimes(1);
  });

  it("keeps a hidden card mounted out of sight and counting", () => {
    // Asserts: the region; the hidden region's hidden attribute; the number after 4 s; onPlay calls once it runs out; the attribute after a rerender without hidden.
    const { props, rerender } = renderCard({ hidden: true });

    expect(screen.queryByRole("region", { name: "Up next" })).toBeNull();
    // A hidden element has no accessible name, so it is found by its label.
    const region = document.querySelector('section[aria-label="Up next"]');
    expect(region?.hasAttribute("hidden")).toBe(true);

    advance(4_000);
    expect(/Playing in (\d+)/.exec(region?.textContent ?? "")?.[1]).toBe("6");

    rerender(<NextEpisodeCard {...props} hidden={false} />);
    expect(card().hasAttribute("hidden")).toBe(false);
    expect(countdown()).toBe(6);

    rerender(<NextEpisodeCard {...props} hidden />);
    advance(6_000);
    expect(props.onPlay).toHaveBeenCalledTimes(1);
  });

  describe("leaves a modified click on Play now to the browser", () => {
    afterEach(() => {
      // An unprevented link click navigates; drop it so no test inherits it.
      window.location.hash = "";
    });

    it.each([
      { key: "Cmd", init: { metaKey: true } },
      { key: "Ctrl", init: { ctrlKey: true } },
      { key: "Shift", init: { shiftKey: true } },
      { key: "Alt", init: { altKey: true } },
    ])("leaves a $key click to the link", async ({ init }) => {
      // Asserts: the fireEvent return value (true: default not prevented); onPlay's call count (0).
      const { props } = renderCard({ running: false });

      const notPrevented = fireEvent.click(
        within(card()).getByRole("link", { name: "Play now" }),
        init,
      );
      // jsdom follows the unprevented link in a queued task, and flush needs
      // real timers to let it run here.
      vi.useRealTimers();
      await flush();

      expect(notPrevented).toBe(true);
      expect(props.onPlay).not.toHaveBeenCalled();
    });
  });
});
