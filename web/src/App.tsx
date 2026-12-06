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
import {
  readBrowserEnvironment,
  shouldSuggestHomeScreen,
} from "./pairing/standalone";
import { PlayerPage } from "./player/PlayerPage";
import { type PageRoute, parseRoute, type Route, routeHash } from "./route";
import { HomeScreenBanner } from "./shell/HomeScreenBanner";
import {
  readHomeScreenHintDismissed,
  writeHomeScreenHintDismissed,
} from "./shell/homeScreenHintDismissal";
import { TopBar } from "./shell/TopBar";
import { useScrolled } from "./shell/useScrolled";
import { AuthPage } from "./ui/AuthPage";

/**
 * Builds the client the app talks to the server with: the browser's `fetch`
 * and the stored device token (ADR 0026).
 *
 * @param onUnauthorized - Called when the server itself refuses the device
 *   token, or none is held; see `ApiClientOptions.onUnauthorized`.
 * @returns The client.
 */
function browserClient(onUnauthorized: () => void): ApiClient {
  return createApiClient({
    // Looked up per call, not captured, so a replaced global fetch is honoured.
    fetch: (input, init) => globalThis.fetch(input, init),
    getToken: readDeviceToken,
    onUnauthorized,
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

/** Props for {@link App}. */
export interface AppProps {
  /**
   * Whether to suggest adding Media Player to the Home Screen (#1298); when
   * omitted, `shouldSuggestHomeScreen` of the running browser, read once on
   * mount. Tests and stories pass it rather than stubbing the browser.
   */
  suggestHomeScreen?: boolean;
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
 * when the link was opened directly. Anything else is home. When the server
 * itself refuses the token mid-session (a 401 with the code `unauthorized`,
 * a revoked token say), the token is forgotten and the pairing screen comes
 * back at once, with no reload (#1330). A 401 from a proxy in front of the
 * server (#1331) is not that: the token is kept, and the page or the player
 * shows its ordinary could-not-load failure.
 *
 * Searching from the bar navigates to `#/search?q=`, pushing one history
 * entry from another page and replacing it while already on the search page.
 *
 * `#/admin/pairing` opens the operator's screen for issuing pairing codes
 * (#1007), paired or not: it authorises with the admin token the operator
 * types, never with the device token, so it sits outside the gate.
 *
 * In Safari outside a Home Screen web app, which may clear the stored token
 * after a week without a visit (ADR 0026), the pairing card and every library
 * page suggest adding Media Player to the Home Screen (#1298). On the pages it
 * is a {@link HomeScreenBanner} below the top bar, until the viewer dismisses
 * it; the player and the admin screen have no top bar and show no banner.
 *
 * @param props - See {@link AppProps}; `main.tsx` passes none.
 * @returns The screen for the current route.
 *
 * @example
 * ```tsx
 * <StrictMode>
 *   <App />
 * </StrictMode>
 * ```
 */
export function App({ suggestHomeScreen }: AppProps = {}): ReactElement {
  // Read once: pairing sets it, and the server's own 401 clears it.
  const [paired, setPaired] = useState(() => readDeviceToken() !== null);
  // INVARIANT: one client for the app's life; usePlayback restarts its load on
  // a new client. A lazy state initialiser is what guarantees one: React runs
  // it once and never discards it, where useMemo is only a cache. setPaired
  // is stable, so the closure it captures stays valid for that whole life.
  const [client] = useState(() =>
    browserClient(() => {
      clearDeviceToken();
      setPaired(false);
    }),
  );
  // Decided once: neither the browser nor its display mode changes under a page.
  const [homeScreenHint] = useState(
    () =>
      suggestHomeScreen ?? shouldSuggestHomeScreen(readBrowserEnvironment()),
  );
  const [hintDismissed, setHintDismissed] = useState(
    readHomeScreenHintDismissed,
  );
  /**
   * Hides the banner now and remembers it. Storage that refuses the write
   * still hides it for this page; it shows again on the next load.
   */
  const dismissHint = (): void => {
    writeHomeScreenHintDismissed();
    setHintDismissed(true);
  };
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
      <AuthPage>
        <AdminPairingPage client={client} />
      </AuthPage>
    );
  }
  if (!paired) {
    return (
      <AuthPage>
        <PairingPage
          client={client}
          onPaired={() => setPaired(true)}
          suggestHomeScreen={homeScreenHint}
        />
      </AuthPage>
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
        {homeScreenHint && !hintDismissed && (
          <HomeScreenBanner onDismiss={dismissHint} />
        )}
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
