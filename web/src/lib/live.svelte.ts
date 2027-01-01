import { session } from './session.svelte';

export type LiveStatus = 'idle' | 'connecting' | 'open' | 'lost';
type Handler = (data: unknown) => void;

const firstRetryMs = 1000;
const maxRetryMs = 15_000;
const maxHiddenMs = 60_000;

/**
 * The stream of live updates from the server.
 *
 * It handles reconnecting itself, because EventSource gives up for good after an HTTP error, such
 * as from a restarting server. It also disconnects while the page is hidden for more than a
 * minute: browsers allow only six connections to a server, so forgotten tabs would block new
 * ones, and a phone that wakes up often holds a dead connection without noticing.
 */
export class Live {
  status = $state<LiveStatus>('idle');

  #url: string;
  #onFailure: () => void;
  #handlers = new Map<string, Set<Handler>>();
  #source: EventSource | null = null;
  #retry: ReturnType<typeof setTimeout> | undefined;
  #hide: ReturnType<typeof setTimeout> | undefined;
  #failures = 0;
  /** Not reactive like status, so an effect can call start without depending on it. */
  #running = false;
  #hiddenAt = 0;
  /** Whether there was a connection, or a try, before this one. */
  #gap = false;
  #missed = new Set<() => void>();
  #lost = new Set<() => void>();

  /** onFailure runs after each failed connection. EventSource can't tell why, such as a 401. */
  constructor(url: string, onFailure: () => void) {
    this.#url = url;
    this.#onFailure = onFailure;
  }

  /** Calls the handler with the data of each event of that name. Returns a function to stop. */
  on<T>(event: string, handler: (data: T) => void): () => void {
    let handlers = this.#handlers.get(event);
    if (!handlers) {
      handlers = new Set();
      this.#handlers.set(event, handlers);
      this.#source?.addEventListener(event, this.#dispatch);
    }
    handlers.add(handler as Handler);
    return () => handlers.delete(handler as Handler);
  }

  /**
   * Runs the handler when the server says that one of these topics changed. It also runs after the
   * connection was gone for a while, because the server doesn't repeat what happened meanwhile.
   */
  onChanged(topics: string[], handler: () => void): () => void {
    const off = this.on<{ topic: string }>('changed', ({ topic }) => {
      if (topics.includes(topic)) handler();
    });
    // Its own function, so that the same handler can be added twice.
    const missed = () => handler();
    this.#missed.add(missed);
    return () => {
      off();
      this.#missed.delete(missed);
    };
  }

  /** Runs the handler when the connection ends, also on purpose. What the server said may be old from then on. */
  onLost(handler: () => void): void {
    this.#lost.add(handler);
  }

  start(): void {
    if (this.#running) return;
    this.#running = true;
    this.status = 'connecting';
    window.addEventListener('online', this.#reconnect);
    document.addEventListener('visibilitychange', this.#visibility);
    if (document.hidden) this.#hideSoon();
    this.#connect();
  }

  stop(): void {
    this.#running = false;
    this.status = 'idle';
    this.#failures = 0;
    window.removeEventListener('online', this.#reconnect);
    document.removeEventListener('visibilitychange', this.#visibility);
    clearTimeout(this.#hide);
    this.#disconnect();
  }

  #connect(): void {
    this.#disconnect();
    if (document.hidden && this.#hiddenLong()) return; // Connects when the page shows again.
    const source = new EventSource(this.#url);
    this.#source = source;
    source.onopen = () => {
      this.#failures = 0;
      this.status = 'open';
      if (this.#gap) for (const handler of this.#missed) handler();
    };
    source.onerror = () => this.#fail();
    for (const event of this.#handlers.keys()) source.addEventListener(event, this.#dispatch);
  }

  #disconnect(): void {
    clearTimeout(this.#retry);
    if (!this.#source) return;
    this.#gap = true;
    this.#source.close();
    this.#source = null;
    for (const handler of this.#lost) handler();
  }

  #fail(): void {
    this.#disconnect();
    this.status = 'lost';
    this.#retry = setTimeout(() => this.#connect(), retryDelay(this.#failures));
    this.#failures++;
    this.#onFailure();
  }

  #dispatch = (event: Event): void => {
    const message = event as MessageEvent<string>;
    const data: unknown = JSON.parse(message.data);
    for (const handler of this.#handlers.get(message.type) ?? []) handler(data);
  };

  #reconnect = (): void => {
    this.#failures = 0;
    this.#connect();
  };

  #visibility = (): void => {
    clearTimeout(this.#hide);
    // Without a source, the connection was lost or closed while the page was hidden.
    if (document.hidden) this.#hideSoon();
    else if (!this.#source || this.#hiddenLong()) this.#reconnect();
  };

  /** Notes that the page is hidden, and disconnects if it stays so. */
  #hideSoon(): void {
    this.#hiddenAt = Date.now();
    this.#hide = setTimeout(() => this.#disconnect(), maxHiddenMs);
  }

  #hiddenLong(): boolean {
    return Date.now() - this.#hiddenAt >= maxHiddenMs;
  }
}

/** Doubles from one second up to 15 seconds. */
export function retryDelay(failures: number): number {
  return Math.min(firstRetryMs * 2 ** failures, maxRetryMs);
}

export const live = new Live('/api/v1/events', () => void session.refresh());
