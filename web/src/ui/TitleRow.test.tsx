/**
 * Tests for `TitleRow`, a headed, horizontally scrolling row of title cards
 * with roving keyboard focus and paging arrows (#1304, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. An empty row renders nothing: the render container's child count.
 * 2. A row is a region named by its heading: the region named `<heading>`,
 *    its tag (`SECTION`), and the level-2 heading inside it with the heading
 *    as its text.
 * 3. The cards are a list, one item each, in order: the number of
 *    `listitem`s in the region's one `list`, the number of
 *    `article.title-card` in each item, and the `href` of each card's
 *    `.title-card__frame` in document order.
 * 4. Each item's card props reach its card: the `src` of the card's `<img>`
 *    and the number of `.title-card__progress` bars in that card (one) and
 *    in the whole row (one).
 * 5. The cards at the row's edges are marked: per card, the article's
 *    `title-card--edge-start` and `title-card--edge-end` classes, for rows of
 *    one, two and four items.
 * 6. The row is one tab stop, the first card: the indices of the frame links
 *    whose `tabindex` is `0`, and every other frame's `tabindex` (`-1`).
 * 7. ArrowRight and ArrowLeft move focus one card and take the tab stop with
 *    it: `document.activeElement`, the tab-stop indices, the `fireEvent`
 *    return value (false: default prevented), and the element and options
 *    of the last `scrollIntoView` call.
 * 8. The arrows stop at the row's ends: `document.activeElement` and the
 *    tab-stop indices after ArrowRight on the last and ArrowLeft on the
 *    first card.
 * 9. Home and End jump to the first and last card: `document.activeElement`,
 *    the tab-stop indices, and the element of the last `scrollIntoView` call.
 * 10. Any other key does nothing: the `fireEvent` return value (true),
 *     `document.activeElement`, the tab-stop indices and the number of
 *     `scrollIntoView` calls.
 * 11. Focusing a card directly makes it the tab stop: the tab-stop indices
 *     after a `focus` event on the third card.
 * 12. The scroller is the list: the `.title-row__track` element is the
 *     region's `list`.
 * 13. A row that fits shows no paging arrows: the number of buttons named
 *     `Scroll <heading> back` and `Scroll <heading> forward` after the track
 *     re-measures as fitting, having first overflowed.
 * 14. The paging arrows follow the scroll position: which of the back and
 *     forward buttons exist at `scrollLeft` 0, 600 and 1200 of a 2000-wide
 *     track in an 800-wide view.
 * 15. The row measures itself when it mounts: the forward button's presence
 *     with no scroll event, when the track overflows from the start.
 * 16. The paging arrows are plain buttons kept out of the tab order: each
 *     one's `type` and `tabindex`.
 * 17. The paging arrows scroll the track by one view: the arguments of the
 *     track's `scrollBy` after a click on forward (`left` 800) and back
 *     (`left` -800), `behavior` `smooth` with no `matchMedia` and with a
 *     `matchMedia` that does not match.
 * 18. Reduced motion pages without animation: `behavior` `auto` in the
 *     `scrollBy` call when `(prefers-reduced-motion: reduce)` matches.
 * 19. The heading is isolated text, since a genre comes from the server
 *     (#1305): the `bdi[dir=auto]` inside the level-2 heading and its text,
 *     and the number of `<b>` elements inside the heading (zero, so markup
 *     is shown literally).
 *
 * A row's shape (#86):
 * 20. A row of portrait cards is a portrait row, and each card is portrait:
 *     the section's `title-row--portrait` class (present) and every
 *     `article.title-card`'s `title-card--portrait` class (present).
 * 21. A row mixing portrait and landscape cards is not a portrait row, but
 *     each card keeps its own shape: the section's `title-row--portrait`
 *     class (absent) and, per card in order, its `title-card--portrait`
 *     class.
 * 22. A row of landscape cards, whether shaped or not, is not a portrait
 *     row: the section's `title-row--portrait` class (absent) and the
 *     number of `.title-card--portrait` elements (zero).
 *
 * Out of scope: the row's look, the cards' hover growth and the snap
 * scrolling (checked by eye in Storybook), a real browser's layout (jsdom
 * has none, so sizes are defined on the track), resizing the window, and the
 * card itself (`TitleCard.test.tsx`).
 */
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { TitleRow, type TitleRowItem } from "./TitleRow";

