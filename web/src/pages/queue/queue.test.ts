import { fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, stream } from '../../test/house';
import { house } from '$lib/house.svelte';
import { selection } from '$lib/selection.svelte';
import { QueueList } from './queueList.svelte';
import QueueView from './QueueView.svelte';

describe('QueueList', () => {
  /** A server with the queue "abcde", and a list that has loaded it. */
  async function setUp() {
    const queue = { ids: 'abcde', version: 10 };
    fakeServer({
      'GET /api/v1/streams/s/queue': () =>
        json(200, {
          items: [...queue.ids].map((id) => ({ id, track: { id, title: id } })),
          total: queue.ids.length,
          info: { version: queue.version },
        }),
    });
    const list = new QueueList(stream('s', []).id);
    list.follow(queue.version);
    const load = () => list.need(0, 4);
    const shown = () => [0, 1, 2, 3, 4].map((at) => list.at(at)?.id).join('');
    load();
    await vi.waitFor(() => expect(shown()).toBe('abcde'));
    return { queue, list, load, shown };
  }

  it('shows a move at once, and never twice', async () => {
    const { queue, list, load, shown } = await setUp();
    let answer = (_done: boolean) => {};
    const sent = list.move({ from: 0, to: 2 }, 10, () => new Promise((r) => (answer = r)));
    expect(shown()).toBe('bcade');
    expect(list.current({ index: 0, version: 10 })).toBe(2);
    Object.assign(queue, { ids: 'bcade', version: 11 });
    list.follow(11);
    load();
    expect(list.current({ index: 2, version: 11 })).toBe(2);
    await vi.waitFor(() => expect(list.at(0)?.version).toBe(11));
    expect(shown()).toBe('bcade');
    answer(true);
    await sent;
    expect(shown()).toBe('bcade');
  });

  it('sends moves one after another', async () => {
    const { list, shown } = await setUp();
    const order: string[] = [];
    const send = (name: string) => async () => {
      order.push(`${name} starts`);
      await Promise.resolve();
      order.push(`${name} ends`);
      return true;
    };
    const first = list.move({ from: 4, to: 3 }, 10, send('first'));
    const second = list.move({ from: 3, to: 2 }, 10, send('second'));
    expect(shown()).toBe('abecd');
    await Promise.all([first, second]);
    expect(order).toEqual(['first starts', 'first ends', 'second starts', 'second ends']);
  });

  it('puts the row back if the move fails', async () => {
    const { list, shown } = await setUp();
    await list.move({ from: 0, to: 4 }, 10, async () => false);
    expect(shown()).toBe('abcde');
  });

  it('shows what somebody else changed', async () => {
    const { queue, list, load, shown } = await setUp();
    Object.assign(queue, { ids: 'edcba', version: 12 });
    list.follow(12);
    load();
    await vi.waitFor(() => expect(shown()).toBe('edcba'));
  });
});

describe('QueueView', () => {
  const queueOf = (version: number) => ({ length: 4, index: 0, version, shuffle: false, repeat: 'off' as const });
  let served = { ids: 'abcd', version: 1 };
  const move = vi.fn((_body: unknown) => new Response(null, { status: 204 }));
  const remove = vi.fn((_body: unknown) => new Response(null, { status: 204 }));
  let id = 0;

  /** Shows the queue "abcd", and returns what changes it. */
  async function show() {
    const name = `view${id++}`;
    const music = (version: number) => stream(name, ['a.main'], { queue: queueOf(version) });
    served = { ids: 'abcd', version: 1 };
    fakeServer({
      [`GET /api/v1/streams/${name}/queue`]: () =>
        json(200, {
          items: [...served.ids].map((id) => ({ id, track: { id, title: id, artist: '' } })),
          total: 4,
          info: { version: served.version },
        }),
      [`POST /api/v1/streams/${name}/queue/move`]: move,
      [`POST /api/v1/streams/${name}/queue/remove`]: remove,
    });
    const { rerender } = render(QueueView, { stream: music(1) });
    await screen.findByRole('button', { name: 'Move b' });
    return async (ids: string, version: number) => {
      served = { ids, version };
      await rerender({ stream: music(version) });
    };
  }

  const grip = (title: string) => screen.getByRole('button', { name: `Move ${title}` });

  beforeEach(() => {
    house.update(household());
    selection.set(['a.main']);
    move.mockClear();
    remove.mockClear();
  });

  it('moves a song with the arrow keys', async () => {
    await show();
    await fireEvent.keyDown(grip('b'), { key: 'ArrowDown' });
    await fireEvent.keyUp(grip('b'), { key: 'ArrowDown' });
    await vi.waitFor(() => expect(move).toHaveBeenCalled());
    expect(move.mock.calls[0]?.[0]).toMatchObject({ entryId: 'b', before: 'd' });
  });

  it('moves no other song when the queue changes meanwhile', async () => {
    const change = await show();
    await fireEvent.keyDown(grip('b'), { key: 'ArrowDown' });
    await change('dcba', 2);
    await screen.findByRole('button', { name: 'Move c' });
    await vi.waitFor(() => expect(grip('d').closest('[data-row]')).toHaveAttribute('data-row', '0'));
    // The key is still down.
    await fireEvent.keyDown(grip('b'), { key: 'ArrowDown', repeat: true });
    await fireEvent.keyUp(grip('b'), { key: 'ArrowDown' });
    await tick();
    await new Promise((done) => setTimeout(done, 20));
    expect(move).not.toHaveBeenCalled();
  });

  it('works on the song whose menu is open, also when another one takes its row', async () => {
    const change = await show();
    await fireEvent.click(screen.getByRole('button', { name: 'More for b' }));
    await change('cabd', 2);
    await vi.waitFor(() => expect(grip('a').closest('[data-row]')).toHaveAttribute('data-row', '1'));
    expect(screen.getByRole('menu', { name: 'More for b' })).toBeVisible();
    await fireEvent.click(screen.getByRole('menuitem', { name: 'Remove from queue' }));
    await vi.waitFor(() => expect(remove).toHaveBeenCalled());
    expect(remove.mock.calls[0]?.[0]).toMatchObject({ entryIds: ['b'] });

    await fireEvent.click(screen.getByRole('button', { name: 'More for b' }));
    await change('bcad', 3);
    await vi.waitFor(() => expect(grip('b').closest('[data-row]')).toHaveAttribute('data-row', '0'));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'Move down' }));
    await vi.waitFor(() => expect(move).toHaveBeenCalled());
    expect(move.mock.calls[0]?.[0]).toMatchObject({ entryId: 'b', before: 'a' });
  });
});
