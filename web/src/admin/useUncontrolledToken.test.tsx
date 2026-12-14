/**
 * Tests for `useUncontrolledToken`, the hook that keeps an admin token in a
 * field's live `value` without ever putting it in the `value` attribute (#23,
 * #28).
 *
 * Scenarios and the attributes each one checks:
 * 1. A token is shown: the field's `value` property is the token, and the
 *    field has no `value` attribute.
 * 2. A new token from the state replaces what the field shows: `value`
 *    after a rerender, still with no `value` attribute.
 * 3. Null leaves the field alone: `value` keeps what was typed.
 * 4. A remounted field is synced again: after the field unmounts and mounts
 *    with the same token, its `value` is the token.
 * 5. The returned ref reaches the field, so it can be focused:
 *    `document.activeElement` after `ref.current.focus()`.
 */
import { cleanup, render, screen } from "@testing-library/react";
import { type ReactElement, useEffect } from "react";
import { afterEach, describe, expect, it } from "vitest";

import { useUncontrolledToken } from "./useUncontrolledToken";

/** Props for {@link Field}. */
interface FieldProps {
  /** The token to show, or null to leave the field alone. */
  token: string | null;
  /** Whether the field is mounted at all. */
  shown?: boolean;
  /** Whether to focus the field through the hook's ref once mounted. */
  focus?: boolean;
}

/**
 * A component that uses the hook the way the admin views do, focusing
 * through its ref as they do.
 *
 * @param props - See {@link FieldProps}.
 * @returns A labelled password field, or nothing when not shown.
 */
function Field({
  token,
  shown = true,
  focus = false,
}: FieldProps): ReactElement {
  const ref = useUncontrolledToken(token);
  useEffect(() => {
    if (focus) {
      ref.current?.focus();
    }
  }, [focus, ref]);
  return (
    <form>
      {shown && (
        <label>
          Admin token <input ref={ref} type="password" />
        </label>
      )}
    </form>
  );
}

/**
 * The field under test.
 *
 * @returns The `Admin token` input.
 */
function field(): HTMLInputElement {
  return screen.getByLabelText<HTMLInputElement>("Admin token");
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("useUncontrolledToken", () => {
  it("shows the token in the live value and never in the attribute", () => {
    // Asserts: value property, absence of the value attribute.
    render(<Field token="s3cret" />);

    expect(field().value).toBe("s3cret");
    expect(field().hasAttribute("value")).toBe(false);
  });

  it("replaces what the field shows when the token changes", () => {
    // Asserts: value property after a rerender, absence of the value attribute.
    const { rerender } = render(<Field token="first" />);

    rerender(<Field token="" />);

    expect(field().value).toBe("");
    expect(field().hasAttribute("value")).toBe(false);
  });

  it("leaves the field alone when the token is null", () => {
    // Asserts: value property keeps what was typed.
    const { rerender } = render(<Field token={null} />);
    field().value = "typed";

    rerender(<Field token={null} />);

    expect(field().value).toBe("typed");
  });

  it("syncs a field that mounts again", () => {
    // Asserts: value property of the remounted field.
    const { rerender } = render(<Field token="s3cret" />);
    rerender(<Field token="s3cret" shown={false} />);

    rerender(<Field token="s3cret" />);

    expect(field().value).toBe("s3cret");
  });

  it("returns a ref that reaches the field", () => {
    // Asserts: document.activeElement after focusing through the ref.
    render(<Field token="" focus />);

    expect(document.activeElement).toBe(field());
  });
});
