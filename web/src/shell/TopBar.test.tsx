/**
 * Tests for `TopBar`, the fixed bar above every library page: the app name,
 * the primary links and the search field (#1302, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. It is a banner holding the primary navigation: the `<header>` element,
 *    and the one `navigation` landmark named `Primary` inside it.
 * 2. The app name is a text link home: the `href` of the link named
 *    `Media Player`, and the number of `<img>` elements inside it.
 * 3. The primary links lead to their pages, in the ADR's order: the `href`
 *    of the links named `Home`, `Series` and `Movies`, and their order in the
 *    document.
 * 4. Only the current page's link is marked: per `current`, the
 *    `aria-current` attribute of each of the three links.
 * 5. The bar is transparent over the hero until told to be solid: the
 *    header's `topbar` and `topbar--solid` classes for `solid` false and true.
 * 6. Off the search page the field starts collapsed and the Search button
 *    opens it: the number of `searchbox` roles and the button's
 *    `aria-expanded` before the click; after it, the searchbox named
 *    `Search titles`, the button's `aria-expanded`, and `document.activeElement`.
 * 7. On the search page the field starts open with the query: the
 *    searchbox's `value`.
 * 8. Typing reports the query once, 300 ms after the last keystroke: the
 *    number of `onQueryChange` calls at 299 ms after the last keystroke, then
 *    the calls and their argument at 300 ms.
 * 9. Escape in an empty field collapses it off the search page: the number of
 *    `searchbox` roles, `document.activeElement` and the button's
 *    `aria-expanded`; on the search page the field stays.
 * 10. Unmounting cancels a pending report: the number of `onQueryChange`
 *     calls after the debounce would have run.
 * 11. Navigation to another page or query cancels a pending report: the
 *     number of `onQueryChange` calls after the debounce would have run.
 * 12. A page change closes a field the toggle opened: the number of
 *     `searchbox` roles and the toggle's `aria-expanded`.
 * 13. The open toggle names the field it controls: its `aria-controls`
 *     against the searchbox's `id`.
 * 14. The field follows navigation to another query but not a re-render: the
 *     searchbox's `value` after typing, after a rerender with the same props,
 *     and after one with a new `query`.
 * 15. The Search button of an open field puts the caret back in it and leaves
 *     it open: `document.activeElement`, the number of `searchbox` roles and
 *     the button's `aria-expanded` after a click.
 * 16. The approval page is linked only when the bar is told to (#5): with
 *     `approveLink` true, the `href` of the one link named `Approve a device`
 *     (`#/approve`); with it false or absent, the number of such links (zero).
 *
 * Timers are Vitest's fake `setTimeout`/`clearTimeout` where a scenario
 * needs them, restored after each test.
 *
 * Out of scope: Escape in a non-empty field (unspecified), the bar's styling
 * beyond its classes (checked by eye in Storybook), and what the app does
 * with the query (`App.test.tsx`).
 */
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, type Mock, vi } from "vitest";

import { TopBar, type TopBarProps } from "./TopBar";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/**
 * Renders the bar with defaults a test overrides only where it matters: on
 * the home page, empty query, transparent, and a mock `onQueryChange`.
 *
 * @param overrides - The props this test cares about.
 * @returns The render result and the `onQueryChange` mock.
 */
function renderTopBar(overrides: Partial<TopBarProps> = {}): {
  container: HTMLElement;
  unmount: () => void;
  onQueryChange: Mock<(query: string) => void>;
} {
  const onQueryChange = vi.fn<(query: string) => void>();
  const { container, unmount } = render(
    <TopBar
      current="home"
      query=""
      solid={false}
      onQueryChange={onQueryChange}
      {...overrides}
    />,
  );
  return { container, unmount, onQueryChange };
}

/**
 * Returns the one `<header>` the bar renders, failing the test otherwise.
 *
 * @param container - The element a render returned.
 * @returns The header.
 */
function onlyHeader(container: HTMLElement): HTMLElement {
  const headers = container.querySelectorAll("header");
  expect(headers.length).toBe(1);
  return headers[0] as HTMLElement;
}

/**
 * Returns the Search button by its accessible name.
 *
 * @returns The button named exactly `Search`.
 */
function searchButton(): HTMLElement {
  return screen.getByRole("button", { name: "Search" });
}

/**
 * Returns the search field by its role and accessible name.
 *
 * @returns The searchbox named `Search titles`.
 */
function searchBox(): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("searchbox", {
    name: "Search titles",
  });
}

