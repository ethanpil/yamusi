import { router } from '$lib/router.svelte';

/** How lists can be sorted, with the words for it. */
const names = {
  title: 'Title',
  artist: 'Artist',
  album: 'Album',
  year: 'Year',
  added: 'Recently added',
} as const;

export type SortKey = keyof typeof names;

/**
 * The order of one list. This browser remembers it, except for one that comes from a link, such as
 * /library/albums?sort=added.
 */
export class Sort<K extends SortKey> {
  readonly options: { value: K; label: string }[];
  #storage: string;
  #chosen = $state.raw<K>() as K;

  constructor(name: string, keys: readonly [K, ...K[]]) {
    this.#storage = `sort.${name}`;
    this.options = keys.map((value) => ({ value, label: names[value] }));
    this.#chosen = this.#known(stored(this.#storage)) ?? keys[0];
  }

  get key(): K {
    return this.#known(router.query.get('sort')) ?? this.#chosen;
  }

  set key(key: K) {
    this.#chosen = key;
    try {
      localStorage.setItem(this.#storage, key);
    } catch {
      // Without storage, it lasts until the page closes.
    }
    if (router.query.has('sort')) router.go(router.path, { replace: true });
  }

  #known(text: string | null): K | undefined {
    return this.options.find(({ value }) => value === text)?.value;
  }
}

function stored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export const albumSort = new Sort('albums', ['title', 'artist', 'year', 'added']);
export const songSort = new Sort('songs', ['title', 'artist', 'album', 'added']);
