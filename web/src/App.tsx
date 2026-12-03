import { type ReactElement, useEffect, useState } from "react";

import { AdminPairingPage } from "./admin/AdminPairingPage";
import { type ApiClient, createApiClient } from "./api/client";
import { clearDeviceToken, readDeviceToken } from "./api/deviceToken";
import { documentBase } from "./api/documentBase";
import { PairingPage } from "./pairing/PairingPage";
import { PlayerPage } from "./player/PlayerPage";
import { isAdminPairingRoute, parsePlayRoute } from "./route";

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
 * every route until it is paired (#1005). Once paired, a hash of the form
 * `#/play/{movie|episode}/{id}` opens the player page for that title; any
 * other hash shows the shell alone until the library pages land. A token
 * revoked mid-session does not bring the pairing screen back: the player
 * shows its own "unpaired" message instead.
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
  const hash = useHash();
  if (isAdminPairingRoute(hash)) {
    return (
      <main>
        <h1>Media Player</h1>
        <AdminPairingPage client={client} />
      </main>
    );
  }
  const item = parsePlayRoute(hash);
  if (!paired) {
    return (
      <main>
        <h1>Media Player</h1>
        <PairingPage client={client} onPaired={() => setPaired(true)} />
      </main>
    );
  }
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
