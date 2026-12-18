/**
 * Tests for `fullscreen`, the one place that knows the player's full screen
 * is the document element's (#76): whether it can be asked for, asking for
 * it, leaving it, and reading whether it, or anything, is full screen. The
 * link that opens the player, the player's own button and Escape, and the app
 * leaving the player all go through it, so a browser whose Fullscreen API
 * answers without a promise, or lacks part of it, is handled once, here.
 *
 * jsdom has no Fullscreen API; `./testing/fullscreen` stands it in for each
 * test that needs it, and puts it back after it. A test that leaves it out is
 * a browser without element full screen, as on an iPhone.
 *
 * Scenarios and the attributes each one checks:
 * 1. Element full screen is offered where elements have `requestFullscreen`:
 *    `canRequestDocumentFullscreen()` with it (true) and without it (false).
 * 2. A request asks for the document element's full screen: the number of
 *    `requestFullscreen` calls (one), the element called on
 *    (`document.documentElement`), and `exitFullscreen`'s call count (none).
 * 3. A request does not look at what is full screen; its callers do: with
 *    another element full screen, `requestFullscreen`'s call count (one).
 * 4. A request where no element can go full screen is no error: what the call
 *    threw (nothing).
 * 5. A request that returns nothing, as an older browser's does, is no
 *    error: what the call threw (nothing) and `requestFullscreen`'s call
 *    count (one).
 * 6. A refused request is swallowed: no unhandled rejection once pending
 *    callbacks have run, what the call threw (nothing), and the call count
 *    (one).
 * 7. Leaving asks the document to exit full screen: the number of
 *    `exitFullscreen` calls (one) and `requestFullscreen`'s (none).
 * 8. Leaving does not look at what is full screen; its callers do: with
 *    nothing full screen, `exitFullscreen`'s call count (one).
 * 9. Leaving in a browser without `exitFullscreen` is no error: what the call
 *    threw (nothing).
 * 10. An exit that returns nothing is no error: what the call threw (nothing)
 *     and `exitFullscreen`'s call count (one).
 * 11. A refused exit is swallowed: no unhandled rejection once pending
 *     callbacks have run, what the call threw (nothing), and the call count
 *     (one).
 * 12. The player's full screen is the document element's alone:
 *     `isDocumentFullscreen()` with nothing full screen (false), the document
 *     element (true), another element (false), and in a browser with no
 *     `fullscreenElement` at all (false).
 * 13. Anything full screen counts for the callers that must not ask twice:
 *     `isAnythingFullscreen()` with nothing full screen (false), the document
 *     element (true), another element (true), and in a browser with no
 *     `fullscreenElement` at all (false).
 *
 * Out of scope: which of the three callers asks or leaves, and when
 * (`openInFullscreen.test.ts`, `player/useFullscreen.test.ts`,
 * `App.test.tsx`); Safari's own player for a video on an iPhone, which
 * `player/useFullscreen.ts` owns; and how a real browser grants, refuses and
 * announces full screen, which is checked by eye.
 */
import { describe, expect, it } from "vitest";

import {
  canRequestDocumentFullscreen,
  exitDocumentFullscreen,
  isAnythingFullscreen,
  isDocumentFullscreen,
  requestDocumentFullscreen,
} from "./fullscreen";
import { flush } from "./testing/async";
import { stubElementFullscreen } from "./testing/fullscreen";

describe("canRequestDocumentFullscreen", () => {
  it("is true where elements have requestFullscreen", () => {
    // Asserts: canRequestDocumentFullscreen().
    stubElementFullscreen();

    expect(canRequestDocumentFullscreen()).toBe(true);
  });

  it("is false where no element can go full screen, as on an iPhone", () => {
    // Asserts: canRequestDocumentFullscreen().
    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");

    expect(canRequestDocumentFullscreen()).toBe(false);
  });
});

