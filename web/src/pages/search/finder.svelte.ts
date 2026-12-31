import { api, call } from '$lib/api/client';
import type { SearchResult } from '$lib/api/types';

/** Shorter than the pause between two keys of most people, so that it feels instant. */
const pauseMs = 90;
/** How many of each kind come first, and at most. */
const few = 30;
export const most = 100;

/**
 * What finds more with another letter. In Hebrew and Arabic, the server looks behind prefixes from the second letter
 * on, and a Korean syllable changes while people type it. Signs alone find little.
 */
const growing = /(^[^\p{L}\p{N}]*|(^|[^\p{L}\p{M}])[\p{Script=Hebrew}\p{Script=Arabic}]\p{M}*|\p{Script=Hangul})$/u;
/** The server leaves out an article as soon as a word follows, so "the b" can find more than "the". */
const newWord = /[^\p{L}\p{M}\p{N}]/u;

/** Searches while people type. Only the answer to the latest text counts. */
export class Finder {
  /** The latest answer. It stays until the next one is here, so that nothing flickers. */
  result = $state.raw<SearchResult | null>(null);
  /** The words that the answer belongs to. */
  words = $state('');
  problem = $state('');
  /** The words for which people asked to see more than the first matches. Back shows as many again. */
  expanded = $state('');
  /** The long lists that show everything that is in the answer, and not only the first rows. */
  open = $state.raw<string[]>([]);

  /** Null after leave, so that find asks again. */
  #text: string | null = '';
  #timer: ReturnType<typeof setTimeout> | undefined;
  #request: AbortController | undefined;
  #limit = few;

  /**
   * Whether what the answer lacks is also missing for these words. Most letters that are added don't find more. For
   * other words, the answer isn't here yet.
   */
  covers(text: string): boolean {
    const now = text.trim();
    if (!this.result || !now.startsWith(this.words)) return false;
    const added = now.slice(this.words.length);
    return !added || !(growing.test(this.words) || (newWord.test(added) && !/\s/.test(this.words)));
  }

  find(text: string): void {
    const wanted = text.trim();
    if (wanted === this.#text) return;
    // The answer from an earlier visit says nothing about other words.
    if (this.#text === null && wanted !== this.words) this.result = null;
    this.#text = wanted;
    if (wanted !== this.expanded) {
      this.expanded = '';
      this.open = [];
    }
    this.#limit = this.expanded ? most : few;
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

  /** Loads as much as the server allows for the same words, and opens a list. */
  async more(list = ''): Promise<void> {
    const words = this.#text;
    if (!words) return;
    if (this.expanded !== words) {
      this.#limit = most;
      await this.load();
      if (words !== this.#text) return;
      this.expanded = words;
    }
    this.open = [...this.open, list];
  }

  /** Searches again, such as after the library changed. */
  load = async (): Promise<void> => {
    const q = this.#text;
    if (!q) return;
    this.#request?.abort();
    const { signal } = (this.#request = new AbortController());
    try {
      const params = { query: { q, limit: this.#limit } };
      const result = await call(api.GET('/api/v1/search', { params, signal }));
      if (signal.aborted) return;
      this.result = result;
      this.words = q;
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
