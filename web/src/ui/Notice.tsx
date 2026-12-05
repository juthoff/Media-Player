import "./buttons.css";
import "./Notice.css";

import type { ReactElement, ReactNode } from "react";

/** Props for {@link Notice}. */
export interface NoticeProps {
  /** `info` for a state to explain, such as an empty library; `error` for a failure. */
  tone: "info" | "error";
  /** The one-line headline. */
  title: string;
  /** What to do about it, as paragraphs. */
  children?: ReactNode;
  /** The one action that fixes it, such as Try again. */
  action?: { label: string; onClick: () => void } | undefined;
}

/**
 * A themed panel for a page that has nothing to show (#1311): an empty
 * library, or a load that failed. A centred icon, a headline, an explanation
 * and at most one action (the accent button).
 *
 * Accessibility: an error is an `alert`, so it is announced when it appears;
 * an info notice is plain text. The icon is decorative.
 *
 * @param props - The tone, the headline, the explanation and the action.
 * @returns The notice.
 *
 * @example
 * ```tsx
 * <Notice tone="error" title="The library could not be loaded." action={{ label: "Try again", onClick: retry }} />
 * ```
 */
export function Notice({
  tone,
  title,
  children,
  action,
}: NoticeProps): ReactElement {
  return (
    <div
      className={`notice notice--${tone}`}
      role={tone === "error" ? "alert" : undefined}
    >
      <span className="notice__icon" aria-hidden="true">
        {tone === "error" ? "!" : "i"}
      </span>
      <p className="notice__title">{title}</p>
      {children !== undefined && <div className="notice__body">{children}</div>}
      {action !== undefined && (
        <button
          type="button"
          className="button button--primary"
          onClick={action.onClick}
        >
          {action.label}
        </button>
      )}
    </div>
  );
}
