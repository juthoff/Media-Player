/**
 * Tests for `usePressIntent`, the hook that decides what a click on the video
 * or on the empty part of an overlay bar means from the press before it
 * (#1327, #1389, #1390, ADR 0036).
 *
 * The hook reads nothing of an event but its `pointerType`, so a press is a
 * plain object carrying one. `togglePlay` and `hide` are mocks; the hook
 * renders nothing, so no call needs `act`.
 *
 * Scenarios and the attributes each one checks:
 * 1. A click on the video with no press before it plays or pauses, as a click
 *    from assistive technology must: `togglePlay`'s and `hide`'s call counts.
 * 2. A mouse click on the video plays or pauses, controls shown or hidden:
 *    `togglePlay`'s and `hide`'s call counts for each.
 * 3. A touch or pen tap on the video with the controls shown hides them and
 *    never plays: `hide`'s and `togglePlay`'s call counts for each pointer.
 * 4. A touch or pen tap on the video with the controls hidden does neither:
 *    both call counts for each pointer.
 * 5. A press on the video is used by one click: both call counts after a
 *    second click with no press of its own.
 * 6. A cancelled press on the video is forgotten: both call counts after a
 *    touch press, `forgetVideoPress` and a click.
 * 7. Whether the controls showed is read at the press, not at the click: both
 *    call counts for a touch press while shown clicked after they hid, and
 *    for one while hidden clicked after they showed.
 * 8. The video's press outlives a rerender, and its click calls the latest
 *    `togglePlay` and `hide`: each mock's call count, old and new, for a
 *    mouse click and for a touch tap.
 * 9. A click on a bar's empty part with no press before it does nothing: both
 *    call counts.
 * 10. A mouse click on a bar's empty part does nothing, controls shown or
 *     hidden: both call counts for each.
 * 11. A touch or pen tap on a bar's empty part with the controls shown hides
 *     them and never plays: both call counts for each pointer.
 * 12. A touch or pen tap on a bar's empty part with the controls hidden does
 *     nothing: both call counts for each pointer.
 * 13. A bar press is used by one click: `hide`'s call count after a second
 *     click.
 * 14. A forgotten bar press is gone: both call counts after a touch press,
 *     `forgetBarPress` and a click.
 * 15. A bar's press never reaches a click on the video: both call counts
 *     after a touch press on a bar and a click on the video.
 * 16. The video's press never reaches a click on a bar, and stays for the
 *     video's own click: both call counts after the bar click and after the
 *     video click.
 * 17. Forgetting one press leaves the other: `hide`'s call count after each
 *     click, for the video's press forgotten and for the bar's.
 * 18. Forgetting with no press noted neither throws nor changes the next
 *     click: no throw, and `togglePlay`'s call count.
 *
 * Out of scope: the assembled behaviour (`Player.test.tsx`) — the stage's
 * `pointerdown` waking the controls before the click, which element a press
 * lands on, and what counts as a bar's empty part (`PlayerOverlay.test.tsx`);
 * and the hiding itself (`useAutoHide.test.ts`).
 */
import type { PointerEvent } from "react";

import { cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { usePressIntent } from "./usePressIntent";

/** The hook's arguments, as props so a rerender can change them. */
interface Props {
  /** Whether the controls are shown. */
  visible: boolean;
  /** The play toggle the video's click may call. */
  togglePlay: () => void;
  /** What hides the controls. */
  hide: () => void;
}

/**
 * Renders `usePressIntent` with fresh `togglePlay` and `hide` mocks.
 *
 * @param visible - Whether the controls are shown on the first render.
 * @returns The `renderHook` result, the two mocks, and `show`, which
 *   rerenders with another `visible` and the same mocks.
 */
function renderPressIntent(visible: boolean) {
  const togglePlay = vi.fn<() => void>();
  const hide = vi.fn<() => void>();
  const rendered = renderHook(
    (props: Props) =>
      usePressIntent(props.visible, props.togglePlay, props.hide),
    { initialProps: { visible, togglePlay, hide } },
  );
  return {
    ...rendered,
    togglePlay,
    hide,
    show: (shown: boolean): void =>
      rendered.rerender({ visible: shown, togglePlay, hide }),
  };
}

/**
 * A `pointerdown` on the video, as far as the hook reads one.
 *
 * @param pointerType - `mouse`, `touch` or `pen`.
 * @returns The event.
 */
function videoPress(pointerType: string): PointerEvent<HTMLVideoElement> {
  return { pointerType } as PointerEvent<HTMLVideoElement>;
}

/**
 * A `pointerdown` on an overlay bar, as far as the hook reads one.
 *
 * @param pointerType - `mouse`, `touch` or `pen`.
 * @returns The event.
 */
function barPress(pointerType: string): PointerEvent<HTMLDivElement> {
  return { pointerType } as PointerEvent<HTMLDivElement>;
}

/** The two pointers that tap rather than click. */
const TAPS = [{ pointerType: "touch" }, { pointerType: "pen" }];

/** The controls shown, and hidden. */
const VISIBILITIES = [{ visible: true }, { visible: false }];

afterEach(() => {
  cleanup();
});

describe("usePressIntent on the video", () => {
  it("plays or pauses on a click with no press before it", () => {
    // Asserts: togglePlay's and hide's call counts.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleVideoClick();

    expect(togglePlay).toHaveBeenCalledTimes(1);
    expect(hide).not.toHaveBeenCalled();
  });

  it.each(VISIBILITIES)(
    "plays or pauses on a mouse click with the controls shown: $visible",
    ({ visible }) => {
      // Asserts: togglePlay's and hide's call counts.
      const { result, togglePlay, hide } = renderPressIntent(visible);

      result.current.handleVideoPointerDown(videoPress("mouse"));
      result.current.handleVideoClick();

      expect(togglePlay).toHaveBeenCalledTimes(1);
      expect(hide).not.toHaveBeenCalled();
    },
  );

  it.each(TAPS)(
    "hides shown controls on a $pointerType tap and never plays",
    ({ pointerType }) => {
      // Asserts: hide's and togglePlay's call counts.
      const { result, togglePlay, hide } = renderPressIntent(true);

      result.current.handleVideoPointerDown(videoPress(pointerType));
      result.current.handleVideoClick();

      expect(hide).toHaveBeenCalledTimes(1);
      expect(togglePlay).not.toHaveBeenCalled();
    },
  );

  it.each(TAPS)(
    "does nothing on a $pointerType tap while the controls are hidden",
    ({ pointerType }) => {
      // Asserts: hide's and togglePlay's call counts.
      const { result, togglePlay, hide } = renderPressIntent(false);

      result.current.handleVideoPointerDown(videoPress(pointerType));
      result.current.handleVideoClick();

      expect(hide).not.toHaveBeenCalled();
      expect(togglePlay).not.toHaveBeenCalled();
    },
  );

  it("uses a press for one click only", () => {
    // Asserts: both call counts after a second click with no press of its own.
    const { result, togglePlay, hide } = renderPressIntent(true);
    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.handleVideoClick();
    expect(hide).toHaveBeenCalledTimes(1);

    result.current.handleVideoClick();

    expect(hide).toHaveBeenCalledTimes(1);
    expect(togglePlay).toHaveBeenCalledTimes(1);
  });

  it("forgets a press the browser cancelled", () => {
    // Asserts: both call counts after a touch press, forgetVideoPress and a click.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.forgetVideoPress();
    result.current.handleVideoClick();

    expect(togglePlay).toHaveBeenCalledTimes(1);
    expect(hide).not.toHaveBeenCalled();
  });

  it("reads whether the controls showed at the press, not at the click", () => {
    // Asserts: both call counts for a press while shown clicked once hidden,
    // and for a press while hidden clicked once shown.
    const { result, togglePlay, hide, show } = renderPressIntent(true);

    result.current.handleVideoPointerDown(videoPress("touch"));
    show(false);
    result.current.handleVideoClick();
    expect(hide).toHaveBeenCalledTimes(1);

    result.current.handleVideoPointerDown(videoPress("touch"));
    show(true);
    result.current.handleVideoClick();
    expect(hide).toHaveBeenCalledTimes(1);
    expect(togglePlay).not.toHaveBeenCalled();
  });

  it("keeps the press across a rerender and calls the latest togglePlay and hide", () => {
    // Asserts: each mock's call count, old and new, for a mouse click and a touch tap.
    const { result, togglePlay, hide, rerender } = renderPressIntent(true);
    const laterToggle = vi.fn<() => void>();
    const laterHide = vi.fn<() => void>();

    result.current.handleVideoPointerDown(videoPress("mouse"));
    rerender({ visible: true, togglePlay: laterToggle, hide: laterHide });
    result.current.handleVideoClick();
    expect(laterToggle).toHaveBeenCalledTimes(1);

    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.handleVideoClick();
    expect(laterHide).toHaveBeenCalledTimes(1);

    expect(togglePlay).not.toHaveBeenCalled();
    expect(hide).not.toHaveBeenCalled();
  });
});

describe("usePressIntent on a bar's empty part", () => {
  it("does nothing on a click with no press before it", () => {
    // Asserts: hide's and togglePlay's call counts.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleEmptyBarClick();

    expect(hide).not.toHaveBeenCalled();
    expect(togglePlay).not.toHaveBeenCalled();
  });

  it.each(VISIBILITIES)(
    "does nothing on a mouse click with the controls shown: $visible",
    ({ visible }) => {
      // Asserts: hide's and togglePlay's call counts.
      const { result, togglePlay, hide } = renderPressIntent(visible);

      result.current.handleEmptyBarPointerDown(barPress("mouse"));
      result.current.handleEmptyBarClick();

      expect(hide).not.toHaveBeenCalled();
      expect(togglePlay).not.toHaveBeenCalled();
    },
  );

  it.each(TAPS)(
    "hides shown controls on a $pointerType tap and never plays",
    ({ pointerType }) => {
      // Asserts: hide's and togglePlay's call counts.
      const { result, togglePlay, hide } = renderPressIntent(true);

      result.current.handleEmptyBarPointerDown(barPress(pointerType));
      result.current.handleEmptyBarClick();

      expect(hide).toHaveBeenCalledTimes(1);
      expect(togglePlay).not.toHaveBeenCalled();
    },
  );

  it.each(TAPS)(
    "does nothing on a $pointerType tap while the controls are hidden",
    ({ pointerType }) => {
      // Asserts: hide's and togglePlay's call counts.
      const { result, togglePlay, hide } = renderPressIntent(false);

      result.current.handleEmptyBarPointerDown(barPress(pointerType));
      result.current.handleEmptyBarClick();

      expect(hide).not.toHaveBeenCalled();
      expect(togglePlay).not.toHaveBeenCalled();
    },
  );

  it("uses a press for one click only", () => {
    // Asserts: hide's call count after a second click.
    const { result, hide } = renderPressIntent(true);
    result.current.handleEmptyBarPointerDown(barPress("touch"));
    result.current.handleEmptyBarClick();
    expect(hide).toHaveBeenCalledTimes(1);

    result.current.handleEmptyBarClick();

    expect(hide).toHaveBeenCalledTimes(1);
  });

  it("forgets a press no click on the empty part follows", () => {
    // Asserts: both call counts after a touch press, forgetBarPress and a click.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleEmptyBarPointerDown(barPress("touch"));
    result.current.forgetBarPress();
    result.current.handleEmptyBarClick();

    expect(hide).not.toHaveBeenCalled();
    expect(togglePlay).not.toHaveBeenCalled();
  });
});

describe("usePressIntent between the video and a bar", () => {
  it("keeps a bar's press from a click on the video", () => {
    // Asserts: both call counts after a touch press on a bar and a click on the video.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleEmptyBarPointerDown(barPress("touch"));
    result.current.handleVideoClick();

    expect(togglePlay).toHaveBeenCalledTimes(1);
    expect(hide).not.toHaveBeenCalled();
  });

  it("keeps the video's press from a click on a bar, and for the video's own click", () => {
    // Asserts: both call counts after the bar click and after the video click.
    const { result, togglePlay, hide } = renderPressIntent(true);

    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.handleEmptyBarClick();
    expect(hide).not.toHaveBeenCalled();
    expect(togglePlay).not.toHaveBeenCalled();

    result.current.handleVideoClick();
    expect(hide).toHaveBeenCalledTimes(1);
    expect(togglePlay).not.toHaveBeenCalled();
  });

  it("leaves the other press when one is forgotten", () => {
    // Asserts: hide's call count after each click, for the video's press
    // forgotten and for the bar's.
    const { result, hide } = renderPressIntent(true);

    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.handleEmptyBarPointerDown(barPress("touch"));
    result.current.forgetVideoPress();
    result.current.handleEmptyBarClick();
    expect(hide).toHaveBeenCalledTimes(1);

    result.current.handleVideoPointerDown(videoPress("touch"));
    result.current.handleEmptyBarPointerDown(barPress("touch"));
    result.current.forgetBarPress();
    result.current.handleVideoClick();
    expect(hide).toHaveBeenCalledTimes(2);
  });

  it("neither throws nor changes the next click when there is nothing to forget", () => {
    // Asserts: no throw; togglePlay's call count.
    const { result, togglePlay } = renderPressIntent(true);

    expect(() => {
      result.current.forgetVideoPress();
      result.current.forgetBarPress();
    }).not.toThrow();
    result.current.handleVideoClick();

    expect(togglePlay).toHaveBeenCalledTimes(1);
  });
});
