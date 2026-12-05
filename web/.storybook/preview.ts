/**
 * Settings applied to every story in the workshop.
 *
 * Kept free of decorators on purpose: `composeStories` in the jsdom
 * `*.stories.test.tsx` files does not load this file, so a decorator added
 * here would make the workshop and those tests render different trees. The
 * browser run (`make test-stories`) does load it: addon-vitest applies it
 * itself.
 *
 * The app's theme is imported as a stylesheet, not wrapped around stories
 * as a decorator: it changes how the tree looks, never what it holds, so
 * every story renders on the page the app ships (#1301) and the jsdom tests
 * still see the same tree. The browser run's a11y check therefore judges
 * colour contrast against the real theme.
 *
 * @example
 * ```ts
 * // a story opting out of an a11y rule it legitimately breaks
 * export const Story: Story = { parameters: { a11y: { test: "off" } } };
 * ```
 */
import "../src/ui/theme.css";

import type { Preview } from "@storybook/react-vite";

/** Workshop-wide parameters: the accessibility check. */
const preview: Preview = {
  parameters: {
    a11y: {
      // "error" fails a story on any axe violation when `make test-stories`
      // runs it in a browser (#647); the workshop's a11y panel shows the same
      // findings. A story that legitimately breaks a rule opts out by itself.
      test: "error",
    },
  },
};

export default preview;
