const scrollKey = 'scrolled';
const maxSaved = 50;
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
  path = $state(location.pathname);
  search = $state(location.search);
  /**
   * Goes up when someone goes somewhere, also to the page that is on the screen already. What covers
   * the page is open only as long as this stays the same.
   */
  visits = $state(0);

  /** How far each visited page was scrolled, by the ID of its history entry. */
  #scrolled = new Map<string, number>(savedScroll());
  #entry = entryId();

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
      window.removeEventListener('popstate', this.#back);
      document.removeEventListener('click', this.#click);
      window.removeEventListener('pagehide', this.#save);
    };
  }

  /**
   * Goes to a path, unless it's the one on the screen. Use replace for redirects and for changes that
   * Back should skip.
   */
  go(to: string, { replace = false } = {}): void {
    if (!replace) this.visits++;
    if (to === location.pathname + location.search) return;
    if (replace) history.replaceState(history.state, '', to);
    else history.pushState({ entry: newId(), inside: true }, '', to);
    this.#sync();
  }

  /** Goes to the page before, or to the start page if that would leave the app. */
  back(): void {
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
      const recent = [...this.#scrolled].slice(-maxSaved);
      sessionStorage.setItem(scrollKey, JSON.stringify(recent));
    } catch {
      // Without storage, a reload starts at the top.
    }
  };

  /** Back or Forward. */
  #back = (): void => {
    this.visits++;
    this.#sync();
  };

  #sync = (): void => {
    this.#entry = entryId();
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

function savedScroll(): [string, number][] {
  try {
    return JSON.parse(sessionStorage.getItem(scrollKey) ?? '[]') as [string, number][];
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
