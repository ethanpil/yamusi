/** The sizes that the server makes, in pixels. */
const sizes = [160, 320, 480, 640, 1200];

/** Addresses without a picture. Lists that scroll back and forth would ask for them each time. */
const missing = new Set<string>();

/** The address of a picture that is sharp at this many CSS pixels on this screen. */
export function artAt(url: string, pixels: number): string {
  if (!url.startsWith('/api/v1/art/')) return url; // Receivers have covers of one size.
  const need = pixels * Math.min(devicePixelRatio || 1, 3);
  const size = sizes.find((size) => size >= need * 0.9) ?? sizes.at(-1);
  return `${url}${url.includes('?') ? '&' : '?'}size=${size}`;
}

export function hasArt(url: string | undefined): url is string {
  return !!url && !missing.has(url);
}

/** Notes that there is no picture. The address changes when pictures do, so this stays right. */
export function noArt(url: string): void {
  if (missing.size > 5000) missing.clear();
  missing.add(url);
}

/** A number that is always the same for the same text, to give things without a cover a look. */
export function hash(text: string): number {
  let value = 7;
  for (const char of text) value = (value * 31 + (char.codePointAt(0) ?? 0)) >>> 0;
  return value;
}
