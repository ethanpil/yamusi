import { router } from '$lib/router.svelte';
import { isScope, scopeOf, type Scope } from './scopes';

/** As long as the server allows. An address can hold more. */
export const maxLength = 200;

/** A page whose own search the field does, such as Find stations. */
export interface OwnSearch {
  /** What it searches. Stands where the scope is otherwise. */
  name: string;
  readonly words: string;
  type: (words: string) => void;
}

/** The words and the scope of the search. The address holds both as soon as there are words. */
class Searching {
  field = $state<HTMLInputElement>();
  /** That of the page on the screen, also while people chose another scope. */
  own = $state.raw<OwnSearch | null>(null);
  /** The scope of the page before the search. */
  #from = $state<Scope>('everything');
  /** Chosen before the first letter. It ends with the visit to the page. */
  #chosen = $state.raw<{ scope: Scope; visit: number } | null>(null);
  /** On the way to the page before, which takes a moment. Letters that are typed by then belong to a new search. */
  #leaving: { visit: number; early: string } | null = null;
  readonly #choice = $derived(this.#chosen?.visit === router.visits ? this.#chosen.scope : null);

  /** Whether the page with the results is on the screen. */
  readonly open = $derived(router.path === '/search');
  /**
   * The page whose own search the field does now. Never after people chose another scope, because the page can send
   * their words to the internet.
   */
  readonly page = $derived(!this.open && !this.#choice ? this.own : null);
  readonly text = $derived(
    this.open ? (router.query.get('q') ?? '').slice(0, maxLength) : (this.page?.words ?? ''),
  );
  readonly scope = $derived.by((): Scope => {
    if (!this.open) return this.#choice ?? scopeOf(router.path);
    const wanted = router.query.get('in');
    return isScope(wanted) ? wanted : this.#from;
  });

  /** Remembers the page, for phones, where the search is a page of its own. Its address gets the scope for a reload. */
  watch(): void {
    const { visits } = router;
    if (this.#leaving && this.#leaving.visit !== visits) {
      const { early } = this.#leaving;
      this.#leaving = null;
      if (early.trim()) return this.type(early);
    }
    if (!this.open) this.#from = scopeOf(router.path);
    else if (!isScope(router.query.get('in'))) this.#go(this.text, this.scope);
  }

  /** Lets the field do the search of a page. Returns a function to end that. */
  take(page: OwnSearch): () => void {
    this.own = page;
    return () => {
      if (this.own === page) this.own = null;
    };
  }

  /** Runs for every key. The first letter opens the results, and Back skips the others. */
  type(words: string): void {
    if (this.#leaving) this.#leaving.early = words;
    else if (this.page) this.page.type(words);
    else this.#go(words, this.scope);
  }

  /** Null returns to the search of the page. */
  choose(scope: Scope | null): void {
    if (scope && (this.open || this.text)) this.#go(this.text, scope);
    else this.#chosen = scope && { scope, visit: router.visits };
  }

  /** Goes back to the page before the search. The scope stays, because people often type again. */
  leave(): void {
    if (this.#leaving) return this.type('');
    this.#leaving = { visit: router.visits, early: '' };
    this.#chosen = { scope: this.scope, visit: router.visits + 1 };
    router.back();
  }

  #go(words: string, scope: Scope): void {
    const query = new URLSearchParams(words ? { q: words, in: scope } : { in: scope });
    router.go(`/search?${query}`, { replace: this.open });
  }
}

export const searching = new Searching();
