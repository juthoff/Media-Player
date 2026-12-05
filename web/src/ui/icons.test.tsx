/**
 * Tests for `icons.tsx`, the client's own inline-SVG icons (ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. Every icon is one decorative SVG: per icon, the number of `<svg>`
 *    elements, `aria-hidden`, `focusable`, and its `stroke` of `currentColor`.
 * 2. An extra class is added beside `icon`: the SVG's class list.
 */
import { cleanup, render } from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, describe, expect, it } from "vitest";

import {
  ArrowLeftIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CloseIcon,
  ExitFullscreenIcon,
  FullscreenIcon,
  type IconProps,
  InfoIcon,
  MutedIcon,
  NextEpisodeIcon,
  PauseIcon,
  PlayIcon,
  SearchIcon,
  SkipBackIcon,
  SkipForwardIcon,
  SubtitlesIcon,
  VolumeIcon,
} from "./icons";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup.
  cleanup();
});

/** Every icon the module exports, by name. */
const ICONS: [string, (props: IconProps) => ReactElement][] = [
  ["SearchIcon", SearchIcon],
  ["PlayIcon", PlayIcon],
  ["InfoIcon", InfoIcon],
  ["ChevronLeftIcon", ChevronLeftIcon],
  ["ChevronRightIcon", ChevronRightIcon],
  ["CloseIcon", CloseIcon],
  ["PauseIcon", PauseIcon],
  ["SkipBackIcon", SkipBackIcon],
  ["SkipForwardIcon", SkipForwardIcon],
  ["VolumeIcon", VolumeIcon],
  ["MutedIcon", MutedIcon],
  ["FullscreenIcon", FullscreenIcon],
  ["ExitFullscreenIcon", ExitFullscreenIcon],
  ["SubtitlesIcon", SubtitlesIcon],
  ["ArrowLeftIcon", ArrowLeftIcon],
  ["NextEpisodeIcon", NextEpisodeIcon],
];

describe("icons", () => {
  it.each(ICONS)(
    "renders %s as one hidden, unfocusable SVG in the current colour",
    (_name, Icon) => {
      // Asserts: svg count, aria-hidden, focusable, stroke.
      const { container } = render(<Icon />);

      const svgs = container.querySelectorAll("svg");
      expect(svgs.length).toBe(1);
      const svg = svgs[0];
      expect(svg?.getAttribute("aria-hidden")).toBe("true");
      expect(svg?.getAttribute("focusable")).toBe("false");
      expect(svg?.getAttribute("stroke")).toBe("currentColor");
    },
  );

  it("adds a given class beside icon", () => {
    // Asserts: the svg's class list.
    const { container } = render(<PlayIcon className="hero__play" />);

    expect(container.querySelector("svg")?.getAttribute("class")).toBe(
      "icon hero__play",
    );
  });
});
