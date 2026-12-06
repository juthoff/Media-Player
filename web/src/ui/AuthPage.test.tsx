/**
 * Tests for `AuthPage`, the page the pairing and admin cards sit on, which
 * draws the app's name once for `App` and the workshop alike (#1340).
 *
 * Scenarios and the attributes each one checks:
 * 1. In the app it is the page's landmark and level-1 heading: the root's
 *    tag and class, the brand's tag, class and text, and the children after
 *    the brand.
 * 2. Bare, for a story, it adds no landmark and no heading: the root's tag
 *    and class, the brand's tag, class and text, no `main` and no heading,
 *    and the children after the brand.
 *
 * Out of scope: the look (`authScreen.css`, checked in the workshop) and the
 * cards themselves (`pairing/`, `admin/`).
 */
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { AuthPage } from "./AuthPage";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("AuthPage", () => {
  it("is the page's main landmark with the app's name as its h1", () => {
    // Asserts: the root's tag and class; the brand's tag, class and text; the child after the brand.
    const { container } = render(
      <AuthPage>
        <p>card</p>
      </AuthPage>,
    );
    const root = container.firstElementChild;

    expect(root?.tagName).toBe("MAIN");
    expect(root?.className).toBe("auth-page");
    const brand = screen.getByRole("heading", { level: 1 });
    expect(brand.className).toBe("auth-page__brand");
    expect(brand.textContent).toBe("Media Player");
    expect(root?.firstElementChild).toBe(brand);
    expect(brand.nextElementSibling?.textContent).toBe("card");
  });

  it("adds no landmark and no heading when bare", () => {
    // Asserts: the root's tag and class; the brand's tag, class and text; no main or heading; the child after the brand.
    const { container } = render(
      <AuthPage bare>
        <p>card</p>
      </AuthPage>,
    );
    const root = container.firstElementChild;

    expect(root?.tagName).toBe("DIV");
    expect(root?.className).toBe("auth-page");
    const brand = root?.firstElementChild;
    expect(brand?.tagName).toBe("P");
    expect(brand?.className).toBe("auth-page__brand");
    expect(brand?.textContent).toBe("Media Player");
    expect(screen.queryByRole("main")).toBeNull();
    expect(screen.queryByRole("heading")).toBeNull();
    expect(brand?.nextElementSibling?.textContent).toBe("card");
  });
});
