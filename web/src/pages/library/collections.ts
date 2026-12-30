// What people can do with things that hold songs: albums, artists, genres, folders, playlists.
import { actions, type Playable } from '$lib/actions.svelte';
import { Paged } from '$lib/paged.svelte';
import { playlists } from '$lib/playlists.svelte';
import type { MenuItem } from '$lib/ui/Menu.svelte';

/** Playlists that yamusi keeps by itself. */
export const favorites: Playable = { kind: 'playlist', id: 'favorites', title: 'Favorites' };
export const allSongs: Playable = { kind: 'playlist', id: 'songs', title: 'All songs' };

export const play = (item: Playable) => void actions.play(item);
export const shuffle = (item: Playable) => void actions.play({ ...item, shuffle: true });

/** The menu of all these things. The first entries are for rows that have no Shuffle button. */
export function itemMenu(item: Playable, first: MenuItem[] = []): MenuItem[] {
  return [
    ...first,
    { label: 'Play next', run: () => void actions.play(item, 'next') },
    { label: 'Add to queue', run: () => void actions.play(item, 'end') },
    { label: 'Add to playlist', run: () => void playlists.add(item) },
  ];
}

/** Lets VirtualList show items that are here already. */
export function listOf<T>(items: T[]): Paged<T> {
  return new Paged(async ({ offset, limit }) => ({
    items: items.slice(offset, offset + limit),
    total: items.length,
  }));
}
