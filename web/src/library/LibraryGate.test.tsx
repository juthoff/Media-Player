/**
 * Tests for `LibraryGate`, the loading and failure states every library page
 * shares (#1337), and its persistent loading announcement (#1321).
 *
 * A status inserted with its text already in it is often not announced, so
 * the gate keeps one live region mounted through every state and changes
 * only its text. These tests pin that region: present before the text,
 * holding the text while loading, and the very same node afterwards.
 *
 * Scenarios and the attributes each one checks:
 * 1. Loading announces the library through one hidden status beside the
 *    skeleton, its text arriving a frame after the region: the number of
 *    `status` roles (one), its tag (`P`), its `visually-hidden` class, its
 *    `textContent` right after the render (empty), then the same node's
 *    `textContent` once a frame has passed (exactly `Loading the
 *    library…`), the skeleton's presence and the children's absence.
 * 2. The region is drawn empty first, so the text is a change inside it:
 *    the markup of the gate's first render (`renderToStaticMarkup`, which
 *    runs no effects) holds an empty `p.visually-hidden[role=status]`.
 * 3. The region outlives loading: once it reads `Loading the library…` and
 *    the listings answer, the `status`
 *    found is the very node found while loading, its `textContent` is
 *    empty, the children are drawn and the skeleton is gone.
 * 4. The region outlives a failure and a retry: after a failing listing,
 *    the very node again with empty `textContent` beside the `alert`; after
 *    Try again, the very node with `Loading the library…` once more, at
 *    once, since the region has long been in the page.
 *
 * Out of scope: the failure notices' wording (`ui/LoadFailure.test.tsx`) and
 * each page's skeleton and content (`home/HomePage.test.tsx` and
 * `browse/`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { LibraryGate } from "./LibraryGate";
import { LibraryProvider } from "./LibraryProvider";

/** A page of movies as `listMovies` answers it. */
type MovieList = components["schemas"]["MovieList"];

/** The status text while the library loads. */
const LOADING = "Loading the library…";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
});

/**
 * Builds a client whose movies listing answers only when the test says so,
 * and whose other listings answer empty at once.
 *
 * @returns The client, a function that answers the pending movies listing,
 *   and the `listMovies` mock.
 */
function deferredClient(): {
  client: ApiClient;
  answer: (result: MovieList | Error) => void;
  listMovies: ReturnType<typeof vi.fn<ApiClient["listMovies"]>>;
} {
  /** Settles the movies listing currently pending. */
  let settle: (result: MovieList | Error) => void = () => undefined;
  const listMovies = vi.fn<ApiClient["listMovies"]>(
    () =>
      new Promise<MovieList>((resolve, reject) => {
        settle = (result) => {
          if (result instanceof Error) {
            reject(result);
          } else {
            resolve(result);
          }
        };
      }),
  );
  const client = fakeClient({
    listMovies,
    listSeries: vi
      .fn<ApiClient["listSeries"]>()
      .mockResolvedValue({ items: [], total: 0 }),
    listContinueWatching: vi
      .fn<ApiClient["listContinueWatching"]>()
      .mockResolvedValue({ items: [], total: 0 }),
  });
  return {
    client,
    answer: (result) => {
      settle(result);
    },
    listMovies,
  };
}

/**
 * The gate inside a provider for `client`, with a marked skeleton and
 * marked children.
 *
 * @param props - The client the provider loads with.
 * @returns The element.
 */
function Gated({ client }: { client: ApiClient }): ReactElement {
  return (
    <LibraryProvider client={client}>
      <LibraryGate skeleton={<div data-testid="skeleton" />}>
        <div data-testid="content" />
      </LibraryGate>
    </LibraryProvider>
  );
}

/**
 * Answers the pending movies listing and lets the provider settle.
 *
 * @param answer - The client's answer function.
 * @param result - What the listing answers.
 */
async function settleWith(
  answer: (result: MovieList | Error) => void,
  result: MovieList | Error,
): Promise<void> {
  await act(async () => {
    answer(result);
    await Promise.resolve();
  });
}

describe("LibraryGate", () => {
  it("announces the library loading through one hidden status beside the skeleton", async () => {
    // Asserts: status count; its tag and class; its text at once, then after a frame; skeleton present; content absent.
    render(<Gated client={deferredClient().client} />);

    const statuses = screen.getAllByRole("status");
    expect(statuses.length).toBe(1);
    const status = statuses[0] as HTMLElement;
    expect(status.tagName).toBe("P");
    expect(status.classList.contains("visually-hidden")).toBe(true);
    expect(status.textContent).toBe("");
    await waitFor(() => expect(status.textContent).toBe(LOADING));
    expect(screen.getByRole("status")).toBe(status);
    expect(screen.queryAllByTestId("skeleton").length).toBe(1);
    expect(screen.queryAllByTestId("content").length).toBe(0);
  });

  it("draws the status empty first, so its text arrives as a change", () => {
    // Asserts: the first render's markup holds an empty hidden status.
    const markup = renderToStaticMarkup(
      <Gated client={deferredClient().client} />,
    );

    expect(markup).toContain('<p class="visually-hidden" role="status"></p>');
    expect(markup).not.toContain(LOADING);
  });

  it("keeps the very same status, emptied, once the listings arrive", async () => {
    // Asserts: the status node's identity; its text; content present; skeleton absent.
    const { client, answer } = deferredClient();
    render(<Gated client={client} />);
    const loading = screen.getByRole("status");
    await waitFor(() => expect(loading.textContent).toBe(LOADING));

    await settleWith(answer, { items: [], total: 0 });

    await screen.findByTestId("content");
    expect(screen.getByRole("status")).toBe(loading);
    expect(loading.textContent).toBe("");
    expect(screen.queryAllByTestId("skeleton").length).toBe(0);
  });

  it("keeps the very same status through a failure and a retry", async () => {
    // Asserts: the status node's identity and text after the failure and after Try again.
    const { client, answer, listMovies } = deferredClient();
    render(<Gated client={client} />);
    const loading = screen.getByRole("status");
    await waitFor(() => expect(loading.textContent).toBe(LOADING));

    await settleWith(answer, new ApiError(500, "internal"));

    const alert = await screen.findByRole("alert");
    expect(screen.getByRole("status")).toBe(loading);
    expect(loading.textContent).toBe("");

    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));

    expect(listMovies).toHaveBeenCalledTimes(2);
    expect(screen.getByRole("status")).toBe(loading);
    expect(loading.textContent).toBe(LOADING);
  });
});
