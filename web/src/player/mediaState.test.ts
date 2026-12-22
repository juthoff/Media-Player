/**
 * Tests for `mediaState`: `INITIAL_MEDIA`, the state the overlay draws before
 * the `<video>` reports anything, `bufferedEnd`, the end of the buffered range
 * the scrubber draws, and `mediaStateOf`, the element's state read after one
 * of its events (#1553).
 *
 * The functions read nothing of an element but a few properties, so each
 * element is a plain object carrying them, and its `buffered` a stand-in that
 * throws for an index outside its ranges, as a real `TimeRanges` does.
 *
 * Scenarios and the attributes each one checks:
 * 1. Before anything is reported the overlay draws a paused, unmuted video at
 *    full volume and no length: every field of `INITIAL_MEDIA`, which holds
 *    no `waiting` (#63).
 * 2. Nothing buffered ends at 0: `bufferedEnd`'s result for an empty
 *    `buffered`, and for an element with none at all.
 * 3. The range holding the position wins over the last one: the result for a
 *    position inside the middle of three ranges.
 * 4. A position on a range's edge is inside it: the result for a position on
 *    a range's start and on another's end.
 * 5. A position outside every range falls back to the last range's end: the
 *    result for a position between two ranges, before the first and after the
 *    last.
 * 6. One range is read as both the holding and the last one: the result for a
 *    position inside it and one outside it.
 * 7. `mediaStateOf` mirrors the element, and nothing but the element: every
 *    field for a playing element, no `waiting` among them (#63), and
 *    `playing` for a paused one.
 * 8. An unknown or endless length or position reads as 0: `duration` for
 *    NaN and Infinity, `currentTime` for NaN.
 * 9. A player mounted on an element a run of episodes shares starts from the
 *    element's own volume and mute, and from nothing else of it (#123): every
 *    field of `initialMediaOf` for a muted element at volume 0.4 that is
 *    playing, mid-film, with a length and buffered ranges (`playing` false,
 *    `currentTime`, `duration` and `bufferedEnd` 0, `volume` 0.4, `muted`
 *    true).
 * 10. A fresh element starts as `INITIAL_MEDIA`: every field of
 *     `initialMediaOf` for a newly created `<video>`.
 *
 * Out of scope: `seconds` itself (`mediaSeconds.test.ts`), which media
 * events `Player` reads the state after and how the overlay draws it
 * (`Player.test.tsx`), and whether the video waits for data, which the
 * element cannot say and `useStallWatch` decides (`useStallWatch.test.ts`).
 */
import { describe, expect, it } from "vitest";

import {
  bufferedEnd,
  INITIAL_MEDIA,
  initialMediaOf,
  mediaStateOf,
} from "./mediaState";

/** The element properties the functions read. */
interface ElementValues {
  /** `HTMLMediaElement.paused`. */
  paused: boolean;
  /** `HTMLMediaElement.currentTime`. */
  currentTime: number;
  /** `HTMLMediaElement.duration`. */
  duration: number;
  /** `HTMLMediaElement.volume`. */
  volume: number;
  /** `HTMLMediaElement.muted`. */
  muted: boolean;
  /** `HTMLMediaElement.buffered`; left out for an element without one. */
  buffered?: TimeRanges;
}

/** A paused, unmuted element at full volume, 0 s into a 100 s video, with nothing buffered. */
const ELEMENT: ElementValues = {
  paused: true,
  currentTime: 0,
  duration: 100,
  volume: 1,
  muted: false,
  buffered: timeRanges([]),
};

/**
 * A stand-in `TimeRanges` holding `ranges`, which throws for an index outside
 * them as the browser's does.
 *
 * @param ranges - Each range's start and end, in seconds, in order.
 * @returns The stand-in.
 */
function timeRanges(
  ranges: readonly (readonly [number, number])[],
): TimeRanges {
  /**
   * Returns one range, as `start` and `end` read it.
   *
   * @param index - Which range.
   * @returns Its start and end.
   * @throws RangeError when there is no range at `index`.
   */
  const at = (index: number): readonly [number, number] => {
    const range = ranges[index];
    if (range === undefined) {
      throw new RangeError(`no range at index ${index}`);
    }
    return range;
  };
  return {
    length: ranges.length,
    start: (index: number) => at(index)[0],
    end: (index: number) => at(index)[1],
  };
}

/**
 * A stand-in element: {@link ELEMENT} with `values` over it.
 *
 * @param values - The properties that differ from it.
 * @returns The element, typed as the functions take it.
 */
function element(values: Partial<ElementValues>): HTMLVideoElement {
  return { ...ELEMENT, ...values } as unknown as HTMLVideoElement;
}

/** Three buffered ranges with gaps between them: 0–10, 20–30 and 40–50. */
const THREE_RANGES = timeRanges([
  [0, 10],
  [20, 30],
  [40, 50],
]);

