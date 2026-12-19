/**
 * Tests for `TitleCard`, the poster card a library row or grid shows for one
 * title, with its Play and More info actions, its details and its progress
 * (#1303, ADR 0036).
 *
 * Scenarios and the attributes each one checks:
 * 1. The card is an article: the number of `<article>` elements, its
 *    `title-card` class, and its `title-card--expanded` class for `expanded`
 *    omitted, false and true.
 * 2. The card's main link leads to `href` and is named by the title: the
 *    `href` of the one `.title-card__frame`, its tag, its accessible name
 *    containing the title, and a `<bdi dir="auto">` inside it whose
 *    `textContent` is the title.
 * 3. The main link takes the row's roving tab index: its `tabindex`
 *    attribute for `tabIndex` omitted (`0`), `0` and `-1`.
 * 4. With an image URL the card shows one lazy, decorative image: the number
 *    of `<img>` elements, and its `src`, `loading`, `alt` and `decoding`
 *    attributes; the number of `.title-card__placeholder` elements is zero.
 * 5. Without an image URL the card shows a placeholder: the number of
 *    `<img>` elements is zero; the one `.title-card__placeholder` carries the
 *    `title-card__placeholder--{placeholderVariant(placeholderSeed)}` class,
 *    `aria-hidden="true"` and the title's initials in its `textContent`.
 * 6. An image that fails to load gives way to the placeholder: after an
 *    `error` event on the `<img>`, the number of `<img>` and
 *    `.title-card__placeholder` elements, and the placeholder's variant class.
 * 7. Play and More info are links named after the title: the `href` and
 *    `tabindex` of the link named `Play <title>` and of the one named
 *    `More info about <title>`.
 * 8. Without `infoHref` there is no More info action: the number of links
 *    whose name starts with `More info`; the Play link is still there.
 * 9. The details show the year, the runtime and up to three genres: the
 *    card's `textContent` containing the year and `1 h 31 min`; for five
 *    genres, a `<bdi dir="auto">` holding each of the first three and the
 *    card's `textContent` lacking the last two.
 * 10. Absent details show nothing: with no year, duration or genres, the
 *     card's `textContent` holds no digit, no `min`, no `null`, no
 *     `undefined` and no `NaN`, and `null` year and duration do the same.
 * 11. Progress shows as a decorative bar and in the main link's name (#1323):
 *     for `progress` 0.25, the number of `progressbar` roles (zero), the one
 *     `.title-card__progress` inside the main link, its `aria-hidden`, `role`
 *     and `aria-valuenow` attributes, its fill's `width`, and the main link's
 *     accessible name (`<title>, 25% watched`).
 * 12. Progress is clamped and a non-number shows none: the main link's
 *     accessible name for 1.7 (`100% watched`) and -1 (`0% watched`); for
 *     `NaN` and for `progress` omitted, the number of `.title-card__progress`
 *     elements and the main link's name (no `watched`).
 * 13. An episode label is shown and names the main link: the card's
 *     `textContent` containing `S2:E4`, and the main link's accessible name
 *     containing both the label and the title.
 * 14. Markup in a title is text: the number of `<b>` elements, and a
 *     `<bdi dir="auto">` whose `textContent` is the markup verbatim.
 * 15. A card at a row's edge says which edge (#1304): the article's
 *     `title-card--edge-start` and `title-card--edge-end` classes for `edge`
 *     omitted, `start` and `end`.
 * 16. The frame fades in once it has loaded (#1311): the
 *     `title-card__image--loaded` class of `img.title-card__image` before
 *     (absent) and after (present) its `load` event.
 * 17. A new frame fades in afresh: after a rerender with a different
 *     `imageUrl`, the image's `src` and its `title-card__image--loaded` class
 *     (absent), then present again after that image's `load` event.
 *
 * A link that opens the player asks for full screen in the tap itself on a
 * phone or tablet (#57), with element full screen stood in by
 * `../testing/fullscreen`:
 * 18. On a touch device, a tap on Play, or on the card itself where it leads
 *     to the player, asks once: the number of calls to `requestFullscreen`
 *     (one), the element called on (`document.documentElement`) and whether
 *     the link still navigates (`fireEvent.click`'s return value, true).
 * 19. A tap on More info, or on the card itself where it leads to the
 *     title's detail, does not: the number of calls to `requestFullscreen`
 *     (none) and the link still navigating.
 * 20. On a desktop neither Play nor a card leading to the player asks: the
 *     number of calls to `requestFullscreen` (none).
 *
 * A card's shape and where its picture is anchored (#86):
 * 21. A portrait card says so: the article's `title-card--portrait` class for
 *     `shape` omitted and `landscape` (absent) and `portrait` (present).
 * 22. A picture shown from its top says so: the article's
 *     `title-card--anchor-top` class for `imageAnchor` omitted (absent) and
 *     `top` (present).
 * 23. A card is the same card in either shape: per shape, the main link's
 *     `href`, the `<img>`'s `src`, the `.title-card__title`'s text and the
 *     `href` of the links named `Play <title>` and `More info about <title>`.
 *
 * Out of scope: the card's look and its hover expansion (checked by eye in
 * Storybook and by the workshop's axe run), what happens when `imageUrl`
 * changes after an error (unspecified), the exact strings `formatRuntime`
 * and `initials` build (`format.test.ts`), a row's roving focus, which the
 * row owns, and when a link asks for full screen beyond its route and the
 * device (`../openInFullscreen.test.ts`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { isolatedTexts } from "../testing/dom";
import { stubDevice, stubElementFullscreen } from "../testing/fullscreen";
import { placeholderVariant } from "./format";
import { type CardShape, TitleCard, type TitleCardProps } from "./TitleCard";

/** The fixture title every test renders unless it says otherwise. */
const TITLE = "The Third Man";

