/**
 * Tests for `AudioMenu.stories`, the Storybook stories of the audio menu,
 * rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories (`FIXTURE_AUDIO_TRACKS` excluded).
 * 2. `SingleTrack` and `Unsupported` render no menu: the number of `<select>`
 *    elements.
 * 3. `SeveralTracks` offers at least two tracks: the number of enabled
 *    options.
 * 4. `UnplayableTracks` shows a track that cannot be picked: the number of
 *    disabled options.
 * 5. `RememberedPreference` starts on a track other than the first: the
 *    select's `value`.
 * 6. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: label wording (`AudioMenu.test.tsx`), and the Storybook UI
 * and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./AudioMenu.stories";

/** Every story of `AudioMenu.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "RememberedPreference",
  "SeveralTracks",
  "SingleTrack",
  "UnplayableTracks",
  "Unsupported",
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
 * @returns The select labelled `Audio`.
 */
function menu(): HTMLSelectElement {
  return screen.getByRole("combobox", { name: "Audio" }) as HTMLSelectElement;
}

describe("AudioMenu stories", () => {
  it("declares exactly RememberedPreference, SeveralTracks, SingleTrack, UnplayableTracks and Unsupported", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it.each(["SingleTrack", "Unsupported"] as const)(
    "renders %s without a select",
    (name) => {
      // Asserts: select count.
      const Story = composed[name];
      const { container } = render(<Story />);

      expect(container.querySelectorAll("select").length).toBe(0);
    },
  );

  it("renders SeveralTracks with at least two enabled tracks", () => {
    // Asserts: count of enabled options.
    render(<composed.SeveralTracks />);

    const enabled = Array.from(menu().options).filter(
      (option) => !option.disabled,
    );
    expect(enabled.length).toBeGreaterThanOrEqual(2);
  });

  it("renders UnplayableTracks with a disabled option", () => {
    // Asserts: count of disabled options.
    render(<composed.UnplayableTracks />);

    const disabled = Array.from(menu().options).filter(
      (option) => option.disabled,
    );
    expect(disabled.length).toBeGreaterThanOrEqual(1);
  });

  it("renders RememberedPreference with a track other than the first selected", () => {
    // Asserts: select value is not the first position.
    render(<composed.RememberedPreference />);

    expect(menu().value).not.toBe("0");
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
