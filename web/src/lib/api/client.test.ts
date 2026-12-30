import { afterEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import {
  api,
  ApiError,
  call,
  ConflictError,
  onUnauthorized,
  UnreachableError,
  withConflicts,
  type Conflict,
} from './client';

const conflict: Conflict = {
  kind: 'shared',
  title: 'Patio will be affected',
  body: 'It is on the same receiver.',
  options: [{ id: 'add', label: 'Play there too', zoneIds: ['a.main', 'a.zone2'] }],
};

const unexplained = "Yamusi couldn't do that. Try again, or check the server log.";

function answer(status: number, body: unknown) {
  fakeServer({ 'GET /api/v1/session': () => json(status, body) });
  return call(api.GET('/api/v1/session'));
}

describe('call', () => {
  afterEach(() => onUnauthorized(() => {}));

  it('returns the data', async () => {
    const info = { passwordSet: true, authenticated: false, version: '1' };
    await expect(answer(200, info)).resolves.toEqual(info);
  });

  it('accepts an empty answer', async () => {
    fakeServer({ 'POST /api/v1/logout': () => new Response(null, { status: 204 }) });
    await expect(call(api.POST('/api/v1/logout'))).resolves.toBeUndefined();
  });

  it('reports 401 to the session and throws', async () => {
    const handler = vi.fn();
    onUnauthorized(handler);
    await expect(answer(401, { title: 'Unauthorized' })).rejects.toMatchObject({ status: 401 });
    expect(handler).toHaveBeenCalledOnce();
  });

  it('turns a 409 with choices into a conflict', async () => {
    const error = await answer(409, conflict).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ConflictError);
    expect((error as ConflictError).conflict).toEqual(conflict);
  });

  it('keeps a 409 without choices an ordinary error', async () => {
    const error = await answer(409, { title: 'Conflict', detail: 'It overlaps.' }).catch(
      (e: unknown) => e,
    );
    expect(error).not.toBeInstanceOf(ConflictError);
    expect(error).toMatchObject({ status: 409, message: 'It overlaps.' });
  });

  it.each([
    [
      { title: 'T', detail: 'validation failed', errors: [{ message: 'expected length >= 8' }] },
      'Check what you entered and try again.',
    ],
    [{ title: 'T', detail: 'D' }, 'D'],
    [{ title: 'Internal Server Error' }, unexplained],
    ['<html>', unexplained],
  ])('explains %j', async (body, message) => {
    await expect(answer(500, body)).rejects.toThrow(new ApiError(500, message));
  });

  it('says when the server is out of reach', async () => {
    fakeServer({});
    await expect(call(api.GET('/api/v1/session'))).rejects.toBeInstanceOf(UnreachableError);
  });
});

describe('withConflicts', () => {
  it('sends the request again with each choice', async () => {
    const send = vi
      .fn<(resolve?: string) => Promise<string>>()
      .mockRejectedValueOnce(new ConflictError(conflict))
      .mockRejectedValueOnce(new ConflictError(conflict))
      .mockResolvedValue('ok');
    const ask = vi.fn().mockResolvedValueOnce('add').mockResolvedValueOnce('stop');
    await expect(withConflicts(send, ask)).resolves.toEqual({ done: true, value: 'ok' });
    expect(send.mock.calls).toEqual([[undefined], ['add'], ['stop']]);
  });

  it('stops when the person cancels', async () => {
    const send = vi.fn().mockRejectedValue(new ConflictError(conflict));
    await expect(withConflicts(send, async () => null)).resolves.toEqual({ done: false });
    expect(send).toHaveBeenCalledOnce();
  });

  it('passes other errors on without asking', async () => {
    const ask = vi.fn();
    const send = () => Promise.reject(new ApiError(500, 'broken'));
    await expect(withConflicts(send, ask)).rejects.toThrow('broken');
    expect(ask).not.toHaveBeenCalled();
  });
});
