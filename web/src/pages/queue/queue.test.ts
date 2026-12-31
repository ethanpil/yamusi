import { fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, stream } from '../../test/house';
import { house } from '$lib/house.svelte';
import { questions } from '$lib/questions.svelte';
import { selection } from '$lib/selection.svelte';
import { QueueList, queueOf as queueList } from './queueList.svelte';
import QueueView from './QueueView.svelte';

/** A server with a queue of 300 songs, named after their places. */
function longQueue(streamId: string) {
  const queue = {
    ids: Array.from({ length: 300 }, (_, i) => `${i}`),
    version: 1,
    move(from: number, to: number) {
      this.ids.splice(to, 0, ...this.ids.splice(from, 1));
      this.version++;
    },
  };
  const sent: { entryId: string; before?: string }[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    const { pathname, searchParams: query } = new URL(request.url);
    if (pathname === `/api/v1/streams/${streamId}/queue/move`) {
      sent.push(await request.json());
      return new Response(null, { status: 204 });
    }
    const offset = Number(query.get('offset'));
    const items = queue.ids.slice(offset, offset + Number(query.get('limit')));
    return json(200, {
      items: items.map((id) => ({ id, track: { id, title: id, artist: '' } })),
      total: queue.ids.length,
      info: { version: queue.version },
    });
  });
  return Object.assign(queue, { sent });
}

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

  describe('with some of its pages', () => {
    /** A queue of 300 songs, named after their places, with the pages 0 and 2 loaded. */
    async function setUp() {
      const queue = longQueue('long');
      const list = new QueueList('long');
      list.need(0, 0);
      await vi.waitFor(() => expect(list.total).toBe(300));
      list.need(200, 299);
      await vi.waitFor(() => expect(list.at(250)?.id).toBe('250'));
      return { queue, list };
    }

    it('finds the place for a song that moves up to a page that is not loaded', async () => {
      const { list } = await setUp();
      let before: string | undefined;
      await list.move({ from: 250, to: 150 }, 1, async () => {
        before = await list.idAt(150);
        return true;
      });
      expect(list.at(150)?.id).toBe('250');
      expect(before).toBe('150');
    });

    it('shows no wrong song when only one page has a move', async () => {
      const { queue, list } = await setUp();
      const move = (from: number, to: number) =>
        list.move({ from, to }, queue.version, async () => {
          queue.move(from, to);
          list.reload();
          list.need(200, 299);
          await vi.waitFor(() => expect(list.at(299)?.version).toBe(queue.version));
          return true;
        });
      await move(250, 150);
      expect(list.at(250)?.id).toBe('249');
      expect(list.at(150)?.id).toBe('250');
      await move(50, 260);
      expect(list.at(260)?.id).toBe('50');
      expect(list.at(149)?.id).toBe('250');
      expect(list.at(199)).toBeUndefined(); // It was at 200, but that page has the move already.
      list.need(100, 299);
      await vi.waitFor(() => expect(list.at(199)?.id).toBe('199'));
    });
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
    const music = (version: number, id = name) => stream(id, ['a.main'], { queue: queueOf(version) });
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
    return async (ids: string, version: number, id?: string) => {
      served = { ids, version };
      await rerender({ stream: music(version, id) });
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

  it('shows the time left, unless something repeats or the server has yet to work it out', async () => {
    await show();
    const queue = { ...queueOf(1), restDuration: 2700 };
    const music = (more: Partial<typeof queue>, state: 'playing' | 'paused' = 'paused') =>
      stream('left', ['a.main'], { state, position: 20, queue: { ...queue, ...more } });
    const { rerender } = render(QueueView, { stream: music({}) });
    expect(screen.getByText('4 songs · 48 min left')).toBeInTheDocument(); // 45 min, and 180 of 200 seconds.
    await rerender({ stream: music({ restDuration: undefined }) });
    expect(screen.queryByText(/left/)).toBeNull();
    await rerender({ stream: music({ repeat: 'all' as 'off' }) });
    expect(screen.queryByText(/left/)).toBeNull();
    await rerender({ stream: music({ restDuration: 0 }) });
    expect(screen.getByText('4 songs · 3 min left')).toBeInTheDocument();
  });

  it('clears only the queue that the question was about', async () => {
    const asked = vi.fn(() => json(404, { detail: 'This music is over.' }));
    const other = vi.fn(() => new Response(null, { status: 204 }));
    const change = await show();
    const name = `view${id - 1}`;
    fakeServer({ [`POST /api/v1/streams/${name}/queue/clear`]: asked, 'POST /api/v1/streams/new/queue/clear': other });
    await fireEvent.click(screen.getByRole('button', { name: 'Clear queue' }));
    await change('abcd', 1, 'new');
    questions.answer('clear');
    await vi.waitFor(() => expect(asked).toHaveBeenCalled());
    expect(other).not.toHaveBeenCalled();
  });

  it('asks the server for a place off the screen, because others may have changed it', async () => {
    const queue = longQueue('far');
    const music = (index: number, version: number) =>
      stream('far', ['a.main'], { queue: { ...queueOf(version), length: 300, index } });
    const { rerender } = render(QueueView, { stream: music(150, 1) });
    await screen.findByRole('button', { name: 'Move 2' });
    const list = queueList(music(150, 1));
    list.need(0, 199);
    await vi.waitFor(() => expect(list.at(151)?.id).toBe('151'));
    queue.move(5, 299);
    await rerender({ stream: music(149, queue.version) });
    await vi.waitFor(() => expect(list.at(0)?.version).toBe(queue.version));
    await fireEvent.click(screen.getByRole('button', { name: 'More for 2' }));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'Play next' }));
    await vi.waitFor(() => expect(queue.sent).toHaveLength(1));
    expect(queue.sent[0]).toMatchObject({ entryId: '2', before: '151' });
  });
});
