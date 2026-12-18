/**
 * Tests for `useFullscreen`, the hook behind the player's full screen: the
 * document element's full screen where the browser offers element full
 * screen, Safari's own player for the video on an iPhone, else none (#1308,
 * #1553). The document element, not the player's stage, is what goes full
 * screen (#57): a link's tap may have put it there before the player
 * mounted, and it stays across the route change and a next-episode
 * hand-over.
 *
 * jsdom has no Fullscreen API, so each test says what the browser offers:
 * `requestFullscreen` on every element (a mock, or absent) and
 * `webkitEnterFullscreen` on every `<video>` (a mock, or absent); and gives
 * `document` a settable `fullscreenElement` and a mocked `exitFullscreen`.
 * Every stand-in is put back as it was when the test finishes. The video is
 * a detached element in a ref.
 *
 * Scenarios and the attributes each one checks:
 * 1. Full screen starts off: `fullscreen` on mount with nothing full screen.
 * 2. `fullscreen` follows `fullscreenchange`: true once the document element
 *    is the full-screen element, false once another element is, false after
 *    leaving.
 * 3. Unmounting removes the `fullscreenchange` listener: the listener passed
 *    to `removeEventListener` is the one added.
 * 4. Whether full screen is offered depends on the browser: `canFullscreen`
 *    with element full screen, with only Safari's player, with both and with
 *    neither.
 * 5. What the browser offers is read at render: `canFullscreen` after a
 *    rerender once element full screen appears.
 * 6. Toggling enters the document element's full screen when out of it: the
 *    number of `requestFullscreen` calls and the element called on
 *    (`document.documentElement`), and of `exitFullscreen` calls.
 * 7. Toggling leaves full screen when in it, whichever element holds it:
 *    `exitFullscreen`'s and `requestFullscreen`'s call counts, for the
 *    document element and for another element.
 * 8. On an iPhone toggling hands the video to Safari's player: the number of
 *    `webkitEnterFullscreen` calls and the element called on.
 * 9. Where both are offered, element full screen wins: both mocks' call
 *    counts.
 * 10. Toggling does nothing where neither is offered, or on an iPhone without
 *     a video: no throw, and the mocks' call counts.
 * 11. A refused request or exit is swallowed: no unhandled rejection, and the
 *     mock's call count.
 * 12. Leaving for Escape says whether there was full screen to leave: the
 *     result and `exitFullscreen`'s call count, in and out of full screen.
 *
 * Leaving full screen is reported to `onExit` (#30):
 * 13. A `fullscreenchange` that takes the document element out of full
 *     screen calls `onExit` once; one from none to none, another element
 *     taking and leaving full screen, or a change from one other element to
 *     another, does not: `onExit`'s call count after each.
 * 14. Safari's player closing, the video's `webkitendfullscreen`, calls
 *     `onExit`: its call count.
 * 15. Unmounting removes both listeners: the `fullscreenchange` listener
 *     passed to the document's `removeEventListener` and the
 *     `webkitendfullscreen` one passed to the video's are the ones added.
 * 16. The latest `onExit` is the one called: after a rerender with a new
 *     callback, the old one's and the new one's call counts.
 *
 * Mounted while the document element is already full screen, as a link's
 * tap on a phone or tablet leaves it (#57):
 * 17. `fullscreen` starts true: `fullscreen` in the first render and in
 *     every render after it, and false in each while another element is the
 *     full-screen element.
 * 18. Full screen ending calls `onExit` once: its call count after the
 *     `fullscreenchange` to none (one), and after a later one from none to
 *     none (still one).
 * 19. Another element that was full screen at mount leaving it is no exit:
 *     `onExit`'s call count after the `fullscreenchange` to none (none).
 *
 * `fullscreen` is read from the document, not from the events seen so far
 * (#57), so it cannot go stale when full screen begins between a render and
 * the listener being added:
 * 20. A document element made full screen with no `fullscreenchange` yet is
 *     seen at the next render: `fullscreen` before and after a rerender.
 * 21. Full screen entered after the first render but before its effects run
 *     is seen without a rerender of the test's own: `fullscreen` in the first
 *     render (false) and once mounted (true); and its end is an exit:
 *     `onExit`'s call count after the `fullscreenchange` to none (one).
 * 22. `onExit` follows events, not renders: a full screen that began after
 *     mount with no `fullscreenchange` announcing it, seen through a
 *     rerender, ends with a `fullscreenchange` to none without calling it:
 *     `fullscreen` after the rerender (true) and after the end (false), and
 *     `onExit`'s call count (none). A browser always announces the start, so
 *     this is the stand-in's sequence, not a real one.
 * 23. Announced late, as a browser announces it, that start makes its end an
 *     exit: `onExit`'s call count after the late `fullscreenchange` (none)
 *     and after the one to none (one).
 *
 * A browser whose Fullscreen API answers without a promise, as an older one
 * does, or that has no `document.exitFullscreen`, neither breaks the button
 * nor Escape (#76):
 * 24. Toggling into full screen with a `requestFullscreen` that returns
 *     nothing: what the call threw (nothing) and `requestFullscreen`'s call
 *     count (one).
 * 25. Toggling and leaving while full screen with an `exitFullscreen` that
 *     returns nothing: what each call threw (nothing), `exitFullscreen`'s
 *     call count (one each), and `leaveFullscreen`'s result (true).
 * 26. Toggling and leaving while full screen without `exitFullscreen`: what
 *     each call threw (nothing).
 *
 * Out of scope: the full-screen button's name and Escape's layers
 * (`Player.test.tsx`), the link that asks for full screen in its tap
 * (`../openInFullscreen.test.ts`), and how a real browser and Safari's
 * player behave, which is checked by eye.
 */
