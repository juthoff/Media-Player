/**
 * Tests for `openInFullscreen`, the click handler of every link that opens
 * the player (#57). On a phone or tablet it asks for full screen in the tap
 * itself: since autoplay (#53) the player's first play is no user gesture,
 * and a browser grants full screen only to one. The document element goes
 * full screen, so full screen outlasts the route change to the player. The
 * link still navigates as usual.
 *
 * Every test clicks a real link rendered by React with the handler as its
 * `onClick`, so the event is the one a link receives. jsdom has neither a
 * Fullscreen API nor `matchMedia`; `../testing/fullscreen` stands them in
 * for each test that needs them, and puts them back after it.
 *
 * Scenarios and the attributes each one checks:
 * 1. A plain tap on a play link on a touch device asks for full screen: the
 *    number of calls to `requestFullscreen` (one), the element called on
 *    (`document.documentElement`), and whether the link still navigates
 *    (`fireEvent.click`'s return value, true).
 * 2. Every form of play link does: for a movie, an episode, `start=resume`,
 *    `start=begin` and an encoded id, `requestFullscreen`'s call count (one)
 *    and the link still navigating.
 * 3. A link that does not open the player does not: for a title's detail,
 *    home, Movies, a search, a hash that names nothing and a link without an
 *    `href`, `requestFullscreen`'s call count (none) and the link still
 *    navigating.
 * 4. A click with Cmd, Ctrl, Shift or Alt held, which opens a new tab or
 *    window, does not: the call count (none) and the link still navigating.
 * 5. A desktop does not: with a fine pointer on a Mac, the call count (none)
 *    and the link still navigating.
 * 6. Nothing is asked while something is already full screen: with the
 *    document element and with another element as `fullscreenElement`, the
 *    call count (none) and the link still navigating.
 * 7. A browser without element full screen (an iPhone) is asked nothing and
 *    the tap still goes through: what the handler threw (nothing) and the
 *    link still navigating.
 * 8. A refused request is swallowed: no unhandled rejection, the calls to
 *    every `console` method (none), what the handler threw (nothing) and
 *    the call count (one).
 * 9. A request that returns nothing, as an older browser's does, is not an
 *    error: what the handler threw (nothing), the call count (one) and the
 *    link still navigating.
 *
 * Out of scope: which links use the handler (the tests of `TitleCard`,
 * `Billboard` and `TitleDetail`), how the device is told
 * (`touchDevice.test.ts`), what the player does once open
 * (`player/Player.test.tsx`), and the navigation itself, which jsdom does
 * not perform in a way that matters here.
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createElement, type MouseEvent } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { openInFullscreen } from "./openInFullscreen";
import { flush } from "./testing/async";
import { stubDevice, stubElementFullscreen } from "./testing/fullscreen";

/** The text of the one link each test renders. */
const LINK_TEXT = "Open";

/** A play link of the plainest form, a card's Play. */
const PLAY_HREF = "#/play/movie/42";

/** The console methods a refused request could be reported through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/** What became of one click on a link handled by `openInFullscreen`. */
interface Clicked {
  /** Whether the link's navigation was left to the browser (default not prevented). */
  navigates: boolean;
  /** What the handler threw, if anything. */
  thrown: unknown[];
}

/**
 * Renders one link whose `onClick` hands the click to `openInFullscreen`,
 * recording anything it throws, and clicks it with `init`.
 *
 * @param href - The link's `href`, or null for a link without one.
 * @param init - The modifier keys the click carries.
 * @returns Whether the link still navigates, and what was thrown.
 */
function clickLink(href: string | null, init: MouseEventInit = {}): Clicked {
  const thrown: unknown[] = [];
  /**
   * Passes the click on, catching a throw the test would otherwise only see
   * as an uncaught error React reports after the click.
   *
   * @param event - The link's click.
   */
  const onClick = (event: MouseEvent<HTMLAnchorElement>): void => {
    try {
      openInFullscreen(event);
    } catch (error) {
      thrown.push(error);
    }
  };
  render(
    createElement(
      "a",
      href === null ? { onClick } : { href, onClick },
      LINK_TEXT,
    ),
  );
  // fireEvent returns false when a handler called preventDefault.
  const navigates = fireEvent.click(screen.getByText(LINK_TEXT), init);
  return { navigates, thrown };
}

