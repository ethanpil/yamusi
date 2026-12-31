import { api, call } from '$lib/api/client';
import type { FoundStation } from '$lib/api/types';
import { toasts } from '$lib/toasts.svelte';

/** What to look for. Without anything, these are popular stations. */
export interface Wanted {
  q: string;
  country: string;
  tag: string;
}

/** Volunteers run the servers, so this waits for a short pause in the typing. */
const pauseMs = 250;
const limit = 50;
/** How long the answer to the text before may stay. */
const patienceMs = 800;

/** Searches stations while people type. Only the answer to the latest text counts. */
export class StationFinder {
  /** The latest answer. It stays until the next one is here, so that nothing flickers. */
  items = $state.raw<FoundStation[] | null>(null);
  more = $state(false);
  problem = $state('');
  /** The answer takes so long that the one before would look like it. */
  slow = $state(false);
  /** The next page is on its way. */
  adding = $state(false);

  #wanted: Wanted | null = null;
  /** The items don't belong to what is wanted now, so the next page of it doesn't fit, and "No matches" can be wrong. */
  outdated = $state(true);
  /** How many the server went through. It leaves out broken entries, so items can be fewer. */
  #offset = 0;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #patience: ReturnType<typeof setTimeout> | undefined;
  #request: AbortController | undefined;

  find(wanted: Wanted): void {
    const q = wanted.q.trim();
    const old = this.#wanted;
    if (old && old.q === q && old.country === wanted.country && old.tag === wanted.tag) return;
    const typed = !!old && old.q !== q;
    this.#wanted = { ...wanted, q };
    this.outdated = true;
    this.leave();
    this.#timer = setTimeout(this.load, typed ? pauseMs : 0);
    this.#patience = setTimeout(() => (this.slow = true), patienceMs);
  }

  leave(): void {
    clearTimeout(this.#timer);
    clearTimeout(this.#patience);
    this.#request?.abort();
    this.adding = false;
  }

  load = async (): Promise<void> => {
    this.#offset = 0;
    await this.#ask((items) => {
      this.items = items;
      this.outdated = false;
    });
  };

  add = async (): Promise<void> => {
    if (this.adding || this.outdated || !this.more) return;
    await this.#ask((items) => {
      const known = new Set(this.items?.map((station) => station.id));
      this.items = [...(this.items ?? []), ...items.filter((station) => !known.has(station.id))];
    }, true);
  };

  async #ask(show: (items: FoundStation[]) => void, adding = false): Promise<void> {
    if (!this.#wanted) return;
    this.#request?.abort();
    const { signal } = (this.#request = new AbortController());
    this.adding = adding;
    const { q, country, tag } = this.#wanted;
    const query = {
      q: q || undefined,
      country: country || undefined,
      tag: tag || undefined,
      offset: this.#offset,
      limit,
    };
    try {
      const { items, more } = await call(
        api.GET('/api/v1/stations/search', { params: { query }, signal }),
      );
      if (signal.aborted) return;
      show(items);
      this.more = more;
      this.#offset += limit;
      this.problem = '';
    } catch (error) {
      if (signal.aborted) return;
      // The stations that are here already stay.
      if (adding) toasts.error(error);
      else this.problem = (error as Error).message;
    } finally {
      // What aborted it goes on, with a patience of its own.
      if (!signal.aborted) {
        this.adding = false;
        clearTimeout(this.#patience);
        this.slow = false;
      }
    }
  }
}
