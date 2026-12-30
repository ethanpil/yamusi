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

/** Answers uploads from a map such as { 'POST /api/v1/announcements': () => json(201, {...}) }. */
export function fakeUploads(routes: Record<string, (file: Blob) => Response | Promise<Response>>) {
  const sent = vi.fn(async (route: string, file: Blob) => {
    const answer = routes[route];
    if (!answer) throw new TypeError('Failed to fetch');
    return answer(file);
  });
  class FakeRequest {
    upload: { onprogress?: (event: object) => void; onload?: () => void } = {};
    status = 0;
    responseText = '';
    onload?: () => void;
    onerror?: () => void;
    onabort?: () => void;
    onloadend?: () => void;
    #route = '';
    #aborted = false;

    open(method: string, path: string) {
      this.#route = `${method} ${path}`;
    }
    setRequestHeader() {}
    abort() {
      this.#aborted = true;
      this.onabort?.();
      this.onloadend?.();
    }
    send(file: Blob) {
      void sent(this.#route, file)
        .then(async (response) => {
          this.status = response.status;
          this.responseText = await response.text();
          if (this.#aborted) return;
          this.upload.onload?.();
          this.onload?.();
        })
        .catch(() => this.onerror?.())
        .finally(() => this.onloadend?.());
    }
  }
  vi.stubGlobal('XMLHttpRequest', FakeRequest);
  return sent;
}
