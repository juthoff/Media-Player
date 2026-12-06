/**
 * Tests for `useProgressRecorder`, the hook that turns the player's playback
 * samples into `upsertProgress` calls (#1309): what each sample sends, which
 * samples are not worth sending, and how it keeps to one request in flight.
 *
 * The client is a fake whose `upsertProgress` returns a promise the test
 * settles by hand, so the in-flight window is observable; like `fetch`, it
 * rejects with an `AbortError` once the request's signal aborts. The timeout
 * scenarios run on fake timers.
 *
 * Scenarios and the attributes each one checks:
 * 1. An ordinary sample becomes one update: for `interval`, `pause` and
 *    `seeked`, the number of `upsertProgress` calls, its `type` and `id`, the
 *    update's `positionSeconds`, the absence of a `completed` key, and the
 *    options' `keepalive` (false).
 * 2. An `ended` sample marks the title finished: the update's
 *    `positionSeconds` and `completed` (true), and `keepalive` (false).
 * 3. A sample sent as the page goes away asks for keepalive: for `hidden` and
 *    `unmount`, the options' `keepalive` (true), the update's
 *    `positionSeconds` and the absence of `completed`.
 * 4. The position is clamped to the runtime: the update's `positionSeconds`
 *    for a position past the duration, and for an `ended` sample at a
 *    negative position.
 * 5. A sample with nothing worth storing is not sent: the number of
 *    `upsertProgress` calls for a duration of 0 and of -1, and for a position
 *    of 0 and 0.99 on each non-`ended` reason; a position of exactly 1 is
 *    sent; an `ended` sample at 0 is sent with `completed` true.
 * 6. One request in flight: three samples while one is pending send nothing
 *    more; once it resolves exactly one more goes out, carrying the last
 *    sample's position; once that resolves nothing else is sent.
 * 7. The kept sample also goes out after a failure: the number of calls and
 *    the second call's `positionSeconds` once the pending request rejects.
 * 8. A `hidden` or `unmount` sample does not wait: the number of calls right
 *    after it while another is pending, its `keepalive`, and that settling the
 *    earlier request sends nothing more (the kept sample was dropped).
 * 9. A failed request is not retried and does not escape: the number of calls
 *    after a rejection, no unhandled rejection (Vitest fails the run on one),
 *    the number of calls to every console method, and that the next sample
 *    is sent normally.
 * 10. The recorder keeps one identity: `result.current` across a rerender
 *     with the same client and item.
 * 11. A new item starts afresh: with the old item's request pending and a
 *     sample kept, a sample for the new item goes out at once under the new
 *     `type` and `id`, and settling the old request sends nothing for the old
 *     item.
 * 12. A closing sample keeps the finished mark: after an `ended` sample,
 *     kept or already sent, a `hidden` or `unmount` update carries
 *     `completed` (true) at its `positionSeconds`; after a later seek it
 *     carries no `completed` key.
 * 13. An `ended` sample kept behind a pending request still goes out marked:
 *     the second call's update (`positionSeconds`, `completed` true) and
 *     `keepalive` (false) once the first resolves.
 * 14. A new item does not inherit the old one's finished mark: the update and
 *     `type` of a `hidden` sample for the new item after the old one ended.
 * 15. A keepalive request neither holds back the next sample nor escapes when
 *     it fails: the number of calls right after an `interval` sample while a
 *     `hidden` one is pending, then after the `hidden` one rejects, and the
 *     calls to every console method.
 * 16. The probed runtime clamps when the element reports a longer duration
 *     (#1333): the update of an `interval` sample past the runtime equals
 *     `positionSeconds` the runtime, with no `completed` key.
 * 17. An `ended` sample past the probed runtime is clamped and still
 *     finishes the title: the update equals the runtime with `completed`
 *     true, the update the server would otherwise refuse with a 400.
 * 18. The element's duration wins when it is the shorter: the update's
 *     `positionSeconds` for a position past it with a longer runtime.
 * 19. An unknown probed runtime falls back to the element's duration: for an
 *     absent runtime, 0, -1, NaN and Infinity, the `positionSeconds` of a
 *     sample past the element's duration (clamped) and of one inside it
 *     (unchanged).
 * 20. A probed runtime does not stand in for an unknown element duration:
 *     the number of `upsertProgress` calls for an element duration of 0 and
 *     NaN.
 * 21. A runtime that arrives on a rerender counts for the next sample: the
 *     `ended` update after the runtime changes from absent to known.
 * 22. An ordinary request unanswered for `PROGRESS_TIMEOUT_MS` is aborted
 *     and frees the recorder (#1332): its signal's `aborted` 1 ms before and
 *     at the timeout, the call count and `positionSeconds` of the kept sample
 *     sent at the timeout, the call count after the aborted request's late
 *     rejection, and the call count of a sample taken after a timeout with
 *     nothing kept.
 * 23. The timeout frees the recorder even when the client ignores the abort:
 *     the call count and `positionSeconds` of the kept sample at the
 *     timeout, and the call count once the ignored request resolves late
 *     while a newer one holds the slot.
 * 24. A request answered in time is not aborted and leaves no timer: its
 *     signal's `aborted` and `vi.getTimerCount()` after it resolves and once
 *     the timeout has passed.
 * 25. A `hidden` or `unmount` sample aborts the ordinary request in flight:
 *     that request's signal's `aborted`, the keepalive call's update,
 *     `keepalive` and `signal` (none), and `vi.getTimerCount()` right after.
 * 26. No ordinary request carries an older sample after a keepalive one:
 *     with a newer sample sent after the keepalive and another kept behind
 *     it, the call count and the positions sent once the aborted request
 *     rejects late (the newer one still holds the slot), then the kept
 *     sample's `positionSeconds` once the newer one resolves.
 * 27. An abort is not surfaced: for a timeout and for a keepalive overtaking,
 *     the calls to every console method, and no unhandled rejection (Vitest
 *     fails the run on one).
 * 28. Every ordinary update carries the moment it was sampled (#1388): for
 *     `interval`, `pause`, `seeked` and `ended`, the update's `writtenAt` as
 *     the ISO string of the fake clock at the sample.
 * 29. A closing update carries its own sample time: for `hidden` and
 *     `unmount`, the update's `writtenAt` and `keepalive` (true).
 * 30. A kept sample keeps the time it was taken, not the time it is sent: the
 *     first call's `writtenAt`, and the second call's whole update
 *     (`positionSeconds`, `writtenAt` of the kept sample) once the first
 *     resolves with the clock moved on.
 * 31. A kept sample sent at the timeout keeps its own time: the second call's
 *     `writtenAt`.
 * 32. A closing update that keeps the finished mark carries its own time: the
 *     update (`positionSeconds`, `completed` true, `writtenAt` of the closing
 *     sample, not of the `ended` one).
 *
 * Every other scenario's whole-update assertion admits any string
 * `writtenAt`, since every body carries one; 28 to 32 pin its value.
 *
 * Out of scope: the HTTP request itself (`api/client.test.ts`), and when the
 * player emits samples (`Player.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import type { PlaybackItem } from "./usePlayback";
import {
  type PlaybackSample,
  PROGRESS_TIMEOUT_MS,
  type SampleReason,
  useProgressRecorder,
} from "./useProgressRecorder";

/** A stored position as `upsertProgress` answers it. */
type Progress = components["schemas"]["Progress"];

