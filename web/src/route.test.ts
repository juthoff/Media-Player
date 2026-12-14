/**
 * Tests for `parseRoute` / `routeHash`, which map every hash the app knows to
 * a route and back (#1302, ADR 0036). The play and admin readers it builds on
 * are private to `route.ts` (#1340), so they are tested through it.
 *
 * Scenarios and the attributes each one checks:
 * 1. A play hash names the item: the route's `page` and its item's `type`
 *    and `id` for a movie and for an episode whose id is percent-encoded.
 * 2. Anything else is not a play route: the route is home for an empty
 *    hash, a bare `#` or `#/`, an unknown item type, a missing or empty id, a
 *    trailing extra segment, a different first segment, and a malformed
 *    percent-encoding.
 * 3. An id that is, or decodes to, a dot segment is refused: the route is
 *    home for a literal `..`, a literal `.`, and `%2e%2e` / `%2E`, on both
 *    item types.
 * 4. Exactly `#/admin/pairing` is the admin pairing route (#1007): the route
 *    returned.
 * 5. Nothing else is: the route's `page` is not `admin-pairing` for an
 *    empty hash, a trailing slash, a query, the bare `#/admin`, a play route,
 *    and the route in upper case.
 * 6. An empty hash, a bare `#` and `#/` are home: the route `parseRoute`
 *    returns.
 * 7. `#/movies` and `#/series` are the browse pages, matched exactly: the
 *    route returned for each, and `home` for a trailing slash or an extra
 *    segment.
 * 8. `#/search` carries its query in `q`, read as a query string: the route's
 *    `page` and `query` for no query, an empty `q`, a plain one, a `+` that
 *    reads as a space and a percent-encoded `é`; a malformed percent-encoding
 *    does not throw and still returns `page` `search`.
 * 9. `#/title/{movie|series}/{id}` opens a title: the route's `page`, `type`
 *    and decoded `id`; an empty id, an extra segment, a malformed
 *    percent-encoding, a dot-segment id and an `episode` type return `home`.
 * 10. `#/play/...` plays its item: the route's `page` and `item` for a movie
 *     and an encoded episode id, and `home` for every refused play hash of
 *     scenarios 2 and 3.
 * 11. `#/admin/pairing` exactly is the admin route: the route returned, and
 *     `home` for a trailing slash and the bare `#/admin`.
 * 12. Any other hash is home: the route returned for an unknown page, the
 *     page name in upper case and a hash without its slash.
 * 13. `routeHash` builds each route's hash: the exact string for home, both
 *     browse pages, an empty and a non-empty search, a title and a play route,
 *     with ids and the query percent-encoded by `encodeURIComponent`.
 * 14. `parseRoute` inverts `routeHash`: `parseRoute(routeHash(route))`
 *     deep-equals `route` for every kind of route, with ids and queries that
 *     need encoding (`a/b`, `ü ö`, `%`, `a b&c`, `1+1`).
 * 15. A play hash says where to start in its `start` query (#1306): the
 *     route's `page`, `item` and `start` for `?start=resume` and
 *     `?start=begin`, on a movie and on an encoded episode id.
 * 16. A play hash with any other `start`, or none, carries no `start` key:
 *     the route deep-equals one without it, and `"start" in route` is false,
 *     for `?start=other`, `?start=` and no query at all.
 * 17. `routeHash` writes `start` as a query after the encoded id: the exact
 *     string for `resume` and `begin`, and for an id holding a `?`.
 * 18. A play route with `start`, and one whose id holds a `?`, round-trip:
 *     `parseRoute(routeHash(route))` deep-equals `route`.
 * 19. `start` is one query parameter among others, the first one counting,
 *     and never rescues a refused id: the route for `start` after another
 *     parameter, for `start` given twice, and `home` for a dot-segment id and
 *     an unknown type each carrying `?start=resume`.
 * 20. A search reads its query from `q` among other parameters, the first
 *     one counting: the route's `query` for `q` after another parameter and
 *     for `q` given twice.
 * 21. A play hash whose query holds a line break is no play route, so the
 *     query is never read into the id: the route returned, `home`, for
 *     `#/play/movie/42?a\nb`.
 * 22. Exactly `#/approve` is the approval page (#5): the route returned
 *     (`{ page: "approve" }`), the hash `routeHash` builds for it, and the
 *     round trip; a code in the path (`#/approve/ABCD1234`), a trailing slash
 *     and a query are home, so no user code ever rides in the URL.
 * 23. Exactly `#/admin/scan` is the rescan screen (#11): the route returned
 *     (`{ page: "admin-scan" }`), the hash `routeHash` builds for it, and the
 *     round trip; a trailing slash, a query, an extra segment and the route in
 *     upper case are home, so nothing the screen handles rides in the URL.
 * 24. `replaceRoute` navigates in place (#32): `location.hash` becomes the
 *     given hash while `history.length` stays the same.
 *
 * Out of scope: listening for `hashchange`, which is the caller's job.
 */
