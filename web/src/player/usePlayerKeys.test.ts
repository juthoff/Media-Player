/**
 * Tests for `usePlayerKeys`, the hook that carries out the player's keyboard
 * shortcuts from one document `keydown` listener and wakes the controls on
 * any key (#1308, #1325, #1553).
 *
 * Every handler and `wake` is a mock. Keys are fired with `fireEvent.keyDown`
 * on an element in the document, whose return value is false exactly when the
 * hook prevented the key's default. Elements a test adds are removed when it
 * finishes.
 *
 * Scenarios and the attributes each one checks:
 * 1. Each shortcut reaches its own handler, with the step where it has one:
 *    that handler's calls and arguments, every other handler's call count,
 *    and the `fireEvent` return value.
 * 2. Every key wakes the controls, whether or not the hook acts on it: `wake`'s
 *    call count after a shortcut, a key that is none, a key in a field and a
 *    shortcut held with Control.
 * 3. A key that is no shortcut is left alone: every handler's call count and
 *    the `fireEvent` return value.
 * 4. A field keeps its keys: every handler's call count and the `fireEvent`
 *    return value for K and ← in an input, a range slider, a select and a
 *    textarea.
 * 5. Escape still steps out from a field: `escape`'s call count and the
 *    `fireEvent` return value, for each field.
 * 6. Space is left to a focused button, but K on it plays or pauses and other
 *    shortcuts act: `togglePlay`'s and `skip`'s calls and the `fireEvent`
 *    return values.
 * 7. Space on a focused link plays or pauses: `togglePlay`'s call count and
 *    the `fireEvent` return value.
 * 8. A held key repeats seeking and volume: `skip`'s and `nudgeVolume`'s
 *    calls and the `fireEvent` return values, for repeated keydowns.
 * 9. A held toggle does not flicker, though its default is still prevented:
 *    each toggle handler's call count and the `fireEvent` return value for a
 *    repeated keydown.
 * 10. A shortcut held with Alt, Control or Command is the browser's: every
 *     handler's call count and the `fireEvent` return value.
 * 11. The listener uses the latest handlers and `wake`: each mock's call
 *     count, old and new, after a rerender with new ones.
 * 12. One key acts once however often the player rerenders: `togglePlay`'s
 *     call count after three rerenders.
 * 13. Unmounting removes the listener: every handler's and `wake`'s call
 *     count and the `fireEvent` return value after unmount.
 *
 * Out of scope: which key names which action, both letter cases and each
 * modifier on its own (`playerKeys.test.ts`), what each handler does to the
 * video (`mediaControls.test.ts`, `useFullscreen.test.ts`) and Escape's
 * layers (`Player.test.tsx`).
 */
import { cleanup, fireEvent, renderHook } from "@testing-library/react";
import {
  afterEach,
  describe,
  expect,
  it,
  type Mock,
  onTestFinished,
  vi,
} from "vitest";

import { SEEK_STEP_SECONDS, VOLUME_STEP } from "./playerKeys";
import { type PlayerKeyHandlers, usePlayerKeys } from "./usePlayerKeys";

/** Each handler as a mock, so a test reads its calls. */
type HandlerMocks = {
  [Name in keyof PlayerKeyHandlers]: Mock<PlayerKeyHandlers[Name]>;
};

/** The hook's arguments, as props so a rerender can change them. */
interface Props {
  /** What each shortcut does. */
  handlers: PlayerKeyHandlers;
  /** Shows the controls. */
  wake: () => void;
}

/**
 * A fresh mock for every handler.
 *
 * @returns The handlers.
 */
function handlerMocks(): HandlerMocks {
  return {
    togglePlay: vi.fn(),
    skip: vi.fn(),
    nudgeVolume: vi.fn(),
    toggleFullscreen: vi.fn(),
    toggleMute: vi.fn(),
    toggleSubtitles: vi.fn(),
    escape: vi.fn(),
  };
}

/**
 * Renders `usePlayerKeys` with fresh handler and `wake` mocks.
 *
 * @returns The `renderHook` result, the handlers and `wake`.
 */
function renderKeys() {
  const handlers = handlerMocks();
  const wake = vi.fn<() => void>();
  const rendered = renderHook(
    (props: Props) => usePlayerKeys(props.handlers, props.wake),
    {
      initialProps: { handlers, wake },
    },
  );
  return { ...rendered, handlers, wake };
}

/**
 * The total number of calls across every handler.
 *
 * @param handlers - The mocks.
 * @returns How many times any of them was called.
 */
