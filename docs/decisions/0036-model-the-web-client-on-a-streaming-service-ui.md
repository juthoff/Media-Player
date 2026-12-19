# 0036. Model the web client's design and controls on a streaming-service UI

## Status

Accepted, 2026-12-04, for
[#1300](https://github.com/juthoff/Media-Player-archive/issues/1300). Shapes the remaining M5 work: the library pages, the title detail, the
player's controls and the restyling of the pairing and admin screens. Leaves
[0004](0004-react-pwa-instead-of-native-ios.md), [0005](0005-direct-play-only.md) and
[0019](0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md) standing.
Extended by [0043](0043-read-season-posters-and-compose-them-into-covers.md): a season's poster
file, where the library has one, is composed into a 16:9 cover for its Continue watching card;
the cards stay landscape and a series' own card stays a frame.
Extended by [0044](0044-read-a-series-poster-as-the-series-image.md): a series' own poster file,
where the library has one, is composed the same way and replaces the frame as the series' image.

## Context

The client so far is functional and unstyled: a heading, a pairing form, and a page that plays the
title a `#/play/...` hash names in a `<video controls>` element. The library pages — browsing,
a title's detail, picking an episode, resuming — were "still to come", with no design written
down, so every issue that builds one would otherwise have to invent its own look.

The household already knows how to use one interface for exactly this job: Netflix. Its patterns
answer most of the open questions in a form nobody in the house needs to learn — where "continue
watching" goes, how a series' seasons are picked, what the player shows while a film runs and how it
gets out of the way. The contract already carries what those patterns need: a 16:9 frame per title
(`imageId`), genres as a list (ADR 0023), descriptions from sidecars (ADR 0016), runtimes on every
summary, seasons with their episodes, the viewer's progress, and a continue-watching list.

## Decision

The web client's layout, interaction and controls follow Netflix's established patterns closely.
Its identity does not: no Netflix name, logo, wordmark, typeface, icon set, artwork or sound is
used, and the accent colour is the app's own. "Inspired by" means the patterns below, not a copy.

**Look.**

- A dark theme only: a near-black page, light text, one accent colour for the primary action, the
  progress bars and the focus ring. Colours, type scale, spacing, radii and motion are design tokens
  in one stylesheet, served from `'self'` so the client's CSP needs no exception.
- Imagery carries the page. Titles are shown as landscape 16:9 cards — the shape of the frame a
  scan already caches — with the title drawn as text over a gradient, because there is no poster or
  logo art. A title with no frame yet gets a generated placeholder, never a broken image.
- Motion is short and functional (card expansion, overlay fade) and is switched off under
  `prefers-reduced-motion`.

**Browse.**

- A fixed top bar — Home, Series, Movies, Search — transparent over the hero and opaque once the
  page scrolls.
- Home is a hero billboard (one title, its frame full-bleed, description, Play and More info)
  followed by horizontal rows: Continue watching first, with a progress bar on each card, then
  Recently added (#1313), then one row per genre, then Movies and Series. Rows are built client-side from `listMovies`,
  `listSeries` and `listContinueWatching`; no new list operation is needed.
- A row scrolls sideways with paging arrows on a pointer device, by swipe with scroll snap on touch,
  and by arrow keys when a card has focus. Hovering or focusing a card enlarges it in place to show
  Play, More info, year, runtime and genres.
- Movies and Series are grids of the same cards, filterable by genre. Search filters the loaded
  library by title as the viewer types.
- More info opens the title's detail over the page it came from: the frame as backdrop, Play or
  Resume, year, runtime, genres and description; for a series, a season picker and the episode list,
  each episode with its frame, number, title, runtime, description and progress — a finished
  episode's bar full.
- A series' Play or Resume starts, as Netflix's does, where the viewer is in the show: the episode
  most recently played and not finished; else the episode after the one most recently finished,
  in the order the player's next-episode card follows; else the first regular episode (specials
  are not where a newcomer starts). Continue-watching drops a finished title, so "finished" comes
  from `getSeries`, which carries each episode's own `progress` (#1329).

**Watch.**

- The player is full-viewport black with its own overlay controls in place of the browser's: a
  back arrow, the title (`Series · S2:E4 · Episode`), play/pause, back and forward 10 seconds, a
  scrubber with elapsed and remaining time, volume, one "Audio & subtitles" panel holding the two
  menus ADR 0019 introduced, and fullscreen; for an episode, a next-episode button. The overlay
  fades after three seconds without input and returns on any pointer move, tap or key.
- Clicking the video itself depends on the input (#1327): a mouse click plays or pauses, as on a
  desktop streaming site; a touch or pen tap only shows the controls when they are hidden, or
  hides them when they are shown, and never toggles play, since on a phone or tablet the first tap
  is how the viewer reaches the controls at all. While paused, or with the panel open, the
  controls always show, so there a tap changes nothing. A click with no pointer press before it
  counts as a mouse click. Clicks on the controls themselves only do what that control does.
- Keyboard: Space or K play/pause, ← and → seek 10 s, ↑ and ↓ volume, F fullscreen, M mute, Esc
  leaves fullscreen and then the player.
- Progress is recorded while a title plays, a started title opens on Resume with a Start over
  choice, and near the end of an episode a card counts down to the next one, which can be
  cancelled.

**Out of scope.** Profiles and a "who's watching" picker: progress is household-wide by contract
(#86). "My List": it needs server-side storage the contract does not have. Autoplaying trailers or
previews on hover: there are no trailers, and starting a stream per hovered card would hammer the
NAS for nothing (ADR 0005).

## Alternatives considered and rejected

- **Keep the client plain and native-controlled.** Cheapest, and the most accessible by default,
  but it leaves every screen's design to the issue that builds it and gives the household an
  interface it has to learn. The custom controls carry the accessibility work explicitly instead
  (below).
- **A component library or CSS framework** (MUI, Tailwind, …). Each is a large dependency and a
  build step for what is a handful of components, and most inject styles at runtime, which the
  client's `style-src 'self'` policy would have to loosen to allow.
- **A poster-grid media-server look** (portrait 2:3 tiles, a sidebar of libraries). It needs poster
  art the library does not have — ADR 0016 keeps metadata off the network — so every tile would be
  a cropped video frame or a placeholder. Landscape cards use the frame as it is.
- **Copy Netflix outright,** branding and red included. Rejected: the app is not Netflix and must
  not look like it claims to be.

## Consequences

- The player gives up the browser's native controls on desktop and iPad. Keyboard access, focus
  order, ARIA labels and live announcements for the custom controls become the client's job and are
  checked by the Storybook a11y gate (#647). On the iPhone, Safari plays inline video in its own
  fullscreen player whatever the page draws, so the overlay applies until the viewer enters
  fullscreen and the native controls take over from there; ADR 0019's audio menu still only appears
  where `audioTracks` exists.
- The client gains a stylesheet, design tokens and more routes. The hash router in `route.ts` grows
  to cover home, the two browse pages, search and a title's detail rather than being replaced by a
  router library, so the server still needs no fallback for unknown paths (ADR 0031).
- Rows built client-side mean the home page loads the whole library summary up front: two list
  calls and one continue-watching call. That is fine for a household library of a few thousand
  titles, and the summaries are what a grid needs anyway. The "Recently added" row this left out
  for want of `addedAt` on the summaries came with that contract change (#1313): it sits after
  Continue watching, built from the same two listings, and a series' `addedAt` is its newest
  episode's, so a show moves up when an episode arrives.
- Picking the episode after the last finished one needed one contract change too (#1329): each
  episode `getSeries` lists carries the household's `progress` in it, finished or not, read for the
  whole series in one query.
- The pairing and admin screens are restyled in the same language, so a first visit and a playing
  film look like one product.
