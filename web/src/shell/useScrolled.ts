import { useEffect, useState } from "react";

/**
 * Whether the window has scrolled away from the top, for the top bar's switch
 * from transparent to solid (ADR 0036).
 *
 * Listens to `scroll` passively and re-renders only when the answer flips,
 * not on every scroll event. Needs no provider; the listener is removed on
 * unmount.
 *
 * @returns True once `window.scrollY` is above zero.
 *
 * @example
 * ```tsx
 * const scrolled = useScrolled();
 * return <TopBar solid={scrolled} ... />;
 * ```
 */
export function useScrolled(): boolean {
  const [scrolled, setScrolled] = useState(() => window.scrollY > 0);
  useEffect(() => {
    /** Re-reads the scroll position; React drops the render when it is unchanged. */
    const onScroll = (): void => setScrolled(window.scrollY > 0);
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);
  return scrolled;
}
