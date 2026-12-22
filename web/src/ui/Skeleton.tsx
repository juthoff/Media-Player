import "./Skeleton.css";

import type { ReactElement } from "react";

import type { CardShape } from "./TitleCard";

/** How many placeholder cards a {@link RowSkeleton} draws: a screenful and a bit. */
const ROW_CARDS = 6;

/** How many placeholder cards a {@link GridSkeleton} draws. */
const GRID_CARDS = 12;

/** Props for {@link RowSkeleton}. */
export interface RowSkeletonProps {
  /** The shape of the cards the row will hold; landscape unless said otherwise. */
  shape?: CardShape | undefined;
}

/** Props for {@link GridSkeleton}. */
export interface GridSkeletonProps {
  /** The shape of the cards the grid will hold; landscape unless said otherwise. */
  shape?: CardShape | undefined;
}

/** How many placeholder episodes a {@link DetailSkeleton} draws. */
const DETAIL_EPISODES = 4;

/**
 * A list of `count` keys, for drawing that many identical blocks.
 *
 * @param count - How many.
 * @returns `[0, 1, …, count - 1]`.
 */
function keys(count: number): number[] {
  return Array.from({ length: Math.max(0, count) }, (_, index) => index);
}

/**
 * The billboard's shape while the library loads (#1311): a backdrop, a title
 * bar, three description lines and two button shapes.
 *
 * Every skeleton is decorative: hidden from assistive technology, holding no
 * text and nothing focusable. The page beside it announces the loading in a
 * `status`. The shimmer stops under `prefers-reduced-motion` (`Skeleton.css`).
 *
 * @returns The skeleton.
 *
 * @example
 * ```tsx
 * {state.status === "loading" && <BillboardSkeleton />}
 * ```
 */
export function BillboardSkeleton(): ReactElement {
  return (
    <div className="skeleton skeleton--billboard" aria-hidden="true">
      <div className="skeleton__billboard-text">
        <div className="skeleton__block skeleton__title" />
        <div className="skeleton__block skeleton__line" />
        <div className="skeleton__block skeleton__line" />
        <div className="skeleton__block skeleton__line skeleton__line--short" />
        <div className="skeleton__buttons">
          <div className="skeleton__block skeleton__button" />
          <div className="skeleton__block skeleton__button" />
        </div>
      </div>
    </div>
  );
}

/**
 * A row's shape while the library loads (#1311): a heading bar and a line of
 * six card shapes, laid out like `TitleRow`: 16:9 ones, or 2:3 ones, about a
 * third more of them across, where the row's cards will be portrait covers
 * (ADR 0047, #117).
 *
 * @param props - The shape of the cards the row will hold; landscape unless
 *   said otherwise.
 * @returns The skeleton.
 *
 * @example
 * ```tsx
 * <RowSkeleton />
 * <RowSkeleton shape="portrait" />
 * ```
 */
export function RowSkeleton({
  shape = "landscape",
}: RowSkeletonProps): ReactElement {
  return (
    <div
      className={
        shape === "portrait"
          ? "skeleton skeleton--row skeleton--portrait"
          : "skeleton skeleton--row"
      }
      aria-hidden="true"
    >
      <div className="skeleton__block skeleton__heading" />
      <div className="skeleton__row-track">
        {keys(ROW_CARDS).map((key) => (
          <div key={key} className="skeleton__block skeleton__card" />
        ))}
      </div>
    </div>
  );
}

/**
 * A browse grid's shape while the library loads (#1311): twelve card shapes
 * in the grid's own columns, portrait ones where the grid's cards will be
 * (ADR 0046).
 *
 * @param props - The shape of the cards the grid will hold; landscape unless
 *   said otherwise.
 * @returns The skeleton.
 *
 * @example
 * ```tsx
 * <GridSkeleton />
 * <GridSkeleton shape="portrait" />
 * ```
 */
export function GridSkeleton({
  shape = "landscape",
}: GridSkeletonProps): ReactElement {
  return (
    <div
      className={
        shape === "portrait"
          ? "skeleton skeleton--grid skeleton--portrait"
          : "skeleton skeleton--grid"
      }
      aria-hidden="true"
    >
      {keys(GRID_CARDS).map((key) => (
        <div key={key} className="skeleton__block skeleton__card" />
      ))}
    </div>
  );
}

/**
 * A title detail's shape while it loads (#1311): a backdrop, a title bar,
 * description lines and a short episode list.
 *
 * @returns The skeleton.
 *
 * @example
 * ```tsx
 * {detail === null && <DetailSkeleton />}
 * ```
 */
export function DetailSkeleton(): ReactElement {
  return (
    <div className="skeleton skeleton--detail" aria-hidden="true">
      <div className="skeleton__block skeleton__backdrop" />
      <div className="skeleton__detail-body">
        <div className="skeleton__block skeleton__title" />
        <div className="skeleton__block skeleton__line" />
        <div className="skeleton__block skeleton__line" />
        <div className="skeleton__block skeleton__line skeleton__line--short" />
        {keys(DETAIL_EPISODES).map((key) => (
          <div key={key} className="skeleton__block skeleton__episode" />
        ))}
      </div>
    </div>
  );
}