describe("requestDocumentFullscreen", () => {
  it("asks for the document element's full screen", () => {
    // Asserts: requestFullscreen's call count and the element called on; exitFullscreen's call count.
    const { request, exit } = stubElementFullscreen();

    requestDocumentFullscreen();

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);
    expect(exit).not.toHaveBeenCalled();
  });

  it("asks even while another element is full screen, leaving that check to its callers", () => {
    // Asserts: requestFullscreen's call count.
    const { request, setFullscreenElement } = stubElementFullscreen();
    setFullscreenElement(document.createElement("div"));

    requestDocumentFullscreen();

    expect(request).toHaveBeenCalledTimes(1);
  });

  it("does nothing where no element can go full screen, as on an iPhone", () => {
    // Asserts: what the call threw (nothing).
    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");

    expect(() => requestDocumentFullscreen()).not.toThrow();
  });

  it("takes a request that returns nothing, as an older browser's does", () => {
    // Asserts: what the call threw (nothing); requestFullscreen's call count.
    const { request } = stubElementFullscreen();
    // The lib type promises a Promise; an older browser returns undefined.
    request.mockReturnValue(undefined as unknown as Promise<void>);

    expect(() => requestDocumentFullscreen()).not.toThrow();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("swallows a refused request", async () => {
    // Asserts: no unhandled rejection; what the call threw (nothing); requestFullscreen's call count.
    const { request } = stubElementFullscreen();
    request.mockImplementation(() =>
      Promise.reject(new TypeError("fullscreen refused")),
    );

    expect(() => requestDocumentFullscreen()).not.toThrow();
    // Lets the rejection's handlers run; a leaked one fails the run.
    await flush();

    expect(request).toHaveBeenCalledTimes(1);
  });
});

describe("exitDocumentFullscreen", () => {
  it("asks the document to leave full screen", () => {
    // Asserts: exitFullscreen's and requestFullscreen's call counts.
    const { request, exit, setFullscreenElement } = stubElementFullscreen();
    setFullscreenElement(document.documentElement);

    exitDocumentFullscreen();

    expect(exit).toHaveBeenCalledTimes(1);
    expect(request).not.toHaveBeenCalled();
  });

  it("asks even with nothing full screen, leaving that check to its callers", () => {
    // Asserts: exitFullscreen's call count.
    const { exit } = stubElementFullscreen();

    exitDocumentFullscreen();

    expect(exit).toHaveBeenCalledTimes(1);
  });

  it("does nothing in a browser without exitFullscreen", () => {
    // Asserts: what the call threw (nothing).
    const { setFullscreenElement } = stubElementFullscreen();
    Reflect.deleteProperty(document, "exitFullscreen");
    expect(typeof document.exitFullscreen).toBe("undefined");
    setFullscreenElement(document.documentElement);

    expect(() => exitDocumentFullscreen()).not.toThrow();
  });

  it("takes an exit that returns nothing, as an older browser's does", () => {
    // Asserts: what the call threw (nothing); exitFullscreen's call count.
    const { exit, setFullscreenElement } = stubElementFullscreen();
    // The lib type promises a Promise; an older browser returns undefined.
    exit.mockReturnValue(undefined as unknown as Promise<void>);
    setFullscreenElement(document.documentElement);

    expect(() => exitDocumentFullscreen()).not.toThrow();
    expect(exit).toHaveBeenCalledTimes(1);
  });

  it("swallows a refused exit", async () => {
    // Asserts: no unhandled rejection; what the call threw (nothing); exitFullscreen's call count.
    const { exit } = stubElementFullscreen();
    exit.mockImplementation(() =>
      Promise.reject(new TypeError("not in full screen")),
    );

    expect(() => exitDocumentFullscreen()).not.toThrow();
    // Lets the rejection's handlers run; a leaked one fails the run.
    await flush();

    expect(exit).toHaveBeenCalledTimes(1);
  });
});

describe("isDocumentFullscreen", () => {
  it.each([
    { holder: "nothing", element: () => null, expected: false },
    {
      holder: "the document element",
      element: () => document.documentElement,
      expected: true,
    },
    {
      holder: "another element",
      element: () => document.createElement("div"),
      expected: false,
    },
  ])("is $expected while $holder is full screen", ({ element, expected }) => {
    // Asserts: isDocumentFullscreen().
    const { setFullscreenElement } = stubElementFullscreen();
    setFullscreenElement(element());

    expect(isDocumentFullscreen()).toBe(expected);
  });

  it("is false in a browser with no fullscreenElement at all", () => {
    // Asserts: isDocumentFullscreen().
    expect(document.fullscreenElement).toBeUndefined();

    expect(isDocumentFullscreen()).toBe(false);
  });
});

describe("isAnythingFullscreen", () => {
  it.each([
    { holder: "nothing", element: () => null, expected: false },
    {
      holder: "the document element",
      element: () => document.documentElement,
      expected: true,
    },
    {
      holder: "another element",
      element: () => document.createElement("div"),
      expected: true,
    },
  ])("is $expected while $holder is full screen", ({ element, expected }) => {
    // Asserts: isAnythingFullscreen().
    const { setFullscreenElement } = stubElementFullscreen();
    setFullscreenElement(element());

    expect(isAnythingFullscreen()).toBe(expected);
  });

  it("is false in a browser with no fullscreenElement at all", () => {
    // Asserts: isAnythingFullscreen().
    expect(document.fullscreenElement).toBeUndefined();

    expect(isAnythingFullscreen()).toBe(false);
  });
});
