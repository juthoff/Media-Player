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
 * 1. A bound handler is called for its event: the handler's calls after a
 *    `pause` (one, with no arguments).
 * 2. After a rerender with a new function, an event reaches the latest
 *    render's handler alone: each handler's calls after a `pause` (the first
 *    none, the second one, with no arguments).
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
 * A provider that unmounts lets go of the signed stream URL its element still
 * holds (#121), since that URL is a short-lived credential and the detached
 * element would otherwise keep it until garbage collection. jsdom implements
 * no `load()`, so `stubMediaLoad` (`../testing/media.ts`) stands it in,
 * recording the element and its `src` attribute at the moment of the call;
 * scenario 6, whose provider `cleanup()` unmounts, stubs it too:
 * 7. Unmounting the provider, with no player beneath it and a stream URL left
 *    on its element, clears the URL and reloads the element once, after the
 *    URL is gone: the element's `src` attribute after the unmount (none), and
 *    each `load()` call's element and `src` then (one, that element, none).
 * 8. Unmounting the provider clears the element at once, with no timer:
 *    `vi.getTimerCount()` after the unmount (zero), the `src` attribute and
 *    the `load()` calls then (none; one), and both again after every timer
 *    has run (unchanged).
 *
 * The provider keeps its element in the page for its whole life (#120): on
 * an iPhone, Safari's own full-screen player belongs to the element and
 * closes when it is detached, so it must stay put between two episodes:
 * 9. The provider renders, before its children, a host of its own holding
 *    its element, which a rerender of the children leaves in place and the
 *    provider's unmount takes out of the page: the provider's first rendered
 *    element (that host), its classes (`player__video-host`,
 *    `player__video-host--shared`), the element's `parentElement` (that host)
 *    and `isConnected` (true) after the first render and after a rerender
 *    with other children, and `isConnected` after the unmount (false).
 * 10. With no player beneath it, the provider parks that host: its class
 *     `player__video-host--parked` (present).
 *
 * `useVideoPlacement` under a provider, through a component that places an
 * element into a host of its own; `pause()`, which jsdom does not implement,
 * is stood in by `stubMediaPause`:
 * 11. An element that is not the provider's is placed as outside a provider:
 *     the hook's return value (false), the element's `parentElement` (the
 *     component's own host), the shared host's parked class (present) and
 *     the provider's element still in it; after the component unmounts, the
 *     element's `isConnected` (false), the parked class (present) and
 *     `pause`'s call count (none).
 * 12. The host is shown by a count of players, not a flag: with two mounted,
 *     the hook's return values (true, true) and the parked class (absent);
 *     after one leaves, the parked class (absent) and the elements `pause`
 *     was called on (the provider's, once); after the other, the parked class
 *     (present), `pause`'s contexts (that element, twice) and the element's
 *     `parentElement` (the shared host).
 * 13. Under `StrictMode`, whose mount runs the layout effect, its clean-up and
 *     the effect again, a mounted player shows the host and its leaving parks
 *     it: the parked class after the mount (absent) and after the unmount
 *     (present), and the element's `parentElement` both times (the shared
 *     host).
 *
 * The play route lets go of the signed stream URL as soon as it shows its
 * error alert (#129), not only when the provider unmounts: the page's error
 * branch calls `useReleaseSharedVideo`, which releases the provider's element
 * in a passive effect as it mounts. `load()` is stood in by `stubMediaLoad`
 * as above:
 * 14. Under a provider whose element holds a stream URL, mounting a component
 *     that calls the hook clears the URL and reloads the element once, after
 *     the URL is gone: the element's `src` attribute after the mount (none),
 *     and each `load()` call's element and `src` then (one, that element,
 *     none).
 * 15. Under a provider whose element holds no URL, the hook leaves the
 *     element alone: the `load()` calls after the mount (none).
 * 16. Outside a provider the hook does nothing: no throw on the mount, and
 *     the `load()` calls after it (none).
 * 17. Once the hook has released the element, the provider's own unmount
 *     (#121) does not reload it again: the `load()` calls after the
 *     provider's unmount (still the one, with `src` none) and the element's
 *     `src` attribute (none).
 *
 * Out of scope: how `Player` uses the element and sets its `src`, the host
 * unparked while a player is mounted, and a provider unmounting with a player
 * beneath it (`Player.test.tsx`, "Player on a shared video (#108)"), and the
 * app's provider around its play route (`App.test.tsx`), and the play
 * route's error branch calling the hook (`PlayerPage.test.tsx`, "PlayerPage
 * on a shared video (#129)").
 */
import { type ReactElement, type ReactNode, StrictMode, useRef } from "react";

import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
} from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  type MockInstance,
  vi,
} from "vitest";

import { stubMediaLoad, stubMediaPause } from "../testing/media";
import {
  type MediaHandlers,
  SharedVideoProvider,
  useMediaListeners,
  useReleaseSharedVideo,
  useSharedVideo,
  useVideoPlacement,
} from "./sharedVideo";

/** The `pause` handler mock's type. */
type OnPause = ReturnType<typeof vi.fn<() => void>>;

/** The hook's changing argument, as a prop so a rerender can change it. */
interface Props {
  /** The handler bound to `pause`. */
  onPause: () => void;
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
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
  it("calls the handler of the event it fired, with no arguments", () => {
    // Asserts: onPause's calls after a pause.
    const element = document.createElement("video");
    const onPause: OnPause = vi.fn();
    renderListeners(element, onPause);

    fireEvent.pause(element);

    expect(onPause.mock.calls).toEqual([[]]);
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
    expect(second.mock.calls).toEqual([[]]);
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
    // cleanup() unmounts the provider, which calls load() (#121).
    stubMediaLoad();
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

describe("SharedVideoProvider unmount (#121)", () => {
  /** A fixture stream URL a player left on the element; never a real one. */
  const LEFT_URL = "/stream/a.token";

  /**
   * Mounts a provider with nothing beneath it but a component reading its
   * element, and leaves {@link LEFT_URL} on that element as a player would.
   *
   * @returns The provider's element and the `unmount` of the render.
   */
  function renderProviderLeftWithUrl() {
    const shared: { video: HTMLVideoElement | null } = { video: null };
    /**
     * Hands the provider's element to the test.
     *
     * @returns Nothing visible.
     */
    function Capture(): null {
      shared.video = useSharedVideo();
      return null;
    }
    const { unmount } = render(
      <SharedVideoProvider>
        <Capture />
      </SharedVideoProvider>,
    );
    const element = shared.video;
    if (element === null) {
      throw new Error("expected the provider's element");
    }
    element.setAttribute("src", LEFT_URL);
    return { element, unmount };
  }

  it("clears its element's stream URL and reloads it once, after the URL is gone, when it unmounts", () => {
    // Asserts: the element's src attribute after the unmount; each load() call's element and src at the call.
    const loads = stubMediaLoad();
    const { element, unmount } = renderProviderLeftWithUrl();

    unmount();

    expect(element.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element, src: null }]);
  });

  it("clears its element at once on unmount, leaving no timer that touches it later", () => {
    // Asserts: vi.getTimerCount() after the unmount; the src attribute and load() calls then and after every timer ran.
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    const loads = stubMediaLoad();
    const { element, unmount } = renderProviderLeftWithUrl();

    unmount();

    expect(vi.getTimerCount(), "timers left behind").toBe(0);
    expect(element.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element, src: null }]);

    act(() => {
      vi.runAllTimers();
    });

    expect(element.hasAttribute("src"), "the src attribute later").toBe(false);
    expect(loads.calls, "load() calls later").toEqual([{ element, src: null }]);
  });
});

describe("useReleaseSharedVideo (#129)", () => {
  /** A fixture stream URL a player left on the element; never a real one. */
  const LEFT_URL = "/stream/a.token";

  /**
   * A component of the play route's error branch: it only calls the hook.
   *
   * @returns Nothing visible.
   */
  function Release(): null {
    useReleaseSharedVideo();
    return null;
  }

  /**
   * Hands the provider's element to the test.
   *
   * @param props - Where to put the element.
   * @returns Nothing visible.
   */
  function Capture({
    into,
  }: {
    into: { video: HTMLVideoElement | null };
  }): null {
    into.video = useSharedVideo();
    return null;
  }

  /**
   * Mounts a provider over a component reading its element, leaves
   * {@link LEFT_URL} on that element as a player would, then mounts
   * {@link Release} beside it.
   *
   * @returns The provider's element and the `unmount` of the render.
   */
  function renderReleaseAfterUrl() {
    const shared: { video: HTMLVideoElement | null } = { video: null };
    const { rerender, unmount } = render(
      <SharedVideoProvider>
        <Capture into={shared} />
      </SharedVideoProvider>,
    );
    const element = shared.video;
    if (element === null) {
      throw new Error("expected the provider's element");
    }
    element.setAttribute("src", LEFT_URL);
    rerender(
      <SharedVideoProvider>
        <Capture into={shared} />
        <Release />
      </SharedVideoProvider>,
    );
    return { element, unmount };
  }

  it("clears the provider's stream URL and reloads its element once, after the URL is gone, as it mounts", () => {
    // Asserts: the element's src attribute after the mount; each load() call's element and src at the call.
    const loads = stubMediaLoad();

    const { element } = renderReleaseAfterUrl();

    expect(element.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element, src: null }]);
  });

  it("leaves a provider's element that holds no stream URL alone", () => {
    // Asserts: the load() calls after the mount.
    // cleanup() unmounts the provider, which may call load() (#121); the
    // calls are read before that.
    const loads = stubMediaLoad();

    render(
      <SharedVideoProvider>
        <Release />
      </SharedVideoProvider>,
    );

    expect(loads.calls).toEqual([]);
  });

  it("does nothing outside a provider", () => {
    // Asserts: no throw on the mount; the load() calls after it.
    const loads = stubMediaLoad();

    expect(() => renderHook(() => useReleaseSharedVideo())).not.toThrow();
    expect(loads.calls).toEqual([]);
  });

  it("leaves the provider's own unmount nothing to reload once it has released the element", () => {
    // Asserts: each load() call's element and src after the provider's unmount; the element's src attribute then.
    const loads = stubMediaLoad();
    const { element, unmount } = renderReleaseAfterUrl();

    unmount();

    expect(loads.calls, "load() calls in all").toEqual([
      { element, src: null },
    ]);
    expect(element.hasAttribute("src"), "the src attribute").toBe(false);
  });
});

