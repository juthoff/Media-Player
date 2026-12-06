import { type ReactElement, useState } from "react";

/** Props for {@link FrameImage}. */
export interface FrameImageProps {
  /** The frame's URL from `ApiClient.imageUrl`; without it, the placeholder is drawn. */
  src: string | undefined;
  /** The image's class; once loaded it also gets `<className>--loaded`, which the caller's CSS fades in. */
  className: string;
  /** The placeholder's class, drawn when there is no URL or the image fails. */
  placeholderClassName: string;
  /** Text the placeholder shows, such as a title's initials; none by default. */
  placeholderText?: string | undefined;
  /** Whether the image waits until it nears the viewport: true in rows and lists, false for a hero. */
  lazy?: boolean | undefined;
}

/**
 * A video frame that fades in once loaded and falls back to a placeholder
 * when there is none or it fails (#1338). The one place a card, the
 * billboard, the detail's backdrop and an episode keep the URL that failed
 * and the URL that loaded: URLs, not flags, so a frame handed a new URL tries
 * it and fades it in afresh.
 *
 * Both the image and the placeholder are decorative (`alt=""`,
 * `aria-hidden`): the title next to them names what they show. The
 * placeholder is a `span`, so the frame fits inside a link.
 *
 * @param props - The URL, the classes and whether to load lazily.
 * @returns The image or the placeholder.
 *
 * @example
 * ```tsx
 * <FrameImage
 *   src={frameUrl(summary.imageId, imageUrl)}
 *   className="billboard__image"
 *   placeholderClassName="billboard__placeholder"
 * />
 * ```
 */
export function FrameImage({
  src,
  className,
  placeholderClassName,
  placeholderText,
  lazy = false,
}: FrameImageProps): ReactElement {
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const [loadedUrl, setLoadedUrl] = useState<string | null>(null);

  if (src === undefined || src === failedUrl) {
    return (
      <span className={placeholderClassName} aria-hidden="true">
        {placeholderText}
      </span>
    );
  }
  return (
    <img
      className={
        src === loadedUrl ? `${className} ${className}--loaded` : className
      }
      src={src}
      alt=""
      loading={lazy ? "lazy" : undefined}
      decoding="async"
      onLoad={() => setLoadedUrl(src)}
      onError={() => setFailedUrl(src)}
    />
  );
}
