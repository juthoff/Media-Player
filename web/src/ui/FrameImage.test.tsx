/**
 * Tests for `FrameImage`, the one fading video frame with its broken-image
 * fallback that cards, the billboard, the detail and the episode list share
 * (#1338).
 *
 * Scenarios and the attributes each one checks:
 * 1. With no URL the placeholder is drawn: no `img`; one element of the
 *    placeholder class, `aria-hidden`, holding the placeholder text.
 * 2. A URL draws a decorative image that has not faded in yet: the `img`'s
 *    `src`, empty `alt`, `decoding="async"`, its class without `--loaded`,
 *    and no placeholder.
 * 3. A loaded image fades in: after `load`, the class gains
 *    `<className>--loaded`.
 * 4. A broken image falls back to the placeholder: after `error`, no `img`
 *    and the placeholder.
 * 5. A new URL starts over: after a failed URL is replaced, the new one is
 *    drawn; after a loaded one is replaced, the new one has no `--loaded`.
 * 6. Lazy loading is opt-in: `loading` is `lazy` with `lazy`, absent without.
 *
 * Out of scope: the fade itself (CSS) and each caller's classes, covered by
 * their own tests.
 */
import { cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { FrameImage } from "./FrameImage";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/** A frame URL as `ApiClient.imageUrl` would build it. */
const FRAME = "api/v1/images/abc";

/** Another frame URL. */
const OTHER_FRAME = "api/v1/images/def";

/** A third frame URL. */
const THIRD_FRAME = "api/v1/images/ghi";

/**
 * Draws a frame image with the test's classes.
 *
 * @param src - The frame URL, or none.
 * @param lazy - Whether the image loads lazily.
 * @returns The render result.
 */
function draw(
  src: string | undefined,
  lazy?: boolean,
): ReturnType<typeof render> {
  return render(
    <FrameImage
      src={src}
      className="frame"
      placeholderClassName="frame-placeholder"
      placeholderText="AB"
      lazy={lazy}
    />,
  );
}

describe("FrameImage", () => {
  it("draws the placeholder when there is no URL", () => {
    // Asserts: no img; one aria-hidden placeholder with its text.
    const { container } = draw(undefined);

    expect(container.querySelector("img")).toBeNull();
    const placeholders = container.querySelectorAll(".frame-placeholder");
    expect(placeholders).toHaveLength(1);
    expect(placeholders[0]?.getAttribute("aria-hidden")).toBe("true");
    expect(placeholders[0]?.textContent).toBe("AB");
  });

  it("draws a decorative image that has not faded in yet", () => {
    // Asserts: src, alt, decoding, class without --loaded, no placeholder.
    const { container } = draw(FRAME);

    const img = container.querySelector("img");
    expect(img?.getAttribute("src")).toBe(FRAME);
    expect(img?.getAttribute("alt")).toBe("");
    expect(img?.getAttribute("decoding")).toBe("async");
    expect(img?.className).toBe("frame");
    expect(container.querySelector(".frame-placeholder")).toBeNull();
  });

  it("fades the image in once it has loaded", () => {
    // Asserts: the class after load.
    const { container } = draw(FRAME);

    fireEvent.load(container.querySelector("img") as HTMLImageElement);

    expect(container.querySelector("img")?.className).toBe(
      "frame frame--loaded",
    );
  });

  it("falls back to the placeholder when the image fails", () => {
    // Asserts: no img and the placeholder after error.
    const { container } = draw(FRAME);

    fireEvent.error(container.querySelector("img") as HTMLImageElement);

    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector(".frame-placeholder")).not.toBeNull();
  });

  it("starts over when handed a new URL", () => {
    // Asserts: a new URL is drawn after a failure; a new URL is not --loaded after a load.
    const { container, rerender } = draw(FRAME);
    fireEvent.error(container.querySelector("img") as HTMLImageElement);

    rerender(
      <FrameImage
        src={OTHER_FRAME}
        className="frame"
        placeholderClassName="frame-placeholder"
      />,
    );
    const next = container.querySelector("img");
    expect(next?.getAttribute("src")).toBe(OTHER_FRAME);

    fireEvent.load(next as HTMLImageElement);
    expect(container.querySelector("img")?.className).toBe(
      "frame frame--loaded",
    );
    rerender(
      <FrameImage
        src={THIRD_FRAME}
        className="frame"
        placeholderClassName="frame-placeholder"
      />,
    );
    expect(container.querySelector("img")?.className).toBe("frame");
  });

  it("loads lazily only when asked", () => {
    // Asserts: the loading attribute with and without lazy.
    const { container } = draw(FRAME, true);
    expect(container.querySelector("img")?.getAttribute("loading")).toBe(
      "lazy",
    );
    cleanup();

    const eager = draw(FRAME);
    expect(eager.container.querySelector("img")?.hasAttribute("loading")).toBe(
      false,
    );
  });
});
