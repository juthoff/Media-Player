import "./App.css";

import { type ReactElement, useEffect, useState } from "react";

import { AdminPairingPage } from "./admin/AdminPairingPage";
import { type ApiClient, createApiClient } from "./api/client";
import { clearDeviceToken, readDeviceToken } from "./api/deviceToken";
import { documentBase } from "./api/documentBase";
import { BrowsePage } from "./browse/BrowsePage";
import { SearchPage } from "./browse/SearchPage";
import { TitleDetail } from "./detail/TitleDetail";
import { HomePage } from "./home/HomePage";
import { LibraryProvider } from "./library/LibraryProvider";
import { PairingPage } from "./pairing/PairingPage";
import { PlayerPage } from "./player/PlayerPage";
import { type PageRoute, parseRoute, type Route, routeHash } from "./route";
import { TopBar } from "./shell/TopBar";
import { useScrolled } from "./shell/useScrolled";

/**
 * Builds the client the app talks to the server with: the browser's `fetch`,
 * the stored device token, and forgetting that token on a 401 (ADR 0026).
 *
 * @returns The client.
 */
function browserClient(): ApiClient {
  return createApiClient({
    // Looked up per call, not captured, so a replaced global fetch is honoured.
    fetch: (input, init) => globalThis.fetch(input, init),
    getToken: readDeviceToken,
    onUnauthorized: clearDeviceToken,
    // Non-empty behind Home Assistant Ingress, which serves the page under a prefix (ADR 0032).
    base: documentBase(window.location.pathname),
  });
}

/**
 * Tracks `window.location.hash`, re-rendering when it changes.
 *
 * Needs no provider; the listener is added on mount and removed on unmount.
 * Only `hashchange` is observed, so a `history.pushState` that rewrites the
 * hash without firing it is not seen.
 *
 * @returns The current hash, including its leading `#`.
 */
