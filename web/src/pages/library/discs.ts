import type { Track } from '$lib/api/types';
import { quality } from '$lib/format';

export interface Disc {
  number: number;
  tracks: Track[];
}

/** The songs of an album by disc, in the order they come. */
export function discs(tracks: Track[]): Disc[] {
  const all: Disc[] = [];
  for (const track of tracks) {
    const number = track.disc ?? 0;
    const last = all.at(-1);
    if (last?.number === number) last.tracks.push(track);
    else all.push({ number, tracks: [track] });
  }
  return all;
}

/** What all the files have in common: the quality, or at least the format. Else empty. */
export function commonQuality(tracks: Track[]): string {
  return only(tracks.map(quality)) ?? only(tracks.map((track) => track.format.toUpperCase())) ?? '';
}

function only(texts: string[]): string | undefined {
  return new Set(texts).size === 1 ? texts[0] : undefined;
}
