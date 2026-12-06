import type { ReactElement } from "react";

import { isUnpaired } from "../api/client";
import { Notice } from "./Notice";

/** Props for {@link LoadFailure}. */
export interface LoadFailureProps {
  /** Why the load failed: an `ApiError`, or whatever the request threw. */
  error: unknown;
  /** What failed to load, as the headline names it: `library` or `title`. */
  what: string;
  /** Loads again; offered as Try again unless only pairing again can help. */
  onRetry: () => void;
}

/**
 * The notice a page shows when what it reads failed to load (#1337): after the
 * server's own 401 (code `unauthorized`), that the browser is not paired,
 * which only pairing again fixes, so nothing is offered; after anything else,
 * a proxy's 401 included (#1331), that the thing could not be
 * loaded, with Try again. The one place these texts are written, so home,
 * the grids and the detail say the same thing.
 *
 * Accessibility: both are error notices, so `Notice` makes them alerts.
 *
 * @param props - The error, what failed and how to try again.
 * @returns The notice.
 *
 * @example
 * ```tsx
 * <LoadFailure error={state.error} what="library" onRetry={retry} />
 * ```
 */
export function LoadFailure({
  error,
  what,
  onRetry,
}: LoadFailureProps): ReactElement {
  // Only the server's own 401 means unpaired; a proxy's 401 (#1331) leaves
  // the token in place, so it is an ordinary failure Try again can fix.
  if (isUnpaired(error)) {
    return (
      <Notice
        tone="error"
        title="This browser is not paired with the server yet."
      />
    );
  }
  return (
    <Notice
      tone="error"
      title={`The ${what} could not be loaded.`}
      action={{ label: "Try again", onClick: onRetry }}
    >
      <p>Check that the server is running, then try again.</p>
    </Notice>
  );
}
