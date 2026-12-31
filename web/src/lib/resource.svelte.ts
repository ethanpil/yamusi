import { live } from './live.svelte';

/** Something that a page loads once, such as an album. Show it with Loaded. */
export class Resource<T> {
  data = $state.raw<T | null>(null);
  /** Why it didn't load, or null. */
  problem = $state.raw<Error | null>(null);

  #load: () => Promise<T>;
  #round = 0;

  constructor(load: () => Promise<T>) {
    this.#load = load;
  }

  /** Loads it, or loads it again. Old data stays until then. */
  load = async (): Promise<void> => {
    const round = ++this.#round;
    try {
      const data = await this.#load();
      if (round !== this.#round) return;
      this.data = data;
      this.problem = null;
    } catch (error) {
      if (round === this.#round) this.problem = error as Error;
    }
  };
}

/**
 * Loads something for a component, again when a value that `load` reads before its first await
 * changes, and again when the server says that one of the topics changed. Call it while the
 * component starts.
 *
 *   const album = resource(() =>
 *     call(api.GET('/api/v1/library/albums/{id}', { params: { path: { id: params.id ?? '' } } })));
 */
export function resource<T>(load: () => Promise<T>, topics = ['library']): Resource<T> {
  const result = new Resource(load);
  $effect(() => {
    result.data = null;
    result.problem = null; // It belongs to what was there before.
    void result.load();
  });
  $effect(() => live.onChanged(topics, () => void result.load()));
  return result;
}
