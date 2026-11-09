import type { ReactElement } from "react";

/**
 * Props for {@link Player}.
 */
export interface PlayerProps {
  /** The item's display title. Derived from a filename, so untrusted: rendered as text only. */
  title: string;
  /**
   * The signed stream URL from `createStreamUrl`, e.g. `/stream/<token>`.
   * It is a short-lived credential: it goes into the `<video>` `src` and
   * nowhere else — never logged, never persisted.
   */
  streamUrl: string;
}

/**
 * Plays one library item with the browser's own `<video>` element.
 *
 * The server never transcodes (ADR 0005), so the client hands the signed URL
 * to the element and lets the browser issue its own range requests. Obtaining
 * the URL (`createStreamUrl` through the generated client) is the caller's
 * job; this component makes no network call of its own today. The subtitle
 * and audio-language menus (#610) belong here, not in a caller: track
 * selection is the player's alone, since the stream URL is the same for every
 * track (ADR 0019).
 *
 * Accessibility: playback uses the browser's native `controls`, so keyboard
 * and screen-reader operation are the browser's own; the title is an `<h2>`,
 * so the page that hosts the player owns the `<h1>`.
 *
 * @example
 * ```tsx
 * <Player title="Night of the Living Dead" streamUrl={stream.url} />
 * ```
 */
export function Player({ title, streamUrl }: PlayerProps): ReactElement {
  return (
    <section>
      <h2>{title}</h2>
      {/* playsInline keeps iOS Safari from forcing fullscreen on play;
          preload="metadata" fetches duration and dimensions, not the film. */}
      <video src={streamUrl} controls playsInline preload="metadata" />
    </section>
  );
}
