/**
 * Browser entry point: mounts {@link App} into `#root` from `index.html`.
 *
 * StrictMode double-invokes effects in development so a missing cleanup —
 * a Blob URL left unrevoked, a listener left attached — shows up early.
 *
 * The theme is imported here, once, so Vite bundles it into `assets/` and the
 * page links it from 'self' before any screen renders (#1301).
 */
import "./ui/theme.css";

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";

/** The mount point declared in index.html; its absence is a build error, not a runtime state. */
const root = document.getElementById("root");
if (root === null) {
  throw new Error("index.html has no #root element");
}

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
