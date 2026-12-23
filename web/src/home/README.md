# The home page

The landing page of
[ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md): a
billboard featuring one title, drawn under the transparent top bar, then rows of cards — Continue
watching, Recently added (#1313), the library's common genres, every movie and every series (#1305).

## What's in here

| Path | |
|---|---|
| `HomePage.tsx` | `HomePage()`: behind `../library/LibraryGate` with skeletons of the billboard and two rows while loading (#1311) and the shared failure notices (#1337), then the billboard and rows once ready, or an info `Notice` for an empty library. |
| `HomePage.css` | The rows tucked into the billboard's faded edge. |
| `HomePage.test.tsx` | The hidden heading in every state, loading with its skeletons and status, the status kept mounted once loaded, the order of the billboard and the rows, progress on Continue watching, a series shown there once at its newer episode with More info on the series (#54), isolated genre headings, the empty notice, unpaired, and Try again. |
| `HomePage.stories.tsx` | A full library, one with nothing in progress, an empty one, one still loading, and one whose listing failed. |
| `HomePage.stories.test.tsx` | The story names, the rows each story shows, the series in progress shown once, the skeleton, the empty and error notices, `data:` frames and no web storage. |
| `Billboard.tsx` | `Billboard({ title, continueWatching, client })`: the featured title on its frame, faded from the left and the bottom, with its year, runtime or seasons, three genres, a clamped description fetched from its detail, Play (for a series `Play S1:E1`, or `Resume S1:E3` for an episode in progress, #1328, worded by `../library/pickAction` as the detail is, #1392; for a movie in progress `Resume from 31:20`, routed and worded by `../library/movieAction` as the detail is, #1398, #1420) and More info. |
| `Billboard.css` | The hero's layout and gradients, the accent placeholder, the frame's fade-in once loaded, and the narrow-screen layout with the frame on top. |
| `Billboard.test.tsx` | The region and its isolated heading, frame and placeholder, the loaded mark per frame, year and genres, the links, the description fetched once and shown as text, a silent failure, a series' Play before and after its detail answers, a series resuming its episode in progress or else playing its first, a movie's Play untouched by continue-watching, a movie in progress resuming once its detail answers (and Play for one unstarted, finished, still loading or failed), the same primary button as the detail's for that movie (#1398), and abort on unmount. |
| `Billboard.stories.tsx` | A movie, a movie in progress, a series, a series with an episode in progress, a title without a frame, and a long right-to-left title. |
| `Billboard.stories.test.tsx` | The story names, one region each named by its heading, the placeholder, the resumed series' and the resumed movie's Resume links, `data:` frames and no web storage. |
| `fixtures.ts` | The stories' made-up library and a `fakeClient` answering it, frames as inline SVG, each title added at its own time so Recently added has an order to show, and a series in progress at two episodes so Continue watching has one to reduce. Never imported by the app. |

## How it works

```
<LibraryProvider> ──useLibrary()──► <HomePage/> ──► library/<LibraryGate skeleton/>
                                      ├── loading ──► ui/<BillboardSkeleton/>, two portrait <RowSkeleton/>s
                                      │               + "Loading the library…" in the gate's
                                      │                 persistent hidden status (#1321)
                                      ├── error ────► ui/<LoadFailure/> + Try again ──► retry()
                                      ├── empty ────► ui/<Notice tone="info"/> "Your library is empty."
                                      └── ready ────► <Billboard title={pickBillboard(…)}
                                                                 continueWatching={data.continueWatching}/>
                                                      <TitleRow/> per buildRows(data) row
```

The billboard fetches the featured title's detail (`getMovie` or `getSeries`, through
`../library/useTitle`, which the detail dialog uses too) once, for its
description and, for a series, the episode Play starts; until that answers, or if it fails, the
billboard has no description and a series' Play opens its detail. The episode is the one the
detail's own Play picks — `../library/primaryEpisode` given the library's continue-watching list
and each episode's own progress — so a series in progress reads `Resume S1:E3` and resumes from
where it stopped, and otherwise reads `Play S1:E1` (#1328). A movie's Play goes by the progress its
own detail carries (`../library/movieAction`, #1398, which words it too, #1420): `Resume from 31:20` when it is in progress,
and until the detail answers a plain `Play`.

## Design

- **The billboard is drawn on a 640-pixel frame.** That is the width a scan caches (`thumbnailWidth`
  in `server/internal/media/`), so on a wide screen the frame fills the right two thirds, not the
  whole width, and gradients from the left and the bottom fade it into the page. They also keep
  the text readable over any frame. On a narrow screen the frame sits on top at 16:9 and the text
  goes beneath it.
- **Home runs under the top bar.** `App` gives home no top padding, so the billboard starts at the
  top of the window behind the transparent bar; the skeletons and notices pad themselves below it.
- **Loading looks like the page, not a spinner.** The skeletons have the billboard's and the rows'
  shapes, so nothing jumps when the library arrives; a visually hidden `status`, which the gate
  keeps mounted in every state so its text is announced as a change (#1321), is what a screen
  reader hears. Frames fade in once loaded, on the cards and the billboard alike.
- **No admin action on an empty library.** The notice says to add videos and run a scan, but a
  viewer's browser never offers to start one (ADR 0036).
- **One level-1 heading, visually hidden.** The billboard's title is what a sighted viewer reads
  first; the billboard and each row are regions named by their level-2 headings.
- **The billboard resumes, like the detail (#1328).** Its Play and the detail's never disagree on
  which episode a series plays, nor on whether a movie resumes (#1398). It has no Start over of its own: More info opens the detail, which
  has one. The list comes in as a prop from `HomePage`, not from `useLibrary()`, so the billboard
  stays a plain component its tests and stories render without a provider.
- **The description is a paragraph of its own with `dir="auto"`.** It has no neighbouring text for
  a right-to-left description to reorder, and it is clamped to three lines.

## Not covered here

Where the rows and the featured title come from: [`../library/`](../library/). The card and the
row, the skeletons and the notice: [`../ui/`](../ui/).
