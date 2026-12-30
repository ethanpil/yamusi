import { vi } from 'vitest';

type Route = (body: unknown) => Response;

export function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

/** Answers fetch calls from a map such as { 'GET /api/v1/session': () => json(200, {...}) }. */
export function fakeServer(routes: Record<string, Route>) {
  const fetch = vi.fn(async (request: Request) => {
    const route = routes[`${request.method} ${new URL(request.url).pathname}`];
    if (!route) throw new TypeError('Failed to fetch');
    const text = await request.text();
    return route(text ? JSON.parse(text) : undefined);
  });
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

/** An EventSource whose events the test sends. */
export class FakeEventSource extends EventTarget {
  static all: FakeEventSource[] = [];
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;

  constructor(readonly url: string) {
    super();
    FakeEventSource.all.push(this);
  }

  static get last(): FakeEventSource {
    const source = FakeEventSource.all.at(-1);
    if (!source) throw new Error('no EventSource was opened');
    return source;
  }

  static install(): void {
    FakeEventSource.all = [];
    vi.stubGlobal('EventSource', FakeEventSource);
  }

  send(event: string, data: unknown): void {
    this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(data) }));
  }

  close(): void {
    this.closed = true;
  }
}