/** A promise together with the functions that settle it. */
interface Deferred<T> {
  /** The pending promise handed to the hook. */
  promise: Promise<T>;
  /** Fulfils {@link Deferred.promise} with a value. */
  resolve: (value: T) => void;
  /** Rejects {@link Deferred.promise} with a reason. */
  reject: (reason: unknown) => void;
}

/**
 * Creates a promise the test settles by hand.
 *
 * @returns The promise and its resolve and reject functions.
 */
function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** The movie every scenario records unless it says otherwise. */
const MOVIE_ITEM: PlaybackItem = { type: "movie", id: "42" };

/** The item a rerender switches to. */
const EPISODE_ITEM: PlaybackItem = { type: "episode", id: "7" };

/** The runtime every sample reports unless a scenario says otherwise. */
const DURATION = 5460.5;

/** What the fake server answers a stored update with. */
const PROGRESS: Progress = {
  itemType: "movie",
  itemId: "42",
  positionSeconds: 120.5,
  durationSeconds: DURATION,
  completed: false,
  updatedAt: "2026-08-14T20:15:00Z",
};

/**
 * Stands for the `writtenAt` every update carries (#1388) in a scenario about
 * something else; the scenarios in the `writtenAt` block pin its value.
 */
const ANY_WRITTEN_AT: unknown = expect.any(String);

