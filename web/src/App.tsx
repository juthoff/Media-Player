import type { ReactElement } from "react";

/**
 * The application shell: the top-level component `main.tsx` mounts.
 *
 * It holds nothing but the heading until the library and player pages land;
 * nothing here calls the API yet.
 *
 * @example
 * ```tsx
 * <StrictMode>
 *   <App />
 * </StrictMode>
 * ```
 */
export function App(): ReactElement {
  return (
    <main>
      <h1>Media Player</h1>
    </main>
  );
}
