/**
 * The client's own line icons, drawn as inline SVG so nothing is fetched and
 * no icon font or set is borrowed (ADR 0036: no other service's icons). Each
 * icon is decorative: it is hidden from assistive technology, and the control
 * that holds it carries the accessible name.
 */
import type { ReactElement, ReactNode } from "react";

/** Props every icon takes. */
export interface IconProps {
  /** Extra class names, for sizing or colour in the parent's stylesheet. */
  className?: string;
}

/**
 * The shared `<svg>` frame: a 24-unit box drawn in the current text colour,
 * sized to the surrounding text unless the parent's stylesheet says otherwise.
 *
 * @param props - The icon's class and its paths.
 * @returns The decorative SVG.
 */
function Icon({
  className,
  children,
}: IconProps & { children: ReactNode }): ReactElement {
  return (
    <svg
      className={className === undefined ? "icon" : `icon ${className}`}
      viewBox="0 0 24 24"
      width="1em"
      height="1em"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {children}
    </svg>
  );
}

/**
 * A magnifying glass, for the search toggle.
 *
 * @example
 * ```tsx
 * <button aria-label="Search"><SearchIcon /></button>
 * ```
 */
export function SearchIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <circle cx="11" cy="11" r="6.5" />
      <path d="M16 16l4.5 4.5" />
    </Icon>
  );
}

/**
 * A solid right-pointing triangle, for Play.
 *
 * @example
 * ```tsx
 * <button><PlayIcon /> Play</button>
 * ```
 */
export function PlayIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M7 4.5v15l12-7.5z" fill="currentColor" />
    </Icon>
  );
}

/**
 * An "i" in a circle, for More info.
 *
 * @example
 * ```tsx
 * <button><InfoIcon /> More info</button>
 * ```
 */
export function InfoIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v6M12 7.5v.01" />
    </Icon>
  );
}

/**
 * A chevron pointing left, for a row's back arrow and the player's back link.
 *
 * @example
 * ```tsx
 * <button aria-label="Previous"><ChevronLeftIcon /></button>
 * ```
 */
export function ChevronLeftIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M15 5l-7 7 7 7" />
    </Icon>
  );
}

/**
 * A chevron pointing right, for a row's forward arrow.
 *
 * @example
 * ```tsx
 * <button aria-label="Next"><ChevronRightIcon /></button>
 * ```
 */
export function ChevronRightIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M9 5l7 7-7 7" />
    </Icon>
  );
}

/**
 * A cross, for closing a dialog or a panel.
 *
 * @example
 * ```tsx
 * <button aria-label="Close"><CloseIcon /></button>
 * ```
 */
export function CloseIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M6 6l12 12M18 6L6 18" />
    </Icon>
  );
}
