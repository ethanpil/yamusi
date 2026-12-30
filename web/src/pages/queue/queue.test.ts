import { describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { stream } from '../../test/house';
import { pull } from './dragging.svelte';
import { goal, origin } from './order';
import { QueueList } from './queueList.svelte';

const moved = (shift: { from: number; to: number }) =>
  [0, 1, 2, 3, 4].map((at) => origin(at, shift)).join('');

describe('a shift', () => {
  it('makes room for the row', () => {
    expect(moved({ from: 1, to: 3 })).toBe('02314');
    expect(moved({ from: 3, to: 1 })).toBe('03124');
    expect(moved({ from: 2, to: 2 })).toBe('01234');
  });

  it('knows where each row goes', () => {
    for (const shift of [{ from: 1, to: 3 }, { from: 4, to: 0 }]) {
      for (const at of [0, 1, 2, 3, 4]) expect(origin(goal(at, shift), shift)).toBe(at);
    }
  });
});

it('scrolls faster the closer the pointer is to the edge', () => {
  expect(pull(300, 0, 600)).toBe(0);
  expect(pull(0, 0, 600)).toBe(-1);
  expect(pull(564, 0, 600)).toBe(0.5);
  expect(pull(900, 0, 600)).toBe(1);
});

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
