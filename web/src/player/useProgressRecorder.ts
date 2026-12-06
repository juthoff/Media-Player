import { useCallback, useRef } from "react";

import type { ApiClient, ProgressUpdate } from "../api/client";
import type { PlaybackItem } from "./usePlayback";

/** How often a playing title's position is recorded, in ms (#1309). */
export const PROGRESS_INTERVAL_MS = 10_000;

/**
 * How long an ordinary progress request may go unanswered before it is
 * aborted, in ms (#1332). One sample interval: by then the next periodic
 * sample is due with a newer position, so waiting longer for the old one
 * only holds that back, while a LAN request that takes this long is hung
 * rather than slow.
 */
export const PROGRESS_TIMEOUT_MS = PROGRESS_INTERVAL_MS;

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

/** An ordinary request on its way. */
interface OrdinaryRequest {
  /** Aborts it: on its timeout, or when a keepalive request overtakes it. */
  controller: AbortController;
  /** Its timeout, cleared once it settles or is overtaken. */
  timer: ReturnType<typeof setTimeout>;
}

/** The recorder's state for one item. */
interface RecorderState {
  /** The item it belongs to, `type/id`. */
  key: string;
  /** The ordinary request on its way, or null when none is. */
  ordinary: OrdinaryRequest | null;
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
 * The update a sample asks to store, or null when it is not worth storing: an
 * element length not known yet, or a position under a second that does not
 * finish the title. The position is clamped to the shorter of the element's
 * length and the probed runtime (#1333), since the server refuses one past
 * its runtime with a 400 and a browser may report a slightly longer length
 * than ffprobe did; a runtime that is not a positive finite number is
 * ignored. Only the end of the title sends `completed`, so the server decides
 * otherwise. Every update carries `writtenAt`, the moment of the sample, which
 * the server orders writes by, so a late request cannot overwrite a newer
 * position (#1388).
 *
 * @param sample - The player's sample.
 * @param runtimeSeconds - The title's probed runtime, if known.
 * @returns The update, or null.
 */
function toUpdate(
  sample: PlaybackSample,
  runtimeSeconds: number | undefined,
): ProgressUpdate | null {
  const { reason, positionSeconds, durationSeconds } = sample;
  if (!(durationSeconds > 0)) {
    return null;
  }
  const ended = reason === "ended";
  if (!ended && !(positionSeconds >= MIN_POSITION_SECONDS)) {
    return null;
  }
  const limit =
    runtimeSeconds !== undefined &&
    Number.isFinite(runtimeSeconds) &&
    runtimeSeconds > 0
      ? Math.min(durationSeconds, runtimeSeconds)
      : durationSeconds;
  const position = Math.min(Math.max(0, positionSeconds), limit);
  // Stamped now, when the sample is taken, not when it is sent: a kept update
  // sent later must keep its place in the server's order (#1388).
  const writtenAt = new Date().toISOString();
  return ended
    ? { positionSeconds: position, completed: true, writtenAt }
    : { positionSeconds: position, writtenAt };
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
 * - an ordinary request unanswered after {@link PROGRESS_TIMEOUT_MS} is
 *   aborted and counts as settled (#1332), so a hung request cannot hold
 *   recording back;
 * - a sample taken as the tab is hidden or closed, or the player is left, is
 *   sent at once with `keepalive`, even while another is on its way, since
 *   the page may be gone before that one settles; it aborts the ordinary
 *   request on its way and drops the kept sample, so neither an older
 *   position landing late nor a kept one sent after it can overwrite the
 *   position it carries (#1332); after the title ended, it keeps the
 *   finished mark until the viewer seeks or plays on;
 * - a failed or aborted request is dropped, never retried on its own and
 *   never surfaced: the next sample, ten seconds later at most, carries a
 *   newer position anyway.
 *
 * Positions are clamped to the shorter of the element's length and
 * `runtimeSeconds`, the probed runtime the server checks them against
 * (#1333), so the ended update is never refused for running a fraction of a
 * second past it.
 *
 * The returned function keeps its identity while `client`, `item.type`,
 * `item.id` and `runtimeSeconds` do; a new item starts afresh, and an old
 * item's kept sample is never sent. A new `runtimeSeconds` alone keeps the
 * recorder's state.
 *
 * @param client - The API client.
 * @param item - The title being played.
 * @param runtimeSeconds - The title's probed `mediaInfo.durationSeconds`;
 *   absent, or not a positive finite number, while unknown.
 * @returns The function the player hands each sample to.
 *
 * @example
 * ```tsx
 * const record = useProgressRecorder(client, item, state.runtimeSeconds);
 * <Player … onSample={record} />
 * ```
 */
export function useProgressRecorder(
  client: ApiClient,
  item: PlaybackItem,
  runtimeSeconds?: number,
): (sample: PlaybackSample) => void {
  const { type, id } = item;
  const key = `${type}/${id}`;
  const stateRef = useRef<RecorderState>({
    key,
    ordinary: null,
    kept: null,
    finished: false,
  });

  return useCallback(
    (sample: PlaybackSample): void => {
      let state = stateRef.current;
      if (state.key !== key) {
        // A new item: whatever the old one had on its way settles unheard.
        state = { key, ordinary: null, kept: null, finished: false };
        stateRef.current = state;
      }
      const update = toUpdate(sample, runtimeSeconds);
      if (update === null) {
        return;
      }

      /**
       * Sends one update; failures and aborts are swallowed, so nothing
       * escapes as an unhandled rejection or reaches the console.
       *
       * @param body - The update.
       * @param keepalive - Whether the request may outlive the page.
       * @param signal - Aborts the request.
       * @returns A promise that settles, never rejecting, with the request.
       */
      const put = (
        body: ProgressUpdate,
        keepalive: boolean,
        signal?: AbortSignal,
      ): Promise<void> =>
        client.upsertProgress(type, id, body, { keepalive, signal }).then(
          () => undefined,
          () => undefined,
        );

      /**
       * Sends an ordinary update under a timeout and, once it settles or
       * times out, the one kept meanwhile.
       *
       * @param body - The update.
       */
      const sendOrdinary = (body: ProgressUpdate): void => {
        const controller = new AbortController();
        /**
         * Frees the slot and sends the kept update, once per request, and
         * only while this request still holds the slot: one overtaken by a
         * keepalive request, or left behind by a new item, settles unheard.
         */
        const settle = (): void => {
          if (
            stateRef.current !== state ||
            state.ordinary?.controller !== controller
          ) {
            return;
          }
          clearTimeout(state.ordinary.timer);
          state.ordinary = null;
          const next = state.kept;
          state.kept = null;
          if (next !== null) {
            sendOrdinary(next);
          }
        };
        const timer = setTimeout(() => {
          // Settles at once rather than on the abort's rejection, so a
          // client that ignored the signal could not keep the slot.
          controller.abort();
          settle();
        }, PROGRESS_TIMEOUT_MS);
        state.ordinary = { controller, timer };
        void put(body, false, controller.signal).then(settle);
      };

      if (sample.reason === "hidden" || sample.reason === "unmount") {
        // The closing update overtakes: the ordinary request on its way would
        // carry an older position, and so would the kept one.
        const overtaken = state.ordinary;
        if (overtaken !== null) {
          state.ordinary = null;
          clearTimeout(overtaken.timer);
          overtaken.controller.abort();
        }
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
      if (state.ordinary !== null) {
        state.kept = update;
        return;
      }
      sendOrdinary(update);
    },
    [client, type, id, key, runtimeSeconds],
  );
}
