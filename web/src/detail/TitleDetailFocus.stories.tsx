/**
 * A Storybook story whose play function checks, in a real browser, how
 * {@link TitleDetail} hands focus back. The page beside the detail is
 * `inert` while it is open, as `App` renders its `.app-shell`, and a browser
 * refuses focus inside an inert subtree, so the detail must return focus only
 * after the commit that lifts `inert` — an order jsdom, which ignores
 * `inert`, cannot check. `make test-stories` runs the play function in
 * Chromium.
 *
 * Kept apart from `TitleDetail.stories.tsx`, whose stories each open with the
 * dialog showing: this one starts on the page, with the card that opens it.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Detail / TitleDetail focus / ReturnsFocusToTheCard
 * ```
 */
import type { components } from "@media-player/api-client";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { type ReactElement, useState } from "react";
import { expect, userEvent, waitFor, within } from "storybook/test";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { storyImageUrl } from "../home/fixtures";
import { LibraryProvider } from "../library/LibraryProvider";
import { TitleDetail } from "./TitleDetail";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** The movie the card opens. */
const MOVIE: Movie = {
  id: "m-1",
  libraryId: "lib-movies",
  title: "The Third Man",
  year: 1949,
  durationSeconds: 6240,
  imageId: "img-m-1",
  genres: ["Film noir"],
  description:
    "Holly Martins arrives in post-war Vienna to find his friend dead.",
  mediaInfo: {
    container: "mp4",
    videoCodec: "h264",
    audioCodec: "aac",
    durationSeconds: 6240,
    width: 1920,
    height: 1080,
    playable: true,
    audioTracks: [],
    subtitleTracks: [],
  },
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** A client answering the detail's requests with {@link MOVIE} and empty listings. */
const CLIENT: ApiClient = fakeClient({
  getMovie: () => Promise.resolve(MOVIE),
  listMovies: () => Promise.resolve({ items: [], total: 0 }),
  listSeries: () => Promise.resolve({ items: [], total: 0 }),
  listContinueWatching: () => Promise.resolve({ items: [], total: 0 }),
  imageUrl: storyImageUrl,
});

/**
 * A page with one card that opens the detail beside it, laid out as `App`
 * lays out its shell and the detail: the page is `inert` while the detail is
 * open.
 *
 * @returns The story's tree.
 */
function PageWithCard(): ReactElement {
  const [open, setOpen] = useState(false);
  return (
    <LibraryProvider client={CLIENT}>
      <div inert={open}>
        <button type="button" onClick={() => setOpen(true)}>
          The Third Man
        </button>
      </div>
      {open && (
        <TitleDetail type="movie" id="m-1" onClose={() => setOpen(false)} />
      )}
    </LibraryProvider>
  );
}

/** Shared meta: the page and its detail over the whole canvas. */
const meta = {
  title: "Detail/TitleDetail focus",
  component: PageWithCard,
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof PageWithCard>;

export default meta;

/** A story of {@link PageWithCard}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/**
 * Opening the detail from the card moves focus to Close and makes the page
 * inert; closing it lifts `inert` and puts focus back on the card.
 */
export const ReturnsFocusToTheCard: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const card = canvas.getByRole("button", { name: "The Third Man" });

    await userEvent.click(card);
    const close = await canvas.findByRole("button", { name: "Close" });
    await waitFor(() => expect(document.activeElement).toBe(close));
    await expect(card.closest("[inert]")).not.toBeNull();

    await userEvent.click(close);
    await waitFor(() => expect(document.activeElement).toBe(card));
    await expect(card.closest("[inert]")).toBeNull();
  },
};