/** The console methods a failure might be reported through, which it must not be. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

/** A fake client whose `upsertProgress` returns promises the test settles. */
interface FakeRecorderClient {
  /** The client handed to the hook. */
  client: ApiClient;
  /** The `upsertProgress` mock. */
  upsertProgress: ReturnType<typeof vi.fn<ApiClient["upsertProgress"]>>;
  /** One deferred per `upsertProgress` call, in call order. */
  pending: Deferred<Progress>[];
}

/**
 * Builds a {@link FakeRecorderClient}. Like `fetch`, a request rejects with
 * an `AbortError` once its signal aborts. Every other operation fails the
 * scenario if called.
 *
 * @returns The fake and its recorded deferreds.
 */
function recorderClient(): FakeRecorderClient {
  const pending: Deferred<Progress>[] = [];
  const upsertProgress = vi.fn<ApiClient["upsertProgress"]>(
    (_type, _id, _update, options) => {
      const next = deferred<Progress>();
      pending.push(next);
      options?.signal?.addEventListener("abort", () => {
        next.reject(new DOMException("The request was aborted.", "AbortError"));
      });
      return next.promise;
    },
  );
  return { client: fakeClient({ upsertProgress }), upsertProgress, pending };
}

/**
 * Returns the `index`th recorded deferred, failing the test if that call never
 * happened.
 *
 * @param list - The recorded deferreds.
 * @param index - Which call, zero-based.
 * @returns The deferred of that call.
 */
function nth<T>(list: Deferred<T>[], index: number): Deferred<T> {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected call #${index} to have been made`);
  }
  return entry;
}

/**
 * Builds a sample over {@link DURATION}.
 *
 * @param reason - Why the player sampled.
 * @param positionSeconds - The position it reported.
 * @param durationSeconds - The runtime it reported.
 * @returns The sample.
 */
function sample(
  reason: SampleReason,
  positionSeconds: number,
  durationSeconds = DURATION,
): PlaybackSample {
  return { reason, positionSeconds, durationSeconds };
}

/**
 * Renders the hook with `item` as a prop, so a rerender can change it.
 *
 * @param fake - The fake client to render against.
 * @param item - The first item to record.
 * @returns The `renderHook` result.
 */
function renderRecorder(fake: FakeRecorderClient, item = MOVIE_ITEM) {
  return renderHook(
    ({ current }: { current: PlaybackItem }) =>
      useProgressRecorder(fake.client, current),
    { initialProps: { current: item } },
  );
}

/**
 * Renders the hook for {@link MOVIE_ITEM} with the probed runtime as a prop,
 * so a rerender can change it.
 *
 * @param fake - The fake client to render against.
 * @param runtime - The probed runtime handed to the hook, if any.
 * @returns The `renderHook` result.
 */
function renderWithRuntime(
  fake: FakeRecorderClient,
  runtime: number | undefined,
) {
  return renderHook(
    ({ current }: { current: number | undefined }) =>
      useProgressRecorder(fake.client, MOVIE_ITEM, current),
    { initialProps: { current: runtime } },
  );
}

/**
 * Hands one sample to the recorder inside `act`.
 *
 * @param record - The function the hook returned.
 * @param next - The sample.
 */
function send(
  record: (sample: PlaybackSample) => void,
  next: PlaybackSample,
): void {
  act(() => {
    record(next);
  });
}

/**
 * Settles a recorded request inside `act`, letting the hook's handlers run.
 *
 * @param action - Resolves or rejects the request.
 */
async function settle(action: () => void): Promise<void> {
  await act(async () => {
    action();
  });
}

/**
 * The `index`th `upsertProgress` call, failing the test if it was not made.
 *
 * @param fake - The fake client.
 * @param index - Which call, zero-based.
 * @returns The call's arguments.
 */
function callOf(
  fake: FakeRecorderClient,
  index: number,
): Parameters<ApiClient["upsertProgress"]> {
  const call = fake.upsertProgress.mock.calls[index];
  if (call === undefined) {
    throw new Error(`expected upsertProgress call #${index}`);
  }
  return call;
}

