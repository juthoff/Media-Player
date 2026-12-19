import "./TitleRow.css";

import {
  type KeyboardEvent,
  type ReactElement,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import { ChevronLeftIcon, ChevronRightIcon } from "./icons";
import { IsolatedText } from "./IsolatedText";
import { TitleCard, type TitleCardProps } from "./TitleCard";

/** One card in a {@link TitleRow}: the card's props and a stable React key. */
export interface TitleRowItem extends Omit<
  TitleCardProps,
  "tabIndex" | "edge"
> {
  /** Unique within the row, such as `movie/42`. */
  key: string;
}

/**
 * Whether a list's cards are all portrait (ADR 0046), which is when a row or
 * a grid lays them out as portrait cards: more across, each narrower. A list
 * with one landscape card, or none at all, is laid out as it always was.
 *
 * @param items - The list's cards.
 * @returns True when there is a card and every card is portrait.
 *
 * @example
 * ```ts
 * allPortrait([{ ...card, shape: "portrait" }]); // true
 * allPortrait([]); // false
 * ```
 */
export function allPortrait(items: readonly TitleRowItem[]): boolean {
  return items.length > 0 && items.every((item) => item.shape === "portrait");
}

/** Props for {@link TitleRow}. */
export interface TitleRowProps {
  /** The row's heading, such as `Continue watching` or a genre; untrusted when a genre. */
  heading: string;
  /** The cards, in the order shown. */
  items: readonly TitleRowItem[];
}

/** Which way the track can still scroll; each true shows that paging arrow. */
interface Overflow {
  /** Content is hidden before the start. */
  back: boolean;
  /** Content is hidden past the end. */
  forward: boolean;
}

/** Slack, in pixels, for subpixel scroll positions at either end. */
const EDGE_SLACK = 1;

/**
 * Reads which ways a track overflows. Every value is re-read, never cached,
 * because a resize changes the widths and a scroll the position.
 *
 * @param track - The scrolling list.
 * @returns Which arrows to show.
 */
function measure(track: HTMLElement): Overflow {
  const max = track.scrollWidth - track.clientWidth;
  return {
    back: max > EDGE_SLACK && track.scrollLeft > EDGE_SLACK,
    forward: max > EDGE_SLACK && track.scrollLeft < max - EDGE_SLACK,
  };
}

/**
 * Whether the viewer asked for less motion. A browser without `matchMedia`
 * (jsdom) counts as not asking.
 *
 * @returns True under `prefers-reduced-motion: reduce`.
 */
function prefersReducedMotion(): boolean {
  return (
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

/**
 * A heading and one sideways-scrolling line of {@link TitleCard}s (ADR 0036),
 * built to work by pointer, touch and keyboard alike.
 *
 * - Pointer: paging arrows at each edge, shown while the row is hovered and
 *   only where there is more to see, scroll by one visible page.
 * - Touch: native horizontal scrolling with scroll snap (`TitleRow.css`).
 * - Keyboard: the row is one tab stop (roving tabindex); ← and → move between
 *   cards, Home and End jump to the ends, and the focused card is scrolled
 *   into view.
 *
 * The first and last cards grow inward when expanded, so the row's edges do
 * not clip them. A row with no items renders nothing.
 *
 * Accessibility: a `<section>` named by its `<h2>`, holding a list. The
 * arrows are pointer conveniences, out of the tab order, since the arrow
 * keys do the same for a keyboard.
 *
 * @example
 * ```tsx
 * <TitleRow heading="Film noir" items={movies.map(toRowItem)} />
 * ```
 */
export function TitleRow({
  heading,
  items,
}: TitleRowProps): ReactElement | null {
  const headingId = useId();
  const track = useRef<HTMLUListElement>(null);
  const [active, setActive] = useState(0);
  const [overflow, setOverflow] = useState<Overflow>({
    back: false,
    forward: false,
  });
  // A shorter list (a new library) must not leave the tab stop past its end.
  const current = Math.min(active, Math.max(0, items.length - 1));

  /** Re-reads the track and stores which arrows apply, re-rendering only on a change. */
  const remeasure = useCallback((): void => {
    const element = track.current;
    if (element === null) {
      return;
    }
    const next = measure(element);
    setOverflow((previous) =>
      previous.back === next.back && previous.forward === next.forward
        ? previous
        : next,
    );
  }, []);

  // Measured before paint, so the arrows never flash in or out on mount.
  useLayoutEffect(remeasure, [remeasure, items]);

  // A resize changes what fits; jsdom has no ResizeObserver, a browser does.
  useEffect(() => {
    const element = track.current;
    if (element === null || typeof ResizeObserver === "undefined") {
      return undefined;
    }
    const observer = new ResizeObserver(remeasure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [remeasure, items.length]);

  /**
   * Scrolls the track by one visible page.
   *
   * @param direction - -1 back, 1 forward.
   */
  function page(direction: -1 | 1): void {
    const element = track.current;
    if (element === null) {
      return;
    }
    element.scrollBy({
      left: direction * element.clientWidth,
      behavior: prefersReducedMotion() ? "auto" : "smooth",
    });
  }

  /**
   * Finds which card an element sits in.
   *
   * @param element - An element inside the track.
   * @returns The card's position in the row, or -1 when it is in none.
   */
  function cardIndex(element: Element): number {
    const item = element.closest(".title-row__item");
    return item === null || track.current === null
      ? -1
      : Array.prototype.indexOf.call(track.current.children, item);
  }

  /**
   * Moves focus to card `index` and makes it the row's tab stop.
   *
   * @param index - The card to focus, already clamped to the row.
   */
  function focusCard(index: number): void {
    setActive(index);
    // TitleCard's own link, the one tab stop each card has.
    const link =
      track.current?.querySelectorAll<HTMLAnchorElement>(".title-card__frame")[
        index
      ];
    if (link !== undefined) {
      link.focus();
      link.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  }

  /**
   * Moves between cards with ←, →, Home and End.
   *
   * @param event - A keydown inside the track.
   */
  function handleKeyDown(event: KeyboardEvent<HTMLUListElement>): void {
    // Alt+← and Cmd+← are the browser's history shortcuts; leave them alone.
    if (event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }
    const last = items.length - 1;
    // The card the key was pressed on, read from the DOM rather than from
    // state, which a focus moved by script may not have updated yet.
    const from = event.target instanceof Element ? cardIndex(event.target) : -1;
    const at = from === -1 ? current : from;
    const target: Record<string, number> = {
      ArrowLeft: Math.max(0, at - 1),
      ArrowRight: Math.min(last, at + 1),
      Home: 0,
      End: last,
    };
    const index = target[event.key];
    if (index === undefined) {
      return;
    }
    event.preventDefault();
    focusCard(index);
  }

  if (items.length === 0) {
    return null;
  }

  return (
    <section
      className={
        allPortrait(items) ? "title-row title-row--portrait" : "title-row"
      }
      aria-labelledby={headingId}
    >
      <h2 id={headingId} className="title-row__heading">
        {/* A genre heading is server text, so every heading is an isolate. */}
        <IsolatedText text={heading} />
      </h2>
      <div className="title-row__viewport">
        {overflow.back && (
          <button
            type="button"
            className="title-row__arrow title-row__arrow--back"
            tabIndex={-1}
            aria-label={`Scroll ${heading} back`}
            onClick={() => page(-1)}
          >
            <ChevronLeftIcon />
          </button>
        )}
        <ul
          ref={track}
          className="title-row__track"
          onScroll={remeasure}
          onKeyDown={handleKeyDown}
        >
          {items.map(({ key, ...card }, index) => (
            <li
              key={key}
              className="title-row__item"
              // Focus by click or Tab makes that card the row's tab stop.
              onFocus={() => setActive(index)}
            >
              <TitleCard
                {...card}
                tabIndex={index === current ? 0 : -1}
                edge={
                  index === 0
                    ? "start"
                    : index === items.length - 1
                      ? "end"
                      : undefined
                }
              />
            </li>
          ))}
        </ul>
        {overflow.forward && (
          <button
            type="button"
            className="title-row__arrow title-row__arrow--forward"
            tabIndex={-1}
            aria-label={`Scroll ${heading} forward`}
            onClick={() => page(1)}
          >
            <ChevronRightIcon />
          </button>
        )}
      </div>
    </section>
  );
}