function useHash(): string {
  const [hash, setHash] = useState(() => window.location.hash);
  useEffect(() => {
    /** Re-reads the hash from `window.location` on every `hashchange`, not from the event's `newURL`. */
    const onHashChange = (): void => setHash(window.location.hash);
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);
  return hash;
}

/**
 * The application shell: the top-level component `main.tsx` mounts.
 *
 * A browser that holds no device token sees the pairing screen in place of
 * every route until it is paired (#1005). Once paired, the hash picks the
 * screen (`route.ts`, ADR 0036): `#/play/{movie|episode}/{id}` opens the
 * full-viewport player with no top bar; home, `#/series`, `#/movies` and
 * `#/search?q=` show their page under the {@link TopBar}; a title's detail,
 * `#/title/{movie|series}/{id}`, is drawn over the last page shown, or home
 * when the link was opened directly. Anything else is home. A token revoked
 * mid-session does not bring the pairing screen back: the pages and the
 * player show their own "unpaired" message instead.
 *
 * Searching from the bar navigates to `#/search?q=`, pushing one history
 * entry from another page and replacing it while already on the search page.
 *
 * `#/admin/pairing` opens the operator's screen for issuing pairing codes
 * (#1007), paired or not: it authorises with the admin token the operator
 * types, never with the device token, so it sits outside the gate.
 *
 * @example
 * ```tsx
 * <StrictMode>
 *   <App />
 * </StrictMode>
 * ```
 */
export function App(): ReactElement {
  // INVARIANT: one client for the app's life; usePlayback restarts its load on
  // a new client. A lazy state initialiser is what guarantees one: React runs
  // it once and never discards it, where useMemo is only a cache.
  const [client] = useState(browserClient);
  // Read once: pairing flips it, and nothing else does (see the doc comment).
  const [paired, setPaired] = useState(() => readDeviceToken() !== null);
  const route = parseRoute(useHash());
  // The page a title's detail is drawn over: the last page route shown, or
  // home when a title link was opened directly. Adjusted during render, so the
  // page and the detail never disagree for a frame.
  const [lastPage, setLastPage] = useState<PageRoute>({ page: "home" });
  if (isPageRoute(route) && routeHash(route) !== routeHash(lastPage)) {
    setLastPage(route);
  }
  // Whether a page has been shown in this tab: a detail opened from one closes
  // with Back; a detail opened directly has no page entry to go back to.
  const [pageShown, setPageShown] = useState(false);
  if (isPageRoute(route) && !pageShown) {
    setPageShown(true);
  }
  const scrolled = useScrolled();
  if (route.page === "admin-pairing") {
    return (
      // `.auth-page` here and below is ui/authScreen.css's, which the two
      // pairing views import; App.css does not define it.
      <main className="auth-page">
        <h1 className="auth-page__brand">Media Player</h1>
        <AdminPairingPage client={client} />
      </main>
    );
  }
  if (!paired) {
    return (
      <main className="auth-page">
        <h1 className="auth-page__brand">Media Player</h1>
        <PairingPage client={client} onPaired={() => setPaired(true)} />
      </main>
    );
  }
  if (route.page === "play") {
    const { item } = route;
    return (
      <main className="app-player">
        {/* Keyed by the item, so a new title mounts a fresh page rather than
            showing the previous title's player for one render. Player's Up
            next hand-over relies on it: the unmount sends the closing sample. */}
        <PlayerPage
          key={`${item.type}/${item.id}`}
          client={client}
          item={item}
          start={route.start}
        />
      </main>
    );
  }
  const page = isPageRoute(route) ? route : lastPage;
  /** Leaves a title's detail for the page beneath it. */
  const closeDetail = (): void => {
    if (pageShown) {
      // The detail's entry was pushed from that page: Back is the way out, and
      // keeps the history a viewer's own Back button expects.
      window.history.back();
    } else {
      window.location.replace(routeHash(lastPage));
    }
  };
  return (
    // Around the library pages only: moving between them keeps the listings,
    // and coming back from the player loads them afresh, so Continue
    // watching shows where the viewer just stopped.
    <LibraryProvider client={client}>
      {/* One element beside the detail, which makes it inert while open. */}
      <div className="app-shell">
        <TopBar
          current={page.page}
          query={page.page === "search" ? page.query : ""}
          // Transparent only at the top of home, where the hero sits under it.
          solid={scrolled || page.page !== "home"}
          onQueryChange={showSearch}
        />
        <main
          className={
            page.page === "home" ? "app-page app-page--home" : "app-page"
          }
        >
          <LibraryPage route={page} />
        </main>
      </div>
      {route.page === "title" && (
        <TitleDetail
          // Keyed, so another title starts from its own loading state.
          key={`${route.type}/${route.id}`}
          type={route.type}
          id={route.id}
          onClose={closeDetail}
        />
      )}
    </LibraryProvider>
  );
}

/**
 * Whether a route is one of the pages the top bar links to.
 *
 * @param route - The parsed route.
 * @returns True for home, movies, series and search.
 */
function isPageRoute(route: Route): route is PageRoute {
  return (
    route.page === "home" ||
    route.page === "movies" ||
    route.page === "series" ||
    route.page === "search"
  );
}

/**
 * Navigates to the search results for `query`. While already on the search
 * page the entry is replaced, so typing does not fill the history with one
 * entry per pause; from any other page it is pushed, so Back returns there.
 *
 * @param query - What the viewer typed; untrusted, percent-encoded into the hash.
 */
function showSearch(query: string): void {
  const next = routeHash({ page: "search", query });
  if (parseRoute(window.location.hash).page === "search") {
    window.location.replace(next);
  } else {
    window.location.hash = next;
  }
}

/** Props for {@link LibraryPage}. */
interface LibraryPageProps {
  /** The page to show. */
  route: PageRoute;
}

/**
 * The library page a route names. Each page owns its level-1 heading; home's
 * is visually hidden, because the billboard names what the page shows.
 *
 * @param props - The page route.
 * @returns The page.
 */
function LibraryPage({ route }: LibraryPageProps): ReactElement {
  switch (route.page) {
    case "home":
      return <HomePage />;
    case "search":
      return <SearchPage query={route.query} />;
    default:
      // Keyed by kind, so Series does not inherit the genre chosen on Movies.
      return <BrowsePage key={route.page} kind={route.page} />;
  }
}