/** The initials `initials` builds from {@link TITLE}. */
const TITLE_INITIALS = "TT";

/** Where the card itself leads: the title's More info hash. */
const HREF = "#/title/movie/42";

/** Where the Play action leads. */
const PLAY_HREF = "#/play/movie/42";

/** Where the More info action leads. */
const INFO_HREF = "#/title/movie/42";

/** A fixture image URL; never fetched, since jsdom loads no images. */
const IMAGE_URL = "/api/v1/images/img-42";

/** A second fixture image URL, for a card handed a new frame. */
const OTHER_IMAGE_URL = "/api/v1/images/img-43";

/** The class a frame carries once it has loaded, so it fades in. */
const LOADED = "title-card__image--loaded";

/** The seed the placeholder variant is picked from: the title's id. */
const SEED = "movie-42";

/** Five genres, of which the card shows only the first three. */
const GENRES = ["Film-Noir", "Thriller", "Mystery", "Drama", "Crime"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Renders a card with the required props filled in and nothing optional,
 * overridden where a test cares.
 *
 * @param overrides - The props this test cares about.
 * @returns The element the card was rendered into.
 */
function renderCard(overrides: Partial<TitleCardProps> = {}): HTMLElement {
  const { container } = render(
    <TitleCard
      title={TITLE}
      href={HREF}
      playHref={PLAY_HREF}
      placeholderSeed={SEED}
      {...overrides}
    />,
  );
  return container;
}

/**
 * Returns the one `<article>` a card renders, failing the test otherwise.
 *
 * @param container - The element a render returned.
 * @returns The card's root.
 */
function onlyArticle(container: HTMLElement): HTMLElement {
  const articles = container.querySelectorAll("article");
  expect(articles.length).toBe(1);
  return articles[0] as HTMLElement;
}

/**
 * Returns the card's main link, `.title-card__frame`, failing the test when
 * there is not exactly one.
 *
 * @param container - The element a render returned.
 * @returns The main link.
 */
function onlyFrame(container: HTMLElement): HTMLElement {
  const frames = container.querySelectorAll(".title-card__frame");
  expect(frames.length).toBe(1);
  return frames[0] as HTMLElement;
}

/**
 * Returns the accessible name of the card's main link, as Testing Library
 * computes it, failing the test unless exactly one link carries the
 * `title-card__frame` class.
 *
 * @returns The main link's accessible name.
 */
function frameName(): string {
  let found = "";
  screen.getByRole("link", {
    name: (name, element) => {
      const isFrame = element.classList.contains("title-card__frame");
      if (isFrame) {
        found = name;
      }
      return isFrame;
    },
  });
  return found;
}

describe("TitleCard", () => {
  it.each([
    { expanded: undefined, expandedClass: false },
    { expanded: false, expandedClass: false },
    { expanded: true, expandedClass: true },
  ])(
    "renders one article.title-card, with title-card--expanded only when expanded is $expanded",
    ({ expanded, expandedClass }) => {
      // Asserts: article count; its title-card and title-card--expanded classes.
      const container = renderCard(expanded === undefined ? {} : { expanded });

      const article = onlyArticle(container);
      expect(article.classList.contains("title-card")).toBe(true);
      expect(article.classList.contains("title-card--expanded")).toBe(
        expandedClass,
      );
    },
  );

  it("links the card to href, named by its title held in an isolate", () => {
    // Asserts: the frame's tag and href; its accessible name contains the title; a bdi in it holds the title.
    const container = renderCard();

    const frame = onlyFrame(container);
    expect(frame.tagName).toBe("A");
    expect(frame.getAttribute("href")).toBe(HREF);
    expect(isolatedTexts(frame)).toContain(TITLE);
  });

  it("names the main link with the title", () => {
    // Asserts: the frame's accessible name contains the title.
    renderCard();

    expect(frameName()).toContain(TITLE);
  });

  it.each<{ tabIndex: 0 | -1 | undefined; attribute: string }>([
    { tabIndex: undefined, attribute: "0" },
    { tabIndex: 0, attribute: "0" },
    { tabIndex: -1, attribute: "-1" },
  ])(
    "gives the main link tabindex $attribute for tabIndex $tabIndex",
    ({ tabIndex, attribute }) => {
      // Asserts: the frame's tabindex attribute.
      const container = renderCard(tabIndex === undefined ? {} : { tabIndex });

      expect(onlyFrame(container).getAttribute("tabindex")).toBe(attribute);
    },
  );

  it("shows one lazy, decorative image and no placeholder when given an image URL", () => {
    // Asserts: img count; its src, loading, alt and decoding; placeholder count.
    const container = renderCard({ imageUrl: IMAGE_URL });

    const images = container.querySelectorAll("img");
    expect(images.length).toBe(1);
    const image = images[0] as HTMLImageElement;
    expect(image.getAttribute("src")).toBe(IMAGE_URL);
    expect(image.getAttribute("loading")).toBe("lazy");
    expect(image.getAttribute("alt")).toBe("");
    expect(image.getAttribute("decoding")).toBe("async");
    expect(container.querySelectorAll(".title-card__placeholder").length).toBe(
      0,
    );
  });

  it("shows a hidden placeholder with the title's initials and the seed's variant when there is no image URL", () => {
    // Asserts: img count; placeholder count, variant class, aria-hidden and textContent.
    const container = renderCard();

    expect(container.querySelectorAll("img").length).toBe(0);
    const placeholders = container.querySelectorAll(".title-card__placeholder");
    expect(placeholders.length).toBe(1);
    const placeholder = placeholders[0] as HTMLElement;
    expect(
      placeholder.classList.contains(
        `title-card__placeholder--${placeholderVariant(SEED)}`,
      ),
    ).toBe(true);
    expect(placeholder.getAttribute("aria-hidden")).toBe("true");
    expect(placeholder.textContent).toContain(TITLE_INITIALS);
  });

  it("replaces an image that fails to load with the placeholder", () => {
    // Asserts: img and placeholder counts after the error event; the placeholder's variant class.
    const container = renderCard({ imageUrl: IMAGE_URL });
    const image = container.querySelector("img");
    expect(image).not.toBeNull();

    fireEvent.error(image as HTMLImageElement);

    expect(container.querySelectorAll("img").length).toBe(0);
    const placeholders = container.querySelectorAll(".title-card__placeholder");
    expect(placeholders.length).toBe(1);
    expect(
      (placeholders[0] as HTMLElement).classList.contains(
        `title-card__placeholder--${placeholderVariant(SEED)}`,
      ),
    ).toBe(true);
  });

  it("offers Play and More info links named after the title, out of the tab order", () => {
    // Asserts: href and tabindex of the Play link and of the More info link.
    renderCard({ infoHref: INFO_HREF });

    const play = screen.getByRole("link", { name: `Play ${TITLE}` });
    expect(play.getAttribute("href")).toBe(PLAY_HREF);
    expect(play.getAttribute("tabindex")).toBe("-1");
    const info = screen.getByRole("link", { name: `More info about ${TITLE}` });
    expect(info.getAttribute("href")).toBe(INFO_HREF);
    expect(info.getAttribute("tabindex")).toBe("-1");
  });

  it("offers no More info link without infoHref", () => {
    // Asserts: count of links named "More info…"; the Play link's href.
    renderCard();

    expect(screen.queryAllByRole("link", { name: /^More info/ }).length).toBe(
      0,
    );
    expect(
      screen.getByRole("link", { name: `Play ${TITLE}` }).getAttribute("href"),
    ).toBe(PLAY_HREF);
  });

  it("shows the year and the runtime", () => {
    // Asserts: the card's textContent contains the year and the formatted runtime.
    const container = renderCard({ year: 1949, durationSeconds: 5460.5 });

    const text = onlyArticle(container).textContent;
    expect(text).toContain("1949");
    expect(text).toContain("1 h 31 min");
  });

  it("shows only the first three of five genres, each in an isolate", () => {
    // Asserts: a bdi holds each of the first three genres; textContent lacks the last two.
    const container = renderCard({ genres: GENRES });

    const article = onlyArticle(container);
    const isolates = isolatedTexts(article);
    for (const genre of GENRES.slice(0, 3)) {
      expect(isolates, genre).toContain(genre);
    }
    for (const genre of GENRES.slice(3)) {
      expect(article.textContent, genre).not.toContain(genre);
    }
  });

  it.each<{ label: string; props: Partial<TitleCardProps> }>([
    { label: "omitted", props: {} },
    { label: "null", props: { year: null, durationSeconds: null, genres: [] } },
  ])(
    "shows no year, runtime or stray placeholder text when the details are $label",
    ({ props }) => {
      // Asserts: the card's textContent holds no digit, "min", "null", "undefined" or "NaN".
      const container = renderCard(props);

      const text = onlyArticle(container).textContent ?? "";
      expect(text).not.toMatch(/[0-9]/);
      expect(text).not.toContain("min");
      expect(text).not.toContain("null");
      expect(text).not.toContain("undefined");
      expect(text).not.toContain("NaN");
    },
  );

  it("shows a quarter watched as a decorative bar and as 25% watched in the link's name", () => {
    // Asserts: progressbar role count; the bar in the frame, its aria-hidden, role, aria-valuenow and fill width; the frame's name.
    const container = renderCard({ progress: 0.25 });

    expect(screen.queryAllByRole("progressbar").length).toBe(0);
    const bars = onlyFrame(container).querySelectorAll(".title-card__progress");
    expect(bars.length).toBe(1);
    const bar = bars[0] as HTMLElement;
    expect(bar.getAttribute("aria-hidden")).toBe("true");
    expect(bar.hasAttribute("role")).toBe(false);
    expect(bar.hasAttribute("aria-valuenow")).toBe(false);
    expect(
      bar.querySelector<HTMLElement>(".title-card__progress-fill")?.style.width,
    ).toBe("25%");
    expect(frameName()).toBe(`${TITLE}, 25% watched`);
  });

  it.each([
    { progress: 1.7, percent: "100" },
    { progress: -1, percent: "0" },
  ])(
    "clamps a progress of $progress to $percent% watched",
    ({ progress, percent }) => {
      // Asserts: the frame's accessible name.
      renderCard({ progress });

      expect(frameName()).toBe(`${TITLE}, ${percent}% watched`);
    },
  );

  it.each<{ label: string; props: Partial<TitleCardProps> }>([
    { label: "NaN", props: { progress: Number.NaN } },
    { label: "omitted", props: {} },
  ])("shows no progress bar when progress is $label", ({ props }) => {
    // Asserts: the number of .title-card__progress elements; the frame's name lacks "watched".
    const container = renderCard(props);

    expect(container.querySelectorAll(".title-card__progress").length).toBe(0);
    expect(frameName()).not.toContain("watched");
  });

  it("shows the episode label and names the main link with it and the title", () => {
    // Asserts: the card's textContent contains the label; the frame's accessible name contains label and title.
    const container = renderCard({ episodeLabel: "S2:E4" });

    expect(onlyArticle(container).textContent).toContain("S2:E4");
    const name = frameName();
    expect(name).toContain("S2:E4");
    expect(name).toContain(TITLE);
  });

  it.each<{
    edge: "start" | "end" | undefined;
    startClass: boolean;
    endClass: boolean;
  }>([
    { edge: undefined, startClass: false, endClass: false },
    { edge: "start", startClass: true, endClass: false },
    { edge: "end", startClass: false, endClass: true },
  ])(
    "marks the article as a row's $edge edge only when edge is $edge",
    ({ edge, startClass, endClass }) => {
      // Asserts: the article's title-card--edge-start and title-card--edge-end classes.
      const container = renderCard(edge === undefined ? {} : { edge });

      const article = onlyArticle(container);
      expect(article.classList.contains("title-card--edge-start")).toBe(
        startClass,
      );
      expect(article.classList.contains("title-card--edge-end")).toBe(endClass);
    },
  );

  it("marks the frame loaded only once its load event fires", () => {
    // Asserts: img.title-card__image's title-card__image--loaded class before and after the load event.
    const container = renderCard({ imageUrl: IMAGE_URL });
    const image = container.querySelector("img.title-card__image");
    expect(image).not.toBeNull();
    expect(image?.classList.contains(LOADED)).toBe(false);

    fireEvent.load(image as HTMLImageElement);

    expect(
      container
        .querySelector("img.title-card__image")
        ?.classList.contains(LOADED),
    ).toBe(true);
  });

  it("drops the loaded mark for a new frame until that frame loads", () => {
    // Asserts: after a rerender with another imageUrl, the img's src and loaded class; the class after its load event.
    const { container, rerender } = render(
      <TitleCard
        title={TITLE}
        href={HREF}
        playHref={PLAY_HREF}
        placeholderSeed={SEED}
        imageUrl={IMAGE_URL}
      />,
    );
    fireEvent.load(
      container.querySelector("img.title-card__image") as HTMLImageElement,
    );

    rerender(
      <TitleCard
        title={TITLE}
        href={HREF}
        playHref={PLAY_HREF}
        placeholderSeed={SEED}
        imageUrl={OTHER_IMAGE_URL}
      />,
    );

    const image = container.querySelector("img.title-card__image");
    expect(image?.getAttribute("src")).toBe(OTHER_IMAGE_URL);
    expect(image?.classList.contains(LOADED)).toBe(false);

    fireEvent.load(image as HTMLImageElement);

    expect(
      container
        .querySelector("img.title-card__image")
        ?.classList.contains(LOADED),
    ).toBe(true);
  });

  it("shows markup in a title as text", () => {
    // Asserts: count of <b> elements; a bdi holds the markup verbatim.
    const container = renderCard({ title: "<b>x</b>" });

    expect(container.querySelectorAll("b").length).toBe(0);
    expect(isolatedTexts(onlyArticle(container))).toContain("<b>x</b>");
  });
});

describe("TitleCard shape (#86)", () => {
  it.each<{ shape: CardShape | undefined; portrait: boolean }>([
    { shape: undefined, portrait: false },
    { shape: "landscape", portrait: false },
    { shape: "portrait", portrait: true },
  ])(
    "marks the article title-card--portrait only for shape $shape when portrait is $portrait",
    ({ shape, portrait }) => {
      // Asserts: the article's title-card and title-card--portrait classes.
      const container = renderCard(shape === undefined ? {} : { shape });

      const article = onlyArticle(container);
      expect(article.classList.contains("title-card")).toBe(true);
      expect(article.classList.contains("title-card--portrait")).toBe(portrait);
    },
  );

  it.each<{ imageAnchor: "top" | undefined; anchored: boolean }>([
    { imageAnchor: undefined, anchored: false },
    { imageAnchor: "top", anchored: true },
  ])(
    "marks the article title-card--anchor-top only for imageAnchor $imageAnchor",
    ({ imageAnchor, anchored }) => {
      // Asserts: the article's title-card--anchor-top class.
      const container = renderCard(
        imageAnchor === undefined ? {} : { imageAnchor },
      );

      expect(
        onlyArticle(container).classList.contains("title-card--anchor-top"),
      ).toBe(anchored);
    },
  );

  it.each<{ shape: CardShape }>([
    { shape: "landscape" },
    { shape: "portrait" },
  ])(
    "keeps its link, picture, label and actions on a $shape card",
    ({ shape }) => {
      // Asserts: the frame's href; the img's src; the .title-card__title text; the Play and More info hrefs.
      const container = renderCard({
        shape,
        imageUrl: IMAGE_URL,
        infoHref: INFO_HREF,
      });

      expect(onlyFrame(container).getAttribute("href")).toBe(HREF);
      expect(container.querySelector("img")?.getAttribute("src")).toBe(
        IMAGE_URL,
      );
      expect(container.querySelector(".title-card__title")?.textContent).toBe(
        TITLE,
      );
      expect(
        screen
          .getByRole("link", { name: `Play ${TITLE}` })
          .getAttribute("href"),
      ).toBe(PLAY_HREF);
      expect(
        screen
          .getByRole("link", { name: `More info about ${TITLE}` })
          .getAttribute("href"),
      ).toBe(INFO_HREF);
    },
  );
});

/** A card's link a test taps, found once the card is rendered. */
interface CardLink {
  /** What the test calls the link. */
  link: string;
  /** Renders a card and returns the link. */
  find: () => HTMLElement;
}

/** The links of a card that open the player: Play, and the card itself when it resumes a title. */
const PLAYER_LINKS: CardLink[] = [
  {
    link: "Play",
    find: () => {
      renderCard();
      return screen.getByRole("link", { name: `Play ${TITLE}` });
    },
  },
  {
    link: "the card leading to the player",
    find: () => onlyFrame(renderCard({ href: PLAY_HREF })),
  },
];

describe("TitleCard full screen in the tap (#57)", () => {
  it.each(PLAYER_LINKS)(
    "asks for the document element's full screen from $link on a touch device",
    ({ find }) => {
      // Asserts: requestFullscreen's call count and the element called on; the click's default not prevented.
      stubDevice("touch");
      const { request } = stubElementFullscreen();

      const navigates = fireEvent.click(find());

      expect(request).toHaveBeenCalledTimes(1);
      expect(request.mock.contexts[0]).toBe(document.documentElement);
      expect(navigates).toBe(true);
    },
  );

  it.each<CardLink>([
    {
      link: "More info",
      find: () => {
        renderCard({ infoHref: INFO_HREF });
        return screen.getByRole("link", { name: `More info about ${TITLE}` });
      },
    },
    {
      link: "the card leading to the title's detail",
      find: () => onlyFrame(renderCard()),
    },
  ])("asks nothing from $link on a touch device", ({ find }) => {
    // Asserts: requestFullscreen's call count (none); the click's default not prevented.
    stubDevice("touch");
    const { request } = stubElementFullscreen();

    const navigates = fireEvent.click(find());

    expect(request).not.toHaveBeenCalled();
    expect(navigates).toBe(true);
  });

  it.each(PLAYER_LINKS)("asks nothing from $link on a desktop", ({ find }) => {
    // Asserts: requestFullscreen's call count (none).
    stubDevice("desktop");
    const { request } = stubElementFullscreen();

    fireEvent.click(find());

    expect(request).not.toHaveBeenCalled();
  });
});