function handlerCalls(handlers: HandlerMocks): number {
  return Object.values(handlers)
    .map((handler) => handler.mock.calls.length)
    .reduce((total, calls) => total + calls, 0);
}

/**
 * Adds an element to the document for the current test and removes it when
 * the test finishes, pass or fail.
 *
 * @param tag - The element's tag name.
 * @param attributes - Attributes to set on it.
 * @returns The element.
 */
function mount<Tag extends keyof HTMLElementTagNameMap>(
  tag: Tag,
  attributes: Record<string, string> = {},
): HTMLElementTagNameMap[Tag] {
  const element = document.createElement(tag);
  for (const [name, value] of Object.entries(attributes)) {
    element.setAttribute(name, value);
  }
  document.body.append(element);
  onTestFinished(() => element.remove());
  return element;
}

/**
 * Fires a keydown on `target`.
 *
 * @param key - `KeyboardEvent.key`.
 * @param init - Further event properties: `repeat` and the modifiers.
 * @param target - Where the key lands; the document's body by default.
 * @returns False when the hook prevented the key's default.
 */
function press(
  key: string,
  init: KeyboardEventInit = {},
  target: Element = document.body,
): boolean {
  return fireEvent.keyDown(target, { key, ...init });
}

/** Each shortcut key, the handler it reaches and the arguments it passes. */
const SHORTCUTS: {
  key: string;
  handler: keyof PlayerKeyHandlers;
  args: number[];
}[] = [
  { key: " ", handler: "togglePlay", args: [] },
  { key: "k", handler: "togglePlay", args: [] },
  { key: "ArrowLeft", handler: "skip", args: [-SEEK_STEP_SECONDS] },
  { key: "ArrowRight", handler: "skip", args: [SEEK_STEP_SECONDS] },
  { key: "ArrowUp", handler: "nudgeVolume", args: [VOLUME_STEP] },
  { key: "ArrowDown", handler: "nudgeVolume", args: [-VOLUME_STEP] },
  { key: "f", handler: "toggleFullscreen", args: [] },
  { key: "m", handler: "toggleMute", args: [] },
  { key: "c", handler: "toggleSubtitles", args: [] },
  { key: "Escape", handler: "escape", args: [] },
];

/** The fields that own their keys, each as a tag and its attributes. */
const FIELDS: {
  field: string;
  tag: "input" | "select" | "textarea";
  attributes: Record<string, string>;
}[] = [
  { field: "a text input", tag: "input", attributes: {} },
  { field: "a range slider", tag: "input", attributes: { type: "range" } },
  { field: "a select", tag: "select", attributes: {} },
  { field: "a textarea", tag: "textarea", attributes: {} },
];

afterEach(() => {
  cleanup();
});

