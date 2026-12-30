import { SvelteSet } from 'svelte/reactivity';
import { live } from './live.svelte';

/** The sizes that the server makes, in pixels. */
const sizes = [160, 320, 480, 640, 1200];

/** Addresses without a picture. Lists that scroll back and forth would ask for them each time. */
const missing = new SvelteSet<string>();
/** Those that failed for another reason, such as a lost connection. They get another chance after it. */
const doubtful = new Set<string>();

// Covers that are on the screen try again, too, because the set is reactive.
live.onChanged([], () => {
  for (const url of doubtful) missing.delete(url);
  doubtful.clear();
});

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

/**
 * Notes that a picture didn't load. An image doesn't say why, so this asks. If there is none, that
 * stays right, because the address changes when pictures do.
 */
export async function noArt(url: string): Promise<void> {
  if (missing.has(url)) return; // It is on the screen more than once.
  if (missing.size > 5000) missing.clear();
  missing.add(url);
  const answer = await fetch(url, { method: 'HEAD' }).catch(() => null);
  if (answer?.status === 404) return;
  // It's there again already. Only once, because the picture itself can be broken.
  if (answer?.ok && !doubtful.has(url)) missing.delete(url);
  doubtful.add(url);
}

/** A number that is always the same for the same text, to give things without a cover a look. */
export function hash(text: string): number {
  let value = 7;
  for (const char of text) value = (value * 31 + (char.codePointAt(0) ?? 0)) >>> 0;
  return value;
}