/** The row's heading in every test. */
const HEADING = "Film noir";

/** The name of the back paging arrow. */
const BACK = `Scroll ${HEADING} back`;

/** The name of the forward paging arrow. */
const FORWARD = `Scroll ${HEADING} forward`;

/** The width of the track's visible part, in pixels, when it is measured. */
const VIEW_WIDTH = 800;

/** The width of the track's content, in pixels, when it overflows. */
const CONTENT_WIDTH = 2000;

/** What `Element.prototype` held for `scrollIntoView` before the tests stubbed it. */
const originalScrollIntoView = Object.getOwnPropertyDescriptor(
  Element.prototype,
  "scrollIntoView",
);

/** What `window` held for `matchMedia` before a test stubbed it. */
const originalMatchMedia = Object.getOwnPropertyDescriptor(
  window,
  "matchMedia",
);

/** The stand-in for `scrollIntoView`, which jsdom does not implement. */
let scrollIntoView = vi.fn();

beforeEach(() => {
  scrollIntoView = vi.fn();
  Object.defineProperty(Element.prototype, "scrollIntoView", {
    configurable: true,
    writable: true,
    value: scrollIntoView,
  });
});

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  if (originalScrollIntoView === undefined) {
    Reflect.deleteProperty(Element.prototype, "scrollIntoView");
  } else {
    Object.defineProperty(
      Element.prototype,
      "scrollIntoView",
      originalScrollIntoView,
    );
  }
  if (originalMatchMedia === undefined) {
    Reflect.deleteProperty(window, "matchMedia");
  } else {
    Object.defineProperty(window, "matchMedia", originalMatchMedia);
  }
});

/**
 * Builds `count` fixture items, `m-1` to `m-{count}`, each with only the
 * props a card requires.
 *
 * @param count - How many items.
 * @returns The items, in order.
 */
function items(count: number): TitleRowItem[] {
  return Array.from({ length: count }, (_, index) => {
    const id = `m-${index + 1}`;
    return {
      key: id,
      title: `Title ${index + 1}`,
      href: `#/title/movie/${id}`,
      playHref: `#/play/movie/${id}`,
      placeholderSeed: id,
    };
  });
}

/**
 * Renders a row headed {@link HEADING} holding `rowItems`.
 *
 * @param rowItems - The row's items.
 * @returns The element the row was rendered into.
 */
function renderRow(rowItems: readonly TitleRowItem[]): HTMLElement {
  const { container } = render(<TitleRow heading={HEADING} items={rowItems} />);
  return container;
}

/**
 * Lists every card's main link, `a.title-card__frame`, in document order.
 *
 * @param container - The element a render returned.
 * @returns The frame links.
 */
function frames(container: HTMLElement): HTMLElement[] {
  return Array.from(
    container.querySelectorAll<HTMLElement>("a.title-card__frame"),
  );
}

/**
 * Lists the indices of the frame links whose `tabindex` is `0`.
 *
 * @param container - The element a render returned.
 * @returns The tab stops' indices; a roving row has exactly one.
 */
function tabStops(container: HTMLElement): number[] {
  return frames(container).flatMap((frame, index) =>
    frame.getAttribute("tabindex") === "0" ? [index] : [],
  );
}

/**
 * Returns the row's scroller, `.title-row__track`, failing the test when
 * there is not exactly one.
 *
 * @param container - The element a render returned.
 * @returns The track.
 */
function onlyTrack(container: HTMLElement): HTMLElement {
  const tracks = container.querySelectorAll<HTMLElement>(".title-row__track");
  expect(tracks.length).toBe(1);
  return tracks[0] as HTMLElement;
}

/**
 * Gives the track the layout jsdom lacks, then fires a `scroll` event on it
 * so the row re-measures.
 *
 * @param track - The row's track.
 * @param layout - The track's visible width, content width and scroll offset.
 */