describe("usePlayerKeys", () => {
  it.each(SHORTCUTS)(
    "hands $key to $handler and prevents its default",
    ({ key, handler, args }) => {
      // Asserts: the handler's calls and arguments; the other handlers' call count; fireEvent's return value.
      const { handlers } = renderKeys();

      const notPrevented = press(key);

      expect(handlers[handler]).toHaveBeenCalledTimes(1);
      expect(handlers[handler]).toHaveBeenCalledWith(...args);
      expect(handlerCalls(handlers)).toBe(1);
      expect(notPrevented).toBe(false);
    },
  );

  it("wakes the controls on every key, acted on or not", () => {
    // Asserts: wake's call count after each of four keys.
    const { wake } = renderKeys();
    const input = mount("input");

    press("k");
    expect(wake).toHaveBeenCalledTimes(1);
    press("x");
    expect(wake).toHaveBeenCalledTimes(2);
    press("k", {}, input);
    expect(wake).toHaveBeenCalledTimes(3);
    press("k", { ctrlKey: true });
    expect(wake).toHaveBeenCalledTimes(4);
  });

  it("leaves a key that is no shortcut alone", () => {
    // Asserts: every handler's call count; fireEvent's return value.
    const { handlers } = renderKeys();

    const notPrevented = press("x");

    expect(handlerCalls(handlers)).toBe(0);
    expect(notPrevented).toBe(true);
  });

  it.each(FIELDS)("leaves K and ← to $field", ({ tag, attributes }) => {
    // Asserts: every handler's call count; fireEvent's return values.
    const { handlers } = renderKeys();
    const field = mount(tag, attributes);

    expect(press("k", {}, field)).toBe(true);
    expect(press("ArrowLeft", {}, field)).toBe(true);
    expect(handlerCalls(handlers)).toBe(0);
  });

  it.each(FIELDS)("steps out on Escape from $field", ({ tag, attributes }) => {
    // Asserts: escape's call count; fireEvent's return value.
    const { handlers } = renderKeys();
    const field = mount(tag, attributes);

    const notPrevented = press("Escape", {}, field);

    expect(handlers.escape).toHaveBeenCalledTimes(1);
    expect(notPrevented).toBe(false);
  });

  it("leaves Space to a focused button, but plays on K and skips on → there", () => {
    // Asserts: togglePlay's and skip's calls; fireEvent's return values.
    const { handlers } = renderKeys();
    const button = mount("button");

    expect(press(" ", {}, button)).toBe(true);
    expect(handlers.togglePlay).not.toHaveBeenCalled();

    expect(press("k", {}, button)).toBe(false);
    expect(handlers.togglePlay).toHaveBeenCalledTimes(1);

    expect(press("ArrowRight", {}, button)).toBe(false);
    expect(handlers.skip).toHaveBeenCalledWith(SEEK_STEP_SECONDS);
  });

  it("plays or pauses on Space on a focused link", () => {
    // Asserts: togglePlay's call count; fireEvent's return value.
    const { handlers } = renderKeys();
    const link = mount("a", { href: "#/movies" });

    const notPrevented = press(" ", {}, link);

    expect(handlers.togglePlay).toHaveBeenCalledTimes(1);
    expect(notPrevented).toBe(false);
  });

  it.each([
    { key: "ArrowLeft", handler: "skip" as const },
    { key: "ArrowRight", handler: "skip" as const },
    { key: "ArrowUp", handler: "nudgeVolume" as const },
    { key: "ArrowDown", handler: "nudgeVolume" as const },
  ])("repeats $handler while $key is held", ({ key, handler }) => {
    // Asserts: the handler's call count; fireEvent's return values.
    const { handlers } = renderKeys();

    expect(press(key)).toBe(false);
    expect(press(key, { repeat: true })).toBe(false);
    expect(press(key, { repeat: true })).toBe(false);

    expect(handlers[handler]).toHaveBeenCalledTimes(3);
  });

  it.each([
    { key: " ", handler: "togglePlay" as const },
    { key: "k", handler: "togglePlay" as const },
    { key: "f", handler: "toggleFullscreen" as const },
    { key: "m", handler: "toggleMute" as const },
    { key: "c", handler: "toggleSubtitles" as const },
    { key: "Escape", handler: "escape" as const },
  ])(
    "does not repeat $handler while $key is held, but still prevents its default",
    ({ key, handler }) => {
      // Asserts: the handler's call count; fireEvent's return value.
      const { handlers } = renderKeys();

      const notPrevented = press(key, { repeat: true });

      expect(handlers[handler]).not.toHaveBeenCalled();
      expect(notPrevented).toBe(false);
    },
  );

  it.each([
    { modifier: "Alt", init: { altKey: true } },
    { modifier: "Control", init: { ctrlKey: true } },
    { modifier: "Command", init: { metaKey: true } },
  ])("leaves a shortcut held with $modifier to the browser", ({ init }) => {
    // Asserts: every handler's call count; fireEvent's return values.
    const { handlers } = renderKeys();

    expect(press("k", init)).toBe(true);
    expect(press("ArrowLeft", init)).toBe(true);
    expect(handlerCalls(handlers)).toBe(0);
  });

  it("uses the handlers and wake of the latest render", () => {
    // Asserts: each mock's call count, old and new.
    const { handlers, wake, rerender } = renderKeys();
    const later = handlerMocks();
    const laterWake = vi.fn<() => void>();

    rerender({ handlers: later, wake: laterWake });
    press("k");

    expect(later.togglePlay).toHaveBeenCalledTimes(1);
    expect(laterWake).toHaveBeenCalledTimes(1);
    expect(handlers.togglePlay).not.toHaveBeenCalled();
    expect(wake).not.toHaveBeenCalled();
  });

  it("acts once on a key however often the player rerenders", () => {
    // Asserts: togglePlay's call count.
    const { handlers, wake, rerender } = renderKeys();

    rerender({ handlers, wake });
    rerender({ handlers, wake });
    rerender({ handlers, wake });
    press("k");

    expect(handlers.togglePlay).toHaveBeenCalledTimes(1);
  });

  it("stops listening when it unmounts", () => {
    // Asserts: every handler's and wake's call count; fireEvent's return value.
    const { handlers, wake, unmount } = renderKeys();

    unmount();
    const notPrevented = press("k");

    expect(handlerCalls(handlers)).toBe(0);
    expect(wake).not.toHaveBeenCalled();
    expect(notPrevented).toBe(true);
  });
});
