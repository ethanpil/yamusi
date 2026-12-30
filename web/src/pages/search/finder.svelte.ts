import { api, call } from '$lib/api/client';
import type { SearchResult } from '$lib/api/types';

/** Shorter than the pause between two keys of most people, so that it feels instant. */
const pauseMs = 90;
const limit = 30;

/** Searches while people type. Only the answer to the latest text counts. */
export class Finder {
  /** The latest answer. It stays until the next one is here, so that nothing flickers. */
  result = $state.raw<SearchResult | null>(null);
  problem = $state('');

  /** Null after leave, so that find asks again. */
  #text: string | null = '';
  #timer: ReturnType<typeof setTimeout> | undefined;
  #request: AbortController | undefined;

  /** Whether the answer has nothing in it. */
  get empty(): boolean {
    const { result } = this;
    return (
      !!result &&
      !result.artists.length &&
      !result.albums.length &&
      !result.tracks.length &&
      !result.playlists.length &&
      !result.stations.length
    );
  }

  find(text: string): void {
    const wanted = text.trim();
    if (wanted === this.#text) return;
    this.#text = wanted;
    clearTimeout(this.#timer);
    this.#request?.abort();
    if (!wanted) {
      this.result = null;
      this.problem = '';
      return;
    }
    // The first letter doesn't wait.
    this.#timer = setTimeout(this.load, this.result ? pauseMs : 0);
  }

  /** The page closes. The answer stays, but it can be out of date when the page opens again. */
  leave(): void {
    this.#text = null;
  }

  /** Searches again, such as after the library changed. */
  load = async (): Promise<void> => {
    const q = this.#text;
    if (!q) return;
    this.#request?.abort();
    const { signal } = (this.#request = new AbortController());
    try {
      const params = { query: { q, limit } };
      const result = await call(api.GET('/api/v1/library/search', { params, signal }));
      if (signal.aborted) return;
      this.result = result;
      this.problem = '';
    } catch (error) {
      if (signal.aborted) return;
      this.result = null;
      this.problem = (error as Error).message;
    }
  };
}

/** Stays while people look at other pages, so that Back shows the results at once. */
export const finder = new Finder();
