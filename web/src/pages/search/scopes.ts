import type { SearchResult } from '$lib/api/types';

export type Scope =
  | 'everything'
  | 'library'
  | 'playlists'
  | 'radio'
  | 'inputs'
  | 'scenes'
  | 'schedules'
  | 'announcements';

export const scopeNames: Record<Scope, string> = {
  everything: 'Everything',
  library: 'Library',
  playlists: 'Playlists',
  radio: 'Radio',
  inputs: 'Inputs',
  scenes: 'Scenes',
  schedules: 'Schedules',
  announcements: 'Announcements',
};

/** In the order of the menu. */
export const scopes = Object.keys(scopeNames) as Scope[];

type Kind = keyof SearchResult['counts'];

/** What the server finds for each scope. For everything, it's the sum of the others. */
const kinds: Record<Scope, Kind[]> = {
  everything: [],
  library: ['tracks', 'artists', 'albums', 'genres', 'folders'],
  playlists: ['playlists'],
  radio: ['stations'],
  inputs: ['inputs'],
  scenes: ['scenes'],
  schedules: ['schedules'],
  announcements: ['announcements'],
};

export const isScope = (text: string | null): text is Scope => !!text && Object.hasOwn(scopeNames, text);

const libraryPages = ['library', 'albums', 'artists', 'genres', 'folders'];

/** What people most likely look for on a page. */
export function scopeOf(path: string): Scope {
  const [first = '', ...below] = path.split('/').filter(Boolean);
  if (libraryPages.includes(first)) return 'library';
  if (first === 'playlists' && below.length) return 'everything'; // For songs to add to the open playlist.
  return isScope(first) ? first : 'everything';
}

/** How many matches there are, such as "12" or "1000+", or empty without any. The server doesn't count forever. */
export function countText({ counts }: SearchResult, ...of: Kind[]): string {
  const total = of.reduce((sum, kind) => sum + counts[kind].total, 0);
  return total ? `${total}${of.some((kind) => counts[kind].more) ? '+' : ''}` : '';
}

export const countIn = (result: SearchResult, ...of: Scope[]): string =>
  countText(result, ...of.flatMap((scope) => kinds[scope]));

/** Whether the server sent only a part of the matches. */
export const isCut = (result: SearchResult, scope: Scope): boolean =>
  kinds[scope].some((kind) => result.counts[kind].total > result[kind].length);
