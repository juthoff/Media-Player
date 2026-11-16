/**
 * Tests for `App`, the root component of the web client.
 *
 * `fetch` is stubbed globally per test; the URL hash and web storage are reset
 * after each one.
 *
 * Scenarios and the attributes each one checks:
 * 1. It renders without throwing and names the application: the text of the
 *    level-1 heading.
 * 2. Without a play hash it is only the shell: the level-1 heading's text, the
 *    number of `<video>` elements, and the number of `fetch` calls.
 * 3. A play hash plays the item with the stored device token: the level-1
 *    heading's text, the video's `src`, and the `Authorization` header and URL
 *    of every `fetch` call.
 * 4. A 401 from the API unpairs this browser: the `alert` role's text and the
 *    stored value under `DEVICE_TOKEN_KEY`.
 * 5. A `hashchange` to another play route switches titles: the `status` role's
 *    text and the number of `<video>` elements right after the change, then
 *    the video's `src` and the level-2 heading's text once the second movie
 *    has loaded.
 * 6. Served under a Home Assistant Ingress prefix, every request and the
 *    stream URL take that prefix (#762, ADR 0032): the URL of every `fetch`
 *    call and the video's `src`.
 *
 * The document path is reset to `/` after each test as well.
 */
import type { components } from "@media-player/api-client";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { App } from "./App";

/**
 * The `localStorage` key the device token lives under. Spelled out rather
 * than imported so this file exercises `App` alone; `api/deviceToken.test.ts`
 * pins `DEVICE_TOKEN_KEY` to this same value.
 */
const DEVICE_TOKEN_KEY = "media-player.device-token";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** The device token seeded into `localStorage` before the app mounts. */
const SEEDED_TOKEN = "device-token-app-test";

/** The hash that asks the app to play movie `1`. */
const PLAY_HASH = "#/play/movie/1";

/** The movie the stubbed server answers for id `1`. */
const MOVIE: Movie = {
  id: "1",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: {
    container: "mp4",
    videoCodec: "h264",
    audioCodec: "aac",
    durationSeconds: 5460.5,
    width: 1920,
    height: 1080,
    playable: true,
    audioTracks: [],
    subtitleTracks: [],
  },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The stream URL the stubbed server answers for movie `1`. */
const STREAM: StreamUrl = {
  url: "/stream/v1.app-test.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** The directory Home Assistant Ingress serves the page from, without its trailing slash. */
const INGRESS_PREFIX = "/api/hassio_ingress/abc";

/** The hash that asks the app to play movie `2`. */
const SECOND_PLAY_HASH = "#/play/movie/2";

/** The movie the stubbed server answers for id `2`. */
const SECOND_MOVIE: Movie = { ...MOVIE, id: "2", title: "Brief Encounter" };

/** The stream URL the stubbed server answers for movie `2`. */
const SECOND_STREAM: StreamUrl = {
  url: "/stream/v1.app-test-second.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.location.hash = "";
  window.history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Builds a response with a JSON body, the way the server answers.
 *
 * @param status - The HTTP status.
 * @param body - The value to serialise as the body.
 * @returns The response.
 */
function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/**
 * The URL a fetch call was made with, whatever form it was passed in.
 *
 * @param input - The first argument of the fetch call.
 * @returns The URL as a string.
 */
function urlOf(input: Parameters<typeof fetch>[0]): string {
  return typeof input === "string"
    ? input
    : input instanceof URL
      ? input.href
      : input.url;
}

/**
 * A stand-in server for movies `1` and `2`: their metadata, their stream URLs,
 * and a 404 for anything else.
 */
const fakeServer: typeof fetch = async (input) => {
  const url = urlOf(input);
  if (url.endsWith("/api/v1/movies/1")) {
    return jsonResponse(200, MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/1/stream-url")) {
    return jsonResponse(200, STREAM);
  }
  if (url.endsWith("/api/v1/movies/2")) {
    return jsonResponse(200, SECOND_MOVIE);
  }
  if (url.endsWith("/api/v1/items/movie/2/stream-url")) {
    return jsonResponse(200, SECOND_STREAM);
  }
  return jsonResponse(404, { code: "not_found", message: "no such route" });
};

describe("App", () => {
  it("renders a level-1 heading reading Media Player", () => {
    // Asserts: the level-1 heading's textContent.
    render(<App />);

    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading.textContent).toBe("Media Player");
  });

  it("renders only the shell, with no video and no request, without a play hash", () => {
    // Asserts: level-1 heading text; video count; fetch call count.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "Media Player",
    );
    expect(container.querySelectorAll("video").length).toBe(0);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("plays the item named by the hash, authorising with the stored device token", async () => {
    // Asserts: level-1 heading text; video src; Authorization header and URL of every fetch call.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;

    const { container } = render(<App />);

    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(
      "Media Player",
    );
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );
    expect(fetchMock).toHaveBeenCalled();
    for (const [input, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe(
        `Bearer ${SEEDED_TOKEN}`,
      );
      expect(urlOf(input)).not.toContain(SEEDED_TOKEN);
    }
  });

  it("forgets the device token and shows the unpaired alert when the API answers 401", async () => {
    // Asserts: alert role text; stored value under DEVICE_TOKEN_KEY.
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async () =>
        jsonResponse(401, { code: "unauthorized", message: "bad token" }),
      ),
    );
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;

    render(<App />);

    expect((await screen.findByRole("alert")).textContent).toBe(
      "This browser is not paired with the server yet.",
    );
    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
  });

  it("switches to the second movie, through Loading…, when the hash changes to its play route", async () => {
    // Asserts: status text and video count right after the hashchange; video src and h2 text once loaded.
    vi.stubGlobal("fetch", vi.fn<typeof fetch>(fakeServer));
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.location.hash = PLAY_HASH;
    const { container } = render(<App />);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        STREAM.url,
      ),
    );

    act(() => {
      window.location.hash = SECOND_PLAY_HASH;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(container.querySelectorAll("video").length).toBe(0);
    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        SECOND_STREAM.url,
      ),
    );
    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Brief Encounter",
    );
  });

  it("prefixes every request and the stream URL with the Ingress directory the page is served from", async () => {
    // Asserts: URL of every fetch call; video src.
    const fetchMock = vi.fn<typeof fetch>(fakeServer);
    vi.stubGlobal("fetch", fetchMock);
    localStorage.setItem(DEVICE_TOKEN_KEY, SEEDED_TOKEN);
    window.history.replaceState(null, "", `${INGRESS_PREFIX}/${PLAY_HASH}`);

    const { container } = render(<App />);

    await waitFor(() =>
      expect(container.querySelector("video")?.getAttribute("src")).toBe(
        INGRESS_PREFIX + STREAM.url,
      ),
    );
    expect(fetchMock.mock.calls.map(([input]) => urlOf(input))).toEqual([
      `${INGRESS_PREFIX}/api/v1/movies/1`,
      `${INGRESS_PREFIX}/api/v1/items/movie/1/stream-url`,
    ]);
  });
});