import { describe, expect, it } from "vitest";

import { parseRoute, replaceRoute, type Route, routeHash } from "./route";

describe("replaceRoute (#32)", () => {
  it("shows the hash without adding a history entry", () => {
    // Asserts: location.hash after the call, and history.length unchanged.
    window.location.hash = "#/movies";
    const entries = window.history.length;

    replaceRoute("#/series");

    expect(window.location.hash).toBe("#/series");
    expect(window.history.length).toBe(entries);
  });
});

/** The route every hash the app does not recognise falls back to. */
const HOME: Route = { page: "home" };

/** Play-shaped hashes that are no play route (scenarios 2 and 3), which `parseRoute` must send home. */
const REFUSED_PLAY_HASHES = [
  "#/play/series/1",
  "#/play/movie/",
  "#/play/movie",
  "#/play/movie/1/extra",
  "#/play/movie/%E0%A4%A",
  "#/play/movie/%2e%2e",
  "#/play/episode/.",
];

describe("parseRoute on a play hash", () => {
  it("reads a movie id from #/play/movie/{id}", () => {
    // Asserts: the returned route's page and item type and id.
    expect(parseRoute("#/play/movie/42")).toEqual({
      page: "play",
      item: { type: "movie", id: "42" },
    });
  });

  it("decodes a percent-encoded episode id from #/play/episode/{id}", () => {
    // Asserts: the returned route's page, item type and decoded id.
    expect(parseRoute("#/play/episode/a%2Fb")).toEqual({
      page: "play",
      item: { type: "episode", id: "a/b" },
    });
  });

  it.each([
    "",
    "#",
    "#/",
    "#/play/series/1",
    "#/play/movie/",
    "#/play/movie",
    "#/play/movie/1/extra",
    "#/other/movie/1",
    "#/play/movie/%E0%A4%A",
  ])("reads %j as no play route, but home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });

  it.each([
    "#/play/movie/%2e%2e",
    "#/play/movie/%2E",
    "#/play/movie/..",
    "#/play/episode/.",
  ])("reads the dot-segment id in %j as home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });
});

describe("parseRoute on the admin pairing hash", () => {
  it("recognises exactly #/admin/pairing", () => {
    // Asserts: the returned route.
    expect(parseRoute("#/admin/pairing")).toEqual({ page: "admin-pairing" });
  });

  it.each([
    "",
    "#/admin/pairing/",
    "#/admin/pairing?x",
    "#/admin",
    "#/play/movie/1",
    "#/ADMIN/PAIRING",
  ])("does not read %j as the admin pairing route", (hash) => {
    // Asserts: the returned route's page.
    expect(parseRoute(hash).page).not.toBe("admin-pairing");
  });
});

describe("parseRoute", () => {
  it.each(["", "#", "#/"])("reads %j as home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });

  it.each([
    { hash: "#/movies", route: { page: "movies" } },
    { hash: "#/series", route: { page: "series" } },
  ])("reads $hash as its browse page", ({ hash, route }) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(route);
  });

  it.each(["#/movies/", "#/movies/x", "#/series/", "#/series/1"])(
    "reads %j, which is not exactly a browse page, as home",
    (hash) => {
      // Asserts: the returned route.
      expect(parseRoute(hash)).toEqual(HOME);
    },
  );

  it.each([
    { hash: "#/search", query: "" },
    { hash: "#/search?q=", query: "" },
    { hash: "#/search?q=abc", query: "abc" },
    { hash: "#/search?q=a+b", query: "a b" },
    { hash: "#/search?q=caf%C3%A9", query: "café" },
  ])("reads $hash as a search for $query", ({ hash, query }) => {
    // Asserts: the returned route's page and query.
    expect(parseRoute(hash)).toEqual({ page: "search", query });
  });

  it("reads a search with a malformed percent-encoding without throwing", () => {
    // Asserts: no throw; the returned route's page.
    expect(parseRoute("#/search?q=%E0%A4%A").page).toBe("search");
  });

  it.each([
    { hash: "#/title/movie/42", type: "movie", id: "42" },
    { hash: "#/title/series/a%2Fb", type: "series", id: "a/b" },
  ])("reads $hash as the $type title $id", ({ hash, type, id }) => {
    // Asserts: the returned route's page, type and decoded id.
    expect(parseRoute(hash)).toEqual({ page: "title", type, id });
  });

  it.each([
    "#/title/movie/",
    "#/title/movie",
    "#/title/movie/1/extra",
    "#/title/movie/%E0%A4%A",
    "#/title/movie/%2e%2e",
    "#/title/series/.",
    "#/title/series/..",
    "#/title/episode/1",
  ])("reads the malformed title hash %j as home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });

  it.each([
    { hash: "#/play/movie/42", item: { type: "movie", id: "42" } },
    { hash: "#/play/episode/a%2Fb", item: { type: "episode", id: "a/b" } },
  ])("reads $hash as playing its item", ({ hash, item }) => {
    // Asserts: the returned route's page and item.
    expect(parseRoute(hash)).toEqual({ page: "play", item });
  });

  it.each(REFUSED_PLAY_HASHES)(
    "reads the refused play hash %j as home",
    (hash) => {
      // Asserts: the returned route.
      expect(parseRoute(hash)).toEqual(HOME);
    },
  );

  it("reads exactly #/admin/pairing as the admin pairing route", () => {
    // Asserts: the returned route.
    expect(parseRoute("#/admin/pairing")).toEqual({ page: "admin-pairing" });
  });

  it.each([
    "#/admin/pairing/",
    "#/admin",
    "#/library",
    "#/nonsense",
    "#/MOVIES",
    "#movies",
  ])("reads the unknown hash %j as home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });
});

describe("routeHash", () => {
  it.each<{ route: Route; hash: string }>([
    { route: { page: "home" }, hash: "#/" },
    { route: { page: "movies" }, hash: "#/movies" },
    { route: { page: "series" }, hash: "#/series" },
    { route: { page: "search", query: "" }, hash: "#/search" },
    {
      route: { page: "search", query: "a b&c" },
      hash: `#/search?q=${encodeURIComponent("a b&c")}`,
    },
    {
      route: { page: "title", type: "movie", id: "a/b" },
      hash: `#/title/movie/${encodeURIComponent("a/b")}`,
    },
    {
      route: { page: "title", type: "series", id: "7" },
      hash: "#/title/series/7",
    },
    {
      route: { page: "play", item: { type: "episode", id: "ü ö" } },
      hash: `#/play/episode/${encodeURIComponent("ü ö")}`,
    },
    {
      route: { page: "play", item: { type: "movie", id: "1" } },
      hash: "#/play/movie/1",
    },
    { route: { page: "admin-pairing" }, hash: "#/admin/pairing" },
  ])("builds $hash", ({ route, hash }) => {
    // Asserts: the returned hash string.
    expect(routeHash(route)).toBe(hash);
  });

  it.each<Route>([
    { page: "home" },
    { page: "movies" },
    { page: "series" },
    { page: "search", query: "" },
    { page: "search", query: "noir" },
    { page: "search", query: "a b&c" },
    { page: "search", query: "1+1" },
    { page: "search", query: "%" },
    { page: "search", query: "ü ö" },
    { page: "title", type: "movie", id: "a/b" },
    { page: "title", type: "series", id: "ü ö" },
    { page: "title", type: "movie", id: "%" },
    { page: "play", item: { type: "movie", id: "a/b" } },
    { page: "play", item: { type: "episode", id: "ü ö" } },
    { page: "play", item: { type: "episode", id: "%" } },
    { page: "admin-pairing" },
  ])("round-trips %j through parseRoute", (route) => {
    // Asserts: parseRoute(routeHash(route)) deep-equals route.
    expect(parseRoute(routeHash(route))).toEqual(route);
  });
});

describe("where a play route starts (#1306)", () => {
  it.each([
    {
      hash: "#/play/movie/42?start=resume",
      item: { type: "movie", id: "42" },
      start: "resume",
    },
    {
      hash: "#/play/movie/42?start=begin",
      item: { type: "movie", id: "42" },
      start: "begin",
    },
    {
      hash: "#/play/episode/a%2Fb?start=resume",
      item: { type: "episode", id: "a/b" },
      start: "resume",
    },
  ])("reads $hash as starting at $start", ({ hash, item, start }) => {
    // Asserts: the returned route's page, item and start.
    expect(parseRoute(hash)).toEqual({ page: "play", item, start });
  });

  it.each([
    "#/play/movie/42?start=other",
    "#/play/movie/42?start=",
    "#/play/movie/42",
  ])("reads %j as playing movie 42 with no start key", (hash) => {
    // Asserts: the returned route deep-equals one without start; "start" in route is false.
    const route = parseRoute(hash);

    expect(route).toEqual({ page: "play", item: { type: "movie", id: "42" } });
    expect("start" in route).toBe(false);
  });

  it.each<{ route: Route; hash: string }>([
    {
      route: {
        page: "play",
        item: { type: "movie", id: "42" },
        start: "resume",
      },
      hash: "#/play/movie/42?start=resume",
    },
    {
      route: {
        page: "play",
        item: { type: "episode", id: "e-22" },
        start: "begin",
      },
      hash: "#/play/episode/e-22?start=begin",
    },
    {
      route: {
        page: "play",
        item: { type: "movie", id: "a?b" },
        start: "resume",
      },
      hash: "#/play/movie/a%3Fb?start=resume",
    },
  ])("builds $hash", ({ route, hash }) => {
    // Asserts: the returned hash string.
    expect(routeHash(route)).toBe(hash);
  });

  it.each<Route>([
    { page: "play", item: { type: "movie", id: "42" }, start: "resume" },
    { page: "play", item: { type: "episode", id: "ü ö" }, start: "begin" },
    { page: "play", item: { type: "movie", id: "a?b" }, start: "resume" },
    { page: "play", item: { type: "episode", id: "a?start=begin" } },
  ])("round-trips %j through parseRoute", (route) => {
    // Asserts: parseRoute(routeHash(route)) deep-equals route.
    expect(parseRoute(routeHash(route))).toEqual(route);
  });

  it.each<{ hash: string; route: Route }>([
    {
      hash: "#/play/movie/42?x=1&start=begin",
      route: {
        page: "play",
        item: { type: "movie", id: "42" },
        start: "begin",
      },
    },
    {
      hash: "#/play/movie/42?start=resume&start=begin",
      route: {
        page: "play",
        item: { type: "movie", id: "42" },
        start: "resume",
      },
    },
    { hash: "#/play/movie/..?start=resume", route: HOME },
    { hash: "#/play/series/1?start=resume", route: HOME },
  ])("reads $hash", ({ hash, route }) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(route);
  });
});

describe("where a search's query comes from", () => {
  it.each([
    { hash: "#/search?x=1&q=noir", query: "noir" },
    { hash: "#/search?q=noir&q=heat", query: "noir" },
  ])("reads $hash as a search for $query", ({ hash, query }) => {
    // Asserts: the returned route's page and query.
    expect(parseRoute(hash)).toEqual({ page: "search", query });
  });
});

describe("the approval page's hash (#5)", () => {
  it("reads exactly #/approve as the approval page", () => {
    // Asserts: the returned route.
    expect(parseRoute("#/approve")).toEqual({ page: "approve" });
  });

  it.each(["#/approve/ABCD1234", "#/approve/", "#/approve?x"])(
    "reads %j, which could carry a code, as home",
    (hash) => {
      // Asserts: the returned route.
      expect(parseRoute(hash)).toEqual(HOME);
    },
  );

  it("builds #/approve and round-trips it through parseRoute", () => {
    // Asserts: the returned hash string; parseRoute(routeHash(route)) deep-equals route.
    const route: Route = { page: "approve" };

    expect(routeHash(route)).toBe("#/approve");
    expect(parseRoute(routeHash(route))).toEqual(route);
  });
});

describe("the rescan screen's hash (#11)", () => {
  it("reads exactly #/admin/scan as the rescan screen", () => {
    // Asserts: the returned route.
    expect(parseRoute("#/admin/scan")).toEqual({ page: "admin-scan" });
  });

  it.each([
    "#/admin/scan/",
    "#/admin/scan?x",
    "#/admin/scan/1",
    "#/ADMIN/SCAN",
  ])("reads %j, which is not exactly the rescan screen, as home", (hash) => {
    // Asserts: the returned route.
    expect(parseRoute(hash)).toEqual(HOME);
  });

  it("builds #/admin/scan and round-trips it through parseRoute", () => {
    // Asserts: the returned hash string; parseRoute(routeHash(route)) deep-equals route.
    const route: Route = { page: "admin-scan" };

    expect(routeHash(route)).toBe("#/admin/scan");
    expect(parseRoute(routeHash(route))).toEqual(route);
  });
});

describe("a play hash whose query holds a line break", () => {
  it("reads #/play/movie/42?a\\nb as home, not as a movie whose id holds the query", () => {
    // Asserts: the returned route.
    expect(parseRoute("#/play/movie/42?a\nb")).toEqual(HOME);
  });
});
