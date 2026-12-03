/**
 * Tests for `IsolatedText`, which renders an untrusted string (a device name,
 * a file path, a title) as plain text inside a `<bdi dir="auto">` whose
 * inline style isolates its bidi run and clips whatever it paints.
 *
 * Scenarios and the attributes each one checks:
 * 1. Markup in the input is shown, not parsed: the number of `<b>` elements
 *    and the `<bdi>`'s `textContent`.
 * 2. The root is an isolating, clipping `<bdi>`: the container's only child's
 *    `tagName`, its `dir` attribute, and its `style` values for
 *    `unicode-bidi`, `display`, `max-width`, `overflow` and `contain`.
 * 3. A Hebrew name beside a pairing code keeps the code outside its isolate:
 *    the `<bdi>`'s `textContent`, the paragraph's `textContent`, and the
 *    `textContent` of the node after the `<bdi>`.
 * 4. A name with 60 stacked U+0350 combining marks renders unchanged: the
 *    `<bdi>`'s `textContent` and its length.
 * 5. A name ending in U+06DD before digits renders unchanged in one isolate:
 *    the number of `<bdi>` elements and the `<bdi>`'s `textContent`.
 * 6. An RTL path holding an escaped RLO token stays literal: the `<bdi>`'s
 *    `textContent`, and that it contains no U+202E character.
 * 7. An empty string renders an empty isolate: the number of `<bdi>`
 *    elements and the `<bdi>`'s `textContent`.
 *
 * Out of scope: how the browser lays out and clips the text (jsdom does no
 * layout, so isolation is tested structurally and clipping through the style
 * that requests it), and the Storybook stories (`IsolatedText.stories.test.tsx`).
 */
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { IsolatedText } from "./IsolatedText";

/** U+0350 COMBINING RIGHT ARROWHEAD ABOVE, stacked to make a name paint far above its line. */
const COMBINING_MARK = String.fromCodePoint(0x0350);

/** U+06DD ARABIC END OF AYAH, a prepended concatenation mark that swallows the digits after it. */
const END_OF_AYAH = String.fromCodePoint(0x06dd);

/** U+202E RIGHT-TO-LEFT OVERRIDE, which must never appear in the output. */
const RIGHT_TO_LEFT_OVERRIDE = String.fromCodePoint(0x202e);

/**
 * The six characters backslash, `u`, `{202E}`: the escaped spelling of an
 * RLO, assembled so the source never holds an escape a tool could decode.
 */
const ESCAPED_RLO_TOKEN = "\\" + "u{202E}";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Returns the single `<bdi>` inside `container`, failing the test when there
 * is not exactly one.
 *
 * @param container - The element a render returned.
 * @returns The one isolate.
 */
function onlyIsolate(container: HTMLElement): HTMLElement {
  const isolates = container.querySelectorAll("bdi");
  expect(isolates.length).toBe(1);
  return isolates[0] as HTMLElement;
}

describe("IsolatedText", () => {
  it("shows markup in the text literally instead of rendering it", () => {
    // Asserts: count of <b> elements, bdi textContent.
    const { container } = render(<IsolatedText text="<b>bold</b>" />);

    expect(container.querySelectorAll("b").length).toBe(0);
    expect(onlyIsolate(container).textContent).toBe("<b>bold</b>");
  });

  it("renders a bdi with dir auto, styled to isolate the bidi run and clip its paint", () => {
    // Asserts: root tagName, dir attribute, style unicode-bidi, display, max-width, overflow, contain.
    const { container } = render(<IsolatedText text="Living room iPad" />);

    expect(container.childElementCount).toBe(1);
    const root = container.firstElementChild as HTMLElement;
    expect(root.tagName).toBe("BDI");
    expect(root.getAttribute("dir")).toBe("auto");
    // jsdom 30 knows both unicode-bidi and contain, so getPropertyValue reads
    // what React wrote through the CSSOM rather than a dropped declaration.
    expect(root.style.getPropertyValue("unicode-bidi")).toBe("isolate");
    expect(root.style.getPropertyValue("display")).toBe("inline-block");
    expect(root.style.getPropertyValue("max-width")).toBe("100%");
    expect(root.style.getPropertyValue("overflow")).toBe("hidden");
    expect(root.style.getPropertyValue("contain")).toBe("paint");
  });

  it("keeps a pairing code beside a Hebrew name outside the name's isolate", () => {
    // Asserts: bdi textContent, paragraph textContent, textContent after the bdi.
    const { container } = render(
      <p>
        <IsolatedText text="סלון iPad" /> ABCD-1234
      </p>,
    );

    const bdi = onlyIsolate(container);
    expect(bdi.textContent).toBe("סלון iPad");
    expect(bdi.textContent).not.toContain("ABCD-1234");
    expect(container.querySelector("p")?.textContent).toBe(
      "סלון iPad ABCD-1234",
    );
    expect(bdi.nextSibling?.textContent).toBe(" ABCD-1234");
  });

  it("renders a name with 60 stacked combining marks unchanged inside the isolate", () => {
    // Asserts: bdi textContent, its length.
    const name = "Zalgo" + COMBINING_MARK.repeat(60);
    const { container } = render(<IsolatedText text={name} />);

    const bdi = onlyIsolate(container);
    expect(bdi.textContent).toBe(name);
    expect(bdi.textContent?.length).toBe(65);
  });

  it("renders a name ending in an end-of-ayah mark before digits unchanged in one isolate", () => {
    // Asserts: bdi count, bdi textContent.
    const name = "x" + END_OF_AYAH + "123";
    const { container } = render(<IsolatedText text={name} />);

    expect(onlyIsolate(container).textContent).toBe(name);
  });

  it("renders an RTL path holding an escaped override token literally", () => {
    // Asserts: bdi textContent, absence of U+202E in it.
    const path = "/media/סרטים/" + ESCAPED_RLO_TOKEN + "evil.mkv";
    const { container } = render(<IsolatedText text={path} />);

    const bdi = onlyIsolate(container);
    expect(bdi.textContent).toBe(path);
    expect(bdi.textContent).toContain(ESCAPED_RLO_TOKEN);
    expect(bdi.textContent).not.toContain(RIGHT_TO_LEFT_OVERRIDE);
  });

  it("renders an empty string as an empty isolate", () => {
    // Asserts: bdi count, bdi textContent.
    const { container } = render(<IsolatedText text="" />);

    expect(onlyIsolate(container).textContent).toBe("");
  });
});
