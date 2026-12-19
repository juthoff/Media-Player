/**
 * Stand-ins for what tells a phone or tablet from a desktop, for the
 * document's element full screen and for Safari's own player of a video,
 * none of which jsdom has: for the tests of the links that open the player
 * in full screen in the tap itself (#57), of the app leaving full screen with
 * the player, and of the player's own full screen (#85).
 *
 * Every stand-in is put back as it was once the current test finishes, pass
 * or fail, so each function here must be called while a test is running.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { fireEvent } from "@testing-library/react";
import { type Mock, onTestFinished, vi } from "vitest";

/** The kinds of device {@link stubDevice} makes the browser report. */
export type Device = "touch" | "desktop";

/** The document's element full screen, as {@link stubElementFullscreen} stands it in. */
export interface ElementFullscreen {
  /**
   * `requestFullscreen` on every element, resolving; `mock.contexts` holds
   * the element it was called on.
   */
  request: Mock<() => Promise<void>>;
  /** `document.exitFullscreen`, resolving. */
  exit: Mock<() => Promise<void>>;
  /**
   * Makes `element` the document's `fullscreenElement`, or none for null,
   * and fires one `fullscreenchange` on the document.
   */
  setFullscreenElement: (element: Element | null) => void;
  /**
   * Makes `element` the document's `fullscreenElement`, or none for null,
   * and fires nothing: the moment before a browser dispatches its
   * `fullscreenchange`.
   */
  setFullscreenElementQuietly: (element: Element | null) => void;
}

/** What {@link stubElementFullscreen} offers besides the document's side. */
export interface ElementFullscreenOptions {
  /**
   * Whether elements get a `requestFullscreen`. False is the iPhone, whose
   * elements have none, while the document still answers `fullscreenElement`
   * and `exitFullscreen`. True by default.
   */
  request?: boolean;
}

/**
 * Replaces `name` on `target` for the current test with `descriptor`, and
 * once the test finishes puts the original back, or removes the stand-in
 * where `target` had no such property of its own.
 *
 * @param target - The object to change: `window`, `navigator`, `document` or
 *   a prototype.
 * @param name - The property.
 * @param descriptor - The stand-in; made configurable here.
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

/**
 * Makes the browser report `device` for the current test. A touch device is
 * an Android tablet: a coarse primary pointer, platform `Linux aarch64` and
 * five touch points. A desktop is a Mac: a fine primary pointer, platform
 * `MacIntel` and no touch points.
 *
 * @param device - Which kind of device to report.
 *
 * @example
 * ```ts
 * stubDevice("touch");
 * window.matchMedia("(pointer: coarse)").matches; // true
 * ```
 */
export function stubDevice(device: Device): void {
  const touch = device === "touch";
  stubProperty(window, "matchMedia", {
    writable: true,
    value: (query: string) => ({ matches: touch, media: query }),
  });
  stubProperty(navigator, "platform", {
    value: touch ? "Linux aarch64" : "MacIntel",
  });
  stubProperty(navigator, "maxTouchPoints", { value: touch ? 5 : 0 });
}

/**
 * Offers element full screen for the current test: a resolving
 * `requestFullscreen` on every element, a `document.fullscreenElement` that
 * starts as null, and a resolving `document.exitFullscreen`. Leaving it out,
 * or passing `{ request: false }`, is the iPhone, whose elements have no
 * `requestFullscreen`.
 *
 * @param options - Whether elements get a `requestFullscreen`; they do by
 *   default.
 * @returns The two mocks and the two setters of the full-screen element.
 *   `request` is returned uninstalled with `{ request: false }`.
 *
 * @example
 * ```ts
 * const { request, setFullscreenElement } = stubElementFullscreen();
 * setFullscreenElement(document.documentElement);
 * ```
 */
export function stubElementFullscreen(
  options: ElementFullscreenOptions = {},
): ElementFullscreen {
  const request = vi.fn<() => Promise<void>>(() => Promise.resolve());
  const exit = vi.fn<() => Promise<void>>(() => Promise.resolve());
  let current: Element | null = null;
  // An own property holding undefined hides any requestFullscreen another
  // stand-in put there, and is removed like every other stand-in.
  stubProperty(HTMLElement.prototype, "requestFullscreen", {
    writable: true,
    value: options.request === false ? undefined : request,
  });
  stubProperty(document, "fullscreenElement", { get: () => current });
  stubProperty(document, "exitFullscreen", { writable: true, value: exit });
  return {
    request,
    exit,
    setFullscreenElement: (element) => {
      current = element;
      fireEvent(document, new Event("fullscreenchange"));
    },
    setFullscreenElementQuietly: (element) => {
      current = element;
    },
  };
}

/**
 * Offers Safari's own player for every `<video>` for the current test: a
 * `webkitEnterFullscreen` mock on `HTMLVideoElement.prototype`, as on an
 * iPhone, where it is the only full screen there is.
 *
 * @returns The mock; `mock.contexts` holds the video it was called on.
 *
 * @example
 * ```ts
 * const enter = stubVideoFullscreen();
 * (video as WebkitVideo).webkitEnterFullscreen?.();
 * enter.mock.contexts[0]; // video
 * ```
 */
export function stubVideoFullscreen(): Mock<() => void> {
  const enter = vi.fn<() => void>();
  stubProperty(HTMLVideoElement.prototype, "webkitEnterFullscreen", {
    writable: true,
    value: enter,
  });
  return enter;
}
