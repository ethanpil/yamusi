// The API client. Paths, parameters, and results are typed from the server's OpenAPI document;
// run `npm run gen:api` after the API changes.
//
//   const { items } = await call(api.GET('/api/v1/playlists'));
import createClient from 'openapi-fetch';
import { clock } from '../clock.svelte';
import type { paths } from './schema';

const readTimeoutMs = 30_000;
/** Waking and linking receivers takes a while. */
const changeTimeoutMs = 90_000;

/** One way to go on after a conflict. */
export interface ConflictOption {
  id: string;
  label: string;
  zoneIds: string[];
}

/** The server's answer when a request would change zones that weren't selected. */
export interface Conflict {
  kind: string;
  title: string;
  body: string;
  options: ConflictOption[];
}

/** A failed request. The message is ready to show to people. */
export class ApiError extends Error {
  override name = 'ApiError';
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

/** Yamusi can't go on without a choice. See withConflicts. */
export class ConflictError extends ApiError {
  override name = 'ConflictError';
  constructor(readonly conflict: Conflict) {
    super(409, conflict.title);
  }
}

/** Changes something, or makes it anew if somebody deleted it meanwhile, so that nobody types it all again. */
export async function saveOr<T>(change: () => Promise<T>, create: () => Promise<T>): Promise<T> {
  try {
    return await change();
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return create();
    throw error;
  }
}

/** The server didn't answer. */
export class UnreachableError extends Error {
  override name = 'UnreachableError';
  constructor(cause?: unknown) {
    super("Can't reach yamusi. Check your connection and try again.", { cause });
  }
}

export const api = createClient<paths>({
  baseUrl: location.origin,
  fetch: async (request) => {
    const timeout = AbortSignal.timeout(request.method === 'GET' ? readTimeoutMs : changeTimeoutMs);
    const sentAt = Date.now();
    // Looked up per call, so tests can replace it.
    const response = await fetch(request, { signal: AbortSignal.any([request.signal, timeout]) });
    clock.observe(response.headers.get('Date'), sentAt, Date.now());
    return response;
  },
});

let unauthorized = () => {};

/** Sets what happens when the server says that the person isn't signed in. */
export function onUnauthorized(handler: () => void) {
  unauthorized = handler;
}

interface Result<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

/** Waits for a request and returns its data, or throws one of the errors in this file. */
export async function call<T>(request: Promise<Result<T>>): Promise<T> {
  let result: Result<T>;
  try {
    result = await request;
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause;
    throw new UnreachableError(cause);
  }
  const { data, error, response } = result;
  if (response.ok) return data as T;
  throw refusal(response.status, error);
}

/** The error for an answer other than success. If the login ended, it also leads to the sign-in page. */
export function refusal(status: number, body: unknown): ApiError {
  if (status === 401) unauthorized();
  if (status === 409 && isConflict(body)) return new ConflictError(body);
  return new ApiError(status, describe(body));
}

export type Outcome<T> = { done: true; value: T } | { done: false };

/**
 * Sends a request that may meet a conflict. For each conflict it asks the person, then sends the
 * request again with the ID of the chosen option, which belongs in the request's `resolve` field.
 * Returns done: false if the person cancels.
 */
export async function withConflicts<T>(
  send: (resolve?: string) => Promise<T>,
  ask: (conflict: Conflict) => Promise<string | null>,
): Promise<Outcome<T>> {
  let resolve: string | undefined;
  for (;;) {
    try {
      return { done: true, value: await send(resolve) };
    } catch (error) {
      if (!(error instanceof ConflictError)) throw error;
      const choice = await ask(error.conflict);
      if (choice === null) return { done: false };
      resolve = choice;
    }
  }
}

function isConflict(body: unknown): body is Conflict {
  return isObject(body) && typeof body.title === 'string' && Array.isArray(body.options);
}

/**
 * Turns an RFC 9457 problem document into text for people. Only the detail is written for them.
 * The title is the name of the HTTP status, and errors holds the schema check's findings, such as
 * "expected length >= 8".
 */
function describe(body: unknown): string {
  if (isObject(body)) {
    if (Array.isArray(body.errors) && body.errors.length) {
      return 'Check what you entered and try again.';
    }
    if (isText(body.detail)) return body.detail;
  }
  return "Yamusi couldn't do that. Try again, or check the server log.";
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function isText(value: unknown): value is string {
  return typeof value === 'string' && value !== '';
}
