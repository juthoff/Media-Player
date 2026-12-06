/**
 * Tests for `LibraryProvider` and `useLibrary`, which load the library's
 * three listings once and share them, a retry, a billboard seed and the
 * client with every page beneath (#1305, ADR 0036).
 *
 * A probe component renders what `useLibrary` returns and records every
 * value it saw; the client is a `fakeClient` whose listings the test
 * controls.
 *
 * Scenarios and the attributes each one checks:
 * 1. It starts loading: the probe's rendered `state.status` before any
 *    listing answers.
 * 2. It asks for each listing once, abortably: the number of calls to
 *    `listMovies`, `listSeries` and `listContinueWatching`, and that each
 *    call's argument is an `AbortSignal`.
 * 3. It becomes ready with the listings' items: the rendered `state.status`
 *    and the last value's `state.data` (`movies`, `series`,
 *    `continueWatching` equal to each listing's `items`).
 * 4. A re-render and a second consumer do not fetch again: the number of
 *    calls to each listing after a `rerender` with two probes, and both
 *    probes' rendered status.
 * 5. Any one failing listing fails the library with its error: per listing,
 *    the rendered `state.status` and the last value's `state.error` (the very
 *    object rejected).
 * 6. `retry` loads again: the rendered status right after `retry` (loading),
 *    the number of calls to each listing (two), and the status once they
 *    answer (ready).
 * 7. Unmounting aborts the requests: each listing's signal's `aborted`
 *    before (false) and after (true) unmount.
 * 8. The seed is drawn once from `Math.random` and kept: the last value's
 *    `seed` (0.25, the stubbed first draw) before and after a re-render, and
 *    after the listings answer.
 * 9. The seed is a number in `[0, 1)` unstubbed, and the context carries the
 *    provider's client: `typeof seed`, its range, and `client` identity.
 * 10. `useLibrary` outside a provider is a programming error: rendering the
 *     probe alone throws an `Error`.
 *
 * Out of scope: how the home page shows each state (`home/HomePage.test.tsx`)
 * and how rows are built from the data (`buildRows.test.ts`).
 */
import type { components } from "@media-player/api-client";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import {
  type LibraryContextValue,
  LibraryProvider,
  useLibrary,
} from "./LibraryProvider";

/** A page of movies as `listMovies` answers it. */
type MovieList = components["schemas"]["MovieList"];

/** A page of series as `listSeries` answers it. */
type SeriesList = components["schemas"]["SeriesList"];

/** The titles in progress as `listContinueWatching` answers them. */
type ContinueWatchingList = components["schemas"]["ContinueWatchingList"];

/** The movies listing the fake client answers. */
const MOVIES: MovieList = {
  items: [
    {
      id: "m-1",
      libraryId: "lib-1",
      title: "The Third Man",
      addedAt: "2026-08-01T09:00:00Z",
    },
  ],
  total: 1,
};

/** The series listing the fake client answers. */
const SERIES: SeriesList = {
  items: [
    {
      id: "s-1",
      libraryId: "lib-2",
      title: "Inspector Morse",
      seasonCount: 8,
      episodeCount: 33,
      addedAt: "2026-08-01T09:00:00Z",
    },
  ],
  total: 1,
};

/** The continue-watching listing the fake client answers. */
const CONTINUE: ContinueWatchingList = {
  items: [
    {
      itemType: "movie",
      itemId: "m-1",
      title: "The Third Man",
      positionSeconds: 600,
      durationSeconds: 6000,
      updatedAt: "2026-08-14T20:15:00Z",
    },
  ],
  total: 1,
};

/** The three listing operations the provider calls. */
const LISTINGS = ["listMovies", "listSeries", "listContinueWatching"] as const;

/** Every value the probes saw from `useLibrary`, in render order. */
let seen: LibraryContextValue[] = [];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  seen = [];
});

/**
 * Renders what `useLibrary` returns — the status, and a Retry button — and
 * records each value in {@link seen}.
 *
 * @param props - A label telling two probes apart.
 * @returns The probe.
 */
function Probe({ label = "probe" }: { label?: string }): ReactElement {
  const value = useLibrary();
  seen.push(value);
  return (
    <div>
      <p data-testid={label}>{value.state.status}</p>
      <button type="button" onClick={value.retry}>
        Retry {label}
      </button>
    </div>
  );
}

/**
 * The last value any probe saw, failing the test when none rendered.
 *
 * @returns The value.
 */
function last(): LibraryContextValue {
  const value = seen.at(-1);
  if (value === undefined) {
    throw new Error("expected the probe to have rendered");
  }
  return value;
}

/** The mocks a {@link listingClient} answers its listings with. */
interface ListingMocks {
  /** `listMovies`. */
  listMovies: ReturnType<typeof vi.fn<ApiClient["listMovies"]>>;
  /** `listSeries`. */
  listSeries: ReturnType<typeof vi.fn<ApiClient["listSeries"]>>;
  /** `listContinueWatching`. */
  listContinueWatching: ReturnType<
    typeof vi.fn<ApiClient["listContinueWatching"]>
  >;
}

/**
 * Builds a client whose listings answer {@link MOVIES}, {@link SERIES} and
 * {@link CONTINUE} at once, and fails every other call.
 *
 * @returns The client and its listing mocks, for a test to re-program.
 */
function listingClient(): { client: ApiClient; mocks: ListingMocks } {
  const mocks: ListingMocks = {
    listMovies: vi.fn<ApiClient["listMovies"]>().mockResolvedValue(MOVIES),
    listSeries: vi.fn<ApiClient["listSeries"]>().mockResolvedValue(SERIES),
    listContinueWatching: vi
      .fn<ApiClient["listContinueWatching"]>()
      .mockResolvedValue(CONTINUE),
  };
  return { client: fakeClient(mocks), mocks };
}

