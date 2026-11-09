/**
 * Tests for `Player.stories`, the Storybook stories of the player, rendered
 * outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories are `Default`, `LongTitle` and `UntrustedTitle`, so
 *    the non-story export `FIXTURE_STREAM_URL` is not composed as a story.
 * 2. Every story feeds its own URL to one video: per story, the number of
 *    `<video>` elements and that element's `src` attribute against the
 *    story's `args.streamUrl`.
 * 3. Stories use fixture URLs only, never a signed stream URL: per story,
 *    whether `args.streamUrl` starts with `/stream/`; whether
 *    `FIXTURE_STREAM_URL` does; and `Default.args.streamUrl` against
 *    `FIXTURE_STREAM_URL`.
 * 4. `UntrustedTitle` renders its markup-bearing title as literal text:
 *    `args.title` contains `<b>`, the container's `textContent` contains
 *    `args.title`, and no `<b>` element exists.
 * 5. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: real playback (jsdom implements no `HTMLMediaElement`
 * playback), and the Storybook UI and its addons, which run in the Storybook
 * dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./Player.stories";
import { FIXTURE_STREAM_URL } from "./Player.stories";

/**
 * Every export of `Player.stories` that Storybook treats as a story, composed
 * with its meta and the default project annotations.
 */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["Default", "LongTitle", "UntrustedTitle"];

/** The path prefix of a real signed stream URL, which no story may use. */
const SIGNED_STREAM_PREFIX = "/stream/";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the `streamUrl` a composed story passes to the player, failing the
 * test if the story does not set one.
 *
 * @param name - The story's export name, used in the failure message.
 * @param args - The story's composed args.
 * @returns The story's stream URL.
 */
function streamUrlOf(name: string, args: { streamUrl?: string }): string {
  const { streamUrl } = args;
  if (typeof streamUrl !== "string") {
    throw new Error(`story ${name} sets no args.streamUrl`);
  }
  return streamUrl;
}

describe("Player stories", () => {
  it("declares exactly Default, LongTitle and UntrustedTitle as stories", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
    expect(composed.Default).toBeDefined();
    expect(composed.LongTitle).toBeDefined();
    expect(composed.UntrustedTitle).toBeDefined();
  });

  it("gives exactly one video the story's own stream URL in every story", () => {
    // Asserts: per story, the <video> count and its src against args.streamUrl.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      const videos = container.querySelectorAll("video");
      expect(videos.length, name).toBe(1);
      expect(videos[0]?.getAttribute("src"), name).toBe(
        streamUrlOf(name, Story.args),
      );

      cleanup();
    }
  });

  it("uses fixture URLs only, never a signed /stream/ URL", () => {
    // Asserts: no args.streamUrl or FIXTURE_STREAM_URL starts with /stream/;
    // Default's streamUrl equals FIXTURE_STREAM_URL.
    for (const [name, Story] of Object.entries(composed)) {
      expect(
        streamUrlOf(name, Story.args).startsWith(SIGNED_STREAM_PREFIX),
        name,
      ).toBe(false);
    }
    expect(FIXTURE_STREAM_URL.startsWith(SIGNED_STREAM_PREFIX)).toBe(false);
    expect(composed.Default.args.streamUrl).toBe(FIXTURE_STREAM_URL);
  });

  it("renders the UntrustedTitle story's markup as literal text", () => {
    // Asserts: args.title contains <b>; container textContent contains it; no <b> element.
    const { UntrustedTitle } = composed;
    const title = UntrustedTitle.args.title;
    expect(title).toContain("<b>");

    const { container } = render(<UntrustedTitle />);

    expect(container.textContent).toContain(title);
    expect(container.querySelector("b")).toBeNull();
  });

  it("persists nothing to web storage when any story renders", () => {
    // Asserts: per story, localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
