/**
 * Tests for `playerKeys`, the pure rule that turns a keydown into the player
 * action it stands for (#1308, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. The step sizes are fixed: `SEEK_STEP_SECONDS` and `VOLUME_STEP`.
 * 2. Every shortcut maps to its action, in either case for letters: per key,
 *    the returned action object (`type`, and `by` for seek and volume).
 * 3. A shortcut held with Alt, Ctrl or Cmd is left to the browser: per key
 *    and per modifier, the result is null.
 * 4. Any other key is not a shortcut: per key, the result is null.
 *
 * Out of scope: where the keys come from and what the player does with an
 * action (`Player.test.tsx`).
 */
import { describe, expect, it } from "vitest";

import {
  playerKeyAction,
  type PlayerKeyAction,
  SEEK_STEP_SECONDS,
  VOLUME_STEP,
} from "./playerKeys";

/** A keydown with no modifier held. */
const PLAIN = { altKey: false, ctrlKey: false, metaKey: false };

/** Every shortcut key and the action it is specified to map to. */
const SHORTCUTS: { key: string; action: PlayerKeyAction }[] = [
  { key: " ", action: { type: "toggle-play" } },
  { key: "k", action: { type: "toggle-play" } },
  { key: "K", action: { type: "toggle-play" } },
  { key: "ArrowLeft", action: { type: "seek", by: -10 } },
  { key: "ArrowRight", action: { type: "seek", by: 10 } },
  { key: "ArrowUp", action: { type: "volume", by: 0.1 } },
  { key: "ArrowDown", action: { type: "volume", by: -0.1 } },
  { key: "f", action: { type: "fullscreen" } },
  { key: "F", action: { type: "fullscreen" } },
  { key: "m", action: { type: "mute" } },
  { key: "M", action: { type: "mute" } },
  { key: "c", action: { type: "subtitles" } },
  { key: "C", action: { type: "subtitles" } },
  { key: "Escape", action: { type: "escape" } },
];

/** The modifiers that hand a key back to the browser. */
const MODIFIERS = ["altKey", "ctrlKey", "metaKey"] as const;

describe("playerKeys", () => {
  it("steps 10 seconds when seeking and a tenth when changing volume", () => {
    // Asserts: SEEK_STEP_SECONDS and VOLUME_STEP.
    expect(SEEK_STEP_SECONDS).toBe(10);
    expect(VOLUME_STEP).toBe(0.1);
  });

  it.each(SHORTCUTS)("maps $key to its action", ({ key, action }) => {
    // Asserts: the returned action object.
    expect(playerKeyAction({ key, ...PLAIN })).toEqual(action);
  });

  it.each(
    SHORTCUTS.flatMap(({ key }) =>
      MODIFIERS.map((modifier) => ({ key, modifier })),
    ),
  )("ignores $key held with $modifier", ({ key, modifier }) => {
    // Asserts: the result is null.
    expect(playerKeyAction({ key, ...PLAIN, [modifier]: true })).toBeNull();
  });

  it.each(["Enter", "a", "Tab", "j", "Shift", "ArrowUpDown", ""])(
    "maps %j to nothing",
    (key) => {
      // Asserts: the result is null.
      expect(playerKeyAction({ key, ...PLAIN })).toBeNull();
    },
  );
});
