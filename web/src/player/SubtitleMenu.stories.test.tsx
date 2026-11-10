/**
 * Tests for `SubtitleMenu.stories`, the Storybook stories of the subtitle
 * menu, rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. `NoTracks` renders no menu: the number of `<select>` elements.
 * 3. `SeveralTracks` offers Off and at least two tracks: the first option's
 *    text and value, and the number of enabled options after it.
 * 4. `UnavailableTracks` shows a track that cannot be picked: the number of
 *    disabled options.
 * 5. `RememberedPreference` starts on a track, not Off: the select's `value`.
 * 6. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: label wording (`SubtitleMenu.test.tsx`), and the Storybook UI
 * and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./SubtitleMenu.stories";

/** Every story of `SubtitleMenu.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "NoTracks",
  "RememberedPreference",
  "SeveralTracks",
  "UnavailableTracks",
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the menu's `<select>` by its accessible name.
 *
 * @returns The select labelled `Subtitles`.
 */
function menu(): HTMLSelectElement {
  return screen.getByRole("combobox", {
    name: "Subtitles",
  }) as HTMLSelectElement;
}

describe("SubtitleMenu stories", () => {
  it("declares exactly NoTracks, RememberedPreference, SeveralTracks and UnavailableTracks", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders NoTracks without a select", () => {
    // Asserts: select count.
    const { container } = render(<composed.NoTracks />);

    expect(container.querySelectorAll("select").length).toBe(0);
  });

  it("renders SeveralTracks as Off followed by at least two enabled tracks", () => {
    // Asserts: first option text and value; count of enabled options after it.
    render(<composed.SeveralTracks />);

    const options = Array.from(menu().options);
    expect(options[0]?.textContent).toBe("Off");
    expect(options[0]?.value).toBe("");
    expect(
      options.slice(1).filter((option) => !option.disabled).length,
    ).toBeGreaterThanOrEqual(2);
  });

  it("renders UnavailableTracks with a disabled option", () => {
    // Asserts: count of disabled options.
    render(<composed.UnavailableTracks />);

    const disabled = Array.from(menu().options).filter(
      (option) => option.disabled,
    );
    expect(disabled.length).toBeGreaterThanOrEqual(1);
  });

  it("renders RememberedPreference with a track selected rather than Off", () => {
    // Asserts: select value is not the Off value.
    render(<composed.RememberedPreference />);

    expect(menu().value).not.toBe("");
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
