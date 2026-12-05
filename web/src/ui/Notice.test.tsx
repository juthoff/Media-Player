/**
 * Tests for `Notice`, the themed message a page shows in place of its content
 * when there is nothing to show or something went wrong (#1311): a title, an
 * optional body, an optional action, and an icon.
 *
 * Scenarios and the attributes each one checks:
 * 1. A notice is one `div.notice` toned by `tone`: per tone, the number of
 *    `.notice` elements (one), its tag (`DIV`), and its `notice--info` and
 *    `notice--error` classes.
 * 2. An error is announced and information is not: the root's `role`
 *    attribute (`alert` for `error`, none for `info`), and the number of
 *    `alert` and `status` roles on the page.
 * 3. The title is a paragraph of its own: the number of `p.notice__title`
 *    elements (one) and its `textContent`.
 * 4. The children sit in the body: the `textContent` of the one
 *    `div.notice__body`, and the child element found inside it.
 * 5. An action is a primary button that calls back: the button named by the
 *    action's label, its `type` (`button`) and its `button` and
 *    `button--primary` classes, and the number of calls to `onClick` before
 *    (zero) and after (one) a click.
 * 6. Without an action there is no button: the number of `button` roles and
 *    of `<button>` elements (zero), per tone.
 * 7. The icon is decorative: the number of `.notice__icon` elements (one)
 *    and its `aria-hidden` (`true`), per tone.
 *
 * Out of scope: the notice's look per tone (CSS, checked by eye in Storybook
 * and by the workshop's axe run), and the text of the icon's SVG, which
 * `icons.test.tsx` covers if the notice uses one of the shared icons.
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Notice } from "./Notice";

/** Both tones a notice takes. */
const TONES = ["info", "error"] as const;

/** The title every test renders unless it says otherwise. */
const TITLE = "The library could not be loaded.";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Returns the one `.notice` element inside `container`, failing the test
 * otherwise.
 *
 * @param container - The element a render returned.
 * @returns The notice's root.
 */
function onlyNotice(container: HTMLElement): HTMLElement {
  const notices = container.querySelectorAll(".notice");
  expect(notices.length).toBe(1);
  return notices[0] as HTMLElement;
}

describe("Notice", () => {
  it.each(TONES)(
    "renders a %s notice as one div.notice of that tone",
    (tone) => {
      // Asserts: .notice count; its tag; its notice--info and notice--error classes.
      const { container } = render(<Notice tone={tone} title={TITLE} />);

      const notice = onlyNotice(container);
      expect(notice.tagName).toBe("DIV");
      expect(notice.classList.contains("notice--info")).toBe(tone === "info");
      expect(notice.classList.contains("notice--error")).toBe(tone === "error");
    },
  );

  it("announces an error notice as an alert", () => {
    // Asserts: the root's role; count of alert roles.
    const { container } = render(<Notice tone="error" title={TITLE} />);

    expect(onlyNotice(container).getAttribute("role")).toBe("alert");
    expect(screen.getAllByRole("alert").length).toBe(1);
  });

  it("gives an info notice no role, as static text", () => {
    // Asserts: the root's role attribute; count of alert and status roles.
    const { container } = render(<Notice tone="info" title={TITLE} />);

    expect(onlyNotice(container).hasAttribute("role")).toBe(false);
    expect(screen.queryAllByRole("alert").length).toBe(0);
    expect(screen.queryAllByRole("status").length).toBe(0);
  });

  it.each(TONES)(
    "shows the title of a %s notice in p.notice__title",
    (tone) => {
      // Asserts: p.notice__title count and textContent.
      const { container } = render(<Notice tone={tone} title={TITLE} />);

      const titles = onlyNotice(container).querySelectorAll("p.notice__title");
      expect(titles.length).toBe(1);
      expect(titles[0]?.textContent).toBe(TITLE);
    },
  );

  it("puts the children in div.notice__body", () => {
    // Asserts: div.notice__body count and textContent; the child element inside it.
    const { container } = render(
      <Notice tone="info" title="Your library is empty.">
        <p data-testid="hint">Add videos to a library folder and run a scan.</p>
      </Notice>,
    );

    const bodies = onlyNotice(container).querySelectorAll("div.notice__body");
    expect(bodies.length).toBe(1);
    const body = bodies[0] as HTMLElement;
    expect(body.textContent).toBe(
      "Add videos to a library folder and run a scan.",
    );
    expect(body.contains(screen.getByTestId("hint"))).toBe(true);
  });

  it("offers the action as a primary button that calls onClick when clicked", () => {
    // Asserts: the button named by the label; its type and classes; onClick call count before and after a click.
    const onClick = vi.fn<() => void>();
    render(
      <Notice
        tone="error"
        title={TITLE}
        action={{ label: "Try again", onClick }}
      />,
    );

    const button = screen.getByRole("button", { name: "Try again" });
    expect(button.getAttribute("type")).toBe("button");
    expect(button.classList.contains("button")).toBe(true);
    expect(button.classList.contains("button--primary")).toBe(true);
    expect(onClick).toHaveBeenCalledTimes(0);

    fireEvent.click(button);

    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it.each(TONES)(
    "renders no button for a %s notice without an action",
    (tone) => {
      // Asserts: count of button roles and of <button> elements.
      const { container } = render(<Notice tone={tone} title={TITLE} />);

      expect(screen.queryAllByRole("button").length).toBe(0);
      expect(container.querySelectorAll("button").length).toBe(0);
    },
  );

  it.each(TONES)("draws a decorative icon on a %s notice", (tone) => {
    // Asserts: .notice__icon count; its aria-hidden.
    const { container } = render(<Notice tone={tone} title={TITLE} />);

    const icons = onlyNotice(container).querySelectorAll(".notice__icon");
    expect(icons.length).toBe(1);
    expect(icons[0]?.getAttribute("aria-hidden")).toBe("true");
  });
});
