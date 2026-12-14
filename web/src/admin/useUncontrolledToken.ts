import { type RefObject, useLayoutEffect, useRef } from "react";

/**
 * Keeps an admin token in a field's live `value` without ever writing it
 * into the `value` attribute, so the token is never in the page's HTML (#23).
 * Both admin screens use it for their `Admin token` field (#28).
 *
 * The field is given no `value` prop: React would copy a controlled value
 * into the `value` attribute, and it writes it again after each change event,
 * past any effect that removed it. Instead the hook sets only the live
 * `value` property, to `token`, after every commit in which the two differ;
 * typing already leaves them equal. The effect has no dependency array, so a
 * field that mounts again (the form returning after Done) is synced too.
 *
 * The hook owns the ref: a write through a ref received as a prop is what
 * `react-hooks/immutability` refuses.
 *
 * @param token - What the field must show, or null when no form is shown,
 *   which leaves the field alone.
 * @returns The ref to pass as the field's `ref`; also usable for focus.
 *
 * @example
 * ```tsx
 * const tokenField = useUncontrolledToken(
 *   state.status === "form" ? state.adminToken : null,
 * );
 * return <input ref={tokenField} type="password" onChange={onChange} />;
 * ```
 */
export function useUncontrolledToken(
  token: string | null,
): RefObject<HTMLInputElement | null> {
  const field = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    const current = field.current;
    if (current !== null && token !== null && current.value !== token) {
      current.value = token;
    }
  });
  return field;
}
