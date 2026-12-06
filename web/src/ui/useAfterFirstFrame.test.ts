/**
 * Tests for `useAfterFirstFrame`, which tells a persistent live region when
 * it may let its text in (#1321, #1322).
 *
 * `requestAnimationFrame` is spied on, so the test decides when the frame
 * comes.
 *
 * Scenarios and the attributes each one checks:
 * 1. False until the frame, true after it: the returned value on the first
 *    render, the number of frames asked for (one), the value once that frame
 *    has run, and after a rerender, the number of frames asked for (still
 *    one).
 * 2. Unmounting before the frame cancels it: the id passed to
 *    `cancelAnimationFrame` (the one `requestAnimationFrame` returned).
 *
 * Out of scope: the regions that use it (`library/LibraryGate.test.tsx`,
 * `browse/SearchPage.test.tsx`).
 */
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, type MockInstance, vi } from "vitest";

import { useAfterFirstFrame } from "./useAfterFirstFrame";

/** The id the spied `requestAnimationFrame` returns. */
const FRAME_ID = 7;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Spies on `requestAnimationFrame`, holding each callback until the test
 * runs it.
 *
 * @returns The spy and a function that runs the held callbacks.
 */
function heldFrames(): {
  request: MockInstance<typeof requestAnimationFrame>;
  runFrames: () => void;
} {
  /** The callbacks asked for and not yet run. */
  const held: FrameRequestCallback[] = [];
  const request = vi
    .spyOn(window, "requestAnimationFrame")
    .mockImplementation((callback) => {
      held.push(callback);
      return FRAME_ID;
    });
  return {
    request,
    runFrames: () => {
      act(() => {
        held.splice(0).forEach((callback) => {
          callback(0);
        });
      });
    },
  };
}

describe("useAfterFirstFrame", () => {
  it("is false until the frame after the first paint, then true", () => {
    // Asserts: the value at first; frames asked for; the value after the frame; frames asked for after a rerender.
    const { request, runFrames } = heldFrames();
    const { result, rerender } = renderHook(() => useAfterFirstFrame());

    expect(result.current).toBe(false);
    expect(request).toHaveBeenCalledTimes(1);

    runFrames();

    expect(result.current).toBe(true);
    rerender();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("cancels the frame when unmounted before it", () => {
    // Asserts: the id passed to cancelAnimationFrame.
    heldFrames();
    const cancel = vi.spyOn(window, "cancelAnimationFrame");
    const { unmount } = renderHook(() => useAfterFirstFrame());

    unmount();

    expect(cancel).toHaveBeenCalledWith(FRAME_ID);
  });
});
