/**
 * Stand-ins for `HTMLMediaElement.prototype.load` and `pause`, which jsdom
 * does not implement: it prints `Not implemented: HTMLMediaElement's load()
 * method` (or `pause()`) for every call. `SharedVideoProvider` calls `load()`
 * as it unmounts, to drop the signed stream URL its `<video>` still holds
 * (#121), and a player beneath it calls `pause()` as it leaves, since the
 * element stays in the page (#120), so every test that unmounts either,
 * through `cleanup()` too, needs them stubbed.
 *
 * Each stand-in is put back as it was once the current test finishes, pass
 * or fail, so {@link stubMediaLoad} and {@link stubMediaPause} must be called
 * while a test is running, a `beforeEach` included.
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

/**
 * Stands in `pause()` on every media element for the current test: a call
 * does nothing but count, with the element it was called on in the spy's
 * `mock.contexts`. Unlike a browser's, it leaves `paused` as it is and fires
 * no `pause` event: the tests that play set `paused` and fire the event
 * themselves, and one fired here, as a player leaves, would add a `pause`
 * progress sample nothing in the app hears.
 *
 * A test that needs its own `pause()` still spies on it after this one ran,
 * a `beforeEach` included: `vi.spyOn` hands back this same spy, whose new
 * implementation wins, and `vi.restoreAllMocks()` puts jsdom's own back.
 *
 * @returns The spy.
 *
 * @example
 * ```ts
 * const pause = stubMediaPause();
 * video.pause();
 * pause.mock.contexts; // [video]
 * ```
 */
export function stubMediaPause(): MockInstance<() => void> {
  const pause = vi
    .spyOn(HTMLMediaElement.prototype, "pause")
    .mockImplementation(() => undefined);
  onTestFinished(() => {
    pause.mockRestore();
  });
  return pause;
}