describe("SharedVideoProvider's host (#120)", () => {
  /**
   * Hands the provider's element to the test.
   *
   * @param props - Where to put the element.
   * @returns Nothing visible.
   */
  function Capture({
    into,
  }: {
    into: { video: HTMLVideoElement | null };
  }): null {
    into.video = useSharedVideo();
    return null;
  }

  /**
   * Mounts a provider over a component reading its element and a paragraph
   * standing in for the page beneath it.
   *
   * @returns The provider's element, the render's container, and its
   *   `rerender` and `unmount`.
   */
  function renderProvider() {
    const shared: { video: HTMLVideoElement | null } = { video: null };
    const { container, rerender, unmount } = render(
      <SharedVideoProvider>
        <Capture into={shared} />
        <p>Loading…</p>
      </SharedVideoProvider>,
    );
    const element = shared.video;
    if (element === null) {
      throw new Error("expected the provider's element");
    }
    /** Renders the provider again over other children. */
    function rerenderOtherChildren(): void {
      rerender(
        <SharedVideoProvider>
          <Capture into={shared} />
          <p>Something else</p>
        </SharedVideoProvider>,
      );
    }
    return { element, container, rerenderOtherChildren, unmount };
  }

  it("holds its element in a host of its own, rendered before its children, until it unmounts", () => {
    // Asserts: the first rendered element and its classes; the element's parentElement and isConnected after the first render and a rerender; isConnected after the unmount.
    // The unmount calls load() (#121).
    stubMediaLoad();
    const { element, container, rerenderOtherChildren, unmount } =
      renderProvider();
    const host = container.firstElementChild;

    expect(element.isConnected, "the element after the first render").toBe(
      true,
    );
    expect(element.parentElement, "the element's parent").toBe(host);
    expect(
      host?.classList.contains("player__video-host"),
      "the host class",
    ).toBe(true);
    expect(
      host?.classList.contains("player__video-host--shared"),
      "the shared host class",
    ).toBe(true);

    rerenderOtherChildren();

    expect(element.isConnected, "the element after a rerender").toBe(true);
    expect(element.parentElement, "the element's parent after a rerender").toBe(
      host,
    );

    unmount();

    expect(element.isConnected, "the element after the unmount").toBe(false);
  });

  it("parks its host while no player is mounted beneath it", () => {
    // Asserts: the host's class player__video-host--parked.
    // cleanup() unmounts the provider, which calls load() (#121).
    stubMediaLoad();
    const { element } = renderProvider();

    expect(
      element.parentElement?.classList.contains("player__video-host--parked"),
      "the host's parked class",
    ).toBe(true);
  });
});

