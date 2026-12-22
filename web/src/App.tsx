import "./App.css";

import { type ReactElement, useEffect, useState } from "react";

import { AdminPairingPage } from "./admin/AdminPairingPage";
import { AdminScanPage } from "./admin/AdminScanPage";
import { ApprovePage } from "./approve/ApprovePage";
import {
  type ApiClient,
  createApiClient,
  type IdentityAnswer,
} from "./api/client";
import { clearDeviceToken, readDeviceToken } from "./api/deviceToken";
import { documentBase } from "./api/documentBase";
import { BrowsePage } from "./browse/BrowsePage";
import { SearchPage } from "./browse/SearchPage";
import { TitleDetail } from "./detail/TitleDetail";
import { exitDocumentFullscreen, isAnythingFullscreen } from "./fullscreen";
import { HomePage } from "./home/HomePage";
import { LibraryProvider } from "./library/LibraryProvider";
import { PairingPage } from "./pairing/PairingPage";
import { decideHomeScreenHint } from "./pairing/standalone";
import { PlayerPage } from "./player/PlayerPage";
import { SharedVideoProvider } from "./player/sharedVideo";
import {
  type PageRoute,
  parseRoute,
  replaceRoute,
  type Route,
  routeHash,
} from "./route";
import { HomeScreenBanner } from "./shell/HomeScreenBanner";
import {
  readHomeScreenHintDismissed,
  writeHomeScreenHintDismissed,
} from "./shell/homeScreenHintDismissal";
import { TopBar } from "./shell/TopBar";
import { useScrolled } from "./shell/useScrolled";
import { AuthPage } from "./ui/AuthPage";
import { UnreachableCard } from "./ui/UnreachableCard";

/**
 * What lets this browser in to the library, or keeps it out:
 *
 * - `checking`: no token is stored and the server has not yet said whether it
 *   accepts the proxy's Home Assistant identity; neither pairing nor a route
 *   is shown.
 * - `token`: a device token is stored (ADR 0026).
 * - `identity`: the server authorises this browser by the Home Assistant
 *   identity its proxy adds (ADR 0038), so no token is stored or sent.
 * - `unpaired`: neither; the pairing screen is shown.
 * - `unreachable`: no token is stored and the server could not be asked
 *   (#1588), so a retry is offered. Not pairing: that would leave a token on
 *   Home Assistant's origin for what may be a passing failure.
 */
type Access = "checking" | "token" | "identity" | "unpaired" | "unreachable";

/** The app's client, with the one switch that changes how it authorises. */
interface BrowserSession {
  /** The client every page talks to the server with. */
  client: ApiClient;
  /**
   * From now on, sends requests without a device token when none is stored.
   * It lasts until the server itself answers 401, which ends it before
   * `onUnauthorized` runs.
   */
  relyOnIdentity: () => void;
}

/**
 * Builds the client the app talks to the server with: the browser's `fetch`
 * and the stored device token (ADR 0026), or no token at all once
 * `relyOnIdentity` has been called (ADR 0038).
 *
 * @param base - The page's directory from `documentBase`; non-empty behind
 *   Home Assistant Ingress, which serves the page under a prefix (ADR 0032).
 * @param onUnauthorized - Called when the server itself refuses the request's
 *   credential, or no token is held where one is needed; see
 *   `ApiClientOptions.onUnauthorized`.
 * @returns The client and its switch.
 */