function layOut(
  track: HTMLElement,
  layout: { clientWidth: number; scrollWidth: number; scrollLeft: number },
): void {
  Object.defineProperty(track, "clientWidth", {
    configurable: true,
    value: layout.clientWidth,
  });
  Object.defineProperty(track, "scrollWidth", {
    configurable: true,
    value: layout.scrollWidth,
  });
  Object.defineProperty(track, "scrollLeft", {
    configurable: true,
    writable: true,
    value: layout.scrollLeft,
  });
  fireEvent.scroll(track);
}

/**
 * Reports which paging arrows the row shows.
 *
 * @returns Whether a button named {@link BACK} and one named {@link FORWARD} exist.
 */
function arrows(): { back: boolean; forward: boolean } {
  return {
    back: screen.queryAllByRole("button", { name: BACK }).length === 1,
    forward: screen.queryAllByRole("button", { name: FORWARD }).length === 1,
  };
}

/**
 * Stands in for `window.matchMedia`, which jsdom does not implement,
 * matching only `(prefers-reduced-motion: reduce)` and only when asked to.
 *
 * @param reducedMotion - Whether the reduced-motion query matches.
 */
function stubMatchMedia(reducedMotion: boolean): void {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: (query: string) => ({
      matches: reducedMotion && query === "(prefers-reduced-motion: reduce)",
      media: query,
      onchange: null,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    }),
  });
}

/**
 * Returns the element the last `scrollIntoView` call was made on.
 *
 * @returns The element, or undefined when it was never called.
 */
function lastScrolledIntoView(): unknown {
  return scrollIntoView.mock.contexts.at(-1);
}

