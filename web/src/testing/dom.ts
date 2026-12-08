/**
 * Helpers for tests that read the rendered document: a grid's item count, the
 * text of the isolates untrusted strings are drawn in, and whether a form's
 * submit was prevented.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { onTestFinished } from "vitest";

/**
 * The number of direct items of a grid. Items of a list nested inside an item
 * are not counted.
 *
 * @param list - The grid's list element.
 * @returns How many `li` children it has.
 *
 * @example
 * ```ts
 * expect(itemCount(screen.getByRole("list"))).toBe(12);
 * ```
 */
export function itemCount(list: HTMLElement): number {
  return Array.from(list.children).filter((child) => child.tagName === "LI")
    .length;
}

/**
 * Returns the text of every `<bdi dir="auto">` isolate inside `container`,
 * the element `ui/IsolatedText` renders an untrusted string in.
 *
 * @param container - The element to search, itself excluded.
 * @returns Each isolate's `textContent`, in document order.
 *
 * @example
 * ```ts
 * const { container } = render(<PairingView state={state} />);
 * expect(isolatedTexts(container)).toContain("<b>x</b>");
 * ```
 */
export function isolatedTexts(container: HTMLElement): (string | null)[] {
  return Array.from(container.querySelectorAll('bdi[dir="auto"]')).map(
    (bdi) => bdi.textContent,
  );
}

/**
 * Records, for every `submit` event that bubbles to `document` during the
 * current test, whether its default action was prevented. React handles the
 * event at its root container first, so the flag is final by then. The
 * listener is removed when the test finishes, pass or fail, so it must be
 * called while a test is running.
 *
 * @returns The list the flags are appended to, one per submit.
 *
 * @example
 * ```ts
 * const prevented = watchSubmits();
 * fireEvent.submit(form);
 * expect(prevented).toEqual([true]);
 * ```
 */
export function watchSubmits(): boolean[] {
  const prevented: boolean[] = [];
  /**
   * Appends one submit's `defaultPrevented` flag.
   *
   * @param event - The submit event.
   */
  const listener = (event: Event): void => {
    prevented.push(event.defaultPrevented);
  };
  document.addEventListener("submit", listener);
  onTestFinished(() => document.removeEventListener("submit", listener));
  return prevented;
}
