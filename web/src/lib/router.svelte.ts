const scrollKey = 'scrolled';
const lateKey = 'late';
const maxSaved = 50;
/** The shortest time between two changes of the address. Safari refuses more than 100 in 30 seconds, or in 10 lately. */
const pauseMs = 500;
let ids = 0;

export type Params = Record<string, string>;

/** What the history keeps for each page. */
type State = {
  entry?: string;
  /** Whether the page before belongs to the app. */
  inside?: boolean;
} | null;

/** A small router on the browser's history. The server answers every app path with the app. */
export class Router {
  /** The addresses that the browser doesn't have yet, by the ID of the history entry. */
  #late = new Map<string, string>(saved(lateKey));
  #entry = this.#arrive();
  path = $state(location.pathname);
  search = $state(location.search);
  /**
   * Goes up when someone goes somewhere, also to the page that is on the screen already. What covers
   * the page is open only as long as this stays the same.
   */
  visits = $state(0);

  /** How far each visited page was scrolled, by the ID of its history entry. */
  #scrolled = new Map<string, number>(saved(scrollKey));
  #timer: ReturnType<typeof setTimeout> | undefined;
  #changedAt = -Infinity;

  /** The query, such as ?q=jazz. */
  get query(): URLSearchParams {
    return new URLSearchParams(this.search);
  }

  /** Follows history and plain clicks on links to this site. Returns a function to stop. */
  start(): () => void {
    window.addEventListener('popstate', this.#back);
    document.addEventListener('click', this.#click);
    window.addEventListener('pagehide', this.#save);
    return () => {
      this.#catchUp();
      window.removeEventListener('popstate', this.#back);
      document.removeEventListener('click', this.#click);
      window.removeEventListener('pagehide', this.#save);
    };
  }

  /**
   * Goes to a path, unless it's the one on the screen. Use replace for redirects and for changes that
   * Back should skip. A replaced address can reach the browser later, so read it here and not from location.
   */
  go(to: string, { replace = false } = {}): void {
    if (!replace) this.visits++;
    const { pathname, search } = new URL(to, location.origin);
    if (pathname === this.path && search === this.search) return;
    if (replace) {
      this.path = pathname;
      this.search = search;
      this.#late.set(this.#entry, pathname + search);
      clearTimeout(this.#timer);
      const wait = this.#changedAt + pauseMs - performance.now();
      if (wait > 0) this.#timer = setTimeout(this.#catchUp, wait);
      else this.#catchUp();
      return;
    }
    this.#catchUp();
    history.pushState({ entry: newId(), inside: true }, '', pathname + search);
    this.#changedAt = performance.now();
    this.#sync();
  }

  /** Gives the browser the address on the screen, such as before people go to another page. */
  #catchUp = (): void => {
    clearTimeout(this.#timer);
    if (!this.#late.has(this.#entry)) return;
    this.#arrive();
    this.#changedAt = performance.now();
  };

  /** Gives the browser the address that it lacks for this entry. Returns the ID of the entry. */
  #arrive(): string {
    const id = entryId();
    const late = this.#late.get(id);
    this.#late.delete(id);
    if (late) history.replaceState(history.state, '', late);
    return id;
  }

  /** Goes to the page before, or to the start page if that would leave the app. */
  back(): void {
    this.#catchUp();
    if ((history.state as State)?.inside) history.back();
    else this.go('/');
  }

  /** How far this page was scrolled when the person left it. 0 for a page that is new. */
  get scrolled(): number {
    return this.#scrolled.get(this.#entry) ?? 0;
  }

  set scrolled(top: number) {
    this.#scrolled.set(this.#entry, top);
  }

  /** For a reload, and for phones, which close pages that nobody looks at. */
  #save = (): void => {
    try {
      sessionStorage.setItem(scrollKey, JSON.stringify([...this.#scrolled].slice(-maxSaved)));
      // Changing the address now is too late: a reload has chosen its address already.
      sessionStorage.setItem(lateKey, JSON.stringify([...this.#late].slice(-maxSaved)));
    } catch {
      // Without storage, a reload starts at the top, and can lack the last letters of a search.
    }
  };

  /** Back or Forward. */
  #back = (): void => {
    clearTimeout(this.#timer); // The late address belongs to the page that is gone already. It waits for Forward.
    this.visits++;
    this.#sync();
  };

  #sync = (): void => {
    this.#entry = this.#arrive();
    this.path = location.pathname;
    this.search = location.search;
  };

  #click = (event: MouseEvent): void => {
    if (event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = (event.target as Element).closest?.('a');
    if (!link || link.target || link.hasAttribute('download')) return;
    if (link.origin !== location.origin || isServerPath(link.pathname)) return;
    event.preventDefault();
    this.go(link.pathname + link.search);
  };
}

function entryId(): string {
  const entry = (history.state as State)?.entry;
  if (entry) return entry;
  // The first page, or an address that someone typed.
  const id = newId();
  history.replaceState({ entry: id }, '');
  return id;
}

function saved<T>(key: string): [string, T][] {
  try {
    return JSON.parse(sessionStorage.getItem(key) ?? '[]') as [string, T][];
  } catch {
    return [];
  }
}

function newId(): string {
  // A reload keeps the history but starts counting again, so the time makes it unique.
  return `${Date.now()}-${ids++}`;
}

function isServerPath(path: string): boolean {
  return path.startsWith('/api/') || path.startsWith('/media/');
}

/** Matches a path such as /albums/42 with a pattern such as /albums/:id. */
export function match(pattern: string, path: string): Params | null {
  const want = segments(pattern);
  const have = segments(path);
  if (want.length !== have.length) return null;
  const params: Params = {};
  for (const [i, name] of want.entries()) {
    const value = have[i] ?? '';
    if (name.startsWith(':')) {
      try {
        params[name.slice(1)] = decodeURIComponent(value);
      } catch {
        return null; // A malformed address, such as /albums/%zz.
      }
    } else if (name !== value) return null;
  }
  return params;
}

function segments(path: string): string[] {
  return path.split('/').filter(Boolean);
}

export const router = new Router();
