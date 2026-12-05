/**
 * Stand-in video frames for stories: never a request to a server, and never
 * a real title's image.
 */

/**
 * Draws a 16:9 stand-in "frame" as an inline SVG `data:` URL: a dusky
 * two-hue gradient with a soft light, so a story looks like a card over a
 * film still. The client's CSP admits `data:` images (`img-src 'self' data:`).
 *
 * @param hue - The main hue, in degrees.
 * @param accentHue - The hue of the light, in degrees.
 * @returns The `data:image/svg+xml` URL.
 *
 * @example
 * ```tsx
 * <TitleCard imageUrl={fixtureFrame(250, 30)} ... />
 * ```
 */
export function fixtureFrame(hue: number, accentHue: number): string {
  const svg = [
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 180">',
    "<defs>",
    `<linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="hsl(${hue} 45% 32%)"/><stop offset="1" stop-color="hsl(${hue} 50% 8%)"/></linearGradient>`,
    `<radialGradient id="l" cx="0.7" cy="0.3" r="0.6"><stop offset="0" stop-color="hsl(${accentHue} 80% 70% / 0.55)"/><stop offset="1" stop-color="hsl(${accentHue} 80% 70% / 0)"/></radialGradient>`,
    "</defs>",
    '<rect width="320" height="180" fill="url(#g)"/>',
    '<rect width="320" height="180" fill="url(#l)"/>',
    `<path d="M0 150 Q80 110 160 140 T320 125 V180 H0Z" fill="hsl(${hue} 40% 5% / 0.8)"/>`,
    "</svg>",
  ].join("");
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}
