/**
 * The directory the page was served from, as a prefix for every root-relative
 * path the client sends (ADR 0032).
 *
 * Behind Home Assistant Ingress the page lives at `/api/hassio_ingress/<token>/`
 * and the proxy strips that prefix before the server sees a request, so the
 * server's own paths (`/api/v1/…`, `/stream/…`) are right only once this prefix
 * is put back in front of them. Read from the document's own location rather
 * than from a header such as `X-Ingress-Path`, which a client can forge
 * (ADR 0029). On the LAN port the page is served at `/`, so the prefix is empty.
 *
 * A run of leading slashes is collapsed to one first. The server never serves
 * the page at such a path, but a base beginning `//` would be a
 * protocol-relative URL, and every request the client prefixes with it, Bearer
 * token included, would go to whichever host the path named.
 *
 * @param pathname - `location.pathname` of the page.
 * @returns Everything up to the last `/`, without that slash: `""` for a page
 *   at the root. Never starts with `//`.
 *
 * @example
 * ```ts
 * documentBase("/api/hassio_ingress/abc/"); // "/api/hassio_ingress/abc"
 * documentBase("/index.html"); // ""
 * ```
 */
export function documentBase(pathname: string): string {
  const rooted = pathname.replace(/^\/+/, "/");
  // INVARIANT: internal/webui serves the page only at its directory (/ or /index.html, no SPA
  // fallback), so the directory is the prefix; a deep-path fallback would break this (ADR 0032).
  return rooted.slice(0, Math.max(rooted.lastIndexOf("/"), 0));
}