/**
 * The abort signal the `index`th `upsertProgress` call carried, failing the
 * test if it carried none.
 *
 * @param fake - The fake client.
 * @param index - Which call, zero-based.
 * @returns The call's signal.
 */
function signalOf(fake: FakeRecorderClient, index: number): AbortSignal {
  const signal = callOf(fake, index)[3]?.signal;
  if (signal === undefined) {
    throw new Error(`expected upsertProgress call #${index} to carry a signal`);
  }
  return signal;
}

/**
 * Advances the fake clock inside `act`, letting the handlers it fires and
 * the promises they settle run.
 *
 * @param ms - How far to advance, in ms.
 */
async function advance(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("useProgressRecorder", () => {
  it.each(["interval", "pause", "seeked"] as const)(
    "sends a %s sample as one update without completed or keepalive",
    (reason) => {
      // Asserts: upsertProgress call count; type, id; positionSeconds; no completed key; keepalive false.
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      send(result.current, sample(reason, 120.5));

      expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
      const [type, id, update, options] = callOf(fake, 0);
      expect(type).toBe("movie");
      expect(id).toBe("42");
      expect(update.positionSeconds).toBe(120.5);
      expect("completed" in update).toBe(false);
      expect(options?.keepalive).toBe(false);
    },
  );

  it("marks an ended sample completed, without keepalive", () => {
    // Asserts: update positionSeconds and completed; keepalive false.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);

    send(result.current, sample("ended", DURATION));

    const [, , update, options] = callOf(fake, 0);
    expect(update).toEqual({
      positionSeconds: DURATION,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
    expect(options?.keepalive).toBe(false);
  });

  it.each(["hidden", "unmount"] as const)(
    "sends a %s sample with keepalive, so it outlives the page",
    (reason) => {
      // Asserts: keepalive true; update positionSeconds; no completed key.
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      send(result.current, sample(reason, 300));

      expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
      const [, , update, options] = callOf(fake, 0);
      expect(options?.keepalive).toBe(true);
      expect(update.positionSeconds).toBe(300);
      expect("completed" in update).toBe(false);
    },
  );

  it("clamps a position past the runtime to the runtime", () => {
    // Asserts: update positionSeconds.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);

    send(result.current, sample("interval", 5461.75, 5460.5));

    expect(callOf(fake, 0)[2].positionSeconds).toBe(5460.5);
  });

  it("clamps a negative position on an ended sample to zero", () => {
    // Asserts: update positionSeconds and completed.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);

    send(result.current, sample("ended", -2));

    expect(callOf(fake, 0)[2]).toEqual({
      positionSeconds: 0,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
  });

  it.each([0, -1])(
    "sends nothing while the duration is unknown (%s)",
    (duration) => {
      // Asserts: upsertProgress call count across every reason.
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      for (const reason of [
        "interval",
        "pause",
        "seeked",
        "ended",
        "hidden",
        "unmount",
      ] as const) {
        send(result.current, sample(reason, 120, duration));
      }

      expect(fake.upsertProgress).not.toHaveBeenCalled();
    },
  );

  it.each(["interval", "pause", "seeked", "hidden", "unmount"] as const)(
    "sends no %s sample before the first second, and sends one at exactly one second",
    (reason) => {
      // Asserts: upsertProgress call count at 0 and 0.99 s, then at 1 s and its positionSeconds.
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      send(result.current, sample(reason, 0));
      send(result.current, sample(reason, 0.99));
      expect(fake.upsertProgress).not.toHaveBeenCalled();

      send(result.current, sample(reason, 1));
      expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
      expect(callOf(fake, 0)[2].positionSeconds).toBe(1);
    },
  );

  it("sends an ended sample at zero, marked completed", () => {
    // Asserts: upsertProgress call count; update positionSeconds and completed.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);

    send(result.current, sample("ended", 0));

    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
    expect(callOf(fake, 0)[2]).toEqual({
      positionSeconds: 0,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
  });

  it("keeps one request in flight and sends only the latest sample once it resolves", async () => {
    // Asserts: call count while pending; call count and second positionSeconds after it resolves; call count after the second resolves.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));

    send(result.current, sample("interval", 20));
    send(result.current, sample("seeked", 30));
    send(result.current, sample("pause", 40));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);

    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].positionSeconds).toBe(40);

    await settle(() => nth(fake.pending, 1).resolve(PROGRESS));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
  });

  it("sends the kept sample once the pending request fails, too", async () => {
    // Asserts: call count and the second call's positionSeconds after a rejection.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    send(result.current, sample("interval", 20));

    await settle(() =>
      nth(fake.pending, 0).reject(new TypeError("Failed to fetch")),
    );

    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].positionSeconds).toBe(20);
  });

  it.each(["hidden", "unmount"] as const)(
    "sends a %s sample at once while another is pending, and drops the kept one",
    async (reason) => {
      // Asserts: call count right after it; its keepalive and positionSeconds; call count after the first settles.
      const fake = recorderClient();
      const { result } = renderRecorder(fake);
      send(result.current, sample("interval", 10));
      send(result.current, sample("interval", 20));

      send(result.current, sample(reason, 25));

      expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
      const [, , update, options] = callOf(fake, 1);
      expect(update.positionSeconds).toBe(25);
      expect(options?.keepalive).toBe(true);

      await settle(() => nth(fake.pending, 0).resolve(PROGRESS));
      expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    },
  );

  it.each(["hidden", "unmount"] as const)(
    "keeps the finished mark on a %s sample that follows the end, kept or already sent",
    (reason) => {
      // Asserts: the closing update's positionSeconds and completed, with the ended update kept and with it sent.
      const kept = recorderClient();
      const keptHook = renderRecorder(kept);
      send(keptHook.result.current, sample("pause", DURATION));
      send(keptHook.result.current, sample("ended", DURATION));
      send(keptHook.result.current, sample(reason, DURATION));
      expect(callOf(kept, 1)[2]).toEqual({
        positionSeconds: DURATION,
        completed: true,
        writtenAt: ANY_WRITTEN_AT,
      });

      const sent = recorderClient();
      const sentHook = renderRecorder(sent);
      send(sentHook.result.current, sample("ended", DURATION));
      send(sentHook.result.current, sample(reason, DURATION));
      expect(callOf(sent, 1)[2]).toEqual({
        positionSeconds: DURATION,
        completed: true,
        writtenAt: ANY_WRITTEN_AT,
      });
    },
  );

  it("drops the finished mark once the viewer seeks back after the end", async () => {
    // Asserts: the unmount update after a seek following the end has no completed key.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("ended", DURATION));
    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));
    send(result.current, sample("seeked", 60));
    send(result.current, sample("unmount", 61));

    expect(callOf(fake, 2)[2]).toEqual({
      positionSeconds: 61,
      writtenAt: ANY_WRITTEN_AT,
    });
  });

  it("does not retry a failed update, never lets the failure escape or log, and sends the next sample normally", async () => {
    // Asserts: call count after the rejection; console call count; call count and positionSeconds of the next sample.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));

    await settle(() =>
      nth(fake.pending, 0).reject(new TypeError("Failed to fetch")),
    );
    // A second tick of microtasks, so a retry scheduled after the rejection would show.
    await settle(() => undefined);

    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);

    send(result.current, sample("interval", 20));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].positionSeconds).toBe(20);
  });

  it("returns the same function across rerenders with the same client and item", () => {
    // Asserts: result.current identity before and after a rerender.
    const fake = recorderClient();
    const { result, rerender } = renderRecorder(fake);
    const first = result.current;

    rerender({ current: MOVIE_ITEM });

    expect(result.current).toBe(first);
  });

  it("sends a new item's sample at once under its own path and forgets the old item's kept sample", async () => {
    // Asserts: call count and the new call's type, id and positionSeconds; call count after the old request settles.
    const fake = recorderClient();
    const { result, rerender } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    send(result.current, sample("interval", 20));

    rerender({ current: EPISODE_ITEM });
    send(result.current, sample("interval", 5));

    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    const [type, id, update] = callOf(fake, 1);
    expect(type).toBe("episode");
    expect(id).toBe("7");
    expect(update.positionSeconds).toBe(5);

    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));
    expect(
      fake.upsertProgress.mock.calls.filter(([kind]) => kind === "movie"),
    ).toHaveLength(1);
  });

  it("sends an ended sample kept behind a pending request marked completed once it settles", async () => {
    // Asserts: the second call's update and keepalive after the first resolves.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("pause", 5400));
    send(result.current, sample("ended", DURATION));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);

    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));

    const [, , update, options] = callOf(fake, 1);
    expect(update).toEqual({
      positionSeconds: DURATION,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
    expect(options?.keepalive).toBe(false);
  });

  it("does not carry the old item's finished mark over to a new item", () => {
    // Asserts: the new item's hidden update and its type.
    const fake = recorderClient();
    const { result, rerender } = renderRecorder(fake);
    send(result.current, sample("ended", DURATION));

    rerender({ current: EPISODE_ITEM });
    send(result.current, sample("hidden", 30));

    const [type, , update] = callOf(fake, 1);
    expect(type).toBe("episode");
    expect(update).toEqual({ positionSeconds: 30, writtenAt: ANY_WRITTEN_AT });
  });

  it("sends the next sample while a keepalive one is pending, and swallows that one's failure", async () => {
    // Asserts: call count after the interval sample and after the hidden one rejects; the calls to every console method.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("hidden", 300));

    send(result.current, sample("interval", 310));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[3]?.keepalive).toBe(false);

    await settle(() =>
      nth(fake.pending, 0).reject(new TypeError("Failed to fetch")),
    );
    await settle(() => undefined);

    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });
});

