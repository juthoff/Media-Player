import "../ui/buttons.css";
import "./HomeScreenBanner.css";

import type { ReactElement } from "react";

import { HOME_SCREEN_HINT } from "../pairing/standalone";

/** Props for {@link HomeScreenBanner}. */
export interface HomeScreenBannerProps {
  /** Called once per press of Dismiss; the caller hides the banner and remembers it. */
  onDismiss: () => void;
}

/**
 * The Add to Home Screen hint as a dismissible banner below the top bar
 * (#1298): the pairing card's text, so the paired app says the same thing,
 * and a Dismiss button. `App` decides whether it shows and keeps the
 * dismissal; the banner holds no state and stores nothing.
 *
 * A `complementary` landmark named "Add to Home Screen", not a live region:
 * it is advice present from the first render, not news to announce.
 *
 * @param props - What to call on Dismiss.
 * @returns The banner.
 *
 * @example
 * ```tsx
 * {showHint && <HomeScreenBanner onDismiss={dismissHint} />}
 * ```
 */
export function HomeScreenBanner({
  onDismiss,
}: HomeScreenBannerProps): ReactElement {
  return (
    <aside className="home-screen-banner" aria-label="Add to Home Screen">
      <p className="home-screen-banner__text">{HOME_SCREEN_HINT}</p>
      <button
        type="button"
        className="button button--secondary"
        onClick={onDismiss}
      >
        Dismiss
      </button>
    </aside>
  );
}
