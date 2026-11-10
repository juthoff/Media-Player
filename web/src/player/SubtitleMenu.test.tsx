/**
 * Tests for `SubtitleMenu`, the stateless `<select>` that lists a title's
 * subtitle tracks and reports the viewer's choice.
 *
 * Scenarios and the attributes each one checks:
 * 1. No tracks, no menu: the container's child count and the number of
 *    `<select>` elements.
 * 2. The menu is labelled and lists Off then every track in order: the
 *    combobox found by the accessible name `Subtitles`, and each option's
 *    `value`, `textContent` and `disabled` flag.
 * 3. A track that cannot be shown is a disabled option that says why: the
 *    `textContent` and `disabled` flag for a track with an `unsupportedReason`
 *    and one not converted yet.
 * 4. The select shows the current choice: its `value` for `selected` null and
 *    for a position, and after a rerender with another `selected`.
 * 5. A choice reaches `onSelect`: its call count and argument for a track (a
 *    number) and for Off (null).
 * 6. An untrusted title renders as text: the option's `textContent` holds the
 *    markup and no `<b>` element exists.
 * 7. An empty `unsupportedReason` reads as not converted yet: the option's
 *    `textContent` and `disabled` flag.
 *
 * Out of scope: how a label is worded beyond its suffixes
 * (`subtitleChoice.test.ts`), and remembering the choice (`useSubtitle`).
 */
import type { components } from "@media-player/api-client";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { SubtitleMenu } from "./SubtitleMenu";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

/**
 * Builds a track that is embedded, not default, not forced and not SDH,
 * with `overrides` applied on top.
 *
 * @param overrides - The fields that make this track the one a test needs.
 * @returns The track.
 */
function track(overrides: Partial<SubtitleTrack>): SubtitleTrack {
  return {
    source: "embedded",
    default: false,
    forced: false,
    hearingImpaired: false,
    ...overrides,
  };
}

/** Two selectable tracks, English then French, as most menus in these tests list. */
const TWO_TRACKS: SubtitleTrack[] = [
  track({ id: "sb_en", language: "en" }),
  track({ id: "sb_fr", language: "fr", forced: true }),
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
 * @returns The select labelled `Subtitles`.
 */
function menu(): HTMLSelectElement {
  return screen.getByRole("combobox", {
    name: "Subtitles",
  }) as HTMLSelectElement;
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

describe("SubtitleMenu", () => {
  it("renders nothing when the title has no subtitle tracks", () => {
    // Asserts: container child count; select count.
    const { container } = render(
      <SubtitleMenu tracks={[]} selected={null} onSelect={vi.fn()} />,
    );

    expect(container.childElementCount).toBe(0);
    expect(container.querySelectorAll("select").length).toBe(0);
  });

  it("lists Off and then every track in order under the label Subtitles", () => {
    // Asserts: the combobox named Subtitles; each option's value, text, disabled flag.
    render(
      <SubtitleMenu tracks={TWO_TRACKS} selected={null} onSelect={vi.fn()} />,
    );

    expect(optionsOf(menu())).toEqual([
      { value: "", text: "Off", disabled: false },
      { value: "0", text: "English", disabled: false },
      { value: "1", text: "French (forced)", disabled: false },
    ]);
  });

  it("shows a track that cannot be shown as a disabled option saying why", () => {
    // Asserts: text and disabled flag of an unsupported and an unconverted track's option.
    const tracks = [
      track({ id: "sb_en", language: "en" }),
      track({
        language: "de",
        unsupportedReason: "unsupported subtitle codec: hdmv_pgs_subtitle",
      }),
      track({ language: "fr" }),
    ];

    render(<SubtitleMenu tracks={tracks} selected={0} onSelect={vi.fn()} />);

    expect(optionsOf(menu()).slice(2)).toEqual([
      {
        value: "1",
        text: "German — unavailable: unsupported subtitle codec: hdmv_pgs_subtitle",
        disabled: true,
      },
      { value: "2", text: "French — not available yet", disabled: true },
    ]);
  });

  it("shows Off for no selection and the selected track's position otherwise", () => {
    // Asserts: select value for selected null, 1, then 0 after a rerender.
    const { rerender } = render(
      <SubtitleMenu tracks={TWO_TRACKS} selected={null} onSelect={vi.fn()} />,
    );
    expect(menu().value).toBe("");

    rerender(
      <SubtitleMenu tracks={TWO_TRACKS} selected={1} onSelect={vi.fn()} />,
    );
    expect(menu().value).toBe("1");

    rerender(
      <SubtitleMenu tracks={TWO_TRACKS} selected={0} onSelect={vi.fn()} />,
    );
    expect(menu().value).toBe("0");
  });

  it("reports a track's position as a number and Off as null", () => {
    // Asserts: onSelect call count and arguments.
    const onSelect = vi.fn();
    render(
      <SubtitleMenu tracks={TWO_TRACKS} selected={0} onSelect={onSelect} />,
    );

    fireEvent.change(menu(), { target: { value: "1" } });
    fireEvent.change(menu(), { target: { value: "" } });

    expect(onSelect).toHaveBeenCalledTimes(2);
    expect(onSelect).toHaveBeenNthCalledWith(1, 1);
    expect(onSelect).toHaveBeenNthCalledWith(2, null);
  });

  it("renders an untrusted track title as literal text rather than markup", () => {
    // Asserts: the option's textContent holds the markup; no <b> element.
    const { container } = render(
      <SubtitleMenu
        tracks={[track({ id: "sb_en", language: "en", title: "<b>x</b>" })]}
        selected={null}
        onSelect={vi.fn()}
      />,
    );

    expect(menu().options[1]?.textContent).toBe("English — <b>x</b>");
    expect(container.querySelector("b")).toBeNull();
  });

  it("says not available yet for a track whose unsupported reason is empty", () => {
    // Asserts: the option's text and disabled flag.
    render(
      <SubtitleMenu
        tracks={[track({ language: "de", unsupportedReason: "" })]}
        selected={null}
        onSelect={vi.fn()}
      />,
    );

    expect(optionsOf(menu())[1]).toEqual({
      value: "0",
      text: "German — not available yet",
      disabled: true,
    });
  });
});
