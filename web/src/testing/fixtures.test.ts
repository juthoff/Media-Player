/**
 * Tests for the fixture helpers: `deepFreeze`, `fakeImageUrl`, `jsonResponse`
 * and `apiError`.
 *
 * Scenarios and the attributes each one checks:
 * 1. `deepFreeze` returns its argument, frozen throughout: the returned
 *    value's identity, and `Object.isFrozen` of the root, a nested object, a
 *    nested array and an object inside that array.
 * 2. A write anywhere in a frozen value throws: the thrown error's class
 *    (`TypeError`) for a property of a nested object and a push to a nested
 *    array.
 * 3. `deepFreeze` returns a primitive as it is: the returned value for a
 *    string, a number, `undefined` and `null`.
 * 4. `fakeImageUrl` shows the id it was given, unencoded: the returned string
 *    for a plain id and for one holding a slash and a space.
 * 5. `jsonResponse` answers the way the server does: the response's `status`,
 *    `ok`, `Content-Type` header and parsed body, for an object with a 200
 *    and with a 404, and for an array and `null` bodies.
 * 6. `jsonResponse` is a response built by hand from the serialised body:
 *    its `status`, `Content-Type` header and body text against those of
 *    `new Response(JSON.stringify(body), …)`.
 * 7. `apiError` is the client's own error for the status and code: the
 *    resolved value's class, `status`, `code` and `message` (the status and
 *    the code, never the server's text), per status and code.
 * 8. `apiError` carries what the client reads off such an answer and no
 *    more: `isUnpaired` for a 401 `unauthorized` (true) and for a 401 with
 *    another code (false), and `retryAfterSeconds` (undefined) of a 429,
 *    whose fake answer names no `Retry-After`.
 * 9. `apiError` fails for a status the client does not reject: the
 *    rejection's class and `message` for a 200.
 * 10. `urlOf` gives the URL a `fetch` was called with, whatever form the
 *     input took: the returned string for a string, a `URL` and a `Request`
 *     (#1551).
 *
 * Out of scope: the client's error mapping itself (`api/client.test.ts`), and
 * the tests that use these helpers, each in its own directory.
 */
import { describe, expect, it } from "vitest";

import { ApiError, isUnpaired } from "../api/client";
import {
  apiError,
  deepFreeze,
  fakeImageUrl,
  jsonResponse,
  urlOf,
} from "./fixtures";

describe("urlOf", () => {
  it.each([
    [
      "a string",
      "http://localhost/api/v1/movies",
      "http://localhost/api/v1/movies",
    ],
    [
      "a URL",
      new URL("http://localhost/api/v1/movies?x=1"),
      "http://localhost/api/v1/movies?x=1",
    ],
    [
      "a Request",
      new Request("http://localhost/api/v1/series"),
      "http://localhost/api/v1/series",
    ],
  ] as const)("gives the URL of %s", (_kind, input, want) => {
    // Asserts: the returned string.
    expect(urlOf(input)).toBe(want);
  });
});

describe("deepFreeze", () => {
  it("returns its argument, frozen throughout", () => {
    // Asserts: the returned value's identity; Object.isFrozen at every level.
    const value = {
      summary: { id: "m-1", genres: ["War", "Drama"] },
      seasons: [{ number: 1 }],
    };

    const frozen = deepFreeze(value);

    expect(frozen).toBe(value);
    expect(Object.isFrozen(value)).toBe(true);
    expect(Object.isFrozen(value.summary)).toBe(true);
    expect(Object.isFrozen(value.summary.genres)).toBe(true);
    expect(Object.isFrozen(value.seasons)).toBe(true);
    expect(Object.isFrozen(value.seasons[0])).toBe(true);
  });

  it("makes a write anywhere in the value throw", () => {
    // Asserts: the thrown error's class for a nested property and a nested push.
    const value = deepFreeze({ summary: { id: "m-1", genres: ["War"] } });

    expect(() => {
      value.summary.id = "m-2";
    }).toThrow(TypeError);
    expect(() => value.summary.genres.push("Drama")).toThrow(TypeError);
  });

  it.each([
    { value: "text" },
    { value: 42 },
    { value: undefined },
    { value: null },
  ])("returns the primitive $value as it is", ({ value }) => {
    // Asserts: the returned value.
    expect(deepFreeze(value)).toBe(value);
  });
});

describe("fakeImageUrl", () => {
  it.each([
    { id: "img-m-1", url: "/img/img-m-1" },
    { id: "a/b c", url: "/img/a/b c" },
  ])("answers $url for the id $id", ({ id, url }) => {
    // Asserts: the returned string.
    expect(fakeImageUrl(id)).toBe(url);
  });
});

describe("jsonResponse", () => {
  it.each<{ label: string; status: number; ok: boolean; body: unknown }>([
    {
      label: "an object with a 200",
      status: 200,
      ok: true,
      body: { id: "42" },
    },
    {
      label: "an error body with a 404",
      status: 404,
      ok: false,
      body: { code: "not_found", message: "server text" },
    },
    { label: "an array", status: 200, ok: true, body: [1, "two", null] },
    { label: "null", status: 200, ok: true, body: null },
  ])("answers $label as JSON", async ({ status, ok, body }) => {
    // Asserts: status, ok, the Content-Type header and the parsed body.
    const response = jsonResponse(status, body);

    expect(response.status).toBe(status);
    expect(response.ok).toBe(ok);
    expect(response.headers.get("Content-Type")).toBe("application/json");
    expect(await response.json()).toEqual(body);
  });

  it("is a response built by hand from the serialised body", async () => {
    // Asserts: status, Content-Type header and body text against the hand-built response.
    const body = { items: [{ id: "m-1", title: "Zulu" }], total: 1 };
    const byHand = new Response(JSON.stringify(body), {
      status: 201,
      headers: { "Content-Type": "application/json" },
    });

    const response = jsonResponse(201, body);

    expect(response.status).toBe(byHand.status);
    expect(response.headers.get("Content-Type")).toBe(
      byHand.headers.get("Content-Type"),
    );
    expect(await response.text()).toBe(await byHand.text());
  });
});

describe("apiError", () => {
  it.each([
    { status: 404, code: "not_found" },
    { status: 409, code: "not_playable" },
    { status: 500, code: "internal_error" },
  ])(
    "is the client's own error for a $status $code",
    async ({ status, code }) => {
      // Asserts: the resolved value's class, status, code and message.
      const error = await apiError(status, code);

      expect(error).toBeInstanceOf(ApiError);
      expect(error.status).toBe(status);
      expect(error.code).toBe(code);
      expect(error.message).toBe(
        `API request failed with status ${status} (${code})`,
      );
    },
  );

  it("carries what the client reads off such an answer and no more", async () => {
    // Asserts: isUnpaired per code of a 401; retryAfterSeconds of a 429.
    expect(isUnpaired(await apiError(401, "unauthorized"))).toBe(true);
    expect(isUnpaired(await apiError(401, "session_expired"))).toBe(false);
    expect(
      (await apiError(429, "rate_limited")).retryAfterSeconds,
    ).toBeUndefined();
  });

  it("fails for a status the client does not reject", async () => {
    // Asserts: the rejection's class and message.
    await expect(apiError(200, "ok")).rejects.toThrow(
      new Error("expected an ApiError for status 200"),
    );
  });
});
