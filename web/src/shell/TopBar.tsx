import "./TopBar.css";

import {
  type ChangeEvent,
  type KeyboardEvent,
  type ReactElement,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";

import { type PageRoute, routeHash } from "../route";
import { SearchIcon } from "../ui/icons";

/** How long typing must pause before the query is reported, in milliseconds. */
const SEARCH_DEBOUNCE_MS = 300;

/** The pages the bar links to, in ADR 0036's order. */
const LINKS = [
  { page: "home", label: "Home" },
  { page: "series", label: "Series" },
  { page: "movies", label: "Movies" },
] as const;

/** Props for {@link TopBar}. */
export interface TopBarProps {
  /** The page shown, whose link is marked current; null on a page the bar does not link to. */
  current: PageRoute["page"] | null;
  /** The search text the page shows; untrusted. Shown in the field on the search page. */
  query: string;
  /** False while the bar sits transparent over the hero; true once the page has scrolled. */
  solid: boolean;
  /** Receives the field's text once typing has paused for {@link SEARCH_DEBOUNCE_MS}. */
  onQueryChange: (query: string) => void;
  /**
   * Whether to link the approval page, `#/approve` (#5): true where the
   * server let this browser in by its Home Assistant identity, the only place
   * an approval from this page can succeed. False when omitted.
   */
  approveLink?: boolean;
}

/**
 * The fixed bar above every library page (ADR 0036): the app's name as text,
 * Home, Series and Movies, Approve a device when `approveLink` says so (#5),
 * and a search toggle that opens a field.
 *
 * It holds no route state: the caller says which page is current and what
 * was searched for, and turns a reported query into navigation. Only the
 * field's open state, its text while typing and the debounce timer are its
 * own; a pending report is dropped on unmount.
 *
 * Accessibility: a `<header>` holding a `<nav>` named "Primary"; the current
 * page's link carries `aria-current="page"`. The Search button says whether
 * the field is open with `aria-expanded`, moves focus into the field when it
 * opens it, and gets focus back when Escape closes an empty field.
 *
 * @example
 * ```tsx
 * <TopBar current="movies" query="" solid onQueryChange={(q) => navigate(q)} />
 * ```
 */
export function TopBar({
  current,
  query,
  solid,
  onQueryChange,
  approveLink = false,
}: TopBarProps): ReactElement {
  const onSearchPage = current === "search";
  const [expanded, setExpanded] = useState(false);
  const [text, setText] = useState(query);
  // The query and page the field last followed. Navigation to another query
  // replaces what the field shows; navigation to another page also closes a
  // field the toggle opened, as leaving search does.
  const [shown, setShown] = useState({ query, current });
  if (shown.query !== query || shown.current !== current) {
    setShown({ query, current });
    setText(query);
    if (shown.current !== current) {
      setExpanded(false);
    }
  }
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const field = useRef<HTMLInputElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const fieldId = useId();
  const open = onSearchPage || expanded;

  // Navigation (a new page or query) or unmounting drops a report still
  // pending, so a link clicked within the debounce is not undone by a search.
  useEffect(
    () => () => {
      if (timer.current !== null) {
        clearTimeout(timer.current);
        timer.current = null;
      }
    },
    [query, current],
  );

  // The field the toggle just opened mounts in this commit; focus it then.
  useEffect(() => {
    if (expanded) {
      field.current?.focus();
    }
  }, [expanded]);

  /** Opens the field; the effect above puts the caret in it. */
  function openField(): void {
    setExpanded(true);
  }

  /**
   * Shows what was typed and reports it once typing pauses.
   *
   * @param event - The field's change event.
   */
  function handleChange(event: ChangeEvent<HTMLInputElement>): void {
    const value = event.currentTarget.value;
    setText(value);
    if (timer.current !== null) {
      clearTimeout(timer.current);
    }
    timer.current = setTimeout(() => {
      timer.current = null;
      onQueryChange(value);
    }, SEARCH_DEBOUNCE_MS);
  }

  /**
   * Closes an empty field on Escape, off the search page, and hands focus back
   * to the toggle.
   *
   * @param event - The field's keydown event.
   */
  function handleKeyDown(event: KeyboardEvent<HTMLInputElement>): void {
    if (event.key === "Escape" && text === "" && !onSearchPage) {
      setExpanded(false);
      toggle.current?.focus();
    }
  }

  return (
    <header className={solid ? "topbar topbar--solid" : "topbar"}>
      <a className="topbar__brand" href={routeHash({ page: "home" })}>
        Media Player
      </a>
      <nav className="topbar__nav" aria-label="Primary">
        <ul className="topbar__links">
          {LINKS.map(({ page, label }) => (
            <li key={page}>
              <a
                className="topbar__link"
                href={routeHash({ page })}
                aria-current={current === page ? "page" : undefined}
              >
                {label}
              </a>
            </li>
          ))}
          {approveLink && (
            <li>
              <a className="topbar__link" href={routeHash({ page: "approve" })}>
                Approve a device
              </a>
            </li>
          )}
        </ul>
      </nav>
      <div
        className={
          open ? "topbar__search topbar__search--open" : "topbar__search"
        }
      >
        <button
          ref={toggle}
          type="button"
          className="topbar__search-toggle"
          aria-label="Search"
          aria-expanded={open}
          aria-controls={open ? fieldId : undefined}
          onClick={open ? () => field.current?.focus() : openField}
        >
          <SearchIcon />
        </button>
        {open && (
          <input
            ref={field}
            id={fieldId}
            type="search"
            className="topbar__search-field"
            aria-label="Search titles"
            placeholder="Titles"
            value={text}
            onChange={handleChange}
            onKeyDown={handleKeyDown}
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </div>
    </header>
  );
}
