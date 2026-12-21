/**
 * Tests for `sharedVideo`, which hands a player the `<video>` it plays on
 * (#108): the one a `SharedVideoProvider` keeps for a run of episodes, or,
 * outside one, an element of the component's own; and `useMediaListeners`,
 * which binds the media events on an element React did not render.
 *
 * jsdom plays nothing, so the media events are fired by hand on a detached
 * element the test creates.
 *
 * Scenarios and the attributes each one checks:
 * 1. A bound handler receives the element: the handler's calls after a
 *    `pause` (one, with the element).
 * 2. After a rerender with a new function, an event reaches the latest
 *    render's handler alone: each handler's call count after a `pause` (the
 *    first none, the second one, with the element).
 * 3. Unmounting removes the listeners: the handler's call count after a
 *    `pause` fired once the hook has unmounted (none).
 * 4. Outside a provider, `useSharedVideo` returns an element of its own, the
 *    same on every render: its `tagName`, `className` (`player__video`), the
 *    `playsinline` attribute, `preload` (`metadata`), `src` (none), and that a
 *    rerender returns that same element.
 * 5. Two components outside a provider get different elements: the two
 *    results compared by identity.
 * 6. Under one provider, two components get the same element, the same on
 *    every render: the two results compared by identity, before and after a
 *    rerender.
 *
 * Out of scope: how `Player` attaches the element and sets its `src`
 * (`Player.test.tsx`, "Player on a shared video (#108)"), and the app's
 * provider around its play route (`App.test.tsx`).
 */
import type { ReactElement, ReactNode } from "react";

import { cleanup, fireEvent, render, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  type MediaHandlers,
  SharedVideoProvider,
  useMediaListeners,
  useSharedVideo,
} from "./sharedVideo";

/** The `pause` handler mock's type. */
type OnPause = ReturnType<typeof vi.fn<(element: HTMLVideoElement) => void>>;

/** The hook's changing argument, as a prop so a rerender can change it. */
interface Props {
  /** The handler bound to `pause`. */
  onPause: (element: HTMLVideoElement) => void;
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Renders `useMediaListeners` on `element` with `onPause` as its `pause`
 * handler.
 *
 * @param element - The element to listen to.
 * @param onPause - The first render's handler.
 * @returns The `renderHook` result.
 */
function renderListeners(element: HTMLVideoElement, onPause: OnPause) {
  return renderHook(
    ({ onPause: current }: Props) => {
      const handlers: MediaHandlers = { pause: current };
      useMediaListeners(element, handlers);
    },
    { initialProps: { onPause } },
  );
}

describe("useMediaListeners", () => {
  it("passes the element to the handler of the event it fired", () => {
    // Asserts: onPause's calls after a pause.
    const element = document.createElement("video");
    const onPause: OnPause = vi.fn();
    renderListeners(element, onPause);

    fireEvent.pause(element);

    expect(onPause.mock.calls).toEqual([[element]]);
  });

  it("calls the latest render's handler after a rerender with a new function", () => {
    // Asserts: each handler's calls after a pause that follows the rerender.
    const element = document.createElement("video");
    const first: OnPause = vi.fn();
    const second: OnPause = vi.fn();
    const { rerender } = renderListeners(element, first);

    rerender({ onPause: second });
    fireEvent.pause(element);

    expect(first).not.toHaveBeenCalled();
    expect(second.mock.calls).toEqual([[element]]);
  });

  it("removes its listeners on unmount", () => {
    // Asserts: onPause's call count after a pause fired once unmounted.
    const element = document.createElement("video");
    const onPause: OnPause = vi.fn();
    const { unmount } = renderListeners(element, onPause);

    unmount();
    fireEvent.pause(element);

    expect(onPause).not.toHaveBeenCalled();
  });
});

describe("useSharedVideo", () => {
  it("returns, outside a provider, one element of its own with the player's class, inline playback and metadata preload", () => {
    // Asserts: tagName, className, playsinline, preload and src of the element; its identity after a rerender.
    const { result, rerender } = renderHook(() => useSharedVideo());
    const element = result.current;

    expect(element.tagName).toBe("VIDEO");
    expect(element.className).toBe("player__video");
    expect(element.hasAttribute("playsinline")).toBe(true);
    expect(element.getAttribute("preload")).toBe("metadata");
    expect(element.hasAttribute("src")).toBe(false);

    rerender();

    expect(result.current, "the same element on the next render").toBe(element);
  });

  it("gives two components outside a provider different elements", () => {
    // Asserts: the two components' elements compared by identity.
    const one = renderHook(() => useSharedVideo());
    const other = renderHook(() => useSharedVideo());

    expect(one.result.current).not.toBe(other.result.current);
  });

  it("gives two components under one provider the same element on every render", () => {
    // Asserts: the two components' elements compared by identity, before and after a rerender.
    const seen: { first: HTMLVideoElement[]; second: HTMLVideoElement[] } = {
      first: [],
      second: [],
    };
    /**
     * Records the element `useSharedVideo` returns on each render.
     *
     * @param props - Which list to record into.
     * @returns Nothing visible.
     */
    function Capture({ into }: { into: HTMLVideoElement[] }): null {
      into.push(useSharedVideo());
      return null;
    }
    /**
     * The two capturing components under one provider.
     *
     * @param props - A changing child, so a rerender renders both again.
     * @returns The provider.
     */
    function Tree({ children }: { children?: ReactNode }): ReactElement {
      return (
        <SharedVideoProvider>
          <Capture into={seen.first} />
          <Capture into={seen.second} />
          {children}
        </SharedVideoProvider>
      );
    }

    const { rerender } = render(<Tree />);
    rerender(<Tree>again</Tree>);

    const element = seen.first[0];
    expect(element).toBeInstanceOf(HTMLVideoElement);
    expect(seen.first.length).toBeGreaterThanOrEqual(2);
    for (const each of [...seen.first, ...seen.second]) {
      expect(each).toBe(element);
    }
  });
});