describe("useProgressRecorder with the probed runtime", () => {
  it("clamps to the probed runtime when the element reports a longer duration", () => {
    // Asserts: the update's positionSeconds and the absence of completed.
    const fake = recorderClient();
    const { result } = renderWithRuntime(fake, 5460.5);

    send(result.current, sample("interval", 5461, 5461.75));

    expect(callOf(fake, 0)[2]).toEqual({
      positionSeconds: 5460.5,
      writtenAt: ANY_WRITTEN_AT,
    });
  });

  it("clamps an ended sample past the probed runtime and still marks it completed", () => {
    // Asserts: the ended update's positionSeconds and completed.
    const fake = recorderClient();
    const { result } = renderWithRuntime(fake, 5460.5);

    send(result.current, sample("ended", 5461.75, 5461.75));

    expect(callOf(fake, 0)[2]).toEqual({
      positionSeconds: 5460.5,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
  });

  it("clamps to the element's duration when it is the shorter one", () => {
    // Asserts: the update's positionSeconds.
    const fake = recorderClient();
    const { result } = renderWithRuntime(fake, 5470);

    send(result.current, sample("interval", 5465, 5460.5));

    expect(callOf(fake, 0)[2].positionSeconds).toBe(5460.5);
  });

  it.each([
    { label: "absent", runtime: undefined },
    { label: "0", runtime: 0 },
    { label: "-1", runtime: -1 },
    { label: "NaN", runtime: Number.NaN },
    { label: "Infinity", runtime: Number.POSITIVE_INFINITY },
  ])(
    "falls back to the element's duration when the probed runtime is $label",
    ({ runtime }) => {
      // Asserts: positionSeconds of an update past the element's duration, and of one inside it.
      const fake = recorderClient();
      const { result } = renderWithRuntime(fake, runtime);

      send(result.current, sample("hidden", 5461.75, 5460.5));
      send(result.current, sample("hidden", 5465, 5470));

      expect(callOf(fake, 0)[2].positionSeconds).toBe(5460.5);
      expect(callOf(fake, 1)[2].positionSeconds).toBe(5465);
    },
  );

  it.each([0, Number.NaN])(
    "sends nothing while the element's duration is unknown (%s), even with a probed runtime",
    (duration) => {
      // Asserts: upsertProgress call count.
      const fake = recorderClient();
      const { result } = renderWithRuntime(fake, 5460.5);

      send(result.current, sample("interval", 120, duration));
      send(result.current, sample("ended", 120, duration));

      expect(fake.upsertProgress).not.toHaveBeenCalled();
    },
  );

  it("applies a probed runtime that arrives on a rerender to the next sample", () => {
    // Asserts: the update's positionSeconds after the runtime changes from absent to known.
    const fake = recorderClient();
    const { result, rerender } = renderWithRuntime(fake, undefined);

    rerender({ current: 5460.5 });
    send(result.current, sample("ended", 5461.75, 5461.75));

    expect(callOf(fake, 0)[2]).toEqual({
      positionSeconds: 5460.5,
      completed: true,
      writtenAt: ANY_WRITTEN_AT,
    });
  });
});

describe("useProgressRecorder timeouts and keepalive overtaking (#1332)", () => {
  it("aborts an ordinary request unanswered at the timeout and sends the kept sample", async () => {
    // Asserts: signal aborted 1 ms before and at the timeout; call count and kept positionSeconds at the timeout; call count after the late rejection; call count of a sample after a timeout with nothing kept.
    vi.useFakeTimers();
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    send(result.current, sample("interval", 20));

    await advance(PROGRESS_TIMEOUT_MS - 1);
    expect(signalOf(fake, 0).aborted).toBe(false);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);

    await advance(1);
    expect(signalOf(fake, 0).aborted).toBe(true);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].positionSeconds).toBe(20);

    // The second request also hangs; its abort frees the recorder with nothing kept.
    await advance(PROGRESS_TIMEOUT_MS);
    expect(signalOf(fake, 1).aborted).toBe(true);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);

    send(result.current, sample("interval", 30));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(3);
    expect(callOf(fake, 2)[2].positionSeconds).toBe(30);
  });

  it("frees the recorder at the timeout even when the client ignores the abort", async () => {
    // Asserts: call count and positionSeconds of the kept sample at the timeout; call count after the ignored request resolves late.
    vi.useFakeTimers();
    const pending: Deferred<Progress>[] = [];
    const upsertProgress = vi.fn<ApiClient["upsertProgress"]>(() => {
      const next = deferred<Progress>();
      pending.push(next);
      return next.promise;
    });
    const fake: FakeRecorderClient = {
      client: fakeClient({ upsertProgress }),
      upsertProgress,
      pending,
    };
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    send(result.current, sample("interval", 20));

    await advance(PROGRESS_TIMEOUT_MS);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].positionSeconds).toBe(20);

    send(result.current, sample("interval", 30));
    await settle(() => nth(pending, 0).resolve(PROGRESS));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
  });

  it("does not abort a request answered in time and leaves no timer", async () => {
    // Asserts: signal aborted and vi.getTimerCount() after it resolves and once the timeout has passed.
    vi.useFakeTimers();
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    expect(vi.getTimerCount()).toBe(1);

    await advance(PROGRESS_TIMEOUT_MS - 1);
    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));
    expect(vi.getTimerCount()).toBe(0);

    await advance(PROGRESS_TIMEOUT_MS);
    expect(signalOf(fake, 0).aborted).toBe(false);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(1);
  });

  it.each(["hidden", "unmount"] as const)(
    "aborts the ordinary request in flight when a %s sample is sent",
    (reason) => {
      // Asserts: the ordinary request's signal aborted; the keepalive call's signal; vi.getTimerCount().
      vi.useFakeTimers();
      const fake = recorderClient();
      const { result } = renderRecorder(fake);
      send(result.current, sample("interval", 10));

      send(result.current, sample(reason, 15));

      expect(signalOf(fake, 0).aborted).toBe(true);
      const [, , update, options] = callOf(fake, 1);
      expect(update.positionSeconds).toBe(15);
      expect(options?.keepalive).toBe(true);
      expect(options?.signal).toBeUndefined();
      expect(vi.getTimerCount()).toBe(0);
    },
  );

  it("sends no older sample after a keepalive, and a late abort does not free a newer request's slot", async () => {
    // Asserts: call count after the aborted request rejects; call count after a newer request goes out, another is kept and the aborted one rejects late; kept positionSeconds once the newer resolves.
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    send(result.current, sample("interval", 20));
    send(result.current, sample("hidden", 25));

    // The tab comes back: a newer sample goes out, and one more is kept behind it.
    send(result.current, sample("interval", 30));
    send(result.current, sample("interval", 40));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(3);

    // The aborted request's rejection lands only now.
    await settle(() => undefined);
    expect(fake.upsertProgress).toHaveBeenCalledTimes(3);
    expect(
      fake.upsertProgress.mock.calls.map(
        ([, , update]) => update.positionSeconds,
      ),
    ).toEqual([10, 25, 30]);

    await settle(() => nth(fake.pending, 2).resolve(PROGRESS));
    expect(fake.upsertProgress).toHaveBeenCalledTimes(4);
    expect(callOf(fake, 3)[2].positionSeconds).toBe(40);
  });

  it("surfaces neither a timeout nor a keepalive abort", async () => {
    // Asserts: the calls to every console method after a timeout abort and a keepalive abort.
    vi.useFakeTimers();
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    send(result.current, sample("interval", 10));
    await advance(PROGRESS_TIMEOUT_MS);

    send(result.current, sample("interval", 20));
    send(result.current, sample("unmount", 21));
    await settle(() => undefined);

    expect(signalOf(fake, 0).aborted).toBe(true);
    expect(signalOf(fake, 1).aborted).toBe(true);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });
});

