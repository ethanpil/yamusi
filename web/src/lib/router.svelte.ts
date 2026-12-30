export type Params = Record<string, string>;

/** A small router on the browser's history. The server answers every app path with the app. */
export class Router {
  path = $state(location.pathname);
  search = $state(location.search);

  /** The query, such as ?q=jazz. */
  get query(): URLSearchParams {
    return new URLSearchParams(this.search);
  }

  /** Follows history and plain clicks on links to this site. Returns a function to stop. */
  start(): () => void {
    window.addEventListener('popstate', this.#sync);
    document.addEventListener('click', this.#click);
    return () => {
      window.removeEventListener('popstate', this.#sync);
      document.removeEventListener('click', this.#click);
    };
  }

  /** Goes to a path. Use replace for redirects and for changes that Back should skip. */
  go(to: string, { replace = false } = {}): void {
    if (replace) history.replaceState(null, '', to);
    else history.pushState(null, '', to);
    this.#sync();
  }

  #sync = (): void => {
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
    if (link.href !== location.href) this.go(link.pathname + link.search);
  };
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
