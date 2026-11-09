/**
 * Tests for `App`, the root component of the web client.
 *
 * Scenarios and the attributes each one checks:
 * 1. It renders without throwing and names the application: the text of the
 *    level-1 heading.
 */
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { App } from "./App";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("App", () => {
  it("renders a level-1 heading reading Media Player", () => {
    // Asserts: the level-1 heading's textContent.
    render(<App />);

    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading.textContent).toBe("Media Player");
  });
});