describe("useProgressRecorder writtenAt (#1388)", () => {
  /** When the first sample of each scenario is taken. */
  const T1 = Date.parse("2026-08-14T20:15:00.250Z");

  /**
   * Moves the fake clock to `ms` without firing any timer, so a scenario can
   * take a sample at a known time without the request timeout running.
   *
   * @param ms - The epoch time, in ms.
   */
  function clockAt(ms: number): void {
    vi.setSystemTime(ms);
  }

  it.each(["interval", "pause", "seeked", "ended"] as const)(
    "stamps a %s update with the moment it was sampled",
    (reason) => {
      // Asserts: the update's writtenAt.
      vi.useFakeTimers();
      clockAt(T1);
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      send(result.current, sample(reason, 120.5));

      expect(callOf(fake, 0)[2].writtenAt).toBe(new Date(T1).toISOString());
    },
  );

  it.each(["hidden", "unmount"] as const)(
    "stamps a %s update with the moment it was sampled",
    (reason) => {
      // Asserts: the keepalive update's writtenAt and keepalive.
      vi.useFakeTimers();
      clockAt(T1);
      const fake = recorderClient();
      const { result } = renderRecorder(fake);

      send(result.current, sample(reason, 300));

      const [, , update, options] = callOf(fake, 0);
      expect(update.writtenAt).toBe(new Date(T1).toISOString());
      expect(options?.keepalive).toBe(true);
    },
  );

  it("keeps a kept sample's own time, not the time it is sent", async () => {
    // Asserts: the first and second calls' writtenAt, the second sent after the clock moved on.
    vi.useFakeTimers();
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    clockAt(T1);
    send(result.current, sample("interval", 10));
    clockAt(T1 + 3_000);
    send(result.current, sample("interval", 13));

    // The request settles well after the kept sample was taken: a writtenAt
    // read now would rank the kept position as newer than it is.
    clockAt(T1 + 7_000);
    await settle(() => nth(fake.pending, 0).resolve(PROGRESS));

    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 0)[2].writtenAt).toBe(new Date(T1).toISOString());
    expect(callOf(fake, 1)[2]).toEqual({
      positionSeconds: 13,
      writtenAt: new Date(T1 + 3_000).toISOString(),
    });
  });

  it("keeps a kept sample's own time when the timeout sends it", async () => {
    // Asserts: the writtenAt of the kept sample sent at the timeout.
    vi.useFakeTimers();
    const fake = recorderClient();
    const { result } = renderRecorder(fake);
    clockAt(T1);
    send(result.current, sample("interval", 10));
    // Advanced rather than set: setting the clock shifts pending timers with
    // it, and this scenario needs the timeout to keep running from T1.
    await advance(3_000);
    send(result.current, sample("interval", 13));

    await advance(PROGRESS_TIMEOUT_MS - 3_000);

    expect(fake.upsertProgress).toHaveBeenCalledTimes(2);
    expect(callOf(fake, 1)[2].writtenAt).toBe(
      new Date(T1 + 3_000).toISOString(),
    );
  });

  it.each(["hidden", "unmount"] as const)(
    "stamps a %s update that keeps the finished mark with its own time",
    (reason) => {
      // Asserts: the closing update's positionSeconds, completed and writtenAt.
      vi.useFakeTimers();
      const fake = recorderClient();
      const { result } = renderRecorder(fake);
      clockAt(T1);
      send(result.current, sample("ended", DURATION));
      clockAt(T1 + 2_000);
      send(result.current, sample(reason, DURATION));

      expect(callOf(fake, 1)[2]).toEqual({
        positionSeconds: DURATION,
        completed: true,
        writtenAt: new Date(T1 + 2_000).toISOString(),
      });
    },
  );
});
