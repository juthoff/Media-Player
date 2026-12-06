/**
 * Tests for `LoadFailure` and `LoadingStatus`, the loading and failure states
 * home, the grids and the detail share (#1337).
 *
 * Scenarios and the attributes each one checks:
 * 1. The server's own 401 (code `unauthorized`) says the browser is not
 *    paired and offers nothing: the alert's text and no button.
 * 2. Any other failure names what failed and offers Try again: the alert's
 *    headline for `library` and `title`, the explanation, and one Try again
 *    button that calls `onRetry` once per click; for an `ApiError` other
 *    than 401 and for a plain `Error`.
 * 3. The loading status is a visually hidden status holding its text: its
 *    role, class and text.
 * 4. A 401 that is not the server's own (a proxy's, whose code is not
 *    `unauthorized`, #1331) is an ordinary failure: the alert's headline,
 *    the absence of the not-paired text, and one Try again button that calls
 *    `onRetry` once; for the codes `unknown` and `session_expired`.
 *
 * Out of scope: `Notice`'s own markup (`Notice.test.tsx`) and each page's
 * use of these, covered by the pages' tests.
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../api/client";
import { LoadFailure, LoadingStatus } from "./LoadFailure";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("LoadFailure", () => {
  it("says the browser is not paired after a 401 and offers nothing", () => {
    // Asserts: the alert's text; no button.
    render(
      <LoadFailure
        error={new ApiError(401, "unauthorized")}
        what="library"
        onRetry={() => undefined}
      />,
    );

    expect(screen.getByRole("alert").textContent).toContain(
      "This browser is not paired with the server yet.",
    );
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("names what failed and offers Try again for any other failure", () => {
    // Asserts: the headline per `what`, the explanation, and Try again calling onRetry once per click.
    for (const [error, what] of [
      [new ApiError(500, "internal"), "library"],
      [new Error("network down"), "title"],
    ] as const) {
      const onRetry = vi.fn();
      render(<LoadFailure error={error} what={what} onRetry={onRetry} />);

      const alert = screen.getByRole("alert");
      expect(alert.textContent).toContain(`The ${what} could not be loaded.`);
      expect(alert.textContent).toContain(
        "Check that the server is running, then try again.",
      );
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      expect(onRetry).toHaveBeenCalledTimes(1);

      cleanup();
    }
  });

  it.each(["unknown", "session_expired"])(
    "treats a 401 with code %j, not the server's own, as an ordinary failure",
    (code) => {
      // Asserts: the headline; no not-paired text; Try again calling onRetry once.
      const onRetry = vi.fn();
      render(
        <LoadFailure
          error={new ApiError(401, code)}
          what="library"
          onRetry={onRetry}
        />,
      );

      const alert = screen.getByRole("alert");
      expect(alert.textContent).toContain("The library could not be loaded.");
      expect(alert.textContent).not.toContain("not paired");
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      expect(onRetry).toHaveBeenCalledTimes(1);
    },
  );
});

describe("LoadingStatus", () => {
  it("is a visually hidden status holding its text", () => {
    // Asserts: the role, the class and the text.
    render(<LoadingStatus text="Loading the library…" />);

    const status = screen.getByRole("status");
    expect(status.className).toBe("visually-hidden");
    expect(status.textContent).toBe("Loading the library…");
  });
});
