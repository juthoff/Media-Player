import {
  createContext,
  type ReactElement,
  type ReactNode,
  type RefObject,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

/**
 * Creates the `<video>` a player plays on: the class the player's styles
 * target, inline playback so iOS Safari does not force full screen on play,
 * and `preload="metadata"`, which fetches the duration and dimensions rather
 * than the film. Set as attributes, which every browser and jsdom read alike.
 *
 * @returns A detached element with no source.
 */
function createVideo(): HTMLVideoElement {
  const element = document.createElement("video");
  element.className = "player__video";
  element.setAttribute("playsinline", "");
  element.setAttribute("preload", "metadata");
  return element;
}

/**
 * Takes the signed stream URL off `element` and ends its loading: the URL is
 * a short-lived credential, and an element that still holds it may keep a
 * buffering connection open. Removing `src` and calling `load()` ends that at
 * once. An element with no `src` is left alone, so a second release reloads
 * nothing.
 *
 * INVARIANT: the stream URL only ever reaches the element as its `src`
 * attribute (`Player`). A source set as `srcObject` or a `<source>` child
 * would not be seen here, and not released.
 *
 * `load()` on an element without a source resets its position to 0: call this
 * only after whoever samples the position has read it.
 *
 * @param element - The `<video>` to release.
 */
function releaseVideo(element: HTMLVideoElement): void {
  if (!element.hasAttribute("src")) {
    return;
  }
  element.removeAttribute("src");
  element.load();
}

/** What a {@link SharedVideoProvider} hands the players beneath it. */
interface SharedVideo {
  /** The one `<video>`, which stays in the provider's own host. */
  element: HTMLVideoElement;
  /**
   * Says a player is mounted on the element, which shows the provider's host.
   *
   * @returns The function that says the player is gone again; once no player
   *   is left, the host is parked.
   */
  occupy: () => () => void;
}

/** What a {@link SharedVideoProvider} hands its players; null outside one. */
const SharedVideoContext = createContext<SharedVideo | null>(null);

/**
 * The classes of the host a {@link SharedVideoProvider} keeps its element in:
 * a video host like a player's own, fixed to the viewport beneath the stage.
 */
const SHARED_HOST_CLASS = "player__video-host player__video-host--shared";

/** Props for {@link SharedVideoProvider}. */
export interface SharedVideoProviderProps {
  /** The players, or the page that mounts them, sharing the one element. */
  children: ReactNode;
}

/**
 * Gives every player mounted beneath it one and the same `<video>` element
 * for as long as it stays mounted (#108).
 *
 * WebKit (Safari, iPhone, iPad) lets an element play with sound without a
 * press only once the viewer has started that very element; a new element is
 * locked again. The Up next hand-over mounts a new player, after the route
 * change and the next episode's load, long after any press. On the element
 * the viewer already started, that player's `play()` is accepted, on the
 * countdown as on Play now. The app keeps one provider around the play route,
 * so a run of episodes shares it and leaving the player drops it, with its
 * signed stream URL taken off first (#121, {@link ReleaseOnUnmount}).
 *
 * The element lives in a host this provider renders before its children, from
 * the first commit to the last, and is never taken out of the page or moved
 * in between (#120): on an iPhone, Safari's own full-screen player belongs to
 * the element and closes when it is detached, which a player attaching and
 * removing it at every hand-over did. The host fills the viewport beneath the
 * player's stage. While no player is mounted (the next episode is loading) it
 * is parked, hidden but still in the page, so the last frame of the finished
 * episode does not show; a player shows it for as long as it is mounted
 * ({@link useVideoPlacement}).
 *
 * @param props - See {@link SharedVideoProviderProps}.
 * @returns The host with the element, then the children, with both provided.
 *
 * @example
 * ```tsx
 * <SharedVideoProvider>
 *   <PlayerPage key={`${item.type}/${item.id}`} client={client} item={item} />
 * </SharedVideoProvider>
 * ```
 */
export function SharedVideoProvider({
  children,
}: SharedVideoProviderProps): ReactElement {
  const [element] = useState(createVideo);
  // How many players are mounted on the element: the host is parked at none.
  // A count, not a flag: at a hand-over in one commit the next player may
  // arrive before the last has gone.
  const [players, setPlayers] = useState(0);
  // One object for the provider's life, so a change of `players` re-renders
  // no consumer of the context.
  const [shared] = useState<SharedVideo>(() => ({
    element,
    occupy: () => {
      setPlayers((count) => count + 1);
      return () => setPlayers((count) => count - 1);
    },
  }));
  // Puts the element into the host as the host mounts: a ref callback, which
  // React calls before any layout effect of the children that follow it. Kept
  // in state so React calls it once, not on every render.
  const [attach] = useState(() => (host: HTMLDivElement | null): void => {
    host?.append(element);
  });
  return (
    <SharedVideoContext.Provider value={shared}>
      {/* INVARIANT: the element is never removed from this host or moved to
          another while the provider is mounted (#120). */}
      <div
        ref={attach}
        className={
          players === 0
            ? `${SHARED_HOST_CLASS} player__video-host--parked`
            : SHARED_HOST_CLASS
        }
      />
      {children}
      {/* INVARIANT: after the children, never before. React runs a removed
          tree's passive clean-ups in order, so this one's load() must come
          after every player's unmount sample; see ReleaseOnUnmount. */}
      <ReleaseOnUnmount element={element} />
    </SharedVideoContext.Provider>
  );
}

/** Props for {@link ReleaseOnUnmount}. */
interface ReleaseOnUnmountProps {
  /** The provider's element, released when this component unmounts. */
  element: HTMLVideoElement;
}

/**
 * Takes the signed stream URL off the provider's `<video>` once the provider
 * is gone (#121): the URL is a short-lived credential, and a dropped element
 * that still holds it may keep a buffering connection open until it is
 * garbage-collected. Removing `src` and calling `load()` ends that at once
 * ({@link releaseVideo}); an element the error page already released (#129,
 * {@link useReleaseSharedVideo}) is not reloaded again.
 *
 * A component of its own, rendered as the provider's last child, because of
 * when its clean-up runs. `load()` on an element without a source resets its
 * position to 0, and every player's `unmount` progress sample
 * (`useProgressSampler`) must read the real position first. React runs the
 * passive clean-ups of a removed tree parent first, then the children in
 * order: the provider's own clean-up would run before the players', this last
 * sibling's runs after all of them, in the same pass, with no timer.
 *
 * @param props - See {@link ReleaseOnUnmountProps}.
 * @returns Nothing visible.
 */
function ReleaseOnUnmount({ element }: ReleaseOnUnmountProps): null {
  useEffect(() => () => releaseVideo(element), [element]);
  return null;
}

/**
 * Takes the signed stream URL off the {@link SharedVideoProvider}'s `<video>`
 * as the calling component mounts (#129), for a page that has stopped showing
 * a player while the provider stays mounted: the play route's error alert.
 * Without it the URL of the title that failed, or of the episode before a
 * hand-over that failed, would stay on the parked element until the viewer
 * left the route.
 *
 * Released in a passive effect, never a layout one: React runs the passive
 * clean-ups of the player this component replaced, its `unmount` progress
 * sample among them, before any new passive effect, so the sample reads the
 * real position before `load()` resets it. Does nothing outside a provider,
 * and nothing where the element holds no URL.
 *
 * @example
 * ```tsx
 * function Failed(): ReactElement {
 *   useReleaseSharedVideo();
 *   return <p role="alert">Couldn't load this title.</p>;
 * }
 * ```
 */
export function useReleaseSharedVideo(): void {
  const element = useContext(SharedVideoContext)?.element;
  useEffect(() => {
    if (element !== undefined) {
      releaseVideo(element);
    }
  }, [element]);
}

/**
 * The `<video>` this player plays on: the {@link SharedVideoProvider}'s, or,
 * outside one, an element of this component's own, kept for its whole life.
 * The same element on every render either way.
 *
 * @returns The element; putting it on the page is {@link useVideoPlacement}'s.
 *
 * @example
 * ```tsx
 * const element = useSharedVideo();
 * ```
 */
export function useSharedVideo(): HTMLVideoElement {
  const shared = useContext(SharedVideoContext);
  // Created only where no provider gives one; otherwise the provider's, so
  // the fallback is never empty.
  const [fallback] = useState(() => shared?.element ?? createVideo());
  return shared?.element ?? fallback;
}

/**
 * Puts the player's `<video>` on the page for as long as the player is
 * mounted, in a layout effect, so it is there before the player's passive
 * effects set its source.
 *
 * Under a {@link SharedVideoProvider} the element already sits in the
 * provider's host and stays there (#120): the player only shows that host
 * while it is mounted, and pauses the element as it leaves, so a finished
 * episode never plays on under the next one's loading. Outside a provider the
 * element is the player's own: it is appended to `host` and removed again on
 * unmount, which pauses it too. Either way its `src` stays, so the player's
 * `unmount` progress sample still reads where it stopped.
 *
 * @param element - The element {@link useSharedVideo} returned.
 * @param host - Where the player's own element goes; unused under a provider.
 * @returns Whether the element lives in a provider's host, beneath the
 *   player's stage, rather than in `host`.
 *
 * @example
 * ```tsx
 * const element = useSharedVideo();
 * const host = useRef<HTMLDivElement>(null);
 * const hosted = useVideoPlacement(element, host);
 * return <div ref={host} className="player__video-host" />;
 * ```
 */
export function useVideoPlacement(
  element: HTMLVideoElement,
  host: RefObject<HTMLElement | null>,
): boolean {
  const shared = useContext(SharedVideoContext);
  // Only the provider's own element lives in the provider's host.
  const occupy = shared?.element === element ? shared.occupy : undefined;
  useLayoutEffect(() => {
    if (occupy === undefined) {
      host.current?.append(element);
      return () => element.remove();
    }
    const vacate = occupy();
    return () => {
      // What taking the element out of the page did by itself before #120.
      element.pause();
      vacate();
    };
  }, [element, host, occupy]);
  return occupy !== undefined;
}

/** The media events {@link useMediaListeners} binds, each to its handler. */
export type MediaHandlers = Partial<
  Record<keyof HTMLMediaElementEventMap, () => void>
>;

/**
 * Binds `handlers` to `element`'s events while the component is mounted.
 *
 * React wires the media events (`loadedmetadata`, `play`, …), which do not
 * bubble, only on the elements it renders itself; an element it is handed is
 * bound here with `addEventListener`. The handlers are read through a ref, so
 * every event reaches the latest render's, and the listeners never re-bind
 * because a parent re-rendered. Bound in a layout effect, so they are in place
 * before any event the mount's own effects cause.
 *
 * @param element - The element to listen to.
 * @param handlers - The handler of each event, called with no arguments: a
 *   handler reads the element it was bound on.
 *
 * @example
 * ```tsx
 * useMediaListeners(element, { pause: () => emitSample("pause") });
 * ```
 */
export function useMediaListeners(
  element: HTMLVideoElement,
  handlers: MediaHandlers,
): void {
  const latest = useRef(handlers);
  useLayoutEffect(() => {
    latest.current = handlers;
  });
  // The event names are fixed by the first render: the handler set never
  // changes shape, only the functions in it.
  const [events] = useState(
    () => Object.keys(handlers) as (keyof HTMLMediaElementEventMap)[],
  );
  useLayoutEffect(() => {
    /**
     * Passes an event on to the latest handler of its type.
     *
     * @param event - Any of the bound media events.
     */
    const dispatch = (event: Event): void => {
      latest.current[event.type as keyof HTMLMediaElementEventMap]?.();
    };
    for (const type of events) {
      element.addEventListener(type, dispatch);
    }
    return () => {
      for (const type of events) {
        element.removeEventListener(type, dispatch);
      }
    };
  }, [element, events]);
}