describe("TitleRow", () => {
  it("renders nothing for an empty row", () => {
    // Asserts: the container's child element count.
    const container = renderRow([]);

    expect(container.childElementCount).toBe(0);
  });

  it("renders a section named by its heading, with the heading as an h2", () => {
    // Asserts: the region named HEADING, its tag; the level-2 heading's text inside it.
    renderRow(items(3));

    const region = screen.getByRole("region", { name: HEADING });
    expect(region.tagName).toBe("SECTION");
    expect(within(region).getByRole("heading", { level: 2 }).textContent).toBe(
      HEADING,
    );
  });

  it("renders its heading through IsolatedText, showing markup literally", () => {
    // Asserts: the bdi[dir=auto] in the h2 and its text; the count of b elements in the h2.
    const heading = "<b>Noir</b> פשע";
    render(<TitleRow heading={heading} items={items(2)} />);

    const h2 = screen.getByRole("heading", { level: 2 });
    expect(h2.querySelector("bdi[dir=auto]")?.textContent).toBe(heading);
    expect(h2.querySelectorAll("b").length).toBe(0);
  });

  it("lists one card per item, in order", () => {
    // Asserts: listitem count; article.title-card count per item; frame hrefs in order.
    const container = renderRow(items(4));

    const region = screen.getByRole("region", { name: HEADING });
    const listItems = within(within(region).getByRole("list")).getAllByRole(
      "listitem",
    );
    expect(listItems.length).toBe(4);
    for (const [index, listItem] of listItems.entries()) {
      expect(
        listItem.querySelectorAll("article.title-card").length,
        `item ${index}`,
      ).toBe(1);
    }
    expect(
      frames(container).map((frame) => frame.getAttribute("href")),
    ).toEqual([
      "#/title/movie/m-1",
      "#/title/movie/m-2",
      "#/title/movie/m-3",
      "#/title/movie/m-4",
    ]);
  });

  it("passes each item's card props through to its card", () => {
    // Asserts: the img src of the second card; the count of progress bars in it and in the row.
    const rowItems = items(2);
    rowItems[1] = {
      ...(rowItems[1] as TitleRowItem),
      imageUrl: "data:image/png;base64,AAAA",
      progress: 0.5,
    };
    const container = renderRow(rowItems);

    const cards = container.querySelectorAll("article.title-card");
    expect(cards[1]?.querySelector("img")?.getAttribute("src")).toBe(
      "data:image/png;base64,AAAA",
    );
    expect(cards[1]?.querySelectorAll(".title-card__progress").length).toBe(1);
    expect(container.querySelectorAll(".title-card__progress").length).toBe(1);
  });

  it.each([
    { count: 1, edges: [["start"]] },
    { count: 2, edges: [["start"], ["end"]] },
    { count: 4, edges: [["start"], [], [], ["end"]] },
  ])(
    "marks the first card edge-start and the last edge-end in a row of $count",
    ({ count, edges }) => {
      // Asserts: per card, the article's title-card--edge-start and title-card--edge-end classes.
      const container = renderRow(items(count));

      const cards = Array.from(
        container.querySelectorAll("article.title-card"),
      );
      expect(
        cards.map((card) =>
          ["start", "end"].filter((edge) =>
            card.classList.contains(`title-card--edge-${edge}`),
          ),
        ),
      ).toEqual(edges);
    },
  );

  it("makes the first card the row's one tab stop", () => {
    // Asserts: the tab-stop indices; every other frame's tabindex.
    const container = renderRow(items(4));

    expect(tabStops(container)).toEqual([0]);
    for (const frame of frames(container).slice(1)) {
      expect(frame.getAttribute("tabindex")).toBe("-1");
    }
  });

  it("moves focus and the tab stop one card with ArrowRight and back with ArrowLeft, scrolling it into view", () => {
    // Asserts: activeElement; tab stops; fireEvent's return value; scrollIntoView's element and options.
    const container = renderRow(items(4));
    const [first, second] = frames(container) as [HTMLElement, HTMLElement];
    first.focus();

    expect(fireEvent.keyDown(first, { key: "ArrowRight" })).toBe(false);
    expect(document.activeElement).toBe(second);
    expect(tabStops(container)).toEqual([1]);
    expect(lastScrolledIntoView()).toBe(second);
    expect(scrollIntoView).toHaveBeenLastCalledWith({
      block: "nearest",
      inline: "nearest",
    });

    expect(fireEvent.keyDown(second, { key: "ArrowLeft" })).toBe(false);
    expect(document.activeElement).toBe(first);
    expect(tabStops(container)).toEqual([0]);
    expect(lastScrolledIntoView()).toBe(first);
    expect(scrollIntoView).toHaveBeenLastCalledWith({
      block: "nearest",
      inline: "nearest",
    });
  });

  it("keeps focus on the last card on ArrowRight and on the first on ArrowLeft", () => {
    // Asserts: activeElement and tab stops after each key at a row's end.
    const container = renderRow(items(3));
    const [first, , last] = frames(container) as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    first.focus();

    fireEvent.keyDown(first, { key: "ArrowLeft" });
    expect(document.activeElement).toBe(first);
    expect(tabStops(container)).toEqual([0]);

    last.focus();
    fireEvent.keyDown(last, { key: "ArrowRight" });
    expect(document.activeElement).toBe(last);
    expect(tabStops(container)).toEqual([2]);
  });

  it("jumps to the last card with End and to the first with Home", () => {
    // Asserts: activeElement, tab stops and the scrollIntoView element after each key.
    const container = renderRow(items(5));
    const all = frames(container);
    const first = all[0] as HTMLElement;
    const last = all[4] as HTMLElement;
    first.focus();

    fireEvent.keyDown(first, { key: "End" });
    expect(document.activeElement).toBe(last);
    expect(tabStops(container)).toEqual([4]);
    expect(lastScrolledIntoView()).toBe(last);

    fireEvent.keyDown(last, { key: "Home" });
    expect(document.activeElement).toBe(first);
    expect(tabStops(container)).toEqual([0]);
    expect(lastScrolledIntoView()).toBe(first);
  });

  it("ignores any other key", () => {
    // Asserts: fireEvent's return value; activeElement; tab stops; scrollIntoView call count.
    const container = renderRow(items(3));
    const first = frames(container)[0] as HTMLElement;
    first.focus();
    const callsBefore = scrollIntoView.mock.calls.length;

    expect(fireEvent.keyDown(first, { key: "a" })).toBe(true);
    expect(document.activeElement).toBe(first);
    expect(tabStops(container)).toEqual([0]);
    expect(scrollIntoView.mock.calls.length).toBe(callsBefore);
  });

  it("makes a card the tab stop when it is focused directly", () => {
    // Asserts: the tab-stop indices after a focus event on the third card.
    const container = renderRow(items(4));

    fireEvent.focus(frames(container)[2] as HTMLElement);

    expect(tabStops(container)).toEqual([2]);
  });

  it("scrolls the list itself, as .title-row__track", () => {
    // Asserts: the track is the region's list.
    const container = renderRow(items(3));

    const region = screen.getByRole("region", { name: HEADING });
    expect(onlyTrack(container)).toBe(within(region).getByRole("list"));
  });

  it("shows no paging arrows once the row fits its view", () => {
    // Asserts: presence of the back and forward buttons, overflowing and then fitting.
    const container = renderRow(items(3));
    const track = onlyTrack(container);

    layOut(track, {
      clientWidth: VIEW_WIDTH,
      scrollWidth: CONTENT_WIDTH,
      scrollLeft: 0,
    });
    expect(arrows()).toEqual({ back: false, forward: true });

    layOut(track, {
      clientWidth: VIEW_WIDTH,
      scrollWidth: VIEW_WIDTH,
      scrollLeft: 0,
    });
    expect(arrows()).toEqual({ back: false, forward: false });
  });

  it.each([
    { scrollLeft: 0, shown: { back: false, forward: true } },
    { scrollLeft: 600, shown: { back: true, forward: true } },
    { scrollLeft: 1200, shown: { back: true, forward: false } },
  ])(
    "shows back $shown.back and forward $shown.forward at scrollLeft $scrollLeft",
    ({ scrollLeft, shown }) => {
      // Asserts: presence of the back and forward buttons.
      const container = renderRow(items(14));

      layOut(onlyTrack(container), {
        clientWidth: VIEW_WIDTH,
        scrollWidth: CONTENT_WIDTH,
        scrollLeft,
      });

      expect(arrows()).toEqual(shown);
    },
  );

  it("measures the track when it mounts", () => {
    // Asserts: the forward button's presence with no scroll event fired.
    const originals = ["clientWidth", "scrollWidth"].map(
      (name) =>
        [
          name,
          Object.getOwnPropertyDescriptor(HTMLElement.prototype, name),
        ] as const,
    );
    Object.defineProperty(HTMLElement.prototype, "clientWidth", {
      configurable: true,
      get(this: HTMLElement) {
        return this.classList.contains("title-row__track") ? VIEW_WIDTH : 0;
      },
    });
    Object.defineProperty(HTMLElement.prototype, "scrollWidth", {
      configurable: true,
      get(this: HTMLElement) {
        return this.classList.contains("title-row__track") ? CONTENT_WIDTH : 0;
      },
    });
    try {
      renderRow(items(14));

      expect(arrows()).toEqual({ back: false, forward: true });
    } finally {
      for (const [name, descriptor] of originals) {
        if (descriptor === undefined) {
          Reflect.deleteProperty(HTMLElement.prototype, name);
        } else {
          Object.defineProperty(HTMLElement.prototype, name, descriptor);
        }
      }
    }
  });

  it("makes the paging arrows plain buttons outside the tab order", () => {
    // Asserts: type and tabindex of the back and forward buttons.
    const container = renderRow(items(14));
    layOut(onlyTrack(container), {
      clientWidth: VIEW_WIDTH,
      scrollWidth: CONTENT_WIDTH,
      scrollLeft: 600,
    });

    for (const name of [BACK, FORWARD]) {
      const button = screen.getByRole("button", { name });
      expect(button.getAttribute("type"), name).toBe("button");
      expect(button.getAttribute("tabindex"), name).toBe("-1");
    }
  });

  it.each([
    { label: "no matchMedia", matchMedia: undefined },
    { label: "motion allowed", matchMedia: false },
  ])("pages the track by one view, smoothly, with $label", ({ matchMedia }) => {
    // Asserts: scrollBy's arguments after forward and back clicks.
    if (matchMedia !== undefined) {
      stubMatchMedia(matchMedia);
    }
    const container = renderRow(items(14));
    const track = onlyTrack(container);
    const scrollBy = vi.fn();
    Object.defineProperty(track, "scrollBy", {
      configurable: true,
      writable: true,
      value: scrollBy,
    });
    layOut(track, {
      clientWidth: VIEW_WIDTH,
      scrollWidth: CONTENT_WIDTH,
      scrollLeft: 600,
    });

    fireEvent.click(screen.getByRole("button", { name: FORWARD }));
    expect(scrollBy).toHaveBeenCalledTimes(1);
    expect(scrollBy).toHaveBeenLastCalledWith({
      left: VIEW_WIDTH,
      behavior: "smooth",
    });

    fireEvent.click(screen.getByRole("button", { name: BACK }));
    expect(scrollBy).toHaveBeenCalledTimes(2);
    expect(scrollBy).toHaveBeenLastCalledWith({
      left: -VIEW_WIDTH,
      behavior: "smooth",
    });
  });

  it("marks a row of portrait cards title-row--portrait, and every card portrait", () => {
    // Asserts: the section's title-row--portrait class; every card's title-card--portrait class.
    const container = renderRow(
      items(3).map((item) => ({ ...item, shape: "portrait" as const })),
    );

    const region = screen.getByRole("region", { name: HEADING });
    expect(region.classList.contains("title-row")).toBe(true);
    expect(region.classList.contains("title-row--portrait")).toBe(true);
    const cards = Array.from(container.querySelectorAll("article.title-card"));
    expect(cards.length).toBe(3);
    for (const [index, card] of cards.entries()) {
      expect(
        card.classList.contains("title-card--portrait"),
        `card ${index}`,
      ).toBe(true);
    }
  });

  it("keeps a row mixing portrait and landscape cards a landscape row, each card in its own shape", () => {
    // Asserts: the section's title-row--portrait class; per card, its title-card--portrait class.
    const [first, second, third] = items(3) as [
      TitleRowItem,
      TitleRowItem,
      TitleRowItem,
    ];
    const container = renderRow([
      { ...first, shape: "portrait" },
      { ...second, shape: "landscape" },
      third,
    ]);

    expect(
      screen
        .getByRole("region", { name: HEADING })
        .classList.contains("title-row--portrait"),
    ).toBe(false);
    expect(
      Array.from(container.querySelectorAll("article.title-card")).map((card) =>
        card.classList.contains("title-card--portrait"),
      ),
    ).toEqual([true, false, false]);
  });

  it("keeps a row of landscape cards, shaped or not, a landscape row", () => {
    // Asserts: the section's title-row--portrait class; the count of .title-card--portrait.
    const [first, second] = items(2) as [TitleRowItem, TitleRowItem];
    const container = renderRow([{ ...first, shape: "landscape" }, second]);

    expect(
      screen
        .getByRole("region", { name: HEADING })
        .classList.contains("title-row--portrait"),
    ).toBe(false);
    expect(container.querySelectorAll(".title-card--portrait").length).toBe(0);
  });

  it("pages the track without animation under prefers-reduced-motion", () => {
    // Asserts: scrollBy's arguments after a forward click.
    stubMatchMedia(true);
    const container = renderRow(items(14));
    const track = onlyTrack(container);
    const scrollBy = vi.fn();
    Object.defineProperty(track, "scrollBy", {
      configurable: true,
      writable: true,
      value: scrollBy,
    });
    layOut(track, {
      clientWidth: VIEW_WIDTH,
      scrollWidth: CONTENT_WIDTH,
      scrollLeft: 0,
    });

    fireEvent.click(screen.getByRole("button", { name: FORWARD }));

    expect(scrollBy).toHaveBeenCalledTimes(1);
    expect(scrollBy).toHaveBeenLastCalledWith({
      left: VIEW_WIDTH,
      behavior: "auto",
    });
  });
});
