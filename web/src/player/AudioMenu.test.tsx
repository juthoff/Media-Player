/**
 * Tests for `AudioMenu`, the stateless `<select>` that lists a title's audio
 * tracks and reports the viewer's choice.
 *
 * Scenarios and the attributes each one checks:
 * 1. No menu where there is nothing to choose or no way to switch: the
 *    container's child count and the number of `<select>` elements for
 *    `supported` false, for one track and for none.
 * 2. The menu is labelled and lists every track in order: the combobox found
 *    by the accessible name `Audio`, and each option's `value`, `textContent`
 *    and `disabled` flag.
 * 3. A track that cannot be played is a disabled option that says why: the
 *    `textContent` and `disabled` flag with a `playabilityReason` and without.
 * 4. The select shows the current choice: its `value` for a position and
 *    after a rerender with another `selected`.
 * 5. A choice reaches `onSelect` as a number: its call count and argument.
 * 6. An untrusted title renders as text: the option's `textContent` holds the
 *    markup and no `<b>` element exists.
 * 7. No playable track (`selected` null) keeps the select controlled on no
 *    option: its `value` (""), each option's `selected` flag, and that
 *    `console.error` (where React warns) is never called.
 * 8. An empty or null `playabilityReason` reads as plain unavailable: the
 *    option's `textContent` and `disabled` flag.
 *
 * Out of scope: how a label is worded beyond the unavailable suffix
 * (`audioChoice.test.ts`), and remembering the choice (`useAudio`).
 */
import type { components } from "@media-player/api-client";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AudioMenu } from "./AudioMenu";

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/**
 * Builds a playable, non-default, non-forced track at stream 1, with
 * `overrides` applied on top.
 *
 * @param overrides - The fields that make this track the one a test needs.
 * @returns The track.
 */
function track(overrides: Partial<AudioTrack>): AudioTrack {
  return {
    index: 1,
    default: false,
    forced: false,
    playable: true,
    ...overrides,
  };
}

/** Two playable tracks, English stereo then French 5.1, as most menus in these tests list. */
const TWO_TRACKS: AudioTrack[] = [
  track({ index: 1, language: "en", channels: 2, default: true }),
  track({ index: 2, language: "fr", channels: 6 }),
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Returns the menu's `<select>` by its accessible name.
 *
 * @returns The select labelled `Audio`.
 */
function menu(): HTMLSelectElement {
  return screen.getByRole("combobox", { name: "Audio" }) as HTMLSelectElement;
}

/**
 * Reads every option of `select` as plain data, so one `toEqual` checks
 * order, values, text and enabled state together.
 *
 * @param select - The menu.
 * @returns Each option's value, text and disabled flag, in order.
 */
function optionsOf(
  select: HTMLSelectElement,
): { value: string; text: string | null; disabled: boolean }[] {
  return Array.from(select.options).map((option) => ({
    value: option.value,
    text: option.textContent,
    disabled: option.disabled,
  }));
}

describe("AudioMenu", () => {
  it.each([
    {
      label: "the browser cannot switch tracks",
      tracks: TWO_TRACKS,
      supported: false,
    },
    {
      label: "the title has one track",
      tracks: TWO_TRACKS.slice(0, 1),
      supported: true,
    },
    { label: "the title has no tracks", tracks: [], supported: true },
  ])("renders nothing when $label", ({ tracks, supported }) => {
    // Asserts: container child count; select count.
    const { container } = render(
      <AudioMenu
        tracks={tracks}
        selected={tracks.length > 0 ? 0 : null}
        onSelect={vi.fn()}
        supported={supported}
      />,
    );

    expect(container.childElementCount).toBe(0);
    expect(container.querySelectorAll("select").length).toBe(0);
  });

  it("lists every track in order under the label Audio", () => {
    // Asserts: the combobox named Audio; each option's value, text, disabled flag.
    render(
      <AudioMenu
        tracks={TWO_TRACKS}
        selected={0}
        onSelect={vi.fn()}
        supported
      />,
    );

    expect(optionsOf(menu())).toEqual([
      { value: "0", text: "English (stereo)", disabled: false },
      { value: "1", text: "French (5.1)", disabled: false },
    ]);
  });

  it("shows a track that cannot be played as a disabled option saying why", () => {
    // Asserts: text and disabled flag of an unplayable track's option with and without a reason.
    const tracks = [
      track({ language: "en" }),
      track({
        language: "de",
        playable: false,
        playabilityReason: "unsupported audio codec: dts",
      }),
      track({ language: "es", playable: false }),
    ];

    render(
      <AudioMenu tracks={tracks} selected={0} onSelect={vi.fn()} supported />,
    );

    expect(optionsOf(menu()).slice(1)).toEqual([
      {
        value: "1",
        text: "German — unavailable: unsupported audio codec: dts",
        disabled: true,
      },
      { value: "2", text: "Spanish — unavailable", disabled: true },
    ]);
  });

  it("shows the selected track's position", () => {
    // Asserts: select value for selected 1, then 0 after a rerender.
    const { rerender } = render(
      <AudioMenu
        tracks={TWO_TRACKS}
        selected={1}
        onSelect={vi.fn()}
        supported
      />,
    );
    expect(menu().value).toBe("1");

    rerender(
      <AudioMenu
        tracks={TWO_TRACKS}
        selected={0}
        onSelect={vi.fn()}
        supported
      />,
    );
    expect(menu().value).toBe("0");
  });

  it("reports the chosen track's position as a number", () => {
    // Asserts: onSelect call count and argument.
    const onSelect = vi.fn();
    render(
      <AudioMenu
        tracks={TWO_TRACKS}
        selected={0}
        onSelect={onSelect}
        supported
      />,
    );

    fireEvent.change(menu(), { target: { value: "1" } });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(1);
  });

  it("renders an untrusted track title as literal text rather than markup", () => {
    // Asserts: the option's textContent holds the markup; no <b> element.
    const { container } = render(
      <AudioMenu
        tracks={[
          track({ language: "en" }),
          track({ language: "en", title: "<b>x</b>" }),
        ]}
        selected={0}
        onSelect={vi.fn()}
        supported
      />,
    );

    expect(menu().options[1]?.textContent).toBe("English — <b>x</b>");
    expect(container.querySelector("b")).toBeNull();
  });

  it("keeps a controlled select on no option, without a React warning, when nothing is selected", () => {
    // Asserts: select value; each option's selected flag; console.error call count.
    const error = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);
    const tracks = [
      track({ language: "en", playable: false }),
      track({ language: "de", playable: false }),
    ];

    render(
      <AudioMenu
        tracks={tracks}
        selected={null}
        onSelect={vi.fn()}
        supported
      />,
    );

    expect(menu().value).toBe("");
    expect(Array.from(menu().options).map((option) => option.selected)).toEqual(
      [false, false],
    );
    expect(error).not.toHaveBeenCalled();
  });

  it.each([
    { label: "an empty", reason: "" },
    { label: "a null", reason: null },
  ])(
    "says only unavailable for a track with $label playabilityReason",
    ({ reason }) => {
      // Asserts: the unplayable option's text and disabled flag.
      const tracks = [
        track({ language: "en" }),
        track({ language: "de", playable: false, playabilityReason: reason }),
      ];

      render(
        <AudioMenu tracks={tracks} selected={0} onSelect={vi.fn()} supported />,
      );

      expect(optionsOf(menu())[1]).toEqual({
        value: "1",
        text: "German — unavailable",
        disabled: true,
      });
    },
  );
});
