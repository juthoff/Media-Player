/**
 * Tests for `useSubtitle`, the hook that picks a title's first subtitle track,
 * remembers the viewer's choice, and turns the chosen WebVTT into a Blob URL a
 * `<track>` can load (ADR 0025).
 *
 * The client is a fake whose `getSubtitle` returns a promise the test settles
 * by hand. jsdom has no `URL.createObjectURL` / `revokeObjectURL`, so both are
 * stubbed with mocks that hand out numbered `blob:fixture/N` URLs.
 *
 * Scenarios and the attributes each one checks:
 * 1. The first selection follows the stored preference: `selected`, and the
 *    number and arguments (id, `AbortSignal`) of `getSubtitle` calls.
 * 2. Without a preference the default track loads into a Blob URL: `src`
 *    before and after the answer, `failed`, the number of `createObjectURL`
 *    calls, and the Blob it was given (`type` and text).
 * 3. Without a preference or a default, nothing loads: `selected`, `src`, and
 *    the number of `getSubtitle` calls.
 * 4. Choosing remembers the language: the stored preference after selecting a
 *    track, after selecting Off (`"off"`), and after selecting a track with no
 *    language (unchanged); and `selected` after each.
 * 5. Choosing another track revokes the old URL and loads the new one: the
 *    `revokeObjectURL` argument, `getSubtitle`'s second id, and `src`.
 * 6. Choosing Off revokes the URL and clears `src`: `src`, `selected` and the
 *    `revokeObjectURL` argument.
 * 7. A choice made while a fetch is in flight aborts it and ignores its late
 *    answer: the first signal's `aborted`, the number of `createObjectURL`
 *    calls, and `src`.
 * 8. Choosing a track that cannot be fetched fetches nothing: `selected`,
 *    `src`, and the number of `getSubtitle` calls.
 * 9. A failed fetch is reported and a new choice clears it: `src` and `failed`
 *    after the rejection, and `failed` after selecting Off.
 * 10. Unmounting cleans up: with a loaded track, the `revokeObjectURL`
 *     argument; with a fetch in flight, its signal's `aborted` and the number
 *     of `createObjectURL` calls after a late answer.
 * 11. New tracks re-run the first selection, the same tracks do not: `selected`
 *     and the number of `getSubtitle` calls across a rerender with the same
 *     array and one with a new array.
 * 12. Re-choosing a track whose URL was revoked never hands that URL back: for
 *     a detour through Off and through another track, `src` on every render
 *     after the re-choice and before the refetch answers (all null), the
 *     number of `getSubtitle` calls, and `src` once the refetch answers.
 * 13. A new client reloads the chosen track: the `revokeObjectURL` argument,
 *     the new client's `getSubtitle` id, `src` of the settled render after the
 *     change (null) and after its answer, and the old client's call count.
 * 14. Two positions sharing one id each get their own fetch: the number and
 *     ids of `getSubtitle` calls, `src` before (null) and after the second
 *     answer, and the `revokeObjectURL` argument.
 * 15. A choice with nothing to remember leaves the preference alone: the
 *     stored preference and `selected` after choosing a track whose language
 *     is an empty string and a position past the end of `tracks`, plus the
 *     number of `getSubtitle` calls for the latter.
 *
 * Out of scope: the selection rules themselves (`subtitleChoice.test.ts`),
 * storage errors (`subtitlePreference.test.ts`), and HTTP
 * (`api/client.test.ts`).
 */
import type { components } from "@media-player/api-client";
import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ApiClient } from "../api/client";
import { fakeClient as unexpectedClient } from "../api/fakeClient";
import { SUBTITLE_PREFERENCE_KEY } from "./subtitlePreference";
import { useSubtitle } from "./useSubtitle";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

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

/** A WebVTT body the fake server answers with. */
const VTT = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n";

