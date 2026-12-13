/**
 * Helpers for tests that read the rendered document: a grid's items and their
 * count, the text of the isolates untrusted strings are drawn in, a matcher
 * for a sentence an isolate splits, and whether a form's submit was prevented.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { onTestFinished } from "vitest";

/**
 * The direct items of a grid, in order. Items of a list nested inside an item
 * are not included, nor are children that are not `li`s.
 *
 * @param list - The grid's list element.
 * @returns Its `li` children.
 *
 * @example
 * ```ts
 * const [first] = gridItems(screen.getByRole("list"));
 * expect(first).toHaveTextContent("Zulu");
 * ```
 */
export function gridItems(list: HTMLElement): HTMLElement[] {
  return Array.from(list.children).filter(
    (child): child is HTMLElement => child.tagName === "LI",
  );
}

/**
 * The number of direct items of a grid: how many {@link gridItems} it has.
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
  return gridItems(list).length;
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
 * A Testing Library text matcher for an element whose whole `textContent` is
 * `text`, isolates included, where the default matcher reads only an
 * element's own text nodes and so misses a sentence an `IsolatedText` splits.
 * Only the innermost such element matches, not every ancestor that holds the
 * same text and nothing more.
 *
 * @param text - The exact text, e.g. `Pair Bedroom TV?`.
 * @returns The matcher to pass to `getByText` and its siblings.
 *
 * @example
 * ```ts
 * screen.getByText(byWholeText("Pair Bedroom TV?"));
 * ```
 */
export function byWholeText(
  text: string,
): (content: string, element: Element | null) => boolean {
  return (_content, element) =>
    element !== null &&
    element.textContent === text &&
    !Array.from(element.children).some((child) => child.textContent === text);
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