/**
 * Builds a client whose listings never answer.
 *
 * @returns The client and its listing mocks.
 */
function pendingClient(): { client: ApiClient; mocks: ListingMocks } {
  const { client, mocks } = listingClient();
  for (const name of LISTINGS) {
    mocks[name].mockReset();
    mocks[name].mockReturnValue(new Promise<never>(() => undefined));
  }
  return { client, mocks };
}

/**
 * The signal a listing mock's first call was given.
 *
 * @param mock - The listing mock.
 * @returns Its first argument.
 */
function firstSignal(mock: { mock: { calls: unknown[][] } }): unknown {
  return mock.mock.calls[0]?.[0];
}

describe("LibraryProvider", () => {
  it("starts out loading", () => {
    // Asserts: the probe's rendered status.
    const { client } = pendingClient();

    render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );

    expect(screen.getByTestId("probe").textContent).toBe("loading");
  });

  it("asks for each listing once, with an abort signal", () => {
    // Asserts: call count of each listing; each call's argument is an AbortSignal.
    const { client, mocks } = pendingClient();

    render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );

    for (const name of LISTINGS) {
      expect(mocks[name], name).toHaveBeenCalledTimes(1);
      expect(firstSignal(mocks[name]), name).toBeInstanceOf(AbortSignal);
    }
  });

  it("becomes ready with each listing's items", async () => {
    // Asserts: the rendered status; state.data of the last value.
    const { client } = listingClient();

    render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );

    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe("ready"),
    );
    const { state } = last();
    expect(state.status === "ready" ? state.data : null).toEqual({
      movies: MOVIES.items,
      series: SERIES.items,
      continueWatching: CONTINUE.items,
    });
  });

  it("does not fetch again for a re-render or a second consumer", async () => {
    // Asserts: call count of each listing after a rerender with two probes; both probes' status.
    const { client, mocks } = listingClient();
    const { rerender } = render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );
    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe("ready"),
    );

    rerender(
      <LibraryProvider client={client}>
        <Probe />
        <Probe label="second" />
      </LibraryProvider>,
    );

    expect(screen.getByTestId("probe").textContent).toBe("ready");
    expect(screen.getByTestId("second").textContent).toBe("ready");
    for (const name of LISTINGS) {
      expect(mocks[name], name).toHaveBeenCalledTimes(1);
    }
  });

  it.each(LISTINGS)(
    "fails with the very error %s rejects with",
    async (name) => {
      // Asserts: the rendered status; state.error of the last value.
      const { client, mocks } = listingClient();
      const failure = new Error(`${name} failed`);
      mocks[name].mockReset();
      mocks[name].mockRejectedValue(failure);

      render(
        <LibraryProvider client={client}>
          <Probe />
        </LibraryProvider>,
      );

      await waitFor(() =>
        expect(screen.getByTestId("probe").textContent).toBe("error"),
      );
      const { state } = last();
      expect(state.status === "error" ? state.error : null).toBe(failure);
    },
  );

  it("loads again on retry, through loading to ready", async () => {
    // Asserts: status after the failure, right after retry, and once answered; call count of each listing.
    const { client, mocks } = listingClient();
    mocks.listSeries.mockReset();
    mocks.listSeries
      .mockRejectedValueOnce(new Error("listSeries failed"))
      .mockResolvedValue(SERIES);
    render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );
    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe("error"),
    );

    act(() => {
      last().retry();
    });

    expect(screen.getByTestId("probe").textContent).toBe("loading");
    for (const name of LISTINGS) {
      expect(mocks[name], name).toHaveBeenCalledTimes(2);
    }
    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe("ready"),
    );
  });

  it("aborts the requests when it unmounts", () => {
    // Asserts: each listing's signal's aborted flag before and after unmount.
    const { client, mocks } = pendingClient();
    const { unmount } = render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );
    const signals = LISTINGS.map(
      (name) => firstSignal(mocks[name]) as AbortSignal,
    );
    expect(signals.map((signal) => signal.aborted)).toEqual([
      false,
      false,
      false,
    ]);

    unmount();

    expect(signals.map((signal) => signal.aborted)).toEqual([true, true, true]);
  });

  it("draws the seed once from Math.random and keeps it", async () => {
    // Asserts: seed of the last value on mount, after a rerender, and once ready.
    vi.spyOn(Math, "random").mockReturnValueOnce(0.25);
    const { client } = listingClient();
    const { rerender } = render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );
    expect(last().seed).toBe(0.25);

    rerender(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );
    expect(last().seed).toBe(0.25);

    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe("ready"),
    );
    expect(last().seed).toBe(0.25);
  });

  it("offers a seed in [0, 1) and its own client", () => {
    // Asserts: typeof seed and its range; client identity.
    const { client } = pendingClient();

    render(
      <LibraryProvider client={client}>
        <Probe />
      </LibraryProvider>,
    );

    const { seed } = last();
    expect(typeof seed).toBe("number");
    expect(seed).toBeGreaterThanOrEqual(0);
    expect(seed).toBeLessThan(1);
    expect(last().client).toBe(client);
  });
});

describe("useLibrary", () => {
  it("throws outside a LibraryProvider", () => {
    // Asserts: rendering the probe alone throws an Error.
    // React logs the render error it rethrows; keep the run's output clean.
    vi.spyOn(console, "error").mockImplementation(() => undefined);

    expect(() => render(<Probe />)).toThrow(Error);
  });
});
