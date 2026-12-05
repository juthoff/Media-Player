/** How far ← and → move playback, in seconds. */
export const SEEK_STEP_SECONDS = 10;

/** How far ↑ and ↓ move the volume, on its 0–1 scale. */
export const VOLUME_STEP = 0.1;

/** What a player shortcut asks for. */
export type PlayerKeyAction =
  | { type: "toggle-play" }
  | { type: "seek"; by: number }
  | { type: "volume"; by: number }
  | { type: "fullscreen" }
  | { type: "mute" }
  | { type: "subtitles" }
  | { type: "escape" };

/** The parts of a keyboard event a shortcut depends on. */
export interface PlayerKeyEvent {
  /** `KeyboardEvent.key`. */
  key: string;
  /** Whether Alt (Option) was held. */
  altKey: boolean;
  /** Whether Control was held. */
  ctrlKey: boolean;
  /** Whether Command (Meta) was held. */
  metaKey: boolean;
}

/** Each shortcut key and its action; letters in both cases. */
const ACTIONS: ReadonlyMap<string, PlayerKeyAction> = new Map<
  string,
  PlayerKeyAction
>([
  [" ", { type: "toggle-play" }],
  ["k", { type: "toggle-play" }],
  ["K", { type: "toggle-play" }],
  ["ArrowLeft", { type: "seek", by: -SEEK_STEP_SECONDS }],
  ["ArrowRight", { type: "seek", by: SEEK_STEP_SECONDS }],
  ["ArrowUp", { type: "volume", by: VOLUME_STEP }],
  ["ArrowDown", { type: "volume", by: -VOLUME_STEP }],
  ["f", { type: "fullscreen" }],
  ["F", { type: "fullscreen" }],
  ["m", { type: "mute" }],
  ["M", { type: "mute" }],
  ["c", { type: "subtitles" }],
  ["C", { type: "subtitles" }],
  ["Escape", { type: "escape" }],
]);

/**
 * The player's keyboard shortcuts (ADR 0036, #1308): Space or K plays and
 * pauses, ← and → seek ten seconds, ↑ and ↓ change the volume, F toggles
 * full screen, M mutes, C toggles subtitles and Escape steps back out. A key
 * held with Alt, Control or Command belongs to the browser or the system, so
 * it is never a shortcut. Pure: which element has focus is the caller's
 * concern.
 *
 * @param event - The keydown.
 * @returns The action, or null for any other key.
 *
 * @example
 * ```ts
 * playerKeyAction({ key: "ArrowRight", altKey: false, ctrlKey: false, metaKey: false });
 * // { type: "seek", by: 10 }
 * ```
 */
export function playerKeyAction(event: PlayerKeyEvent): PlayerKeyAction | null {
  if (event.altKey || event.ctrlKey || event.metaKey) {
    return null;
  }
  return ACTIONS.get(event.key) ?? null;
}
