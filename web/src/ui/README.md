# Shared UI primitives

Small components several screens build on, with no data fetching and no state of their own, and the
theme every screen is drawn on. The first component is the one every screen that shows a string
from outside the app must use.

## What's in here

| Path | |
|---|---|
| `theme.css` | The client's one stylesheet (#1301): the design tokens on `:root`, `color-scheme: dark`, the page and control defaults, the accent focus ring and reduced motion. Imported by `../main.tsx` and by the workshop's `preview.ts`. |
| `theme.test.ts` | Every token declared, colours as `#rrggbb` and the accent pinned, the scheme, the body on the tokens, the focus ring, reduced motion, WCAG AA contrast for each pair the theme draws together, nothing loaded from elsewhere, the three places that load the sheet or announce the scheme, and `--row-visible` at each breakpoint. |
| `IsolatedText.tsx` | `IsolatedText({ text })`: renders an untrusted string as text inside `<bdi dir="auto">`, isolated and paint-clipped (#370). |
| `IsolatedText.test.tsx` | Markup shown literally, the `bdi` and its style, a pairing code staying outside a Hebrew name's isolate, stacked combining marks, an end-of-ayah mark before digits, an escaped override token in an RTL path, and the empty string. |
| `IsolatedText.stories.tsx` | One story per kind of string above. |
| `IsolatedText.stories.test.tsx` | Renders every story and checks each holds one isolate with the text its story is about. |
| `icons.tsx` | The client's own line icons as inline SVG — search, play, info, chevrons, close, and the player's pause, ten-second skips, volume and muted, full screen in and out, subtitles and back arrow — decorative and hidden from assistive technology; the control holding one carries the name. |
| `icons.test.tsx` | Every icon is one hidden, unfocusable `<svg>` drawn in the current colour, and takes an extra class. |
| `buttons.css` | The buttons every screen shares: `.button` with `--primary` (accent), `--secondary` (translucent) and `--quiet` (outlined), and `.round-button` for a card's icon actions. |
| `authScreen.css` | The pairing and admin screens (#1312): `.auth-page` (the app name over a faint accent glow, the card centred) and `.auth-card` (stacked fields, a large monospaced `__code`, the `__divider` "or", the `__waiting` dots, the indeterminate `__progress` bar (#45), the `__unmatched` disclosure with its scrolling list and muted `__unmatched-reason`, the accent-ruled `__unmatched-hint`, `__error`, the accent `__hint` (#1298), `__outcome`, `__meta` and `__actions`). |
| `AuthPage.tsx` | `AuthPage({ children, bare })` (#1340): the page the pairing and admin cards sit on, and the one place the app's name is drawn — `main` with an `h1` in `App`, a `div` with a paragraph (`bare`) in their stories. Imports `authScreen.css`. |
| `AuthPage.test.tsx` | The landmark, heading and brand in the app, none of them when bare, and the card after the brand. |
| `format.ts` | `formatRuntime` (`1 h 31 min`), `formatClock` (`31:20`, `1:02:03`), `episodeLabel` (`S2:E4`), `countLabel` (`1 season`, `3 titles match`), `watchedPercent` (a progress bar's clamped whole percentage, used by `TitleCard` and the detail's episodes), `initials` (whole graphemes, skipping format characters and words without a letter or digit, #1334) and `placeholderVariant` for a frameless title's placeholder. |
| `format.test.ts` | Rounding and the empty cases of each helper, singular and plural counts, the percentage's rounding and clamping, whole code points and graphemes in initials, invisible characters and letterless words skipped, and the variant's range and spread. |
| `isNonEmpty.ts` | `isNonEmpty(value)`: whether an optional text field of a server answer holds text — a non-empty string, never null or undefined — narrowing it to `string`. The one such test: the player's menus (through `../player/languageMatch.ts`), `../library/pickBillboard.ts` and the detail's episode list use it. |
| `isNonEmpty.test.ts` | Text and a single space accepted; the empty string, null and undefined refused. |
| `isModifiedClick.ts` | `isModifiedClick(event)`: whether a link click carries Cmd, Ctrl, Shift or Alt, which asks the browser for a new tab or window. `takeOverClick(event, handler)`: the one place a link's click is taken over (#32), running `handler` in place of the navigation on a plain click and leaving a modified one to the link; the player's Back, Next episode and Play now go through it, and `../openInFullscreen.ts` asks `isModifiedClick` before it requests full screen. |
| `isModifiedClick.test.ts` | A real link's click with each of Cmd, Ctrl, Shift and Alt held, and with none, through `isModifiedClick` and through `takeOverClick` (handler run, default prevented). |
| `isPast.ts` | `isPast(expiresAt, now)`: whether a server-given expiry is reached on this browser's clock, true for an unparseable one. The one such test: the admin page's issued code (`../admin/AdminPairingPage.tsx`, #1395) and the player's stream URL (`../player/usePlayback.ts`, #56) use it. |
| `isPast.test.ts` | Before, at and after the expiry, and an unparseable `expiresAt`. |
| `FrameImage.tsx` | `FrameImage({ src, className, placeholderClassName, placeholderText, lazy })` (#1338): a decorative video frame that gets `<className>--loaded` once it loads, so the caller's CSS fades it in, and a `span` placeholder when there is no URL or it fails. It keeps the failed and loaded URLs, not flags, so a new URL starts over. Used by `TitleCard`, the billboard, the detail's backdrop and its episodes. |
| `FrameImage.test.tsx` | The placeholder without a URL, the decorative image, the loaded class, the fallback on error, a new URL starting over, and lazy loading on request. |
| `GenreList.tsx` | `GenreList({ genres, className, max })`: a title's genres as a `<ul>` in the caller's class, each genre isolated text, at most `max` of them (all without it), and nothing at all when there is none. It has no stylesheet: the class and its look stay with the caller. `MAX_GENRES` (3) is the cap `TitleCard` and the billboard pass; the detail lists every genre. |
| `GenreList.test.tsx` | The list in the given class with the genres in order, the cap and no cap, nothing for no genres or a cap of 0, a genre listed twice kept as two items, each genre in an isolate with markup as text, and the cap's value. |
| `TitleCard.tsx` | `TitleCard`: one title as a 16:9 card (#1303) — the frame lazily loaded or a generated placeholder, the title as isolated text over a scrim, an optional episode label and a decorative progress bar whose percentage ends the link's name (`, 40% watched`, #1323), and on hover or focus an enlarged card with Play, More info, year, runtime and three genres. With `shape="portrait"` the frame is 2:3, the cover every library title has in a row or grid: its poster whole, or its frame cropped to fill ([ADR 0047](../../../docs/decisions/0047-every-title-card-is-a-portrait-cover.md)); `imageAnchor="top"` keeps a poster's upper part where a landscape frame crops it ([ADR 0046](../../../docs/decisions/0046-a-series-card-is-portrait-and-shows-the-poster.md)). |
| `TitleCard.css` | The card's look, the frame's fade-in once loaded, the hover delay (`--card-hover-delay`, declared on `.title-card`), the inward growth at a row's edges, reduced motion, the six placeholder gradients, the 2:3 frame of a portrait card and the top-anchored crop of a poster in a landscape one. |
| `TitleCard.test.tsx` | The links and their names, the image and both placeholder paths, the loaded mark per frame, the details shown and omitted, the hidden progress bar and its clamped percentage in the link's name, the episode label, and markup as text. |
| `TitleCard.stories.tsx` | With and without a frame, a broken frame, progress, an episode, a long right-to-left title, expanded, a series' portrait card, a movie's poster and a movie's frame cropped into a portrait card, and a poster cropped into a landscape card. |
| `TitleCard.stories.test.tsx` | Renders every story and checks the state it is about. |
| `TitleRow.tsx` | `TitleRow({ heading, items })`: a heading and one sideways-scrolling line of cards (#1304) — paging arrows on pointer hover that hide at the ends, swipe with scroll snap on touch, one tab stop with ←, →, Home and End on the keyboard, and the end cards growing inward. The heading is isolated text, since a genre's is server text. Nothing for an empty row. |
| `TitleRow.css` | The cards' width from the theme's `--row-visible`, about a third more across in a row whose cards are all portrait (`title-row--portrait`, which `allPortrait` in `TitleRow.tsx` decides), the snap, the room a growing card needs, and the arrows (absent on touch screens). |
| `TitleRow.test.tsx` | The region and list, the cards in order with their props, the edge classes, roving focus with each key, which arrows show for each scroll position, and paging by one view with or without motion. |
| `TitleRow.stories.tsx` | A short row, a long row, and a long row scrolled to the middle. |
| `TitleRow.stories.test.tsx` | Renders every story and counts its cards. |
| `Skeleton.tsx` | `BillboardSkeleton`, `RowSkeleton`, `GridSkeleton` and `DetailSkeleton` (#1311): shimmering shapes of the content a page is loading, decorative and hidden from assistive technology. `GridSkeleton` takes the `shape` of the cards to come, portrait for the Movies, Series and search grids. |
| `Skeleton.css` | The shimmer (static under reduced motion) and each skeleton's layout, matching the billboard's text column, `TitleRow`'s cards across, the browse grid, landscape or portrait, and the detail. |
| `Skeleton.test.tsx` | Each skeleton's root, its shapes and their counts, and no text, role or focusable element. |
| `Skeleton.stories.tsx` | One story per skeleton. |
| `Skeleton.stories.test.tsx` | Renders every story and checks its root. |
| `Notice.tsx` | `Notice({ tone, title, children, action })` (#1311): a centred panel for an empty or failed page — an icon tinted by the tone, a headline, an explanation and at most one accent action; an `alert` when it is an error. |
| `Notice.css` | The panel's layout below the top bar and the tone's colours. |
| `Notice.test.tsx` | Classes per tone, the alert role on errors only, the title, the body, the action and its click, and the hidden icon. |
| `Notice.stories.tsx` | Info, an error, and an error with an action. |
| `Notice.stories.test.tsx` | Renders every story and checks its tone, role and button. |
| `LoadFailure.tsx` | `LoadFailure({ error, what, onRetry })` (#1337): the one wording of a failed load — not paired after the server's own 401 (code `unauthorized`), otherwise, a proxy's 401 included (#1331), "The library/title could not be loaded." with Try again. Used by `../library/LibraryGate` and the detail; each keeps its own persistent loading status (#1321, #1385). |
| `LoadFailure.test.tsx` | The server's 401 notice without an action, and the headline per `what` with Try again for any other error and for a 401 without the `unauthorized` code. |
| `UnreachableCard.tsx` | `UnreachableCard({ onRetry })` (#1588): the card `App` shows on `AuthPage` when it could not ask the server whether the Home Assistant identity is accepted — a heading, what to do as an `alert`, and Try again. An `auth-card`, not a `Notice`, whose padding makes room for a top bar that `AuthPage` does not have. |
| `UnreachableCard.test.tsx` | The heading, the alert's text, the one button, and its click. |
| `UnreachableCard.stories.tsx` | The card on a bare auth page. |
| `UnreachableCard.stories.test.tsx` | Renders the story and checks its heading and button. |
| `useAfterFirstFrame.ts` | `useAfterFirstFrame()` (#1321, #1322): `false` until the animation frame after a component's first paint, then `true`, so a persistent live region (`../library/LibraryGate`, `../browse/SearchPage`) is drawn empty before it ever holds text. |
| `useAfterFirstFrame.test.ts` | False until the frame and true after it, one frame asked for across rerenders, and the frame cancelled on an early unmount. |
| `fixtureFrame.ts` | `fixtureFrame(hue, accentHue)`: a stand-in frame as an inline SVG `data:` URL, for stories only. |

## The theme

Dark only, with one accent
([ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)): a
near-black page, raised surfaces in steps of grey, and violet for focus, links and primary actions
— the app's own colour, never a streaming brand's red. A component reads a token with
`var(--name)` and never writes a literal colour, size or duration, so a change to the theme is a
change to this one file.

| Token | Value | Use it for |
|---|---|---|
| `--color-bg` | `#141414` | The page. Nothing sits below it. |
| `--color-surface` | `#1f1f1f` | A panel, card or row that sits on the page. |
| `--color-surface-raised` | `#2a2a2a` | Something above a surface: a menu, a dialog, a hovered or expanded card. |
| `--color-border` | `#3a3a3a` | Dividers and field outlines. Decoration only, never the only cue for a state. |
| `--color-text` | `#f2f2f2` | Body text and headings on any surface. |
| `--color-text-muted` | `#b3b3b3` | Secondary text: metadata, captions, hints. Still AA on every surface. |
| `--color-accent` | `#a78bfa` | The focus ring, links, the primary button and the selected state. One accent, used sparingly. |
| `--color-on-accent` | `#0b0b0b` | Text and icons drawn on the accent, such as a primary button's label. |
| `--color-danger` | `#ff7a7a` | Error messages and destructive actions, as text on the page. |
| `--font-family` | system UI stack | All text. The platform's own faces, so nothing is downloaded. |
| `--font-family-mono` | system mono stack | Codes a person reads or types back, such as a pairing code. |
| `--font-size-xs` … `--font-size-2xl` | `0.75rem` … `2.25rem` | xs labels and badges, sm metadata, md body, lg row titles, xl page titles, 2xl the hero title. |
| `--space-1` … `--space-8` | `0.25rem` … `4rem` | Gaps and padding: 1–3 inside a control, 4–5 between controls, 6–8 between sections. |
| `--page-gutter` | `clamp(1rem, 4vw, 3.75rem)` | The page's side margin: rows, grids, the hero's text and the top bar all align to it. |
| `--topbar-height` | `4.25rem` | The fixed top bar's height; a page that starts below the bar pads its top by it. |
| `--row-visible` | `2.3`, then `3.2` / `4` / `5` / `6` from `37.5rem` / `56rem` / `80rem` / `112rem` | How many cards a row shows across: `TitleRow` and the row skeleton. A portrait row shows 1.3 times as many. The fraction leaves a sliver of the next card showing, so a narrow row reads as scrollable. |
| `--radius-sm` / `-md` / `-lg` | `2px` / `4px` / `8px` | sm for badges, md for cards and controls, lg for dialogs and menus. |
| `--radius-pill` | `999px` | Fully rounded chips and pill buttons. |
| `--shadow-1` / `--shadow-2` | small / large | 1 lifts a surface off the page; 2 a raised surface, such as an expanded card or a menu. |
| `--scrim` | `rgb(0 0 0 / 0.75)` | The dark end of every gradient laid over a video frame, so light text reads on any image. |
| `--duration-fast` / `-base` / `-slow` | `120ms` / `200ms` / `320ms` | fast for hover and press, base for most transitions, slow for an expanding card or an overlay. |
| `--ease-standard` | `cubic-bezier(0.2, 0, 0, 1)` | Every transition, unless a motion needs to differ on purpose. |

Contrast is a test, not a judgement: `theme.test.ts` computes the WCAG ratio of every pair above
that the theme draws together from the declared hex values, which is why colours stay six-digit hex.
The workshop's browser run (`make test-stories`) then checks each story's real rendering with axe.

## How it works

```
"סלון iPad" ──► <bdi dir="auto" style="unicode-bidi: isolate; display: inline-block;
                                        max-width: 100%; overflow: hidden; contain: paint;
                                        vertical-align: bottom">
                  סלון iPad          (a React text child: never parsed as HTML)
                </bdi> ABCD-1234     (the code keeps its own order outside)
```

`dir="auto"` takes the direction from the string's first strong character, and the isolate keeps
that direction from reordering the text around it. `inline-block` with `max-width`, `overflow:
hidden` and `contain: paint` keeps the glyphs in the string's own box. `vertical-align: bottom`
keeps that box on the line: an inline-block with hidden overflow would otherwise take its baseline
from its bottom edge and ride above the text beside it.

## Design

- **One bundled stylesheet, never a runtime one.** `main.tsx` imports `theme.css`, so Vite emits it
  into `assets/` and `index.html` links it from `'self'`. The client's policy is `style-src 'self'`
  (#721): an injected `<style>` element, a CSS-in-JS library or a web font from another origin would
  be blocked, which is why the sheet holds no `@import` and no `url()`. `index.html` also carries
  `<meta name="color-scheme" content="dark">`, so the first paint is dark before the sheet loads.
- **Component stylesheets sit beside their component.** `TopBar.tsx` imports `TopBar.css`, and so
  on; Vite bundles every sheet into the same `assets/` stylesheet as this one, so they are served
  from `'self'` too. A component sheet uses plain class names prefixed with the component's name
  (`.topbar__link`), reads only tokens, writes no hex colour, loads nothing and declares no token
  of its own — `../stylesheets.test.ts` holds every sheet to that. A layout value several screens
  share (`--page-gutter`, `--row-visible`) becomes a token here instead; a value one sheet
  repeats stays a custom property of that component, outside the token families
  (`--card-hover-delay` on `.title-card`).
- **Native controls stay native.** `color-scheme: dark` makes the browser draw its own buttons,
  fields, selects and scrollbars dark; the sheet only makes them inherit the page's font. A screen
  that wants a styled control styles it with the tokens itself.
- **Untrusted server strings must go through `IsolatedText`.** That is `Device.name` on the
  pairing and approval screens, a scan report's `UnmatchedFile.path` and `reason`, and every
  title and genre on a card, a row heading or the billboard, in every screen that shows them. A
  description, a block of its own, is a paragraph with `dir="auto"` instead. The server strips
  explicit bidi controls from a device name and escapes lookalike paths, but it cannot strip the
  Hebrew or Arabic letters a real name holds, and those reorder neighbouring digits and neutrals
  under the Unicode Bidi Algorithm. An approval screen whose pairing code moves next to a crafted
  name is the attack ([#370](https://github.com/juthoff/Media-Player-archive/issues/370),
  [#437](https://github.com/juthoff/Media-Player-archive/issues/437)).
- **Text, never HTML.** The string is a React child, so `<b>` in a name is shown as `<b>`.
- **The style is a React `style` prop.** It is applied through the CSSOM, which the client's
  `style-src 'self'` policy does not block, so no stylesheet is needed for it.
- **Progress is said in a link's name, not by a role inside it.** A watched bar sits inside the
  card's link, and a `progressbar` there would nest a widget in a widget and leak into the link's
  name (#1323). The bar is `aria-hidden` and draws only; visually hidden text after the title
  (`, 40% watched`, from `watchedPercent`) tells assistive technology instead. The detail's
  episodes do the same.
- **Paint containment, not truncation.** A name keeps every character; only what it draws outside
  its box is clipped, so stacked combining marks cannot cover the buttons beside it.

## Not covered here

Where the strings come from and what the server already strips: `naming` and `auth` in
[`../../../server/`](../../../server/). The screens that use this component are in their own
directories.
