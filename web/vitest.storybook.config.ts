/**
 * Vitest configuration that runs every Storybook story as a test in a real
 * browser (#647), with the a11y addon failing a story on any violation
 * (`a11y.test: "error"` in `.storybook/preview.ts`).
 *
 * Kept apart from `vite.config.ts`, like `vitest.e2e.config.ts`, so
 * `npm -w web run test`, `make test` and every root-level Vitest run (an
 * editor, a pre-stop check: the root `vitest.config.mts` loads
 * `vite.config.ts`) stay browser-free. It needs Playwright's Chromium on the
 * host; `.storybook/README.md` says how to install it.
 *
 * @example
 * ```sh
 * make test-stories                    # what CI's stories job runs
 * npm -w web run test:stories          # the same, from the workspace
 * ```
 */
import { storybookTest } from "@storybook/addon-vitest/vitest-plugin";
import { playwright } from "@vitest/browser-playwright";
import { defineConfig } from "vitest/config";

/**
 * The `storybook` project: the Storybook plugin turns each story into a test
 * (render, play function, a11y check) and applies `.storybook/preview.ts`
 * itself, so no setup file is needed. It also merges the Vite config of the
 * `@storybook/react-vite` framework, React plugin included, so none is added
 * here. Headless Chromium through Playwright, the `playwright` package #902
 * already pins.
 */
export default defineConfig({
  plugins: [storybookTest()],
  test: {
    name: "storybook",
    browser: {
      enabled: true,
      headless: true,
      provider: playwright(),
      instances: [{ browser: "chromium" }],
    },
  },
});
