// What people can do with things that hold songs: albums, artists, genres, folders, playlists.
import { actions, type Playable } from '$lib/actions.svelte';
import type { Album } from '$lib/api/types';
import { Paged } from '$lib/paged.svelte';
import { playlists } from '$lib/playlists.svelte';
import { router } from '$lib/router.svelte';
import type { MenuItem } from '$lib/ui/Menu.svelte';

/** Playlists that yamusi keeps by itself. */
export const favorites: Playable = { kind: 'playlist', id: 'favorites', title: 'Favorites' };
export const allSongs: Playable = { kind: 'playlist', id: 'songs', title: 'All songs' };

export const play = (item: Playable) => void actions.play(item);
export const shuffle = (item: Playable) => void actions.play({ ...item, shuffle: true });

/** The menu of all these things. The first entries are for places that have no Shuffle button. */
export function itemMenu(item: Playable, first: MenuItem[] = []): MenuItem[] {
  return [
    ...first,
    { label: 'Play next', run: () => void actions.play(item, 'next') },
    { label: 'Add to queue', run: () => void actions.play(item, 'end') },
    { label: 'Add to playlist', run: () => void playlists.add(item) },
  ];
}

/** The menu on a card or row, which has a button only for Play. */
export const cardMenu = (item: Playable): MenuItem[] =>
  itemMenu(item, [{ label: 'Shuffle', run: () => shuffle(item) }]);

/** The same for an album, which also leads to its artist. */
export function albumMenu({ id, title, artistId }: Album): MenuItem[] {
  const artist = `/artists/${artistId}`;
  return [
    ...cardMenu({ kind: 'album', id, title }),
    ...(artistId && router.path !== artist
      ? [{ label: 'Go to artist', run: () => router.go(artist) }]
      : []),
  ];
}

/** Lets VirtualList show items that are here already. */
export function listOf<T>(items: T[]): Paged<T> {
  return new Paged(async ({ offset, limit }) => ({
    items: items.slice(offset, offset + limit),
    total: items.length,
  }));
}
