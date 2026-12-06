import { useEffect, useState } from "react";

/**
 * Whether the animation frame after a component's first paint has passed
 * (#1321, #1322): `false` on the first render, `true` from the frame after.
 *
 * A live region inserted with its text already in it is often not
 * announced, so a persistent `status` draws itself empty until this turns
 * true and only then lets its text in — a change inside a region that is
 * already painted and in the accessibility tree. A frame rather than the
 * effect itself, since an effect can run before the browser paints.
 *
 * @returns `false` until the frame after the first paint, then `true`.
 *
 * @example
 * ```tsx
 * const painted = useAfterFirstFrame();
 * return <p role="status">{painted ? text : ""}</p>;
 * ```
 */
export function useAfterFirstFrame(): boolean {
  const [painted, setPainted] = useState(false);
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      setPainted(true);
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, []);
  return painted;
}
