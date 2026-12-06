import "./authScreen.css";

import type { ReactElement, ReactNode } from "react";

/** Props for {@link AuthPage}. */
export interface AuthPageProps {
  /** The card the page holds: the pairing or the admin screen. */
  children: ReactNode;
  /**
   * Draws a `div` and a paragraph in place of `main` and an `h1`, for a
   * story: the workshop page is no app page, so a story adds no landmark and
   * no heading of its own.
   */
  bare?: boolean | undefined;
}

/**
 * The page the pairing and admin cards sit on (#1312, #1340): the app's name
 * over a faint accent glow, the card centred below it. The one place the
 * brand is drawn, for `App` and the workshop's stories alike. Styling is
 * `authScreen.css`.
 *
 * Accessibility: in the app the page is the `main` landmark and the name its
 * level-1 heading; each card brings its own level-2 heading.
 *
 * @param props - The card, and whether to draw the page bare.
 * @returns The page.
 *
 * @example
 * ```tsx
 * <AuthPage>
 *   <PairingPage client={client} onPaired={() => setPaired(true)} />
 * </AuthPage>
 * ```
 */
export function AuthPage({
  children,
  bare = false,
}: AuthPageProps): ReactElement {
  if (bare) {
    return (
      <div className="auth-page">
        <p className="auth-page__brand">Media Player</p>
        {children}
      </div>
    );
  }
  return (
    <main className="auth-page">
      <h1 className="auth-page__brand">Media Player</h1>
      {children}
    </main>
  );
}
