/**
 * Stand-ins for what tells a phone or tablet from a desktop, and for the
 * document's element full screen, neither of which jsdom has: for the tests
 * of the links that open the player in full screen in the tap itself (#57),
 * and of the app leaving full screen with the player.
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
 * starts as null, and a resolving `document.exitFullscreen`. Leaving it out
 * is the iPhone, whose elements have no `requestFullscreen`.
 *
 * @returns The two mocks and the setter of the full-screen element.
 *
 * @example
 * ```ts
 * const { request, setFullscreenElement } = stubElementFullscreen();
 * setFullscreenElement(document.documentElement);
 * ```
 */
export function stubElementFullscreen(): ElementFullscreen {
  const request = vi.fn<() => Promise<void>>(() => Promise.resolve());
  const exit = vi.fn<() => Promise<void>>(() => Promise.resolve());
  let current: Element | null = null;
  stubProperty(HTMLElement.prototype, "requestFullscreen", {
    writable: true,
    value: request,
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
  };
}
