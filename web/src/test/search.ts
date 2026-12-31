import type { SearchResult } from '../lib/api/types';

const none = { total: 0, more: false };

/** An answer of the search, which found only these. Counts are the lengths of the lists, if they aren't given. */
export function found({ counts, ...lists }: { [K in keyof SearchResult]?: unknown } = {}): SearchResult {
  const kinds = [
    'artists',
    'albums',
    'tracks',
    'genres',
    'folders',
    'playlists',
    'stations',
    'inputs',
    'scenes',
    'schedules',
    'announcements',
  ];
  const list = (kind: string) => (lists as Record<string, unknown[]>)[kind] ?? [];
  return {
    now: '2026-12-30T12:00:00Z',
    ...Object.fromEntries(kinds.map((kind) => [kind, list(kind)])),
    counts: {
      ...Object.fromEntries(kinds.map((kind) => [kind, { ...none, total: list(kind).length }])),
      ...(counts as object),
    },
  } as unknown as SearchResult;
}

export const song = (title: string, id = title) => ({ id, title, artist: 'Ann', album: 'X', duration: 9 });
export const genre = (name: string) => ({ id: name, name, trackCount: 2 });
export const folder = (name: string, parentName?: string, id = `${parentName}/${name}`) => ({ id, name, parentName, trackCount: 2 });
export const playlist = (name: string) => ({ id: name, name, trackCount: 2, duration: 9, automatic: false });
export const announcement = (name: string) => ({ id: name, name, duration: 4, audioUrl: `/media/${name}` });
export const foundInput = (name: string, receiverId: string, receiverName: string, id = 'hdmi1') => ({
  id,
  name,
  network: false,
  linkable: false,
  receiverId,
  receiverName,
});
