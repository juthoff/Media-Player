import "./buttons.css";
import "./authScreen.css";

import type { ReactElement } from "react";

/** Props for {@link UnreachableCard}. */
export interface UnreachableCardProps {
  /** Asks the server again; called once per press of Try again. */
  onRetry: () => void;
}

/**
 * The card `App` shows on the `AuthPage` when it could not learn whether the
 * server accepts the Home Assistant identity (#1588): a restarting add-on, an
 * expired Ingress session or a network failure. It stands in for the pairing
 * screen, since pairing there would leave a device token on Home Assistant's
 * origin. Reloading is suggested because it renews an expired session, which
 * asking again cannot.
 *
 * Accessibility: what to do is an `alert`, so it is announced when the card
 * appears, again after a retry that failed.
 *
 * @param props - How to try again.
 * @returns The card.
 *
 * @example
 * ```tsx
 * <AuthPage>
 *   <UnreachableCard onRetry={probeAgain} />
 * </AuthPage>
 * ```
 */
export function UnreachableCard({
  onRetry,
}: UnreachableCardProps): ReactElement {
  return (
    <section className="auth-card" aria-labelledby="unreachable-heading">
      <h2 id="unreachable-heading">Could not reach the server</h2>
      <p className="auth-card__error" role="alert">
        Check that the server is running, then try again. If that does not help,
        reload the page.
      </p>
      <div className="auth-card__actions">
        <button
          type="button"
          className="button button--primary"
          onClick={onRetry}
        >
          Try again
        </button>
      </div>
    </section>
  );
}
