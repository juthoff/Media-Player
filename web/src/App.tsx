import { type ReactElement, useEffect, useMemo, useState } from "react";

import { type ApiClient, createApiClient } from "./api/client";
import { clearDeviceToken, readDeviceToken } from "./api/deviceToken";
import { documentBase } from "./api/documentBase";
import { PlayerPage } from "./player/PlayerPage";
import { parsePlayRoute } from "./route";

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
 * A hash of the form `#/play/{movie|episode}/{id}` opens the player page for
 * that title; any other hash shows the shell alone until the library pages land.
 *
 * @example
 * ```tsx
 * <StrictMode>
 *   <App />
 * </StrictMode>
 * ```
 */
export function App(): ReactElement {
  // INVARIANT: one client for the app's life; usePlayback restarts its load on a new client.
  const client = useMemo(browserClient, []);
  const item = parsePlayRoute(useHash());
  return (
    <main>
      <h1>Media Player</h1>
      {/* Keyed by the item, so a new title mounts a fresh page rather than
          showing the previous title's player for one render. */}
      {item !== null && (
        <PlayerPage
          key={`${item.type}/${item.id}`}
          client={client}
          item={item}
        />
      )}
    </main>
  );
}
