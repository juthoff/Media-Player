/**
 * Tests for `useAutoHide`, the hook that hides the player's controls after a
 * spell without input while playback runs (#1308, ADR 0036).
 *
 * Timers are Vitest's fake ones; every advance is wrapped in `act` so the
 * hook's state update is flushed before the assertion.
 *
 * Scenarios and the attributes each one checks:
 * 1. The default delay is three seconds: `AUTO_HIDE_MS`.
 * 2. While active the controls start visible and hide after the delay, not
 *    before: `visible` on mount, at `delayMs - 1` and at `delayMs`.
 * 3. `wake` restarts the countdown: `visible` at `delayMs - 1` after a wake
 *    made part-way through, and at `delayMs` after it.
 * 4. `wake` shows hidden controls again, which hide again after the delay:
 *    `visible` right after the wake, at `delayMs - 1` and at `delayMs`.
 * 5. While inactive the controls stay visible however long, a wake included:
 *    `visible` after ten delays.
 * 6. Becoming active starts the countdown from then: `visible` right after the
 *    rerender, at `delayMs - 1` and at `delayMs` after it.
 * 7. Becoming inactive while hidden shows the controls at once and keeps
 *    them: `visible` right after the rerender and ten delays later.
 * 8. Becoming inactive mid-countdown cancels it: `visible` ten delays later.
 * 9. A custom delay is honoured: `visible` at 499 and 500 ms for `delayMs`
 *    500.
 * 10. Unmounting leaves no timer behind: `vi.getTimerCount()` after unmount,
 *     mid-countdown.
 */
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AUTO_HIDE_MS, useAutoHide } from "./useAutoHide";

/** The hook's arguments, as props so a rerender can change them. */
interface Props {
  /** Whether the countdown may run. */
  active: boolean;
  /** The delay to pass, or undefined for the default. */
  delayMs?: number;
}

/**
 * Renders `useAutoHide` with `props` as rerenderable props.
 *
 * @param props - The first arguments.
 * @returns The `renderHook` result.
 */
function renderAutoHide(props: Props) {
  return renderHook(
    ({ active, delayMs }: Props) =>
      delayMs === undefined
        ? useAutoHide(active)
        : useAutoHide(active, delayMs),
    { initialProps: props },
  );
}

/**
 * Moves the fake clock on inside `act`, so the hook's update is rendered.
 *
 * @param ms - How far to move it.
 */
function advance(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

beforeEach(() => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("useAutoHide", () => {
  it("defaults to three seconds", () => {
    // Asserts: AUTO_HIDE_MS.
    expect(AUTO_HIDE_MS).toBe(3000);
  });

  it("starts visible and hides exactly the delay after mount while active", () => {
    // Asserts: visible on mount, at delayMs - 1 and at delayMs.
    const { result } = renderAutoHide({ active: true });
    expect(result.current.visible).toBe(true);

    advance(AUTO_HIDE_MS - 1);
    expect(result.current.visible).toBe(true);

    advance(1);
    expect(result.current.visible).toBe(false);
  });

  it("restarts the countdown on a wake", () => {
    // Asserts: visible at delayMs - 1 and at delayMs after a wake 2 s in.
    const { result } = renderAutoHide({ active: true });
    advance(2000);

    act(() => {
      result.current.wake();
    });
    advance(AUTO_HIDE_MS - 1);
    expect(result.current.visible).toBe(true);

    advance(1);
    expect(result.current.visible).toBe(false);
  });

  it("shows hidden controls on a wake and hides them again after the delay", () => {
    // Asserts: visible right after the wake, at delayMs - 1 and at delayMs.
    const { result } = renderAutoHide({ active: true });
    advance(AUTO_HIDE_MS);
    expect(result.current.visible).toBe(false);

    act(() => {
      result.current.wake();
    });
    expect(result.current.visible).toBe(true);

    advance(AUTO_HIDE_MS - 1);
    expect(result.current.visible).toBe(true);
    advance(1);
    expect(result.current.visible).toBe(false);
  });

  it("stays visible however long while inactive, a wake included", () => {
    // Asserts: visible after ten delays.
    const { result } = renderAutoHide({ active: false });

    act(() => {
      result.current.wake();
    });
    advance(AUTO_HIDE_MS * 10);

    expect(result.current.visible).toBe(true);
  });

  it("starts the countdown when it becomes active", () => {
    // Asserts: visible right after the rerender, at delayMs - 1 and at delayMs after it.
    const { result, rerender } = renderAutoHide({ active: false });
    advance(AUTO_HIDE_MS * 2);

    rerender({ active: true });
    expect(result.current.visible).toBe(true);

    advance(AUTO_HIDE_MS - 1);
    expect(result.current.visible).toBe(true);
    advance(1);
    expect(result.current.visible).toBe(false);
  });

  it("shows hidden controls at once when it becomes inactive, and keeps them", () => {
    // Asserts: visible right after the rerender and ten delays later.
    const { result, rerender } = renderAutoHide({ active: true });
    advance(AUTO_HIDE_MS);
    expect(result.current.visible).toBe(false);

    rerender({ active: false });
    expect(result.current.visible).toBe(true);

    advance(AUTO_HIDE_MS * 10);
    expect(result.current.visible).toBe(true);
  });

  it("cancels a running countdown when it becomes inactive", () => {
    // Asserts: visible ten delays after the rerender.
    const { result, rerender } = renderAutoHide({ active: true });
    advance(AUTO_HIDE_MS - 1);

    rerender({ active: false });
    advance(AUTO_HIDE_MS * 10);

    expect(result.current.visible).toBe(true);
  });

  it("honours a custom delay", () => {
    // Asserts: visible at 499 ms and at 500 ms for delayMs 500.
    const { result } = renderAutoHide({ active: true, delayMs: 500 });

    advance(499);
    expect(result.current.visible).toBe(true);
    advance(1);
    expect(result.current.visible).toBe(false);
  });

  it("leaves no timer behind when it unmounts mid-countdown", () => {
    // Asserts: vi.getTimerCount() after unmount.
    const { unmount } = renderAutoHide({ active: true });
    advance(1000);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
  });
});
