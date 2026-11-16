/**
 * Build and test configuration for the web client.
 *
 * One file serves both tools: `vite build` reads the top level and Vitest
 * reads the `test` block. The output lands in `web/dist`, which the Makefile
 * later copies next to the server's `go:embed` directive (see README.md).
 *
 * @example
 * ```sh
 * npm -w web run build   # vite build  -> web/dist
 * npm -w web run test    # vitest run  under jsdom
 * ```
 */
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

/**
 * The web workspace's single config: the React plugin for the build and the
 * test environment for Vitest. The root `vitest.config.mts` defers to this
 * file, so jsdom is chosen here and nowhere else.
 */
export default defineConfig({
  // Relative asset URLs (`./assets/…`), so the bundle loads under whatever
  // prefix serves the page, Home Assistant Ingress's included (ADR 0032).
  base: "./",
  plugins: [react()],
  test: {
    // Components render into a DOM; jsdom provides one without a browser.
    // It does not implement media playback, so tests assert on the markup a
    // <video> is given, never on it playing.
    environment: "jsdom",
  },
});