import type { RefObject } from "react";

import { cleanup, fireEvent, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { flush, nth } from "../testing/async";

import { useFullscreen, type WebkitVideo } from "./useFullscreen";

/**
 * Replaces `name` on `target` for the current test with `descriptor`, and
 * puts the original back, or removes the stand-in where there was none, when
 * the test finishes, pass or fail.
 *
 * @param target - The object to change: a prototype or `document`.
 * @param name - The property.
 * @param descriptor - The stand-in.
 */
function stubProperty(
  target: object,
  name: string,
  descriptor: PropertyDescriptor,
): void {
  const original = Object.getOwnPropertyDescriptor(target, name);
  Object.defineProperty(target, name, { configurable: true, ...descriptor });
  onTestFinished(() => {
    if (original === undefined) {
      Reflect.deleteProperty(target, name);
    } else {
      Object.defineProperty(target, name, original);
    }
  });
}

/** What a browser offers, each as a mock or absent. */
interface Offers {
  /** Element full screen: `requestFullscreen` on every element. */
  element: boolean;
  /** Safari's player: `webkitEnterFullscreen` on every `<video>`. */
  video: boolean;
}

/**
 * Makes the browser offer what `offers` names, and gives `document` a
 * settable `fullscreenElement` (null to start) and a resolving
 * `exitFullscreen`.
 *
 * @param offers - Which of the two the browser has.
 * @returns The `requestFullscreen`, `webkitEnterFullscreen` and
 *   `exitFullscreen` mocks; `setFullscreenElement`, which sets the
 *   document's full-screen element and fires `fullscreenchange` (called
 *   before the hook mounts, it is the full screen the hook mounts into); and
 *   `setFullscreenElementQuietly`, which sets it and fires nothing, the
 *   moment before a browser's `fullscreenchange` is dispatched.
 */
function browser(offers: Offers) {
  const request = vi.fn<() => Promise<void>>(() => Promise.resolve());
  const enter = vi.fn<() => void>();
  const exit = vi.fn<() => Promise<void>>(() => Promise.resolve());
  stubProperty(HTMLElement.prototype, "requestFullscreen", {
    value: offers.element ? request : undefined,
    writable: true,
  });
  stubProperty(HTMLVideoElement.prototype, "webkitEnterFullscreen", {
    value: offers.video ? enter : undefined,
    writable: true,
  });
  let current: Element | null = null;
  stubProperty(document, "fullscreenElement", { get: () => current });
  stubProperty(document, "exitFullscreen", { value: exit, writable: true });
  return {
    request,
    enter,
    exit,
    setFullscreenElement: (element: Element | null): void => {
      current = element;
      fireEvent(document, new Event("fullscreenchange"));
    },
    setFullscreenElementQuietly: (element: Element | null): void => {
      current = element;
    },
  };
}

/** The hook's arguments, as props so a rerender can change them. */
interface Props {
  /** The player's `<video>`. */
  video: RefObject<WebkitVideo | null>;
  /** Told when full screen is left, if given. */
  onExit?: () => void;
}

/**
 * Renders `useFullscreen` on a detached video, or on an empty ref.
 *
 * @param elements - Whether the ref holds the video; it does by default.
 * @param onExit - The hook's `onExit`, if any.
 * @returns The `renderHook` result, the video and the props rendered with,
 *   for a rerender with the same ref.
 */
function renderFullscreen(
  elements: { video?: boolean } = {},
  onExit?: () => void,
) {
  const video = document.createElement("video");
  const props: Props = {
    video: { current: elements.video === false ? null : video },
    onExit,
  };
  const rendered = renderHook(
    (refs: Props) => useFullscreen(refs.video, refs.onExit),
    { initialProps: props },
  );
  return { ...rendered, video, props };
}

/**
 * Renders `useFullscreen` on a detached video like {@link renderFullscreen},
 * recording `fullscreen` at every render, and runs `afterFirstRender` right
 * after the first one: before React commits it and runs its effects.
 *
 * @param onExit - The hook's `onExit`, if any.
 * @param afterFirstRender - Run once, inside the first render, after the hook.
 * @returns The `renderHook` result and `seen`, `fullscreen` at each render in
 *   order.
 */
function renderRecording(onExit?: () => void, afterFirstRender?: () => void) {
  const video: RefObject<WebkitVideo | null> = {
    current: document.createElement("video"),
  };
  const seen: boolean[] = [];
  const rendered = renderHook(() => {
    const state = useFullscreen(video, onExit);
    seen.push(state.fullscreen);
    if (seen.length === 1) {
      afterFirstRender?.();
    }
    return state;
  });
  return { ...rendered, seen };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("useFullscreen state", () => {
  it("starts out of full screen", () => {
    // Asserts: fullscreen on mount.
    browser({ element: true, video: false });

    const { result } = renderFullscreen();

    expect(result.current.fullscreen).toBe(false);
  });

  it("follows fullscreenchange to the document element, to another element and out", () => {
    // Asserts: fullscreen after each fullscreenchange.
    const { setFullscreenElement } = browser({ element: true, video: false });
    const { result } = renderFullscreen();

    setFullscreenElement(document.documentElement);
    expect(result.current.fullscreen).toBe(true);

    setFullscreenElement(document.createElement("div"));
    expect(result.current.fullscreen).toBe(false);

    setFullscreenElement(document.documentElement);
    setFullscreenElement(null);
    expect(result.current.fullscreen).toBe(false);
  });

  it("removes its fullscreenchange listener when it unmounts", () => {
    // Asserts: the listener passed to removeEventListener is the one added.
    browser({ element: true, video: false });
    const add = vi.spyOn(document, "addEventListener");
    const remove = vi.spyOn(document, "removeEventListener");
    const { unmount } = renderFullscreen();
    const added = add.mock.calls.find(([type]) => type === "fullscreenchange");
    expect(added).toBeDefined();

    unmount();

    expect(remove).toHaveBeenCalledWith("fullscreenchange", added?.[1]);
  });
});

describe("useFullscreen canFullscreen", () => {
  it.each([
    {
      browserKind: "element full screen",
      element: true,
      video: false,
      can: true,
    },
    {
      browserKind: "only Safari's player",
      element: false,
      video: true,
      can: true,
    },
    { browserKind: "both", element: true, video: true, can: true },
    { browserKind: "neither", element: false, video: false, can: false },
  ])("is $can with $browserKind", ({ element, video, can }) => {
    // Asserts: canFullscreen.
    browser({ element, video });

    const { result } = renderFullscreen();

    expect(result.current.canFullscreen).toBe(can);
  });

  it("is read again at each render", () => {
    // Asserts: canFullscreen before and after a rerender once element full screen appears.
    browser({ element: false, video: false });
    const { result, rerender, props } = renderFullscreen();
    expect(result.current.canFullscreen).toBe(false);

    HTMLElement.prototype.requestFullscreen = vi.fn(() => Promise.resolve());
    rerender(props);

    expect(result.current.canFullscreen).toBe(true);
  });
});

describe("useFullscreen toggleFullscreen", () => {
  it("enters the document element's full screen when out of it", () => {
    // Asserts: requestFullscreen's call count and the element called on; exitFullscreen's call count.
    const { request, exit } = browser({ element: true, video: false });
    const { result } = renderFullscreen();

    result.current.toggleFullscreen();

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);
    expect(exit).not.toHaveBeenCalled();
  });

  it.each([{ holder: "the document element" }, { holder: "another element" }])(
    "leaves full screen when $holder holds it",
    ({ holder }) => {
      // Asserts: exitFullscreen's and requestFullscreen's call counts.
      const { request, exit, setFullscreenElement } = browser({
        element: true,
        video: false,
      });
      const { result } = renderFullscreen();
      setFullscreenElement(
        holder === "the document element"
          ? document.documentElement
          : document.createElement("div"),
      );

      result.current.toggleFullscreen();

      expect(exit).toHaveBeenCalledTimes(1);
      expect(request).not.toHaveBeenCalled();
    },
  );

  it("hands the video to Safari's player on an iPhone", () => {
    // Asserts: webkitEnterFullscreen's call count and the element called on.
    const { enter } = browser({ element: false, video: true });
    const { result, video } = renderFullscreen();

    result.current.toggleFullscreen();

    expect(enter).toHaveBeenCalledTimes(1);
    expect(enter.mock.contexts[0]).toBe(video);
  });

  it("uses element full screen where both are offered", () => {
    // Asserts: requestFullscreen's and webkitEnterFullscreen's call counts.
    const { request, enter } = browser({ element: true, video: true });
    const { result } = renderFullscreen();

    result.current.toggleFullscreen();

    expect(request).toHaveBeenCalledTimes(1);
    expect(enter).not.toHaveBeenCalled();
  });

  it("does nothing where neither is offered", () => {
    // Asserts: no throw; exitFullscreen's call count.
    const { exit } = browser({ element: false, video: false });
    const { result } = renderFullscreen();

    expect(() => result.current.toggleFullscreen()).not.toThrow();
    expect(exit).not.toHaveBeenCalled();
  });

  it("does nothing on an iPhone without a video", () => {
    // Asserts: no throw; webkitEnterFullscreen's call count.
    const { enter } = browser({ element: false, video: true });
    const { result } = renderFullscreen({ video: false });

    expect(() => result.current.toggleFullscreen()).not.toThrow();
    expect(enter).not.toHaveBeenCalled();
  });

  it("swallows a refused request", async () => {
    // Asserts: no unhandled rejection; requestFullscreen's call count.
    const { request } = browser({ element: true, video: false });
    request.mockImplementation(() =>
      Promise.reject(new TypeError("fullscreen refused")),
    );
    const { result } = renderFullscreen();

    result.current.toggleFullscreen();
    await flush();

    expect(request).toHaveBeenCalledTimes(1);
  });

  it("swallows a refused exit", async () => {
    // Asserts: no unhandled rejection; exitFullscreen's call count.
    const { exit, setFullscreenElement } = browser({
      element: true,
      video: false,
    });
    exit.mockImplementation(() =>
      Promise.reject(new TypeError("not in full screen")),
    );
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    result.current.toggleFullscreen();
    await flush();

    expect(exit).toHaveBeenCalledTimes(1);
  });
});

describe("useFullscreen leaveFullscreen", () => {
  it("leaves full screen and says there was some to leave", () => {
    // Asserts: the result; exitFullscreen's call count.
    const { exit, setFullscreenElement } = browser({
      element: true,
      video: false,
    });
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    const left = result.current.leaveFullscreen();

    expect(left).toBe(true);
    expect(exit).toHaveBeenCalledTimes(1);
  });

  it("says there was nothing to leave when out of full screen", () => {
    // Asserts: the result; exitFullscreen's call count.
    const { exit } = browser({ element: true, video: false });
    const { result } = renderFullscreen();

    const left = result.current.leaveFullscreen();

    expect(left).toBe(false);
    expect(exit).not.toHaveBeenCalled();
  });

  it("swallows a refused exit", async () => {
    // Asserts: no unhandled rejection; the result; exitFullscreen's call count.
    const { exit, setFullscreenElement } = browser({
      element: true,
      video: false,
    });
    exit.mockImplementation(() =>
      Promise.reject(new TypeError("not in full screen")),
    );
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    const left = result.current.leaveFullscreen();
    await flush();

    expect(left).toBe(true);
    expect(exit).toHaveBeenCalledTimes(1);
  });
});

describe("useFullscreen onExit", () => {
  it("is called once when the document element leaves full screen", () => {
    // Asserts: onExit's call count after the document element enters and after it leaves.
    const { setFullscreenElement } = browser({ element: true, video: false });
    const onExit = vi.fn<() => void>();
    renderFullscreen({}, onExit);

    setFullscreenElement(document.documentElement);
    expect(onExit).not.toHaveBeenCalled();

    setFullscreenElement(null);
    expect(onExit).toHaveBeenCalledTimes(1);
  });

  it("is not called by a change from none to none", () => {
    // Asserts: onExit's call count (none).
    const { setFullscreenElement } = browser({ element: true, video: false });
    const onExit = vi.fn<() => void>();
    renderFullscreen({}, onExit);

    setFullscreenElement(null);

    expect(onExit).not.toHaveBeenCalled();
  });

  it("is not called when another element takes and leaves full screen", () => {
    // Asserts: onExit's call count (none) after another element enters and after it leaves.
    const { setFullscreenElement } = browser({ element: true, video: false });
    const onExit = vi.fn<() => void>();
    renderFullscreen({}, onExit);

    setFullscreenElement(document.createElement("div"));
    setFullscreenElement(null);

    expect(onExit).not.toHaveBeenCalled();
  });

  it("is not called by a change from one other element to another", () => {
    // Asserts: onExit's call count (none) after full screen passes between two other elements.
    const { setFullscreenElement } = browser({ element: true, video: false });
    const onExit = vi.fn<() => void>();
    renderFullscreen({}, onExit);

    setFullscreenElement(document.createElement("div"));
    setFullscreenElement(document.createElement("section"));

    expect(onExit).not.toHaveBeenCalled();
  });

  it("is called when Safari's player for the video closes", () => {
    // Asserts: onExit's call count after webkitendfullscreen on the video.
    browser({ element: false, video: true });
    const onExit = vi.fn<() => void>();
    const { video } = renderFullscreen({}, onExit);

    fireEvent(video, new Event("webkitendfullscreen"));

    expect(onExit).toHaveBeenCalledTimes(1);
  });

  it("stops listening for both kinds of exit when it unmounts", () => {
    // Asserts: the fullscreenchange and webkitendfullscreen listeners removed are the ones added, on the document and the video.
    browser({ element: true, video: true });
    const add = vi.spyOn(EventTarget.prototype, "addEventListener");
    const remove = vi.spyOn(EventTarget.prototype, "removeEventListener");
    const { unmount, video } = renderFullscreen({}, vi.fn<() => void>());
    /** The listener for `type` first added on `target`, if any. */
    const addedOn = (target: EventTarget, type: string): unknown =>
      add.mock.calls.find(
        ([added], call) => added === type && add.mock.contexts[call] === target,
      )?.[1];
    const change = addedOn(document, "fullscreenchange");
    const end = addedOn(video, "webkitendfullscreen");
    expect(change).toBeDefined();
    expect(end).toBeDefined();

    unmount();

    /** Whether `listener` for `type` was removed from `target`. */
    const removedOn = (target: EventTarget, type: string, listener: unknown) =>
      remove.mock.calls.some(
        ([removed, handler], call) =>
          removed === type &&
          handler === listener &&
          remove.mock.contexts[call] === target,
      );
    expect(removedOn(document, "fullscreenchange", change)).toBe(true);
    expect(removedOn(video, "webkitendfullscreen", end)).toBe(true);
  });

  it("calls the latest onExit after a rerender", () => {
    // Asserts: the first and the second onExit's call counts after the document element leaves full screen.
    const { setFullscreenElement } = browser({ element: true, video: false });
    const first = vi.fn<() => void>();
    const second = vi.fn<() => void>();
    const { rerender, props } = renderFullscreen({}, first);

    rerender({ ...props, onExit: second });
    setFullscreenElement(document.documentElement);
    setFullscreenElement(null);

    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
  });
});

describe("useFullscreen mounted while already full screen (#57)", () => {
  it.each([
    { holder: "the document element", expected: true },
    { holder: "another element", expected: false },
  ])(
    "starts with fullscreen $expected while $holder is full screen",
    ({ holder, expected }) => {
      // Asserts: fullscreen in the first render, in every render, and once mounted.
      const { setFullscreenElement } = browser({ element: true, video: false });
      setFullscreenElement(
        holder === "the document element"
          ? document.documentElement
          : document.createElement("div"),
      );

      const { result, seen } = renderRecording();

      expect(nth(seen, 0)).toBe(expected);
      expect(seen.filter((fullscreen) => fullscreen !== expected)).toEqual([]);
      expect(result.current.fullscreen).toBe(expected);
    },
  );

  it("calls onExit once when the full screen it mounted into ends", () => {
    // Asserts: onExit's call count after the fullscreenchange to none, and after a later one from none to none.
    const { setFullscreenElement } = browser({ element: true, video: false });
    setFullscreenElement(document.documentElement);
    const onExit = vi.fn<() => void>();
    const { result } = renderFullscreen({}, onExit);

    setFullscreenElement(null);
    expect(onExit).toHaveBeenCalledTimes(1);
    expect(result.current.fullscreen).toBe(false);

    setFullscreenElement(null);
    expect(onExit).toHaveBeenCalledTimes(1);
  });

  it("does not call onExit when another element full screen at mount leaves it", () => {
    // Asserts: onExit's call count (none) after the fullscreenchange to none.
    const { setFullscreenElement } = browser({ element: true, video: false });
    setFullscreenElement(document.createElement("div"));
    const onExit = vi.fn<() => void>();
    renderFullscreen({}, onExit);

    setFullscreenElement(null);

    expect(onExit).not.toHaveBeenCalled();
  });
});

describe("useFullscreen read from the document, not from past events (#57)", () => {
  it("is true at the next render once the document element is full screen, before any fullscreenchange", () => {
    // Asserts: fullscreen before and after a rerender.
    const { setFullscreenElementQuietly } = browser({
      element: true,
      video: false,
    });
    const { result, rerender, props } = renderFullscreen();
    expect(result.current.fullscreen).toBe(false);

    setFullscreenElementQuietly(document.documentElement);
    rerender(props);

    expect(result.current.fullscreen).toBe(true);
  });

  it("sees full screen entered between its first render and its effects, and calls onExit once when it ends", () => {
    // Asserts: fullscreen in the first render and once mounted; onExit's call count after the fullscreenchange to none.
    const { setFullscreenElement, setFullscreenElementQuietly } = browser({
      element: true,
      video: false,
    });
    const onExit = vi.fn<() => void>();

    const { result, seen } = renderRecording(onExit, () =>
      setFullscreenElementQuietly(document.documentElement),
    );

    expect(nth(seen, 0)).toBe(false);
    expect(result.current.fullscreen).toBe(true);

    setFullscreenElement(null);
    expect(onExit).toHaveBeenCalledTimes(1);
  });

  it("does not call onExit when a full screen no fullscreenchange announced ends (current behaviour: bookkeeping follows events)", () => {
    // Asserts: fullscreen after the rerender and after the end; onExit's call count (none).
    const { setFullscreenElement, setFullscreenElementQuietly } = browser({
      element: true,
      video: false,
    });
    const onExit = vi.fn<() => void>();
    const { result, rerender, props } = renderFullscreen({}, onExit);

    setFullscreenElementQuietly(document.documentElement);
    rerender(props);
    expect(result.current.fullscreen).toBe(true);

    setFullscreenElement(null);

    expect(result.current.fullscreen).toBe(false);
    expect(onExit).not.toHaveBeenCalled();
  });

  it("calls onExit once when that start is announced late, as a browser announces it, and full screen then ends", () => {
    // Asserts: onExit's call count after the late fullscreenchange (none) and after the one to none (one).
    const { setFullscreenElement, setFullscreenElementQuietly } = browser({
      element: true,
      video: false,
    });
    const onExit = vi.fn<() => void>();
    const { rerender, props } = renderFullscreen({}, onExit);
    setFullscreenElementQuietly(document.documentElement);
    rerender(props);

    setFullscreenElement(document.documentElement);
    expect(onExit).not.toHaveBeenCalled();

    setFullscreenElement(null);
    expect(onExit).toHaveBeenCalledTimes(1);
  });
});

describe("useFullscreen on a browser that answers without a promise or cannot exit (#76)", () => {
  it("toggles into full screen when requestFullscreen returns nothing", () => {
    // Asserts: what toggleFullscreen threw (nothing); requestFullscreen's call count.
    const { request } = browser({ element: true, video: false });
    // The lib type promises a Promise; an older browser returns undefined.
    request.mockReturnValue(undefined as unknown as Promise<void>);
    const { result } = renderFullscreen();

    expect(() => result.current.toggleFullscreen()).not.toThrow();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("toggles out of full screen when exitFullscreen returns nothing", () => {
    // Asserts: what toggleFullscreen threw (nothing); exitFullscreen's call count.
    const { exit, setFullscreenElement } = browser({
      element: true,
      video: false,
    });
    // The lib type promises a Promise; an older browser returns undefined.
    exit.mockReturnValue(undefined as unknown as Promise<void>);
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    expect(() => result.current.toggleFullscreen()).not.toThrow();
    expect(exit).toHaveBeenCalledTimes(1);
  });

  it("leaves full screen and says so when exitFullscreen returns nothing", () => {
    // Asserts: what leaveFullscreen threw (nothing); its result; exitFullscreen's call count.
    const { exit, setFullscreenElement } = browser({
      element: true,
      video: false,
    });
    // The lib type promises a Promise; an older browser returns undefined.
    exit.mockReturnValue(undefined as unknown as Promise<void>);
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);
    let left: boolean | undefined;

    expect(() => {
      left = result.current.leaveFullscreen();
    }).not.toThrow();
    expect(left).toBe(true);
    expect(exit).toHaveBeenCalledTimes(1);
  });

  it("toggles while full screen without throwing where the document has no exitFullscreen", () => {
    // Asserts: what toggleFullscreen threw (nothing).
    const { setFullscreenElement } = browser({ element: true, video: false });
    Reflect.deleteProperty(document, "exitFullscreen");
    expect(typeof document.exitFullscreen).toBe("undefined");
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    expect(() => result.current.toggleFullscreen()).not.toThrow();
  });

  it("leaves while full screen without throwing where the document has no exitFullscreen", () => {
    // Asserts: what leaveFullscreen threw (nothing).
    const { setFullscreenElement } = browser({ element: true, video: false });
    Reflect.deleteProperty(document, "exitFullscreen");
    expect(typeof document.exitFullscreen).toBe("undefined");
    const { result } = renderFullscreen();
    setFullscreenElement(document.documentElement);

    expect(() => result.current.leaveFullscreen()).not.toThrow();
  });
});
