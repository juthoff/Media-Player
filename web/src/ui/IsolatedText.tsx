import type { CSSProperties, ReactElement } from "react";

/**
 * The box an untrusted string is drawn in. `unicode-bidi: isolate` (which
 * `<bdi>` implies, restated for browsers that do not) keeps the string's own
 * direction from reordering the text around it. `inline-block`, `max-width`,
 * `overflow: hidden` and `contain: paint` keep its glyphs inside its own box,
 * so a stack of combining marks cannot draw over the neighbouring labels.
 * `verticalAlign: "bottom"`, because an inline-block whose overflow is hidden
 * takes its baseline from its bottom margin edge and would otherwise sit
 * higher than the text beside it.
 */
const ISOLATE_STYLE: CSSProperties = {
  unicodeBidi: "isolate",
  display: "inline-block",
  maxWidth: "100%",
  overflow: "hidden",
  contain: "paint",
  verticalAlign: "bottom",
};

/** What {@link IsolatedText} renders. */
export interface IsolatedTextProps {
  /** The untrusted string, rendered as text: markup in it is shown, never parsed. */
  text: string;
}

/**
 * Renders a string the server took from outside (a device's name, a scanned
 * file's path or reason) so that it cannot rearrange or paint over the UI
 * around it (#370).
 *
 * The server strips explicit bidi controls from a device name, but it cannot
 * strip the Hebrew or Arabic letters a real name may hold, and those reorder
 * neighbouring neutrals and digits (a pairing code beside the name, say) under
 * the Unicode Bidi Algorithm. A `<bdi dir="auto">` takes its direction from
 * the string's first strong character and isolates it, so the surrounding
 * text keeps its own order. The text goes in as a React child, never as HTML.
 * The style is a React `style` prop, which the client's CSP admits because it
 * is applied through the CSSOM.
 *
 * Every component that shows `Device.name`, a scan report's
 * `UnmatchedFile.path` or `reason`, or a title's name or genre (on a card, a
 * row heading or the billboard) must render it through this one. The one
 * exception is an `<option>`, which holds plain text only: one that shows a
 * genre alone needs nothing, and one that sets server text beside a number
 * (a season's title) wraps it in U+2068 and U+2069, the text form of this
 * isolate.
 *
 * @example
 * ```tsx
 * <p>
 *   Approve <IsolatedText text={device.name} /> with code {userCode}?
 * </p>
 * ```
 */
export function IsolatedText({ text }: IsolatedTextProps): ReactElement {
  return (
    <bdi dir="auto" style={ISOLATE_STYLE}>
      {text}
    </bdi>
  );
}
