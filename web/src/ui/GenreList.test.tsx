/**
 * Tests for `GenreList`, the list of a title's genres the card, the home
 * billboard and the title's detail share, and `MAX_GENRES`, the cap the card
 * and the billboard pass it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The genres are one list in the caller's class, in order: the container's
 *    one child, its tag (`UL`), its `className` (exactly the given one), the
 *    number of `<li>` children and each one's `textContent`, in the order
 *    given.
 * 2. `max` caps the list from the first genre: the `<li>` texts for five
 *    genres with `max` 3, with `max` equal to the count and with `max` above
 *    it.
 * 3. Without `max` every genre is listed: the `<li>` texts for five genres.
 * 4. Nothing to show renders nothing at all: the container's `innerHTML`
 *    (empty, so no `<ul>`) for `undefined` genres, for an empty list, each
 *    with and without `max`, and for a `max` of 0.
 * 5. A genre listed twice keeps both items: the `<li>` texts for
 *    `[Drama, Drama]`, and the number of `console.error` calls (zero, so no
 *    duplicate-key warning from React).
 * 6. Each genre is isolated text: every `<li>` holds exactly one child, a
 *    `<bdi dir="auto">` whose `textContent` is the genre, for a
 *    right-to-left genre too; markup in a genre leaves no `<b>` element and
 *    is the isolate's text verbatim.
 * 7. The shared cap is three: the value of `MAX_GENRES`.
 *
 * Out of scope: the list's look, which each caller's stylesheet owns, and
 * `IsolatedText`'s own markup and style (`IsolatedText.test.tsx`).
 */
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { isolatedTexts } from "../testing/dom";
import { GenreList, MAX_GENRES } from "./GenreList";

/** The class the tests hand the list, standing in for a caller's. */
const CLASS_NAME = "fixture__genres";

/** Five genres, more than {@link MAX_GENRES}. */
const GENRES = ["Film-Noir", "Thriller", "Mystery", "Drama", "Crime"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Renders a list in {@link CLASS_NAME}.
 *
 * @param genres - The genres, or none.
 * @param max - The cap; left out of the props when undefined.
 * @returns The element the list was rendered into.
 */
function renderList(
  genres: readonly string[] | undefined,
  max?: number,
): HTMLElement {
  const { container } = render(
    max === undefined ? (
      <GenreList genres={genres} className={CLASS_NAME} />
    ) : (
      <GenreList genres={genres} className={CLASS_NAME} max={max} />
    ),
  );
  return container;
}

/**
 * The text of each `<li>` in a rendered list, in document order.
 *
 * @param container - The element a render returned.
 * @returns Each item's `textContent`.
 */
function itemTexts(container: HTMLElement): (string | null)[] {
  return Array.from(container.querySelectorAll("li")).map(
    (item) => item.textContent,
  );
}

describe("GenreList", () => {
  it("renders the genres in order as one list in the given class", () => {
    // Asserts: the container's one child, its tag and className; the li children's count and texts.
    const container = renderList(GENRES.slice(0, 3));

    expect(container.children).toHaveLength(1);
    const list = container.firstElementChild as HTMLElement;
    expect(list.tagName).toBe("UL");
    expect(list.className).toBe(CLASS_NAME);
    expect(
      Array.from(list.children).map((child) => [
        child.tagName,
        child.textContent,
      ]),
    ).toEqual([
      ["LI", "Film-Noir"],
      ["LI", "Thriller"],
      ["LI", "Mystery"],
    ]);
  });

  it.each([
    { max: 3, expected: ["Film-Noir", "Thriller", "Mystery"] },
    { max: 5, expected: [...GENRES] },
    { max: 9, expected: [...GENRES] },
  ])("lists at most $max of five genres", ({ max, expected }) => {
    // Asserts: the li texts.
    const container = renderList(GENRES, max);

    expect(itemTexts(container)).toEqual(expected);
  });

  it("lists every genre without max", () => {
    // Asserts: the li texts.
    const container = renderList(GENRES);

    expect(itemTexts(container)).toEqual([...GENRES]);
  });

  it.each<{
    label: string;
    genres: readonly string[] | undefined;
    max: number | undefined;
  }>([
    { label: "undefined genres", genres: undefined, max: undefined },
    { label: "undefined genres and a max", genres: undefined, max: 3 },
    { label: "an empty list", genres: [], max: undefined },
    { label: "an empty list and a max", genres: [], max: 3 },
    { label: "a max of 0", genres: GENRES, max: 0 },
  ])("renders nothing at all for $label", ({ genres, max }) => {
    // Asserts: the container's innerHTML is empty.
    const container = renderList(genres, max);

    expect(container.innerHTML).toBe("");
  });

  it("keeps both items of a genre listed twice, without a key warning", () => {
    // Asserts: the li texts; the number of console.error calls.
    const errors = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);

    const container = renderList(["Drama", "Drama"]);

    expect(itemTexts(container)).toEqual(["Drama", "Drama"]);
    expect(errors).not.toHaveBeenCalled();
  });

  it("holds each genre in an isolate of its own", () => {
    // Asserts: each li's one child is a bdi[dir=auto] whose text is the genre.
    const genres = ["Film-Noir", "מתח", "Drama"];

    const container = renderList(genres);

    const items = Array.from(container.querySelectorAll("li"));
    expect(items).toHaveLength(genres.length);
    items.forEach((item, index) => {
      expect(item.children, genres[index]).toHaveLength(1);
      expect(item.firstElementChild?.matches('bdi[dir="auto"]')).toBe(true);
      expect(item.firstElementChild?.textContent).toBe(genres[index]);
    });
    expect(isolatedTexts(container)).toEqual(genres);
  });

  it("shows markup in a genre as text", () => {
    // Asserts: count of <b> elements; the isolates' texts.
    const container = renderList(["<b>x</b>"]);

    expect(container.querySelectorAll("b")).toHaveLength(0);
    expect(isolatedTexts(container)).toEqual(["<b>x</b>"]);
  });
});

describe("MAX_GENRES", () => {
  it("is three", () => {
    // Asserts: the constant's value.
    expect(MAX_GENRES).toBe(3);
  });
});
