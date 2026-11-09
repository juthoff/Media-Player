/**
 * Settings applied to every story in the workshop.
 *
 * Kept free of decorators on purpose: `composeStories` in the `*.stories.test.tsx`
 * files does not load this file, so a decorator added here would make the
 * workshop and the tests render different trees. Add one only together with a
 * Vitest setup file that calls `setProjectAnnotations` with this preview.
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
      // "todo" reports violations in the a11y panel without failing the story;
      // nothing runs stories as tests yet (addon-vitest is a follow-up).
      test: "todo",
    },
  },
};

export default preview;
