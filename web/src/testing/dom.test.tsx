/**
 * Tests for the DOM test helpers: `itemCount`, a grid's direct items,
 * `isolatedTexts`, the text of every isolate an untrusted string is drawn
 * in, `byWholeText`, which matches a sentence an isolate splits, and
 * `watchSubmits`, which records whether each submit was prevented.
 *
 * Scenarios and the attributes each one checks:
 * 1. `itemCount` counts a list's direct `li` children: the count for a list
 *    of three, with an item holding a nested list of two (not counted).
 * 2. `itemCount` skips children that are not items: the count for a list
 *    holding a `template` between two `li`s.
 * 3. `itemCount` is zero for an empty list: the count.
 * 4. `isolatedTexts` lists every `bdi[dir=auto]`'s text in document order,
 *    markup as text: the returned array for two isolates, one holding `<b>`.
 * 5. `isolatedTexts` skips a `bdi` that is not `dir="auto"`: the returned
 *    array for a `bdi` without `dir` and one with `dir="rtl"`.
 * 6. `isolatedTexts` finds what `IsolatedText` renders, and an empty isolate
 *    is an empty string: the returned array.
 * 7. `isolatedTexts` is empty without an isolate, and never includes the
 *    container itself: the returned array for a container that is a
 *    `bdi[dir=auto]`.
 * 8. `watchSubmits` records nothing before a submit: the returned list.
 * 9. `watchSubmits` records each submit's `defaultPrevented`, in order: the
 *    list after a submit a React handler prevented (true), and the same list
 *    after one nothing prevented (false).
 * 10. `watchSubmits` stops listening once its test has finished: the length
 *     of the list the previous test kept, after a submit in this one.
 * 11. `gridItems` returns a list's direct `li` children, in order, the
 *     elements themselves: their identity and text for a list with a nested
 *     list and a `template` among them; an empty array for an empty list
 *     (#1551).
 * 12. `byWholeText` finds a sentence an isolate splits, by its innermost
 *     element only (#5): the element `getByText` returns for `Pair Bedroom
 *     TV?` drawn as text around an `IsolatedText` inside a `section`, the
 *     number of matches (one, the paragraph, not the section holding only
 *     it), and the number of matches for a partial sentence (zero).
 *
 * Out of scope: the tests that use these helpers, each in its own directory.
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { IsolatedText } from "../ui/IsolatedText";
import {
  byWholeText,
  gridItems,
  isolatedTexts,
  itemCount,
  watchSubmits,
} from "./dom";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * The first element `selector` matches, failing the test without one.
 *
 * @param container - The element a render returned.
 * @param selector - A CSS selector.
 * @returns The element.
 */
function only(container: HTMLElement, selector: string): HTMLElement {
  const found = container.querySelector<HTMLElement>(selector);
  expect(found, selector).not.toBeNull();
  return found as HTMLElement;
}

describe("gridItems", () => {
  it("returns a list's direct li children in order, skipping nested items and non-items", () => {
    // Asserts: the identity and text of each returned element.
    const { container } = render(
      <ul id="grid">
        <li id="a">one</li>
        <template />
        <li id="b">
          two
          <ul>
            <li>nested</li>
          </ul>
        </li>
      </ul>,
    );

    const items = gridItems(only(container, "#grid"));
    expect(items).toEqual([only(container, "#a"), only(container, "#b")]);
    expect(items.map((item) => item.id)).toEqual(["a", "b"]);
  });

  it("is empty for an empty list", () => {
    // Asserts: the returned array.
    const { container } = render(<ul />);

    expect(gridItems(only(container, "ul"))).toEqual([]);
  });
});

