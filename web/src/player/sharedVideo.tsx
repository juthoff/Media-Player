import {
  createContext,
  type ReactElement,
  type ReactNode,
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

/** The element a {@link SharedVideoProvider} hands its players; null outside one. */
const SharedVideoContext = createContext<HTMLVideoElement | null>(null);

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
 * @param props - See {@link SharedVideoProviderProps}.
 * @returns The children, with the element provided.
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
  return (
    <SharedVideoContext.Provider value={element}>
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
 * garbage-collected. Removing `src` and calling `load()` ends that at once.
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
  useEffect(
    () => () => {
      element.removeAttribute("src");
      element.load();
    },
    [element],
  );
  return null;
}

/**
 * The `<video>` this player plays on: the {@link SharedVideoProvider}'s, or,
 * outside one, an element of this component's own, kept for its whole life.
 * The same element on every render either way.
 *
 * @returns The element; attaching it to the page is the caller's.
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
  const [fallback] = useState(() => shared ?? createVideo());
  return shared ?? fallback;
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
