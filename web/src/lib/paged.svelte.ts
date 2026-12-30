import { SvelteMap } from 'svelte/reactivity';
import type { PageOf } from './api/types';
import { live } from './live.svelte';

export const pageSize = 100;
/** Pages to keep per list. Those furthest from the screen go first. */
const maxPages = 40;
/** Lists to keep, so that Back shows them at once and at the same place. */
const maxLists = 12;

type Load<T> = (range: { offset: number; limit: number }) => Promise<PageOf<T>>;

interface Loaded<T> {
  items: T[];
  round: number;
}

/** A long list that loads page by page as people scroll. Show it with VirtualList. */
export class Paged<T> {
  /** Null until the first page arrives. */
  total = $state<number | null>(null);
  /** Goes up when the list is out of date. Pages of earlier rounds stay until they load again. */
  round = $state(0);

  #load: Load<T>;
  #pages = new SvelteMap<number, Loaded<T>>();
  #loading = new Map<number, number>();
  /** Why pages didn't load. */
  #problems = new SvelteMap<number, string>();
  /** The pages that are on the screen. */
  #needed = $state.raw({ first: 0, end: 0 });

  constructor(load: Load<T>) {
    this.#load = load;
  }

  /** Why a page on the screen didn't load, or empty. */
  get problem(): string {
    const { first, end } = this.#needed;
    for (const [page, problem] of this.#problems) if (page >= first && page <= end) return problem;
    return '';
  }

  /** The item at this position, or undefined while it loads. */
  at(index: number): T | undefined {
    return this.#pages.get(Math.floor(index / pageSize))?.items[index % pageSize];
  }

  /** Whether this position is on the screen or near it. Pages elsewhere can be out of date. */
  isNear(index: number): boolean {
    const page = Math.floor(index / pageSize);
    return page >= this.#needed.first && page <= this.#needed.end;
  }

  /** Loads what is missing between two positions, both included. */
  need(from: number, to: number): void {
    const last = Math.max(0, (this.total ?? 1) - 1);
    const first = Math.floor(Math.max(0, from) / pageSize);
    const end = Math.floor(Math.min(Math.max(from, to), last) / pageSize);
    this.#needed = { first, end };
    for (let page = first; page <= end; page++) void this.#fetch(page);
    this.#forget((first + end) / 2);
  }

  /** Tries again after a problem. */
  retry(): void {
    this.#problems.clear();
    this.round++;
  }

  /** Loads the list again. What is on the screen stays until then. */
  reload(): void {
    this.round++;
  }

  async #fetch(page: number): Promise<void> {
    const { round } = this;
    if (this.#pages.get(page)?.round === round || this.#loading.get(page) === round) return;
    this.#loading.set(page, round);
    try {
      const { items, total } = await this.#load({ offset: page * pageSize, limit: pageSize });
      if (this.round !== round) return;
      this.#pages.set(page, { items, round });
      this.total = total;
      this.#problems.delete(page);
    } catch (error) {
      if (this.round === round) this.#problems.set(page, (error as Error).message);
    } finally {
      if (this.#loading.get(page) === round) this.#loading.delete(page);
    }
  }

  #forget(middle: number): void {
    if (this.#pages.size <= maxPages) return;
    const distance = (page: number) => Math.abs(page - middle);
    const pages = [...this.#pages.keys()].sort((a, b) => distance(a) - distance(b));
    for (const page of pages.slice(maxPages)) this.#pages.delete(page);
  }
}

const lists = new Map<string, { list: Paged<unknown>; stop: () => void }>();

/**
 * The list with this key. It is kept for a while, so that Back is instant. The key must name
 * everything that load depends on, such as "albums/title". The list loads again when the server
 * says that one of the topics changed.
 *
 *   const list = $derived(paged(`albums/${sort}`, (query) =>
 *     call(api.GET('/api/v1/library/albums', { params: { query: { ...query, sort } } }))));
 */
export function paged<T>(key: string, load: Load<T>, topics = ['library']): Paged<T> {
  const kept = lists.get(key);
  const list = (kept?.list as Paged<T> | undefined) ?? new Paged(load);
  const stop = kept?.stop ?? live.onChanged(topics, () => list.reload());
  lists.delete(key); // Moves it to the end, because the first one goes first.
  lists.set(key, { list, stop });
  const [oldest] = lists;
  if (oldest && lists.size > maxLists) {
    oldest[1].stop();
    lists.delete(oldest[0]);
  }
  return list;
}
