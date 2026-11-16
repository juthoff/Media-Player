/**
 * Tests for `documentBase`, which turns the document's `location.pathname`
 * into the prefix every API request is resolved against, so the app works
 * both at the server's root and under Home Assistant Ingress, whose proxy
 * serves it at `/api/hassio_ingress/<token>/` and strips that prefix (#762).
 *
 * Scenarios and the attributes each one checks:
 * 1. At the server's root the base is empty: the return for `/` and for
 *    `/index.html`.
 * 2. Under an Ingress prefix the base is the document's directory without a
 *    trailing slash: the return for `/api/hassio_ingress/abc/` and for
 *    `/api/hassio_ingress/abc/index.html`.
 * 3. An empty pathname is the root: the return for `""`.
 * 4. A run of leading slashes collapses to one, so the base is never a
 *    protocol-relative URL that would send the Bearer token to another host:
 *    the return for `//evil.example/x/`, `///a/b` and `//`.
 * 5. No pathname in the table, nor any of a set of slash-heavy ones, yields a
 *    base starting with `//`: the first two characters of each return.
 *
 * Out of scope: reading `location` itself, which the caller does; this is a
 * pure function of its argument, so it has no side effects to check.
 */
import { describe, expect, it } from "vitest";

import { documentBase } from "./documentBase";

/** Each pathname the table cases resolve, paired with the base it must give. */
const CASES = [
  { pathname: "/", base: "" },
  { pathname: "/index.html", base: "" },
  { pathname: "/api/hassio_ingress/abc/", base: "/api/hassio_ingress/abc" },
  {
    pathname: "/api/hassio_ingress/abc/index.html",
    base: "/api/hassio_ingress/abc",
  },
  { pathname: "", base: "" },
  { pathname: "//evil.example/x/", base: "/evil.example/x" },
  { pathname: "///a/b", base: "/a" },
  { pathname: "//", base: "" },
];

/**
 * Further slash-heavy pathnames, beyond the table, that must not produce a
 * protocol-relative base either.
 */
const SLASH_HEAVY = [
  "//",
  "///",
  "////x",
  "//evil.example",
  "//evil.example/",
  "//evil.example//x//",
  "/a//b/",
  "///api/hassio_ingress/abc/",
];

describe("documentBase", () => {
  it.each(CASES)(
    "resolves the pathname $pathname to the base $base",
    ({ pathname, base }) => {
      // Asserts: the returned base string.
      expect(documentBase(pathname)).toBe(base);
    },
  );

  it("never returns a base starting with two slashes", () => {
    // Asserts: the first two characters of the return for every pathname above.
    const pathnames = [...CASES.map((c) => c.pathname), ...SLASH_HEAVY];
    const protocolRelative = pathnames.filter((p) =>
      documentBase(p).startsWith("//"),
    );
    expect(protocolRelative).toEqual([]);
  });
});