describe("itemCount", () => {
  it("counts a list's direct li children, not those of a nested list", () => {
    // Asserts: the count for three items, one holding a nested list of two.
    const { container } = render(
      <ul id="grid">
        <li>one</li>
        <li>
          two
          <ul>
            <li>nested one</li>
            <li>nested two</li>
          </ul>
        </li>
        <li>three</li>
      </ul>,
    );

    expect(itemCount(only(container, "#grid"))).toBe(3);
  });

  it("skips children that are not items", () => {
    // Asserts: the count for a template between two items.
    const { container } = render(
      <ul>
        <li>one</li>
        <template />
        <li>two</li>
      </ul>,
    );

    expect(itemCount(only(container, "ul"))).toBe(2);
  });

  it("is zero for an empty list", () => {
    // Asserts: the count.
    const { container } = render(<ul />);

    expect(itemCount(only(container, "ul"))).toBe(0);
  });
});

describe("isolatedTexts", () => {
  it("lists every isolate's text in document order, markup as text", () => {
    // Asserts: the returned array.
    const { container } = render(
      <p>
        <bdi dir="auto">Kitchen iPad</bdi> and{" "}
        <span>
          <bdi dir="auto">{"<b>x</b>"}</bdi>
        </span>
      </p>,
    );

    expect(isolatedTexts(container)).toEqual(["Kitchen iPad", "<b>x</b>"]);
  });

  it("skips a bdi that is not dir=auto", () => {
    // Asserts: the returned array.
    const { container } = render(
      <p>
        <bdi>no direction</bdi>
        <bdi dir="rtl">fixed direction</bdi>
        <bdi dir="auto">isolated</bdi>
      </p>,
    );

    expect(isolatedTexts(container)).toEqual(["isolated"]);
  });

  it("finds what IsolatedText renders, an empty string included", () => {
    // Asserts: the returned array.
    const { container } = render(
      <p>
        <IsolatedText text="Living room iPad" />
        <IsolatedText text="" />
      </p>,
    );

    expect(isolatedTexts(container)).toEqual(["Living room iPad", ""]);
  });

  it("is empty without an isolate, and never includes the container itself", () => {
    // Asserts: the returned array for a container that is itself an isolate.
    const { container } = render(<bdi dir="auto">only the container</bdi>);

    expect(isolatedTexts(only(container, "bdi"))).toEqual([]);
  });
});

describe("byWholeText", () => {
  it("finds a sentence an isolate splits by its innermost element, and nothing for part of it", () => {
    // Asserts: the matched element; the number of matches for the whole and for a partial sentence.
    const { container } = render(
      <section>
        <p id="question">
          Pair <IsolatedText text="Bedroom TV" />?
        </p>
      </section>,
    );

    expect(screen.getByText(byWholeText("Pair Bedroom TV?"))).toBe(
      only(container, "#question"),
    );
    expect(screen.queryAllByText(byWholeText("Pair Bedroom TV?")).length).toBe(
      1,
    );
    expect(screen.queryAllByText(byWholeText("Pair Bedroom")).length).toBe(0);
  });
});

/**
 * The list a test's {@link watchSubmits} call returned, kept so the next test
 * can check that nothing is appended to it once that test has finished.
 */
let keptAcrossTests: boolean[] = [];

describe("watchSubmits", () => {
  it("records nothing before a submit", () => {
    // Asserts: the returned list.
    expect(watchSubmits()).toEqual([]);
  });

  it("records each submit's defaultPrevented, in order", () => {
    // Asserts: the list after a prevented submit, and after an unprevented one.
    const prevented = watchSubmits();
    keptAcrossTests = prevented;
    const { container } = render(
      <>
        <form id="handled" onSubmit={(event) => event.preventDefault()} />
        <form id="unhandled" />
      </>,
    );

    fireEvent.submit(only(container, "#handled"));

    expect(prevented).toEqual([true]);

    fireEvent.submit(only(container, "#unhandled"));

    expect(prevented).toEqual([true, false]);
  });

  it("stops listening once its test has finished", () => {
    // Asserts: the length of the list the previous test kept, after a submit here.
    // The previous test filled the list; without it this one would prove nothing.
    expect(keptAcrossTests).toEqual([true, false]);
    const { container } = render(<form />);

    fireEvent.submit(only(container, "form"));

    expect(keptAcrossTests).toEqual([true, false]);
  });
});
