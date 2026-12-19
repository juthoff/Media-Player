import type { components } from "@media-player/api-client";

import type { ApiClient } from "../api/client";
import { routeHash } from "../route";
import { episodeLabel } from "../ui/format";
import type { CardShape } from "../ui/TitleCard";
import type { TitleRowItem } from "../ui/TitleRow";
import { type LibraryTitle, seriesIdOf } from "./buildRows";

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** Builds a frame's URL from its image id: `ApiClient.imageUrl`. */
export type ImageUrl = (id: string) => string;

/**
 * The client's frame URL builder, bound to the client, so a card builder can
 * call it on its own. The one way a page hands `imageUrl` on (#1340): passing
 * `client.imageUrl` unbound would lose its `this`.
 *
 * @param client - The client the frames come from.
 * @returns A function from an image id to its URL.
 *
 * @example
 * ```ts
 * const imageUrl = boundImageUrl(client);
 * row.titles.map((title) => titleCardItem(title, imageUrl));
 * ```
 */
export function boundImageUrl(client: Pick<ApiClient, "imageUrl">): ImageUrl {
  return (id) => client.imageUrl(id);
}

/**
 * The URL of one of a title's pictures, its frame, cover or poster, or none.
 * An id the client refuses (an empty, `.` or `..` id, never minted by the
 * server) loses its picture rather than throwing during a render, so the card
 * falls back to the next one or to its placeholder.
 *
 * @param imageId - An image id of the title's, such as its `imageId`, if any.
 * @param imageUrl - The client's URL builder.
 * @returns The URL, or undefined.
 */
export function frameUrl(
  imageId: string | null | undefined,
  imageUrl: ImageUrl,
): string | undefined {
  if (imageId === undefined || imageId === null) {
    return undefined;
  }
  try {
    return imageUrl(imageId);
  } catch {
    return undefined;
  }
}

/**
 * The shape of the cards in one list (ADR 0046): portrait where the list
 * holds series alone, so each poster shows whole, and landscape where it
 * holds a movie or nothing, so a row keeps one height.
 *
 * @param titles - The list's titles.
 * @returns The shape every card in the list is drawn in.
 *
 * @example
 * ```ts
 * const shape = listShape(row.titles);
 * row.titles.map((title) => titleCardItem(title, imageUrl, shape));
 * ```
 */
export function listShape(titles: readonly LibraryTitle[]): CardShape {
  return titles.length > 0 && titles.every((title) => title.type === "series")
    ? "portrait"
    : "landscape";
}

/**
 * The card of one library title (#1305): the card and More info open its
 * detail; Play starts a movie, while a series, whose episode to play only its
 * detail knows, plays from there.
 *
 * A series shows its portrait poster (`posterImageId`) where it has one (ADR
 * 0046): whole on a portrait card, and on a landscape card cropped to fill
 * it from the top, so no card shows bars. A series without one, or with one
 * the client refuses, shows its `imageId` in either shape. A movie's card is
 * landscape whatever shape is asked for.
 *
 * @param title - The title.
 * @param imageUrl - The client's URL builder for its frame.
 * @param shape - The shape of the list's cards, from {@link listShape};
 *   landscape when left out, as search results always are.
 * @returns The row item.
 *
 * @example
 * ```ts
 * const shape = listShape(row.titles);
 * row.titles.map((title) => titleCardItem(title, boundImageUrl(client), shape));
 * ```
 */
export function titleCardItem(
  title: LibraryTitle,
  imageUrl: ImageUrl,
  shape: CardShape = "landscape",
): TitleRowItem {
  const { summary } = title;
  const detail = routeHash({ page: "title", type: title.type, id: summary.id });
  const poster =
    title.type === "series"
      ? frameUrl(title.summary.posterImageId, imageUrl)
      : undefined;
  const portrait = title.type === "series" && shape === "portrait";
  return {
    key: `${title.type}/${summary.id}`,
    title: summary.title,
    href: detail,
    infoHref: detail,
    playHref:
      title.type === "movie"
        ? routeHash({ page: "play", item: { type: "movie", id: summary.id } })
        : detail,
    placeholderSeed: summary.id,
    year: summary.year,
    durationSeconds:
      title.type === "movie" ? title.summary.durationSeconds : undefined,
    genres: summary.genres,
    imageUrl: poster ?? frameUrl(summary.imageId, imageUrl),
    shape: portrait ? "portrait" : undefined,
    imageAnchor: poster !== undefined && !portrait ? "top" : undefined,
  };
}

/**
 * The card of one title to carry on with (#1305): a click resumes it in the
 * player, and a bar shows how far it got. An episode stands for its series
 * (#54, ADR 0041): it is shown under the series' name with its `S2:E4` label,
 * on its season's cover where the listing carries one and the episode's own
 * frame otherwise, and More info opens the series' detail. An episode the
 * listing moved on to stands at 0, with an empty bar.
 *
 * @param item - The title in progress.
 * @param imageUrl - The client's URL builder for its frame.
 * @returns The row item.
 *
 * @example
 * ```ts
 * row.items.map((item) => continueCardItem(item, boundImageUrl(client)));
 * ```
 */
export function continueCardItem(
  item: ContinueWatchingItem,
  imageUrl: ImageUrl,
): TitleRowItem {
  const play = routeHash({
    page: "play",
    item: { type: item.itemType, id: item.itemId },
  });
  const isEpisode = item.itemType === "episode";
  const seriesId = seriesIdOf(item);
  const label =
    isEpisode &&
    item.seasonNumber !== undefined &&
    item.seasonNumber !== null &&
    item.episodeNumber !== undefined &&
    item.episodeNumber !== null
      ? episodeLabel(item.seasonNumber, item.episodeNumber)
      : undefined;
  return {
    key: `continue/${item.itemType}/${item.itemId}`,
    title: isEpisode ? (item.seriesTitle ?? item.title) : item.title,
    episodeLabel: label,
    href: play,
    playHref: play,
    infoHref: isEpisode
      ? seriesId === undefined
        ? undefined
        : routeHash({ page: "title", type: "series", id: seriesId })
      : routeHash({ page: "title", type: "movie", id: item.itemId }),
    placeholderSeed: item.itemId,
    progress:
      item.durationSeconds > 0
        ? item.positionSeconds / item.durationSeconds
        : 0,
    // A cover the client refuses yields to the episode's own frame, like one
    // the listing does not carry.
    imageUrl:
      (isEpisode ? frameUrl(item.seasonImageId, imageUrl) : undefined) ??
      frameUrl(item.imageId, imageUrl),
  };
}
