import "./TitleGrid.css";

import type { ReactElement } from "react";

import { TitleCard } from "../ui/TitleCard";
import type { TitleRowItem } from "../ui/TitleRow";

/** Props for {@link TitleGrid}. */
export interface TitleGridProps {
  /** The list's accessible name, such as `Movies` or `Results`. */
  label: string;
  /** The cards, in order; each `key` is unique within the grid. */
  items: readonly TitleRowItem[];
}

/**
 * Cards laid out in rows that wrap (#1307): as many 16:9 cards across as the
 * viewport fits, at least two. Unlike a `TitleRow`, every card is its own tab
 * stop, in reading order, since the grid is the page.
 *
 * Accessibility: a list named by `label`, one item per card.
 *
 * @param props - The list's name and its cards.
 * @returns The grid.
 *
 * @example
 * ```tsx
 * <TitleGrid label="Movies" items={titles.map((t) => titleCardItem(t, imageUrl))} />
 * ```
 */
export function TitleGrid({ label, items }: TitleGridProps): ReactElement {
  return (
    <ul className="title-grid" aria-label={label}>
      {items.map(({ key, ...card }) => (
        <li key={key} className="title-grid__item">
          <TitleCard {...card} />
        </li>
      ))}
    </ul>
  );
}