describe("TopBar", () => {
  it("renders a header holding one navigation landmark named Primary", () => {
    // Asserts: the header element; one nav named Primary, inside the header.
    const { container } = renderTopBar();

    const header = onlyHeader(container);
    const navs = screen.getAllByRole("navigation", { name: "Primary" });
    expect(navs.length).toBe(1);
    expect(header.contains(navs[0] ?? null)).toBe(true);
  });

  it("names the app with a text-only link home", () => {
    // Asserts: href of the Media Player link; img count inside it.
    renderTopBar();

    const link = screen.getByRole("link", { name: "Media Player" });
    expect(link.getAttribute("href")).toBe("#/");
    expect(link.querySelectorAll("img").length).toBe(0);
  });

  it("links Home, Series and Movies to their pages, in that order", () => {
    // Asserts: href of each link; their document order.
    renderTopBar();

    const nav = screen.getByRole("navigation", { name: "Primary" });
    const home = within(nav).getByRole("link", { name: "Home" });
    const series = within(nav).getByRole("link", { name: "Series" });
    const movies = within(nav).getByRole("link", { name: "Movies" });
    expect(home.getAttribute("href")).toBe("#/");
    expect(series.getAttribute("href")).toBe("#/series");
    expect(movies.getAttribute("href")).toBe("#/movies");
    expect(
      within(nav)
        .getAllByRole("link")
        .filter((link) => [home, series, movies].includes(link)),
    ).toEqual([home, series, movies]);
  });

  it.each<{ current: TopBarProps["current"]; marked: string | null }>([
    { current: "home", marked: "Home" },
    { current: "movies", marked: "Movies" },
    { current: "series", marked: "Series" },
    { current: "search", marked: null },
    { current: null, marked: null },
  ])(
    "marks only the $marked link as the current page when current is $current",
    ({ current, marked }) => {
      // Asserts: aria-current of the Home, Series and Movies links.
      renderTopBar({ current, query: "" });

      for (const name of ["Home", "Series", "Movies"]) {
        const link = screen.getByRole("link", { name });
        expect(link.getAttribute("aria-current"), name).toBe(
          name === marked ? "page" : null,
        );
      }
    },
  );

  it.each([
    { solid: false, solidClass: false },
    { solid: true, solidClass: true },
  ])(
    "carries topbar, and topbar--solid only when solid, for solid $solid",
    ({ solid, solidClass }) => {
      // Asserts: the header's topbar and topbar--solid classes.
      const { container } = renderTopBar({ solid });

      const header = onlyHeader(container);
      expect(header.classList.contains("topbar")).toBe(true);
      expect(header.classList.contains("topbar--solid")).toBe(solidClass);
    },
  );

  it("starts with the search field collapsed off the search page and opens it, focused, on Search", () => {
    // Asserts: searchbox count and aria-expanded before; searchbox, aria-expanded and focus after.
    renderTopBar({ current: "home" });

    expect(screen.queryAllByRole("searchbox").length).toBe(0);
    expect(searchButton().getAttribute("aria-expanded")).toBe("false");

    fireEvent.click(searchButton());

    const box = searchBox();
    expect(searchButton().getAttribute("aria-expanded")).toBe("true");
    expect(document.activeElement).toBe(box);
  });

  it("shows the search field open with the query on the search page", () => {
    // Asserts: the searchbox's value.
    renderTopBar({ current: "search", query: "noir" });

    expect(searchBox().value).toBe("noir");
  });

  it("reports the typed query once, 300 ms after the last keystroke", () => {
    // Asserts: onQueryChange call count at 299 ms after the last keystroke; calls and argument at 300 ms.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { onQueryChange } = renderTopBar({ current: "home" });
    fireEvent.click(searchButton());

    fireEvent.change(searchBox(), { target: { value: "a" } });
    act(() => {
      vi.advanceTimersByTime(100);
    });
    fireEvent.change(searchBox(), { target: { value: "ab" } });
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(onQueryChange).not.toHaveBeenCalled();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(onQueryChange.mock.calls).toEqual([["ab"]]);
  });

  it("collapses an empty search field on Escape and returns focus to the Search button", () => {
    // Asserts: searchbox count; document.activeElement; the button's aria-expanded.
    renderTopBar({ current: "home" });
    fireEvent.click(searchButton());

    fireEvent.keyDown(searchBox(), { key: "Escape" });

    expect(screen.queryAllByRole("searchbox").length).toBe(0);
    expect(document.activeElement).toBe(searchButton());
    expect(searchButton().getAttribute("aria-expanded")).toBe("false");
  });

  it("keeps an empty search field open on Escape on the search page", () => {
    // Asserts: the searchbox is still rendered.
    renderTopBar({ current: "search", query: "" });

    fireEvent.keyDown(searchBox(), { key: "Escape" });

    expect(screen.queryAllByRole("searchbox").length).toBe(1);
  });

  it.each<{ change: Partial<TopBarProps> }>([
    { change: { current: "movies" } },
    { change: { query: "elsewhere" } },
  ])(
    "drops a query still pending when navigation changes $change",
    ({ change }) => {
      // Asserts: onQueryChange call count after the debounce would have run.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const onQueryChange = vi.fn<(query: string) => void>();
      const props: TopBarProps = {
        current: "home",
        query: "",
        solid: false,
        onQueryChange,
      };
      const { rerender } = render(<TopBar {...props} />);
      fireEvent.click(searchButton());
      fireEvent.change(searchBox(), { target: { value: "noir" } });

      rerender(<TopBar {...props} {...change} />);
      act(() => {
        vi.advanceTimersByTime(300);
      });

      expect(onQueryChange).not.toHaveBeenCalled();
    },
  );

  it("closes a field the toggle opened when the page changes", () => {
    // Asserts: searchbox count and the toggle's aria-expanded after the rerender.
    const props: TopBarProps = {
      current: "home",
      query: "",
      solid: false,
      onQueryChange: vi.fn<(query: string) => void>(),
    };
    const { rerender } = render(<TopBar {...props} />);
    fireEvent.click(searchButton());

    rerender(<TopBar {...props} current="series" />);

    expect(screen.queryAllByRole("searchbox").length).toBe(0);
    expect(searchButton().getAttribute("aria-expanded")).toBe("false");
  });

  it("points the open toggle at the field it controls", () => {
    // Asserts: aria-controls equals the searchbox's id.
    renderTopBar({ current: "search", query: "noir" });

    expect(searchButton().getAttribute("aria-controls")).toBe(searchBox().id);
  });

  it("does not report a query still pending when the bar unmounts", () => {
    // Asserts: onQueryChange call count after the debounce would have run.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { onQueryChange, unmount } = renderTopBar({ current: "home" });
    fireEvent.click(searchButton());
    fireEvent.change(searchBox(), { target: { value: "noir" } });

    unmount();
    vi.advanceTimersByTime(300);

    expect(onQueryChange).not.toHaveBeenCalled();
  });

  it("keeps the typed text over a re-render and replaces it on navigation to another query", () => {
    // Asserts: the searchbox's value after typing, after a same-props rerender, and after a new query.
    const props: TopBarProps = {
      current: "search",
      query: "noir",
      solid: false,
      onQueryChange: vi.fn<(query: string) => void>(),
    };
    const { rerender } = render(<TopBar {...props} />);
    fireEvent.change(searchBox(), { target: { value: "noi" } });
    expect(searchBox().value).toBe("noi");

    rerender(<TopBar {...props} />);
    expect(searchBox().value).toBe("noi");

    rerender(<TopBar {...props} query="heat" />);
    expect(searchBox().value).toBe("heat");
  });

  it("puts the caret back in an open field from the Search button, leaving it open", () => {
    // Asserts: document.activeElement; searchbox count; aria-expanded after the click.
    renderTopBar({ current: "search", query: "noir" });
    searchButton().focus();

    fireEvent.click(searchButton());

    expect(document.activeElement).toBe(searchBox());
    expect(screen.queryAllByRole("searchbox").length).toBe(1);
    expect(searchButton().getAttribute("aria-expanded")).toBe("true");
  });

  it("links Approve a device to #/approve when approveLink is true", () => {
    // Asserts: the number of links named Approve a device; its href.
    renderTopBar({ approveLink: true });

    const links = screen.getAllByRole("link", { name: "Approve a device" });
    expect(links.length).toBe(1);
    expect(links[0]?.getAttribute("href")).toBe("#/approve");
  });

  it.each([
    { label: "false", overrides: { approveLink: false } },
    { label: "absent", overrides: {} },
  ])(
    "offers no Approve a device link when approveLink is $label",
    ({ overrides }) => {
      // Asserts: the number of links named Approve a device.
      renderTopBar(overrides);

      expect(
        screen.queryAllByRole("link", { name: "Approve a device" }).length,
      ).toBe(0);
    },
  );
});
