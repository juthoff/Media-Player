/**
 * Vitest configuration for the browser playback check (#902), kept apart from
 * `vite.config.ts` so `npm -w web run test` and `make test` never need Docker
 * or a browser.
 *
 * It runs only `e2e/**\/*.e2e.ts`, in Node: the test drives Google Chrome
 * through Playwright rather than rendering into jsdom. `tools/playback-check.sh`
 * starts the container it talks to; see `e2e/README.md`.
 *
 * @example
 * ```sh
 * make test-playback                 # the whole check, container included
 * npm -w web run test:playback       # only the browser half, against a running server
 * ```
 */
import { defineConfig } from "vitest/config";

/** The e2e project: Node environment, only the playback spec, generous timeouts. */
export default defineConfig({
  test: {
    environment: "node",
    // INVARIANT: specs end in .e2e.ts, never .test/.spec.ts, and this file is never named vitest.config.ts:
    // either would put the browser test into the default run (vite.config.ts) that make test uses.
    include: ["e2e/**/*.e2e.ts"],
    // The scan, pairing and the browser's first frames all happen inside one
    // test; two minutes is far above what a ten-second clip needs on a runner.
    testTimeout: 120_000,
    hookTimeout: 60_000,
  },
});
