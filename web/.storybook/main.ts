/**
 * Storybook's build configuration for the web workspace: where the stories
 * are, which framework renders them, and which addons the workshop loads.
 *
 * The Vite builder reads `web/vite.config.ts` on its own, so the workshop is
 * built by the same Vite 8 and React plugin as the app; nothing here repeats
 * that config. See README.md beside this file.
 *
 * @example
 * ```sh
 * npm -w web run storybook         # dev server on 127.0.0.1:6006
 * npm -w web run build-storybook   # static build into web/storybook-static
 * ```
 */
import { defineMain } from "@storybook/react-vite/node";

/**
 * The workshop's main config. Stories sit beside their components as
 * `*.stories.tsx`, so the glob covers all of `src/`.
 */
export default defineMain({
  framework: "@storybook/react-vite",
  stories: ["../src/**/*.stories.tsx"],
  // addon-vitest runs every story as a browser test (#647; see
  // vitest.storybook.config.ts and `make test-stories`).
  addons: ["@storybook/addon-a11y", "@storybook/addon-vitest"],
  core: {
    // Storybook otherwise reports usage to its maintainers on every run; a
    // self-hosted, LAN-only project sends nothing off the machine.
    disableTelemetry: true,
  },
});
