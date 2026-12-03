/**
 * Storybook stories for {@link IsolatedText}, one per kind of untrusted string
 * it has to contain: a plain name, a right-to-left name beside a pairing code,
 * stacked combining marks, an end-of-ayah mark before digits, a right-to-left
 * path holding an escaped override token, and markup.
 *
 * Every special character is built with `String.fromCodePoint`, and the
 * escaped token from a separate backslash, so no source escape can turn into
 * the raw character it names. `IsolatedText.stories.test.tsx` renders each
 * story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> IsolatedText / RtlNameBesideCode
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { IsolatedText } from "./IsolatedText";

/** U+0350 COMBINING RIGHT ARROWHEAD ABOVE, one of the marks a name can stack. */
const COMBINING_MARK = String.fromCodePoint(0x0350);

/** U+06DD ARABIC END OF AYAH, which draws around the digits that follow it. */
const END_OF_AYAH = String.fromCodePoint(0x06dd);

/** A Hebrew device name ("living room") with a Latin model after it. */
const HEBREW_NAME = "סלון iPad";

/** A pairing code as the approval screen shows it beside the name. */
const PAIRING_CODE = "ABCD-1234";

/** Shared meta: every story renders {@link IsolatedText} with its own text. */
const meta = {
  title: "IsolatedText",
  component: IsolatedText,
  args: { text: "Living room iPad" },
} satisfies Meta<typeof IsolatedText>;

export default meta;

/** A story of {@link IsolatedText}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** An ordinary left-to-right device name. */
export const PlainName: Story = {};

/**
 * A Hebrew name followed by a pairing code in the same paragraph: the code
 * stays after the name, in its own order, instead of joining the name's run.
 */
export const RtlNameBesideCode: Story = {
  args: { text: HEBREW_NAME },
  render: (args) => (
    <p>
      <IsolatedText {...args} /> {PAIRING_CODE}
    </p>
  ),
};

/** Sixty stacked combining marks: clipped to the name's own box. */
export const StackedMarks: Story = {
  args: { text: "Zalgo" + COMBINING_MARK.repeat(60) },
};

/**
 * A name ending in an end-of-ayah mark followed by digits, then a pairing code
 * outside it: the mark encloses only the digits inside the isolate, never the
 * code beside it.
 */
export const TrailingMarkBeforeDigits: Story = {
  args: { text: "x" + END_OF_AYAH + "123" },
  render: (args) => (
    <p>
      <IsolatedText {...args} /> {PAIRING_CODE}
    </p>
  ),
};

/**
 * A right-to-left path holding the escaped form of U+202E that the server
 * writes for a lookalike file (#437): shown as the literal token.
 */
export const EscapedRtlPath: Story = {
  args: { text: "/media/סרטים/" + "\\" + "u{202E}evil.mkv" },
};

/** Markup in a name: shown as text, never parsed. */
export const MarkupAsText: Story = {
  args: { text: "<b>bold</b> iPad" },
};
