import { useCallback, useRef } from "react";

import type { ApiClient, ProgressUpdate } from "../api/client";
import type { PlaybackItem } from "./usePlayback";

/** How often a playing title's position is recorded, in ms (#1309). */
export const PROGRESS_INTERVAL_MS = 10_000;

/**
 * Why the player took a sample: the periodic tick while playing, a pause, the
 * end of a seek, the end of the title, the tab being hidden or closed, or the
 * player being left.
 */
export type SampleReason =
  "interval" | "pause" | "seeked" | "ended" | "hidden" | "unmount";

/** Where playback is, as the player reports it to be recorded. */
export interface PlaybackSample {
  /** Why it was taken. */
  reason: SampleReason;
  /** The position, in seconds. */
  positionSeconds: number;
  /** The title's length, in seconds; 0 or less while unknown. */
  durationSeconds: number;
}

/** The smallest position worth recording: a title barely opened is not in progress. */
const MIN_POSITION_SECONDS = 1;

/** The recorder's state for one item. */
interface RecorderState {
  /** The item it belongs to, `type/id`. */
  key: string;
  /** Whether an ordinary request is on its way. */
  inFlight: boolean;
  /** The latest update that arrived while one was on its way, sent when it settles. */
  kept: ProgressUpdate | null;
  /**
   * Whether the title ended with no ordinary sample since: a closing sample
   * then carries `completed` too, so leaving at the end, before the ended
   * update has gone out or settled, cannot unmark the title.
   */
  finished: boolean;
}

/**
 * The update a sample asks to store, or null when it is not worth storing: a
 * length not known yet, or a position under a second that does not finish the
 * title. The position is clamped to the length, since the server refuses one
 * past the end with a 400; only the end of the title sends `completed`, so
 * the server decides otherwise.
 *
 * @param sample - The player's sample.
 * @returns The update, or null.
 */
function toUpdate(sample: PlaybackSample): ProgressUpdate | null {
  const { reason, positionSeconds, durationSeconds } = sample;
  if (!(durationSeconds > 0)) {
    return null;
  }
  const ended = reason === "ended";
  if (!ended && !(positionSeconds >= MIN_POSITION_SECONDS)) {
    return null;
  }
  const position = Math.min(Math.max(0, positionSeconds), durationSeconds);
  return ended
    ? { positionSeconds: position, completed: true }
    : { positionSeconds: position };
}

/**
 * Records a title's playback progress with `upsertProgress` (#1309), so
 * Continue watching and Resume know where the viewer stopped.
 *
 * The player decides when to sample (`Player`'s `onSample`); this decides
 * what reaches the server:
 * - at most one ordinary request at a time: samples that arrive meanwhile
 *   are not queued up, only the latest is kept and sent once the request
 *   settles;
 * - a sample taken as the tab is hidden or closed, or the player is left, is
 *   sent at once with `keepalive`, even while another is on its way, since
 *   the page may be gone before that one settles; after the title ended, it
 *   keeps the finished mark until the viewer seeks or plays on;
 * - a failed request is dropped, never retried on its own and never
 *   surfaced: the next sample, ten seconds later at most, carries a newer
 *   position anyway.
 *
 * The returned function keeps its identity while `client`, `item.type` and
 * `item.id` do; a new item starts afresh, and an old item's kept sample is
 * never sent.
 *
 * @param client - The API client.
 * @param item - The title being played.
 * @returns The function the player hands each sample to.
 *
 * @example
 * ```tsx
 * const record = useProgressRecorder(client, item);
 * <Player … onSample={record} />
 * ```
 */
export function useProgressRecorder(
  client: ApiClient,
  item: PlaybackItem,
): (sample: PlaybackSample) => void {
  const { type, id } = item;
  const key = `${type}/${id}`;
  const stateRef = useRef<RecorderState>({
    key,
    inFlight: false,
    kept: null,
    finished: false,
  });

  return useCallback(
    (sample: PlaybackSample): void => {
      let state = stateRef.current;
      if (state.key !== key) {
        // A new item: whatever the old one had on its way settles unheard.
        state = { key, inFlight: false, kept: null, finished: false };
        stateRef.current = state;
      }
      const update = toUpdate(sample);
      if (update === null) {
        return;
      }

      /**
       * Sends one update; failures are swallowed, so nothing escapes as an
       * unhandled rejection or reaches the console.
       *
       * @param body - The update.
       * @param keepalive - Whether the request may outlive the page.
       * @returns A promise that settles, never rejecting, with the request.
       */
      const put = (body: ProgressUpdate, keepalive: boolean): Promise<void> =>
        client.upsertProgress(type, id, body, { keepalive }).then(
          () => undefined,
          () => undefined,
        );

      /**
       * Sends an ordinary update and, once it settles, the one kept meanwhile.
       *
       * @param body - The update.
       */
      const sendOrdinary = (body: ProgressUpdate): void => {
        state.inFlight = true;
        void put(body, false).then(() => {
          if (stateRef.current !== state) {
            return;
          }
          state.inFlight = false;
          const next = state.kept;
          state.kept = null;
          if (next !== null) {
            sendOrdinary(next);
          }
        });
      };

      if (sample.reason === "hidden" || sample.reason === "unmount") {
        state.kept = null;
        void put(
          state.finished ? { ...update, completed: true } : update,
          true,
        );
        return;
      }
      // INVARIANT: every ordinary sample sets or clears the mark. At the end a
      // browser fires `pause` before `ended` (HTML media spec), so `ended` wins.
      state.finished = update.completed === true;
      if (state.inFlight) {
        state.kept = update;
        return;
      }
      sendOrdinary(update);
    },
    [client, type, id, key],
  );
}