function browserSession(
  base: string,
  onUnauthorized: () => void,
): BrowserSession {
  // Whether requests rely on the proxy's identity. Kept here, not in React
  // state, because the client reads it per request, between renders.
  let relyingOnIdentity = false;
  const client = createApiClient({
    // Looked up per call, not captured, so a replaced global fetch is honoured.
    fetch: (input, init) => globalThis.fetch(input, init),
    getToken: readDeviceToken,
    onUnauthorized: () => {
      // The server's own 401 says the identity is no longer accepted, so the
      // requests that follow are refused locally until this browser pairs.
      relyingOnIdentity = false;
      onUnauthorized();
    },
    tokenOptional: () => relyingOnIdentity,
    base,
  });
  return {
    client,
    relyOnIdentity: () => {
      relyingOnIdentity = true;
    },
  };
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
 * What the app keeps in a history entry's `state`, so a reload, which loses
 * every component's state, still knows the ways back (#31):
 *
 * - `playerOrigin`, on a play entry: the route the player was opened from.
 * - `pageBeneath`, on a title's entry: the page its detail was drawn over,
 *   from which the detail's entry was pushed.
 *
 * Both hold a route hash, as {@link routeHash} builds it.
 */
interface EntryState {
  /** The route hash the player was opened from. */
  playerOrigin?: string;
  /** The page hash a title's detail was drawn over. */
  pageBeneath?: string;
}

/**
 * Reads one of the app's keys out of the current history entry's state,
 * which any script on the page could have written: only a string that
 * parses to a route of the expected kind is taken.
 *
 * @param key - Which key to read.
 * @param accept - Whether the parsed route is one the key may hold.
 * @returns The hash, or null when the entry holds none that fits.
 */
function readEntryState(
  key: keyof EntryState,
  accept: (route: Route) => boolean,
): string | null {
  const state: unknown = window.history.state;
  if (typeof state !== "object" || state === null || !(key in state)) {
    return null;
  }
  const value: unknown = (state as Record<string, unknown>)[key];
  if (typeof value !== "string") {
    return null;
  }
  // parseRoute reads any unknown string as home, so the hash must also be the
  // one routeHash builds for what it parsed to: a made-up string is no route.
  const route = parseRoute(value);
  return routeHash(route) === value && accept(route) ? value : null;
}

/**
 * Adds one of the app's keys to the current history entry's state, keeping
 * whatever else it holds and the entry's URL. Written only when it differs,
 * so a re-render writes nothing.
 *
 * @param key - Which key to write.
 * @param value - The route hash to keep.
 */
function writeEntryState(key: keyof EntryState, value: string): void {
  const state: unknown = window.history.state;
  const current =
    typeof state === "object" && state !== null
      ? (state as Record<string, unknown>)
      : {};
  if (current[key] !== value) {
    window.history.replaceState({ ...current, [key]: value }, "");
  }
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
 * every route until it is paired (#1005), unless the server authorises it by
 * the Home Assistant identity (#1583): served under a path prefix, as behind
 * Ingress, the app asks once with `probeIdentity`, showing only "Loading…"
 * meanwhile if it holds no token. Where the identity is accepted the routes
 * open without pairing, a token an earlier version stored is removed, and
 * none is written; where the server itself refuses, behind a proxy it does
 * not trust say, pairing works as before. When the server could not be asked
 * and no token is held, an {@link UnreachableCard} offers to ask again in
 * place of pairing (#1588). Once let in, the hash picks the
 * screen (`route.ts`, ADR 0036): `#/play/{movie|episode}/{id}` opens the
 * full-viewport player with no top bar; home, `#/series`, `#/movies` and
 * `#/search?q=` show their page under the {@link TopBar}; a title's detail,
 * `#/title/{movie|series}/{id}`, is drawn over the last page shown, or home
 * when the link was opened directly, and that page and the bar are `inert`
 * meanwhile. Anything else is home. When the server
 * itself refuses the token mid-session (a 401 with the code `unauthorized`,
 * a revoked token say, or an identity it has stopped accepting), the token
 * is forgotten and the pairing screen comes
 * back at once, with no reload (#1330). A 401 from a proxy in front of the
 * server (#1331) is not that: the token is kept, and the page or the player
 * shows its ordinary could-not-load failure.
 *
 * Searching from the bar navigates to `#/search?q=`, pushing one history
 * entry from another page and replacing it while already on the search page.
 * Leaving the player for a title's detail goes back when the player was
 * opened from that detail and replaces the player's entry otherwise, so the
 * detail's Close never lands on the player again. Where the player was
 * opened from, and which page a detail was drawn over, are also kept in the
 * history entry's `state`, so both ways back survive a reload (#31).
 *
 * `#/admin/pairing` opens the operator's screen for issuing pairing codes
 * (#1007), paired or not: it authorises with the admin token the operator
 * types, never with the device token, so it sits outside the gate, and so
 * does `#/admin/scan` (#11), which rescans the library with that token.
 * `#/approve` (#5), where a Home Assistant user approves a waiting device,
 * sits outside it too: the proxy's identity authorises it, not a token. The
 * top bar links it only where that identity let this browser in.
 *
 * In Safari outside a Home Screen web app, which may clear the stored token
 * after a week without a visit (ADR 0026), the pairing card and every library
 * page suggest adding Media Player to the Home Screen (#1298). On the pages it
 * is a {@link HomeScreenBanner} below the top bar, until the viewer dismisses
 * it; the player and the admin screen have no top bar and show no banner, and
 * neither does a browser let in by the identity, which has no token to lose.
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
  // The page's directory never changes while the app runs: routes are hashes.
  const [base] = useState(() => documentBase(window.location.pathname));
  // Read once: pairing and the identity probe set it, and the server's own
  // 401 clears it. Only a page under a prefix has a proxy in front that could
  // name a Home Assistant user, so only there is there anything to check.
  const [access, setAccess] = useState<Access>(() => {
    if (readDeviceToken() !== null) {
      return "token";
    }
    return base === "" ? "unpaired" : "checking";
  });
  // INVARIANT: one client for the app's life; usePlayback restarts its load on
  // a new client. A lazy state initialiser is what guarantees one: React runs
  // it once and never discards it, where useMemo is only a cache. setAccess
  // is stable, so the closure it captures stays valid for that whole life.
  const [{ client, relyOnIdentity }] = useState(() =>
    browserSession(base, () => {
      clearDeviceToken();
      setAccess("unpaired");
    }),
  );
  // How often the viewer has pressed Try again. Nothing reads the number: a
  // change is what makes the effect below ask once more.
  const [probeAttempt, setProbeAttempt] = useState(0);
  // Asks the server whether it accepts the proxy's Home Assistant identity
  // (#1583): once at mount, and once per Try again (#1588). With a token
  // stored the routes are already showing and the answer only decides whether
  // that token is still needed.
  useEffect(() => {
    if (base === "") {
      return;
    }
    const controller = new AbortController();
    /**
     * Acts on the probe's answer, unless the effect was cleaned up meanwhile.
     *
     * @param answer - What became of the token-less request.
     */
    const settle = (answer: IdentityAnswer): void => {
      if (controller.signal.aborted) {
        return;
      }
      if (answer === "accepted") {
        // The switch first, so no request ever finds neither a token nor the
        // switch. Then a token an earlier version left on Home Assistant's
        // origin is removed; none is written while this state lasts, since
        // it never shows the pairing screen. Requests already sent with that
        // token are safe: beside an accepted identity the server never judges
        // a bearer (ADR 0039), so none can answer 401 and end this.
        relyOnIdentity();
        clearDeviceToken();
        // Unconditional, unlike the branch below: a 200 also lifts an
        // `unpaired` a refused stored token caused while the probe was out.
        setAccess("identity");
      } else {
        // A stored token keeps working as it did; only a browser with nothing
        // else falls back to pairing, or to asking again.
        const fallback = answer === "refused" ? "unpaired" : "unreachable";
        setAccess((current) => (current === "checking" ? fallback : current));
      }
    };
    // A probe that fails outright says nothing about the identity.
    client.probeIdentity(controller.signal).then(settle, () => {
      settle("unreachable");
    });
    return () => controller.abort();
  }, [base, client, relyOnIdentity, probeAttempt]);
  /** Asks again whether the identity is accepted, waiting as on the first load. */
  const retryProbe = (): void => {
    // INVARIANT: not only for show: outside `checking`, `settle` drops every
    // answer but `accepted`, so a refusal would never reach pairing.
    setAccess("checking");
    setProbeAttempt((attempt) => attempt + 1);
  };
  const [homeScreenHint] = useState(() =>
    decideHomeScreenHint(suggestHomeScreen),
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
  const hash = useHash();
  const route = parseRoute(hash);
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
  // A title's entry that a reload or a Back landed on still says which page
  // its detail was drawn over (#31): then that page is beneath it again, and
  // Close goes back to it rather than replacing the entry.
  if (route.page === "title" && !pageShown) {
    const beneath = readEntryState("pageBeneath", isPageRoute);
    const beneathRoute = beneath === null ? null : parseRoute(beneath);
    if (beneathRoute !== null && isPageRoute(beneathRoute)) {
      setPageShown(true);
      setLastPage(beneathRoute);
    }
  }
  // The route the player was opened from: the last route shown that is not a
  // play route, or null when the tab opened straight onto the player. Kept
  // across a run of episodes, which replace one another's entry, so it is the
  // entry right before the player's. After a reload on the player it is read
  // back from the play entry's state (#31), so Back still goes back.
  const [playerOrigin, setPlayerOrigin] = useState<string | null>(() =>
    route.page === "play"
      ? readEntryState("playerOrigin", (origin) => origin.page !== "play")
      : null,
  );
  if (route.page !== "play" && routeHash(route) !== playerOrigin) {
    setPlayerOrigin(routeHash(route));
  }
  // What the current entry must remember for a reload (#31): a play entry its
  // origin, a title's entry pushed from a page that page.
  let keepKey: keyof EntryState | undefined;
  let keepValue: string | undefined;
  if (route.page === "play" && playerOrigin !== null) {
    keepKey = "playerOrigin";
    keepValue = playerOrigin;
  } else if (route.page === "title" && pageShown) {
    keepKey = "pageBeneath";
    keepValue = routeHash(lastPage);
  }
  useEffect(() => {
    if (keepKey !== undefined && keepValue !== undefined) {
      writeEntryState(keepKey, keepValue);
    }
    // hash too: a new entry with the same value (the next episode) needs it.
  }, [hash, keepKey, keepValue]);
  // Full screen belongs to the player (#57): the tap that opens a title may
  // put the document element in it before the player exists, and it lasts
  // through a run of episodes. So it is ended here, when the player stops
  // being what is shown, however that came about: the route left play, or a
  // 401 brought the pairing screen up over a play route. Neither the library
  // nor a sign-in screen ever stays in it. Not in the player's unmount: each
  // episode mounts a new player (keyed by item below), which must stay in it.
  const playerShown =
    route.page === "play" && (access === "token" || access === "identity");
  useEffect(() => {
    if (!playerShown && isAnythingFullscreen()) {
      exitDocumentFullscreen();
    }
  }, [playerShown]);
  const scrolled = useScrolled();
  // INVARIANT: these three screens return before the access gate below; the
  // pairing screen links #/approve for a browser that is not yet paired, and
  // the admin screens authorise with the admin token, not the device's.
  if (route.page === "admin-pairing") {
    return (
      <AuthPage>
        <AdminPairingPage client={client} />
      </AuthPage>
    );
  }
  if (route.page === "admin-scan") {
    // Leaving it remounts LibraryProvider, so new titles show without a reload.
    return (
      <AuthPage>
        <AdminScanPage client={client} />
      </AuthPage>
    );
  }
  if (route.page === "approve") {
    return (
      <AuthPage>
        <ApprovePage client={client} />
      </AuthPage>
    );
  }
  if (access === "checking") {
    return (
      <AuthPage>
        <p className="auth-page__status" role="status">
          Loading…
        </p>
      </AuthPage>
    );
  }
  if (access === "unreachable") {
    return (
      <AuthPage>
        <UnreachableCard onRetry={retryProbe} />
      </AuthPage>
    );
  }
  if (access === "unpaired") {
    return (
      <AuthPage>
        <PairingPage
          client={client}
          onPaired={() => setAccess("token")}
          suggestHomeScreen={homeScreenHint}
        />
      </AuthPage>
    );
  }
  if (route.page === "play") {
    const { item } = route;
    /**
     * Leaves the player for its Back route, the title's detail. Pushing that
     * route would put the detail after the player, and the detail's Close,
     * which goes back, would land on the player again. So when the player was
     * opened from that very route, Back is the way out; otherwise the
     * player's entry is replaced by it.
     *
     * @param href - The player's Back route.
     */
    const leavePlayer = (href: string): void => {
      if (playerOrigin === href) {
        window.history.back();
      } else {
        replaceRoute(href);
      }
    };
    return (
      <main className="app-player">
        {/* Not keyed: one <video> for a run of episodes, so the next one
            plays on the element the viewer already started, which WebKit
            lets play without a press (#108). It stays in the page, in the
            provider's own host, while the next one loads (#120). Leaving the
            player drops it. */}
        <SharedVideoProvider>
          {/* Keyed by the item, so a new title mounts a fresh page rather than
              showing the previous title's player for one render. Player's Up
              next hand-over relies on it: the unmount sends the closing sample. */}
          <PlayerPage
            key={`${item.type}/${item.id}`}
            client={client}
            item={item}
            start={route.start}
            onLeave={leavePlayer}
          />
        </SharedVideoProvider>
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
      replaceRoute(routeHash(lastPage));
    }
  };
  return (
    // Around the library pages only: moving between them keeps the listings,
    // and coming back from the player loads them afresh, so Continue
    // watching shows where the viewer just stopped.
    <LibraryProvider client={client}>
      {/* One element beside the detail, inert while it is open, so Tab,
          clicks and assistive technology stay inside the dialog. */}
      <div className="app-shell" inert={route.page === "title"}>
        <TopBar
          current={page.page}
          query={page.page === "search" ? page.query : ""}
          // Transparent only at the top of home, where the hero sits under it.
          solid={scrolled || page.page !== "home"}
          onQueryChange={showSearch}
          // Only the Home Assistant identity can approve (ADR 0038).
          approveLink={access === "identity"}
        />
        {/* The hint is about Safari forgetting a stored token, so it is for
            a browser that keeps one. */}
        {homeScreenHint && access === "token" && !hintDismissed && (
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
    replaceRoute(next);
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
