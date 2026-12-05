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

/**
 * Two bars, for the player's Pause.
 *
 * @example
 * ```tsx
 * <button aria-label="Pause"><PauseIcon /></button>
 * ```
 */
export function PauseIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M8 5v14M16 5v14" strokeWidth="3" />
    </Icon>
  );
}

/**
 * An arrow turning back with a short tick, for the player's Back 10 seconds.
 *
 * @example
 * ```tsx
 * <button aria-label="Back 10 seconds"><SkipBackIcon /></button>
 * ```
 */
export function SkipBackIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M4 12a8 8 0 1 0 2.5-5.8" />
      <path d="M4 4v4h4" />
      <path d="M11 9.5v5M14 9.5h2v5h-2z" strokeWidth="1.5" />
    </Icon>
  );
}

/**
 * A play triangle against a bar, for the player's Next episode.
 *
 * @example
 * ```tsx
 * <a href={next.href} aria-label="Next episode"><NextEpisodeIcon /></a>
 * ```
 */
export function NextEpisodeIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M6 5l10 7-10 7z" />
      <path d="M19 5v14" />
    </Icon>
  );
}

/**
 * An arrow turning forward with a short tick, for the player's Forward 10
 * seconds.
 *
 * @example
 * ```tsx
 * <button aria-label="Forward 10 seconds"><SkipForwardIcon /></button>
 * ```
 */
export function SkipForwardIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M20 12a8 8 0 1 1-2.5-5.8" />
      <path d="M20 4v4h-4" />
      <path d="M9 9.5v5M12 9.5h2v5h-2z" strokeWidth="1.5" />
    </Icon>
  );
}

/**
 * A speaker with sound waves, for Mute.
 *
 * @example
 * ```tsx
 * <button aria-label="Mute"><VolumeIcon /></button>
 * ```
 */
export function VolumeIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4z" />
      <path d="M15.5 9a4 4 0 0 1 0 6M18 6.5a7.5 7.5 0 0 1 0 11" />
    </Icon>
  );
}

/**
 * A speaker with a cross, for Unmute.
 *
 * @example
 * ```tsx
 * <button aria-label="Unmute"><MutedIcon /></button>
 * ```
 */
export function MutedIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4z" />
      <path d="M16 9.5l5 5M21 9.5l-5 5" />
    </Icon>
  );
}

/**
 * Four corners pointing out, for Full screen.
 *
 * @example
 * ```tsx
 * <button aria-label="Full screen"><FullscreenIcon /></button>
 * ```
 */
export function FullscreenIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5" />
    </Icon>
  );
}

/**
 * Four corners pointing in, for Exit full screen.
 *
 * @example
 * ```tsx
 * <button aria-label="Exit full screen"><ExitFullscreenIcon /></button>
 * ```
 */
export function ExitFullscreenIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M9 4v5H4M20 9h-5V4M15 20v-5h5M4 15h5v5" />
    </Icon>
  );
}

/**
 * A speech bubble with two lines, for the player's Audio & subtitles.
 *
 * @example
 * ```tsx
 * <button aria-label="Audio & subtitles"><SubtitlesIcon /></button>
 * ```
 */
export function SubtitlesIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M4 5h16v11H11l-4 3.5V16H4z" />
      <path d="M7.5 9.5h4M13.5 9.5h3M7.5 12.5h9" />
    </Icon>
  );
}

/**
 * An arrow pointing left, for the player's Back.
 *
 * @example
 * ```tsx
 * <a href="#/" aria-label="Back"><ArrowLeftIcon /></a>
 * ```
 */
export function ArrowLeftIcon(props: IconProps): ReactElement {
  return (
    <Icon {...props}>
      <path d="M20 12H5M11 5l-7 7 7 7" />
    </Icon>
  );
}
