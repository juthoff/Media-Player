/**
 * A stand-in for `HTMLMediaElement.prototype.load`, which jsdom does not
 * implement: it prints `Not implemented: HTMLMediaElement's load() method`
 * for every call. `SharedVideoProvider` calls it as it unmounts, to drop the
 * signed stream URL its `<video>` still holds (#121), so every test that
 * unmounts one, through `cleanup()` too, needs it stubbed.
 *
 * The stand-in is put back as it was once the current test finishes, pass
 * or fail, so {@link stubMediaLoad} must be called while a test is running,
 * a `beforeEach` included.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { type MockInstance, onTestFinished, vi } from "vitest";

/** One call to the `load()` {@link stubMediaLoad} stands in. */
export interface LoadCall {
  /** The element it was called on. */
  element: HTMLMediaElement;
  /** That element's `src` attribute at the moment of the call. */
  src: string | null;
}

/** The record {@link stubMediaLoad} hands back. */
export interface MediaLoad {
  /** Every call, in order. */
  calls: LoadCall[];
  /** The spy itself, for its call count and `mock.invocationCallOrder`. */
  load: MockInstance<() => void>;
}

/**
 * Stands in `load()` on every media element for the current test. Each call
 * is recorded with its element and that element's `src` attribute, then
 * resets the element's position to 0, as a browser's load does. A position
 * the test made read-only (an own getter with no setter) is left as it is
 * rather than throwing.
 *
 * Call it once per test: a second call takes the same spy over with a new
 * record, and the first stops filling.
 *
 * @returns The record of calls and the spy.
 *
 * @example
 * ```ts
 * const loads = stubMediaLoad();
 * video.load();
 * loads.calls; // [{ element: video, src: video.getAttribute("src") }]
 * ```
 */
export function stubMediaLoad(): MediaLoad {
  const calls: LoadCall[] = [];
  const load = vi
    .spyOn(HTMLMediaElement.prototype, "load")
    .mockImplementation(function (this: HTMLMediaElement) {
      calls.push({ element: this, src: this.getAttribute("src") });
      // Reflect.set returns false, rather than throwing, on a getter-only
      // stand-in for the position.
      Reflect.set(this, "currentTime", 0);
    });
  onTestFinished(() => {
    load.mockRestore();
  });
  return { calls, load };
}