describe("openInFullscreen on a touch device", () => {
  it("asks for the document element's full screen from a play link", () => {
    // Asserts: requestFullscreen's call count and the element called on; the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();

    const { navigates } = clickLink(PLAY_HREF);

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);
    expect(navigates).toBe(true);
  });

  it.each([
    { form: "a movie", href: "#/play/movie/42" },
    { form: "an episode", href: "#/play/episode/e-1" },
    { form: "a resume", href: "#/play/episode/e-1?start=resume" },
    { form: "a start over", href: "#/play/movie/42?start=begin" },
    { form: "an encoded id", href: "#/play/movie/a%2Fb" },
  ])("asks from the play link of $form", ({ href }) => {
    // Asserts: requestFullscreen's call count; the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();

    const { navigates } = clickLink(href);

    expect(request).toHaveBeenCalledTimes(1);
    expect(navigates).toBe(true);
  });

  it.each([
    { target: "a title's detail", href: "#/title/movie/42" },
    { target: "home", href: "#/" },
    { target: "Movies", href: "#/movies" },
    { target: "a search", href: "#/search?q=noir" },
    { target: "a hash that names nothing", href: "#/play/movie" },
    { target: "no href at all", href: null },
  ])("asks nothing from a link to $target", ({ href }) => {
    // Asserts: requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();

    const { navigates, thrown } = clickLink(href);

    expect(thrown).toEqual([]);
    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });

  it.each([
    { key: "Cmd", init: { metaKey: true } },
    { key: "Ctrl", init: { ctrlKey: true } },
    { key: "Shift", init: { shiftKey: true } },
    { key: "Alt", init: { altKey: true } },
  ])("asks nothing from a click with $key held", ({ init }) => {
    // Asserts: requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();

    const { navigates } = clickLink(PLAY_HREF, init);

    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });

  it.each([{ holder: "the document element" }, { holder: "another element" }])(
    "asks nothing while $holder is full screen",
    ({ holder }) => {
      // Asserts: requestFullscreen's call count (none); the click's default not prevented.
      stubDevice("touch");
      const { request, setFullscreenElement } = stubElementFullscreen();
      setFullscreenElement(
        holder === "the document element"
          ? document.documentElement
          : document.createElement("div"),
      );

      const { navigates } = clickLink(PLAY_HREF);

      expect(request).not.toHaveBeenCalled();
      expect(navigates).toBe(true);
    },
  );

  it("asks nothing and lets the tap through where no element can go full screen, as on an iPhone", () => {
    // Asserts: what the handler threw (nothing); the click's default not prevented.
    stubDevice("touch");
    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");

    const { navigates, thrown } = clickLink(PLAY_HREF);

    expect(thrown).toEqual([]);
    expect(navigates).toBe(true);
  });

  it("swallows a refused request quietly", async () => {
    // Asserts: no unhandled rejection; calls to every console method (none); what the handler threw (nothing); requestFullscreen's call count.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    request.mockImplementation(() =>
      Promise.reject(new TypeError("fullscreen refused")),
    );

    const { thrown } = clickLink(PLAY_HREF);
    // Lets the rejection's handlers run; a leaked one fails the run.
    await flush();

    expect(thrown).toEqual([]);
    expect(request).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("takes a request that returns nothing, as an older browser's does", () => {
    // Asserts: what the handler threw (nothing); requestFullscreen's call count; the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    // The lib type promises a Promise; an older browser returns undefined.
    request.mockReturnValue(undefined as unknown as Promise<void>);

    const { navigates, thrown } = clickLink(PLAY_HREF);

    expect(thrown).toEqual([]);
    expect(request).toHaveBeenCalledTimes(1);
    expect(navigates).toBe(true);
  });
});

describe("openInFullscreen on a desktop", () => {
  it("asks nothing from a play link", () => {
    // Asserts: requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("desktop");
    const { request } = stubElementFullscreen();

    const { navigates } = clickLink(PLAY_HREF);

    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });
});