describe("useVideoPlacement under a provider (#120)", () => {
  /** The class the provider's host carries while no player is mounted. */
  const PARKED = "player__video-host--parked";

  /** What each {@link Placed} returned from the hook, last render last. */
  let hosted: boolean[];

  /** The `pause()` stand-in, whose `mock.contexts` the tests read. */
  let pause: MockInstance<() => void>;

  beforeEach(() => {
    hosted = [];
    // cleanup() unmounts the provider, which calls load() (#121), and a
    // player on its element pauses it as it leaves (#120).
    stubMediaLoad();
    pause = stubMediaPause();
  });

  /** Props for {@link Placed}. */
  interface PlacedProps {
    /** An element to place instead of the one `useSharedVideo` returns. */
    element?: HTMLVideoElement;
  }

  /**
   * A player's placement alone: the element `useSharedVideo` returns, or the
   * one given, placed with `useVideoPlacement` into a host of its own.
   *
   * @param props - See {@link PlacedProps}.
   * @returns The component's own host, classed `own-host`.
   */
  function Placed({ element }: PlacedProps): ReactElement {
    const shared = useSharedVideo();
    const host = useRef<HTMLDivElement>(null);
    hosted.push(useVideoPlacement(element ?? shared, host));
    return <div ref={host} className="own-host" />;
  }

  /**
   * Captures the provider's element.
   *
   * @param props - Where to put it.
   * @returns Nothing visible.
   */
  function Capture({
    into,
  }: {
    into: { video: HTMLVideoElement | null };
  }): null {
    into.video = useSharedVideo();
    return null;
  }

  /**
   * Returns the provider's own host, failing the test if there is not
   * exactly one.
   *
   * @param container - The element `render` mounted into.
   * @returns The `.player__video-host--shared` element.
   */
  function sharedHost(container: HTMLElement): HTMLElement {
    const hosts = container.querySelectorAll<HTMLElement>(
      ".player__video-host--shared",
    );
    expect(hosts.length, "the provider's hosts").toBe(1);
    const host = hosts[0];
    if (host === undefined) {
      throw new Error("expected a .player__video-host--shared");
    }
    return host;
  }

  it("places an element that is not the provider's as outside one: in its own host, then out of the page, the host parked and nothing paused", () => {
    // Asserts: the hook's return value; the given element's parentElement; the shared host's parked class and its element; after the component unmounts the given element's isConnected, the parked class and pause's call count.
    const foreign = document.createElement("video");
    const shared: { video: HTMLVideoElement | null } = { video: null };

    const { container, rerender } = render(
      <SharedVideoProvider>
        <Capture into={shared} />
        <Placed element={foreign} />
      </SharedVideoProvider>,
    );
    const host = sharedHost(container);

    expect(hosted.at(-1), "the hook's return value").toBe(false);
    expect(foreign.parentElement, "the given element's parent").toBe(
      container.querySelector(".own-host"),
    );
    expect(host.classList.contains(PARKED), "the shared host parked").toBe(
      true,
    );
    expect(shared.video?.parentElement, "the provider's element's parent").toBe(
      host,
    );

    rerender(
      <SharedVideoProvider>
        <Capture into={shared} />
      </SharedVideoProvider>,
    );

    expect(foreign.isConnected, "the given element after the unmount").toBe(
      false,
    );
    expect(host.classList.contains(PARKED), "the shared host parked").toBe(
      true,
    );
    expect(pause).not.toHaveBeenCalled();
  });

  it("keeps the host shown while a second player is still mounted, and parks it once both have gone", () => {
    // Asserts: the hook's return values; the shared host's parked class with two, one and no players; the elements pause was called on after each unmount; the element's parentElement throughout.
    const shared: { video: HTMLVideoElement | null } = { video: null };

    const { container, rerender } = render(
      <SharedVideoProvider>
        <Capture into={shared} />
        <Placed key="a" />
        <Placed key="b" />
      </SharedVideoProvider>,
    );
    const host = sharedHost(container);
    const element = shared.video;

    expect(hosted, "the hook's return values").toEqual([true, true]);
    expect(element?.parentElement, "the element's parent").toBe(host);
    expect(host.classList.contains(PARKED), "parked with two players").toBe(
      false,
    );

    rerender(
      <SharedVideoProvider>
        <Capture into={shared} />
        <Placed key="b" />
      </SharedVideoProvider>,
    );

    expect(host.classList.contains(PARKED), "parked with one player").toBe(
      false,
    );
    expect(pause.mock.contexts, "paused by the one that left").toEqual([
      element,
    ]);

    rerender(
      <SharedVideoProvider>
        <Capture into={shared} />
      </SharedVideoProvider>,
    );

    expect(host.classList.contains(PARKED), "parked with none").toBe(true);
    expect(pause.mock.contexts, "paused by each that left").toEqual([
      element,
      element,
    ]);
    expect(element?.parentElement, "the element's parent at the end").toBe(
      host,
    );
  });

  it("shows the host for a player mounted under StrictMode and parks it once the player leaves", () => {
    // Asserts: the shared host's parked class after the mount and after the player's unmount; the element's parentElement then.
    const shared: { video: HTMLVideoElement | null } = { video: null };

    const { container, rerender } = render(
      <StrictMode>
        <SharedVideoProvider>
          <Capture into={shared} />
          <Placed />
        </SharedVideoProvider>
      </StrictMode>,
    );
    const host = sharedHost(container);

    // StrictMode ran the layout effect, its clean-up and the effect again.
    expect(host.classList.contains(PARKED), "parked with the player").toBe(
      false,
    );
    expect(shared.video?.parentElement, "the element's parent").toBe(host);

    rerender(
      <StrictMode>
        <SharedVideoProvider>
          <Capture into={shared} />
        </SharedVideoProvider>
      </StrictMode>,
    );

    expect(host.classList.contains(PARKED), "parked once it left").toBe(true);
    expect(shared.video?.parentElement, "the element's parent after").toBe(
      host,
    );
  });
});