describe("INITIAL_MEDIA", () => {
  it("is a paused, unmuted video at full volume with no position, length or buffer", () => {
    // Asserts: every field of INITIAL_MEDIA (no waiting among them).
    // Strict: toEqual would pass a leftover waiting key holding undefined.
    expect(INITIAL_MEDIA).toStrictEqual({
      playing: false,
      currentTime: 0,
      duration: 0,
      bufferedEnd: 0,
      volume: 1,
      muted: false,
    });
  });
});

describe("bufferedEnd", () => {
  it("is 0 when nothing is buffered", () => {
    // Asserts: the result for an empty buffered.
    expect(bufferedEnd(element({ buffered: timeRanges([]) }))).toBe(0);
  });

  it("is 0 for an element without a buffered list", () => {
    // Asserts: the result for an element whose buffered is undefined.
    expect(bufferedEnd(element({ buffered: undefined }))).toBe(0);
  });

  it("is the end of the range around the position, not of the last range", () => {
    // Asserts: the result for a position inside the middle range.
    expect(
      bufferedEnd(element({ buffered: THREE_RANGES, currentTime: 25 })),
    ).toBe(30);
  });

  it.each([
    { edge: "a range's start", currentTime: 20, end: 30 },
    { edge: "a range's end", currentTime: 10, end: 10 },
  ])("counts a position on $edge as inside it", ({ currentTime, end }) => {
    // Asserts: the result.
    expect(bufferedEnd(element({ buffered: THREE_RANGES, currentTime }))).toBe(
      end,
    );
  });

  it.each([
    { where: "between two ranges", currentTime: 15 },
    { where: "after the last range", currentTime: 60 },
  ])("is the last range's end for a position $where", ({ currentTime }) => {
    // Asserts: the result.
    expect(bufferedEnd(element({ buffered: THREE_RANGES, currentTime }))).toBe(
      50,
    );
  });

  it("is the last range's end for a position before the first range", () => {
    // Asserts: the result for a position before a range starting at 5.
    const buffered = timeRanges([
      [5, 10],
      [20, 30],
    ]);

    expect(bufferedEnd(element({ buffered, currentTime: 2 }))).toBe(30);
  });

  it.each([
    { where: "inside it", currentTime: 4 },
    { where: "outside it", currentTime: 9 },
  ])("is a single range's end for a position $where", ({ currentTime }) => {
    // Asserts: the result.
    const buffered = timeRanges([[2, 6]]);

    expect(bufferedEnd(element({ buffered, currentTime }))).toBe(6);
  });
});

describe("mediaStateOf", () => {
  it("mirrors a playing element's position, length, buffer, volume and mute, and nothing else", () => {
    // Asserts: every field of the result (no waiting among them).
    const video = element({
      paused: false,
      currentTime: 25,
      duration: 5400,
      volume: 0.4,
      muted: true,
      buffered: THREE_RANGES,
    });

    // Strict: toEqual would pass a leftover waiting key holding undefined.
    expect(mediaStateOf(video)).toStrictEqual({
      playing: true,
      currentTime: 25,
      duration: 5400,
      bufferedEnd: 30,
      volume: 0.4,
      muted: true,
    });
  });

  it("reads a paused element as not playing", () => {
    // Asserts: playing.
    expect(mediaStateOf(element({ paused: true })).playing).toBe(false);
  });

  it.each([
    { label: "an unknown", duration: Number.NaN },
    { label: "an endless", duration: Number.POSITIVE_INFINITY },
  ])("reads $label length as 0", ({ duration }) => {
    // Asserts: duration.
    expect(mediaStateOf(element({ duration })).duration).toBe(0);
  });

  it("reads an unknown position as 0", () => {
    // Asserts: currentTime.
    expect(mediaStateOf(element({ currentTime: Number.NaN })).currentTime).toBe(
      0,
    );
  });
});

describe("initialMediaOf", () => {
  it("takes a shared element's volume and mute, and not its play state, position, length or buffer", () => {
    // Asserts: every field of the result (only volume and muted from the element).
    const video = element({
      paused: false,
      currentTime: 25,
      duration: 5400,
      volume: 0.4,
      muted: true,
      buffered: THREE_RANGES,
    });

    // Strict: toEqual would pass a leftover key holding undefined.
    expect(initialMediaOf(video)).toStrictEqual({
      playing: false,
      currentTime: 0,
      duration: 0,
      bufferedEnd: 0,
      volume: 0.4,
      muted: true,
    });
  });

  it("is INITIAL_MEDIA for a fresh element", () => {
    // Asserts: every field of the result for a newly created <video>.
    const video = document.createElement("video");

    expect(initialMediaOf(video)).toStrictEqual(INITIAL_MEDIA);
  });
});
