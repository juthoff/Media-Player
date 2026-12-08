/**
 * Tests for `toNextUp`, which turns the episode after the one playing into
 * what the player shows and links to (#1310, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. `toNextUp` with a frame: the whole `NextUp` (`id`, `title`,
 *    `episodeLabel` `S2:E5`, `href` `#/play/episode/...`, `imageUrl`), and
 *    the id `imageUrl` was called with.
 * 2. `toNextUp` without a frame: no `imageUrl` key at all, and `imageUrl`
 *    never called.
 * 3. `toNextUp` percent-encodes the id in `href` and leaves the untrusted
 *    title as it is: `href` and `title` for an id holding a slash and a
 *    title holding markup.
 * 4. `toNextUp` with a frame id the client refuses (it throws): no throw,
 *    and no `imageUrl` key, so the card falls back to no frame.
 *
 * Out of scope: which episode comes next (`library/episodeChain.test.ts`),
 * fetching the series (`useNextEpisode.test.ts`) and drawing the card
 * (`NextEpisodeCard.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it, vi } from "vitest";

import { toNextUp } from "./nextEpisode";

/** One episode inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** The series every fixture belongs to. */
const SERIES_ID = "s-7";

/**
 * Builds an episode of {@link SERIES_ID}.
 *
 * @param id - Its id.
 * @param seasonNumber - The season it is in.
 * @param episodeNumber - Its number in that season.
 * @param extra - Fields over the defaults.
 * @returns The episode.
 */
function episode(
  id: string,
  seasonNumber: number,
  episodeNumber: number,
  extra: Partial<EpisodeSummary> = {},
): EpisodeSummary {
  return {
    id,
    seriesId: SERIES_ID,
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: `Episode ${id}`,
    ...extra,
  };
}

describe("toNextUp", () => {
  it("builds the label, the play route and the frame's URL", () => {
    // Asserts: the whole NextUp; the id imageUrl was called with.
    const imageUrl = vi.fn((id: string) => `/img/${id}`);

    const next = toNextUp(
      episode("e-25", 2, 5, { title: "Last Seen Wearing", imageId: "img-25" }),
      imageUrl,
    );

    expect(next).toEqual({
      id: "e-25",
      title: "Last Seen Wearing",
      episodeLabel: "S2:E5",
      href: "#/play/episode/e-25",
      imageUrl: "/img/img-25",
    });
    expect(imageUrl.mock.calls).toEqual([["img-25"]]);
  });

  it("leaves imageUrl out for an episode without a frame", () => {
    // Asserts: the imageUrl key's absence; the whole NextUp; imageUrl's call count.
    const imageUrl = vi.fn((id: string) => `/img/${id}`);

    const next = toNextUp(episode("e-11", 1, 1), imageUrl);

    expect("imageUrl" in next).toBe(false);
    expect(next).toEqual({
      id: "e-11",
      title: "Episode e-11",
      episodeLabel: "S1:E1",
      href: "#/play/episode/e-11",
    });
    expect(imageUrl).not.toHaveBeenCalled();
  });

  it("percent-encodes the id in href and keeps an untrusted title as it is", () => {
    // Asserts: href for an id with a slash; title holding markup.
    const next = toNextUp(
      episode("a/b c", 0, 3, { title: "<b>Specials</b>" }),
      (id) => `/img/${id}`,
    );

    expect(next.href).toBe("#/play/episode/a%2Fb%20c");
    expect(next.title).toBe("<b>Specials</b>");
    expect(next.episodeLabel).toBe("S0:E3");
  });

  it("drops a frame the client refuses instead of throwing", () => {
    // Asserts: no throw; the imageUrl key's absence.
    const refuse = (): string => {
      throw new Error("unsafe id");
    };

    const next = toNextUp(episode("e-11", 1, 1, { imageId: ".." }), refuse);

    expect("imageUrl" in next).toBe(false);
  });
});
