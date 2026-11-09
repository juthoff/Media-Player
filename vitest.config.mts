/**
 * Root Vitest configuration: names the workspaces that carry tests.
 *
 * `npm -w web run test` runs inside `web/` and finds `web/vite.config.ts` on
 * its own. A runner started at the repository root — an editor's test panel,
 * `npx vitest run web/src/...`, a pre-stop check — would not, and would run
 * the component tests without jsdom ("document is not defined"). Listing
 * `web` as a project makes every root-level run load that workspace's own
 * config, so its environment is defined in exactly one place.
 *
 * @example
 * ```sh
 * npx vitest run web/src/player/Player.test.tsx   # from the repo root
 * ```
 */
import { defineConfig } from "vitest/config";

/**
 * Root-level Vitest config. It sets no test options itself; each listed
 * project loads its own config. A workspace that gains tests is added to
 * `projects`, or root-level runs will not see it.
 */
export default defineConfig({
  test: {
    projects: ["web"],
  },
});