/** English (the file's default), French, and a language-less track, all selectable. */
const TRACKS: SubtitleTrack[] = [
  track({ id: "sb_en", language: "en", default: true }),
  track({ id: "sb_fr", language: "fr" }),
  track({ id: "sb_none" }),
  track({ language: "de", unsupportedReason: "bitmap subtitle" }),
];

/** The functions jsdom lacks, kept so `afterEach` can put back what was there. */
const ORIGINAL_URL_FUNCTIONS = {
  create: URL.createObjectURL,
  revoke: URL.revokeObjectURL,
};

/** The stubbed `URL.createObjectURL`; answers `blob:fixture/1`, `/2`, … in call order. */
let createObjectURL: ReturnType<typeof vi.fn<typeof URL.createObjectURL>>;

/** The stubbed `URL.revokeObjectURL`. */
let revokeObjectURL: ReturnType<typeof vi.fn<typeof URL.revokeObjectURL>>;

beforeEach(() => {
  let count = 0;
  createObjectURL = vi.fn<typeof URL.createObjectURL>(() => {
    count += 1;
    return `blob:fixture/${count}`;
  });
  revokeObjectURL = vi.fn<typeof URL.revokeObjectURL>();
  URL.createObjectURL = createObjectURL;
  URL.revokeObjectURL = revokeObjectURL;
});

afterEach(() => {
  URL.createObjectURL = ORIGINAL_URL_FUNCTIONS.create;
  URL.revokeObjectURL = ORIGINAL_URL_FUNCTIONS.revoke;
  vi.restoreAllMocks();
  localStorage.clear();
});

/** A fake client whose `getSubtitle` returns promises the test settles. */
interface FakeClient {
  /** The client handed to the hook. */
  client: ApiClient;
  /** The `getSubtitle` mock. */
  getSubtitle: ReturnType<typeof vi.fn<ApiClient["getSubtitle"]>>;
  /** One deferred per `getSubtitle` call, in call order. */
  answers: Deferred<string>[];
}

/**
 * Builds a {@link FakeClient}. The other operations reject: the hook has no
 * business calling them.
 *
 * @returns The fake and its recorded deferreds.
 */
