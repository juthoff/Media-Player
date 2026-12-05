/**
 * Tests for `useScrolled`, which tells the top bar when the page has left the
 * top (#1302).
 *
 * Scenarios and the attributes each one checks:
 * 1. At the top it answers false: the hook's result.
 * 2. A scroll away from the top flips it to true and back to the top flips it
 *    back: the hook's result after each `scroll` event.
 * 3. Already scrolled on mount it starts true: the hook's first result.
 * 4. Unmounting removes the listener: the `removeEventListener` call for
 *    `scroll` with the handler that was added.
 *
 * `window.scrollY` is redefined per test and restored afterwards.
 */
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { useScrolled } from "./useScrolled";

/**
 * Sets `window.scrollY`, which jsdom keeps at 0 because it does no layout.
 *
 * @param y - The scroll offset to report.
 */
function setScrollY(y: number): void {
  Object.defineProperty(window, "scrollY", { configurable: true, value: y });
}

afterEach(() => {
  cleanup();
  setScrollY(0);
  vi.restoreAllMocks();
});

describe("useScrolled", () => {
  it("answers false at the top of the page", () => {
    // Asserts: the hook's result.
    const { result } = renderHook(() => useScrolled());

    expect(result.current).toBe(false);
  });

  it("flips to true on a scroll away from the top and back on a scroll to it", () => {
    // Asserts: the hook's result after each scroll event.
    const { result } = renderHook(() => useScrolled());

    act(() => {
      setScrollY(120);
      window.dispatchEvent(new Event("scroll"));
    });
    expect(result.current).toBe(true);

    act(() => {
      setScrollY(0);
      window.dispatchEvent(new Event("scroll"));
    });
    expect(result.current).toBe(false);
  });

  it("starts true when the page is already scrolled on mount", () => {
    // Asserts: the hook's first result.
    setScrollY(40);

    const { result } = renderHook(() => useScrolled());

    expect(result.current).toBe(true);
  });

  it("removes its scroll listener on unmount", () => {
    // Asserts: removeEventListener called for scroll with the added handler.
    const add = vi.spyOn(window, "addEventListener");
    const remove = vi.spyOn(window, "removeEventListener");
    const { unmount } = renderHook(() => useScrolled());
    const added = add.mock.calls.find(([type]) => type === "scroll")?.[1];

    unmount();

    expect(added).toBeDefined();
    expect(remove).toHaveBeenCalledWith("scroll", added);
  });
});
