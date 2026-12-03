/**
 * Settings applied to every story in the workshop.
 *
 * Kept free of decorators on purpose: `composeStories` in the jsdom
 * `*.stories.test.tsx` files does not load this file, so a decorator added
 * here would make the workshop and those tests render different trees. The
 * browser run (`make test-stories`) does load it: addon-vitest applies it
 * itself.
 *
 * @example
 * ```ts
 * // a story opting out of an a11y rule it legitimately breaks
 * export const Story: Story = { parameters: { a11y: { test: "off" } } };
 * ```
 */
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