function fakeClient(): FakeClient {
  const answers: Deferred<string>[] = [];
  const getSubtitle = vi.fn<ApiClient["getSubtitle"]>(() => {
    const next = deferred<string>();
    answers.push(next);
    return next.promise;
  });
  const unexpected = (): Promise<never> =>
    Promise.reject(new Error("useSubtitle must only call getSubtitle"));
  return {
    client: {
      // Anything not listed below fails the scenario if called.
      ...unexpectedClient(),
      getMovie: vi.fn<ApiClient["getMovie"]>(unexpected),
      getEpisode: vi.fn<ApiClient["getEpisode"]>(unexpected),
      createStreamUrl: vi.fn<ApiClient["createStreamUrl"]>(unexpected),
      getSubtitle,
      claimPairing: vi.fn<ApiClient["claimPairing"]>(unexpected),
      startPairing: vi.fn<ApiClient["startPairing"]>(unexpected),
      issuePairing: vi.fn<ApiClient["issuePairing"]>(unexpected),
    },
    getSubtitle,
    answers,
  };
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
 * Renders `useSubtitle` with `tracks` as a prop, so a rerender can change it.
 *
 * @param fake - The fake client to render against.
 * @param tracks - The first track list.
 * @returns The `renderHook` result.
 */
function renderSubtitle(fake: FakeClient, tracks: SubtitleTrack[]) {
  return renderHook(
    ({ current }: { current: SubtitleTrack[] }) =>
      useSubtitle(fake.client, current),
    { initialProps: { current: tracks } },
  );
}

/**
 * Renders the hook on {@link TRACKS} with no preference and settles the
 * default English track's fetch, so it starts at `blob:fixture/1`.
 *
 * @param fake - The fake client to render against.
 * @returns The `renderHook` result with English loaded.
 */
async function renderLoaded(
  fake: FakeClient,
): Promise<ReturnType<typeof renderSubtitle>> {
  const rendered = renderSubtitle(fake, TRACKS);
  await act(async () => {
    nth(fake.answers, 0).resolve(VTT);
  });
  return rendered;
}

describe("useSubtitle", () => {
  it("selects the remembered language's track first and fetches it with a signal", () => {
    // Asserts: selected; getSubtitle call count and arguments.
    localStorage.setItem(SUBTITLE_PREFERENCE_KEY, "fr");
    const fake = fakeClient();

    const { result } = renderSubtitle(fake, TRACKS);

    expect(result.current.selected).toBe(1);
    expect(fake.getSubtitle).toHaveBeenCalledTimes(1);
    expect(fake.getSubtitle).toHaveBeenCalledWith(
      "sb_fr",
      expect.any(AbortSignal),
    );
  });

  it("loads the default track into a text/vtt Blob URL when nothing is remembered", async () => {
    // Asserts: src before and after the answer; failed; createObjectURL call count; the Blob's type and text.
    const fake = fakeClient();

    const { result } = renderSubtitle(fake, TRACKS);
    expect(result.current.selected).toBe(0);
    expect(result.current.src).toBeNull();

    await act(async () => {
      nth(fake.answers, 0).resolve(VTT);
    });

    expect(result.current.src).toBe("blob:fixture/1");
    expect(result.current.failed).toBe(false);
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    const blob = createObjectURL.mock.calls[0]?.[0];
    expect(blob).toBeInstanceOf(Blob);
    expect((blob as Blob).type).toBe("text/vtt");
    expect(await (blob as Blob).text()).toBe(VTT);
  });

  it("selects and fetches nothing when nothing is remembered and no track is default", () => {
    // Asserts: selected; src; getSubtitle call count.
    const fake = fakeClient();

    const { result } = renderSubtitle(fake, [
      track({ id: "sb_en", language: "en" }),
    ]);

    expect(result.current.selected).toBeNull();
    expect(result.current.src).toBeNull();
    expect(fake.getSubtitle).not.toHaveBeenCalled();
  });

  it("remembers the chosen track's language, off for Off, and nothing for a language-less track", () => {
    // Asserts: selected and the stored preference after each of three choices.
    const fake = fakeClient();
    const { result } = renderSubtitle(fake, TRACKS);

    act(() => {
      result.current.select(1);
    });
    expect(result.current.selected).toBe(1);
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("fr");

    act(() => {
      result.current.select(null);
    });
    expect(result.current.selected).toBeNull();
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("off");

    act(() => {
      result.current.select(2);
    });
    expect(result.current.selected).toBe(2);
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("off");
  });

  it("revokes the old Blob URL and loads the newly chosen track", async () => {
    // Asserts: revokeObjectURL argument; getSubtitle's second id; src after the answer.
    const fake = fakeClient();
    const { result } = await renderLoaded(fake);

    act(() => {
      result.current.select(1);
    });
    await act(async () => {
      nth(fake.answers, 1).resolve(VTT);
    });

    expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
    expect(fake.getSubtitle).toHaveBeenLastCalledWith(
      "sb_fr",
      expect.any(AbortSignal),
    );
    expect(result.current.src).toBe("blob:fixture/2");
  });

  it("revokes the Blob URL and clears src when Off is chosen", async () => {
    // Asserts: src; selected; revokeObjectURL argument.
    const fake = fakeClient();
    const { result } = await renderLoaded(fake);

    act(() => {
      result.current.select(null);
    });

    expect(result.current.selected).toBeNull();
    expect(result.current.src).toBeNull();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
  });

  it("aborts an in-flight fetch on a new choice and ignores its late answer", async () => {
    // Asserts: the first signal's aborted flag; createObjectURL call count; src.
    const fake = fakeClient();
    const { result } = renderSubtitle(fake, TRACKS);
    const firstSignal = fake.getSubtitle.mock.calls[0]?.[1];

    act(() => {
      result.current.select(1);
    });
    expect(firstSignal?.aborted).toBe(true);

    await act(async () => {
      nth(fake.answers, 1).resolve(VTT);
    });
    await act(async () => {
      nth(fake.answers, 0).resolve(VTT);
    });

    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(result.current.src).toBe("blob:fixture/1");
  });

  it("fetches nothing for a chosen track that has no id", () => {
    // Asserts: selected; src; getSubtitle call count stays at the default's one.
    const fake = fakeClient();
    const { result } = renderSubtitle(fake, TRACKS);

    act(() => {
      result.current.select(3);
    });

    expect(result.current.selected).toBe(3);
    expect(result.current.src).toBeNull();
    expect(fake.getSubtitle).toHaveBeenCalledTimes(1);
  });

  it("reports a failed fetch and clears the failure on the next choice", async () => {
    // Asserts: src and failed after the rejection; failed after choosing Off.
    const fake = fakeClient();
    const { result } = renderSubtitle(fake, TRACKS);

    await act(async () => {
      nth(fake.answers, 0).reject(new TypeError("Failed to fetch"));
    });
    expect(result.current.src).toBeNull();
    expect(result.current.failed).toBe(true);
    expect(createObjectURL).not.toHaveBeenCalled();

    act(() => {
      result.current.select(null);
    });
    expect(result.current.failed).toBe(false);
  });

  it("revokes the Blob URL on unmount", async () => {
    // Asserts: revokeObjectURL argument after unmount.
    const fake = fakeClient();
    const { unmount } = await renderLoaded(fake);

    unmount();

    expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
  });

  it("aborts an in-flight fetch on unmount and makes no Blob URL from its late answer", async () => {
    // Asserts: the signal's aborted flag; createObjectURL call count.
    const fake = fakeClient();
    const { unmount } = renderSubtitle(fake, TRACKS);
    const signal = fake.getSubtitle.mock.calls[0]?.[1];

    unmount();
    await act(async () => {
      nth(fake.answers, 0).resolve(VTT);
    });

    expect(signal?.aborted).toBe(true);
    expect(createObjectURL).not.toHaveBeenCalled();
  });

  it("chooses afresh for a new track list but not for the same one rerendered", () => {
    // Asserts: selected and getSubtitle call count after a same-array and a new-array rerender.
    const fake = fakeClient();
    const first = [track({ id: "sb_en", language: "en" })];
    const { result, rerender } = renderSubtitle(fake, first);
    expect(result.current.selected).toBeNull();

    rerender({ current: first });
    expect(fake.getSubtitle).not.toHaveBeenCalled();

    rerender({
      current: [
        track({ id: "sb_it", language: "it" }),
        track({ id: "sb_fr", language: "fr", default: true }),
      ],
    });

    expect(result.current.selected).toBe(1);
    expect(fake.getSubtitle).toHaveBeenCalledTimes(1);
    expect(fake.getSubtitle).toHaveBeenCalledWith(
      "sb_fr",
      expect.any(AbortSignal),
    );
  });

  it.each([
    { detour: "Off", via: null },
    { detour: "another track", via: 1 },
  ])(
    "never returns the revoked URL when English is chosen again after $detour",
    async ({ via }) => {
      // Asserts: src on every render between the re-choice and the refetch's answer; getSubtitle call count; src after the answer.
      const fake = fakeClient();
      const seen: (string | null)[] = [];
      const { result } = renderHook(() => {
        const selection = useSubtitle(fake.client, TRACKS);
        seen.push(selection.src);
        return selection;
      });
      await act(async () => {
        nth(fake.answers, 0).resolve(VTT);
      });
      expect(result.current.src).toBe("blob:fixture/1");

      act(() => {
        result.current.select(via);
      });
      seen.length = 0;
      act(() => {
        result.current.select(0);
      });

      expect(seen.length).toBeGreaterThan(0);
      expect(seen.every((src) => src === null)).toBe(true);
      expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
      const refetch = fake.answers.length - 1;
      expect(fake.getSubtitle).toHaveBeenLastCalledWith(
        "sb_en",
        expect.any(AbortSignal),
      );

      await act(async () => {
        nth(fake.answers, refetch).resolve(VTT);
      });

      expect(result.current.src).toBe("blob:fixture/2");
    },
  );

  it("revokes the loaded URL and refetches the chosen track from a new client", async () => {
    // Asserts: revokeObjectURL argument; the new client's getSubtitle id; src before and after its answer; the old client's call count.
    const first = fakeClient();
    const second = fakeClient();
    const seen: (string | null)[] = [];
    const { result, rerender } = renderHook(
      ({ client }: { client: ApiClient }) => {
        const selection = useSubtitle(client, TRACKS);
        seen.push(selection.src);
        return selection;
      },
      { initialProps: { client: first.client } },
    );
    await act(async () => {
      nth(first.answers, 0).resolve(VTT);
    });
    expect(result.current.src).toBe("blob:fixture/1");
    seen.length = 0;

    rerender({ client: second.client });

    // Every render with the new client, the first included, drops the URL the
    // old client's fetch made: it is revoked right after that commit.
    expect(seen.every((src) => src === null)).toBe(true);
    expect(seen.length).toBeGreaterThan(0);
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
    expect(result.current.src).toBeNull();
    expect(second.getSubtitle).toHaveBeenCalledTimes(1);
    expect(second.getSubtitle).toHaveBeenCalledWith(
      "sb_en",
      expect.any(AbortSignal),
    );
    expect(first.getSubtitle).toHaveBeenCalledTimes(1);

    await act(async () => {
      nth(second.answers, 0).resolve(VTT);
    });

    expect(result.current.src).toBe("blob:fixture/2");
  });

  it("fetches again for another position that shares the loaded track's id", async () => {
    // Asserts: getSubtitle call count and ids; src before and after the second answer; revokeObjectURL argument.
    const fake = fakeClient();
    const shared = [
      track({ id: "sb_same", language: "en", default: true }),
      track({ id: "sb_same", language: "en", forced: true }),
    ];
    const { result } = renderSubtitle(fake, shared);
    await act(async () => {
      nth(fake.answers, 0).resolve(VTT);
    });
    expect(result.current.src).toBe("blob:fixture/1");

    act(() => {
      result.current.select(1);
    });

    expect(result.current.src).toBeNull();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:fixture/1");
    expect(fake.getSubtitle).toHaveBeenCalledTimes(2);
    expect(fake.getSubtitle).toHaveBeenLastCalledWith(
      "sb_same",
      expect.any(AbortSignal),
    );

    await act(async () => {
      nth(fake.answers, 1).resolve(VTT);
    });

    expect(result.current.selected).toBe(1);
    expect(result.current.src).toBe("blob:fixture/2");
  });

  it("leaves the remembered language alone for a track with an empty language and for a position past the end", () => {
    // Asserts: stored preference and selected after each choice; getSubtitle call count after the out-of-range one.
    localStorage.setItem(SUBTITLE_PREFERENCE_KEY, "en");
    const fake = fakeClient();
    const tracks = [
      track({ id: "sb_en", language: "en" }),
      track({ id: "sb_blank", language: "" }),
    ];
    const { result } = renderSubtitle(fake, tracks);

    act(() => {
      result.current.select(1);
    });
    expect(result.current.selected).toBe(1);
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("en");
    const callsBefore = fake.getSubtitle.mock.calls.length;

    act(() => {
      result.current.select(5);
    });
    expect(result.current.selected).toBe(5);
    expect(result.current.src).toBeNull();
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("en");
    expect(fake.getSubtitle).toHaveBeenCalledTimes(callsBefore);
  });
});
