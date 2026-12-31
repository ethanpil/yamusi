import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { stream } from '../../test/house';
import { playlists } from '$lib/playlists.svelte';
import { questions } from '$lib/questions.svelte';
import { router } from '$lib/router.svelte';
import { toasts } from '$lib/toasts.svelte';
import QuestionDialog from '$lib/ui/QuestionDialog.svelte';
import { EntryList } from './entries.svelte';
import ImportButton from './ImportButton.svelte';
import ImportReport from './ImportReport.svelte';
import PickerDialog from './PickerDialog.svelte';
import Playlist from './Playlist.svelte';

const list = (id: string, name: string, more = {}) => ({
  id,
  name,
  automatic: false,
  trackCount: 3,
  missingCount: 0,
  duration: 600,
  artUrls: [],
  updatedAt: '2026-01-01T00:00:00Z',
  ...more,
});
const none = () => new Response(null, { status: 204 });

beforeEach(() => {
  playlists.close();
  toasts.clear();
});

describe('Add to playlist', () => {
  const add = vi.fn((_body: unknown) => json(200, list('1', 'Evening')));
  const other = vi.fn((_body: unknown) => json(200, { ...list('2', 'Morning'), addedCount: 1 }));
  const create = vi.fn((_body: unknown) => json(201, list('9', 'Party')));
  const song = { kind: 'track' as const, id: 't1', title: 'First Light' };

  function serve(...own: unknown[]) {
    add.mockReset().mockImplementation(() => json(200, { ...list('1', 'Evening'), addedCount: 1 }));
    other.mockClear();
    create.mockClear();
    fakeServer({
      'GET /api/v1/playlists': () =>
        json(200, { items: [list('favorites', 'Favorites', { automatic: true }), ...own] }),
      'POST /api/v1/playlists/1/tracks': add,
      'POST /api/v1/playlists/2/tracks': other,
      'POST /api/v1/playlists': create,
    });
    render(PickerDialog, { playlists });
  }

  const names = () =>
    screen.getAllByRole('listitem').map((item) => item.querySelector('strong')?.textContent);

  it('clears the search with Escape, and closes with the next one', async () => {
    serve(...Array.from({ length: 9 }, (_, i) => list(`${i + 1}`, `List ${i + 1}`)));
    await playlists.add(song);
    const field = await screen.findByRole('textbox', { name: 'Search playlists' });
    await userEvent.type(field, 'list 3');
    expect(names()).toEqual(['New playlist', 'List 3']);
    await userEvent.type(field, '{Escape}');
    expect(names()).toHaveLength(10);
    await userEvent.type(field, '{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('offers the latest first, and adds with one tap', async () => {
    serve(list('1', 'Evening'), list('2', 'Morning', { updatedAt: '2026-02-01T00:00:00Z' }));
    await playlists.add(song);
    await screen.findByRole('dialog', { name: 'Add to playlist' });
    expect(names()).toEqual(['New playlist', 'Morning', 'Evening']);
    const row = screen.getByRole('button', { name: /^Evening/ });
    await fireEvent.click(row);
    await fireEvent.click(row); // A double tap adds it once.
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(add).toHaveBeenCalledExactlyOnceWith({ items: [{ kind: 'track', id: 't1' }], repeats: 'ask' });
    expect(toasts.items.at(-1)?.text).toBe('Added to Evening');
  });

  describe('with songs that it has already', () => {
    const question = (title: string, ...options: string[][]) => ({
      kind: 'repeated',
      title,
      body: '',
      options: options.map(([id, label]) => ({ id, label, zoneIds: [] })),
    });
    const album = { kind: 'album' as const, id: 'a', title: 'Quiet Signals' };
    const several = question('3 of 12 songs are already in ערב', ['skip', 'Add new songs'], ['add', 'Add all']);

    async function meet(conflict: unknown, addedCount: number) {
      serve(list('1', 'ערב'), list('2', 'Morning'));
      render(QuestionDialog, { questions });
      add.mockImplementation((body) =>
        (body as { repeats: string }).repeats === 'ask'
          ? json(409, conflict)
          : json(200, { ...list('1', 'ערב'), addedCount }),
      );
      await playlists.add(album);
      await fireEvent.click(await screen.findByRole('button', { name: /^ערב/ }));
      return screen.findByRole('dialog', { name: (conflict as { title: string }).title });
    }

    it('adds only the new ones, and says how many', async () => {
      const dialog = await meet(several, 9);
      expect(dialog.querySelector('p')).toBeNull(); // The title says it all.
      await fireEvent.click(screen.getByRole('button', { name: 'Add new songs' }));
      await vi.waitFor(() => expect(playlists.asking).toBeNull());
      expect(add).toHaveBeenLastCalledWith({ items: [{ kind: 'album', id: 'a' }], repeats: 'skip' });
      expect(toasts.items.at(-1)?.text).toBe('9 songs added to \u2068ערב\u2069');
    });

    it('adds all of them', async () => {
      await meet(several, 12);
      await fireEvent.click(screen.getByRole('button', { name: 'Add all' }));
      await vi.waitFor(() => expect(playlists.asking).toBeNull());
      expect(add).toHaveBeenLastCalledWith({ items: [{ kind: 'album', id: 'a' }], repeats: 'add' });
      expect(toasts.items.at(-1)?.text).toBe('Added to \u2068ערב\u2069');
    });

    it('leads back to the choice with Cancel', async () => {
      const dialog = await meet(question('Already in ערב', ['add', 'Add again']), 1);
      await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      await vi.waitFor(() => expect(dialog).not.toBeInTheDocument());
      expect(add).toHaveBeenCalledOnce();
      expect(toasts.items).toEqual([]);
      // The second tap of a double tap on Cancel must not add the songs to the playlist behind it.
      await fireEvent.click(screen.getByRole('button', { name: /^Morning/ }));
      await new Promise((done) => setTimeout(done, 350));
      expect(other).not.toHaveBeenCalled();
      await fireEvent.click(screen.getByRole('button', { name: /^ערב/ }));
      await fireEvent.click(await screen.findByRole('button', { name: 'Add again' }));
      await vi.waitFor(() => expect(playlists.asking).toBeNull());
      expect(add).toHaveBeenCalledTimes(3);
    });

    it('waits for the second tap of a double tap before it asks', async () => {
      const began = performance.now();
      const dialog = await meet(several, 9);
      expect(performance.now() - began).toBeGreaterThan(250);
      await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    });

    it("doesn't ask after someone closed the list", async () => {
      serve(list('1', 'Evening'));
      let answer = (_: Response) => {};
      const { fetch } = globalThis;
      await playlists.add(album);
      vi.stubGlobal('fetch', (request: Request) =>
        request.method === 'POST' ? new Promise((done) => (answer = done)) : fetch(request),
      );
      await fireEvent.click(await screen.findByRole('button', { name: /^Evening/ }));
      playlists.close();
      answer(json(409, several));
      await new Promise((done) => setTimeout(done, 350));
      expect(questions.current).toBeNull();
    });
  });

  it('asks for a name right away if there is no playlist', async () => {
    serve();
    await playlists.add({ kind: 'album', id: 'a', title: 'Quiet Signals' });
    const field = await screen.findByLabelText('Name');
    expect(field).toHaveValue('Quiet Signals');
    await userEvent.clear(field);
    await userEvent.type(field, 'Party{Enter}');
    await vi.waitFor(() => expect(playlists.asking).toBeNull());
    expect(create).toHaveBeenCalledWith({ name: 'Party', items: [{ kind: 'album', id: 'a' }] });
  });

  it('makes a new one from the list, and Cancel leads back to it', async () => {
    serve(list('1', 'Evening'));
    await playlists.add(song);
    await fireEvent.click(await screen.findByRole('button', { name: 'New playlist' }));
    const dialog = await screen.findByRole('dialog', { name: 'New playlist' });
    await userEvent.keyboard('{Escape}');
    expect(dialog).not.toBeInTheDocument();
    expect(screen.getByRole('dialog', { name: 'Add to playlist' })).toBeVisible();
  });

  it("doesn't offer to add a playlist to itself, or a name that is taken", async () => {
    serve(list('1', 'Evening'), list('2', 'Morning'));
    await playlists.add({ kind: 'playlist', id: '1', title: 'Evening' });
    await screen.findByRole('dialog', { name: 'Add to playlist' });
    expect(names()).toEqual(['New playlist', 'Morning']);
    expect(playlists.asking?.name).toBe('');
  });

  it('saves a queue', async () => {
    serve(list('1', 'Evening'));
    const queue = { length: 2, index: 0, version: 1, shuffle: false, repeat: 'off' as const, from: 'Jazz' };
    await playlists.saveQueue(stream('s1', [], { queue }));
    expect(await screen.findByLabelText('Name')).toHaveValue('Jazz');
    await fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }));
    await vi.waitFor(() => expect(toasts.items.at(-1)?.text).toBe('Playlist saved'));
    expect(create).toHaveBeenCalledWith({ name: 'Jazz', streamId: 's1' });
  });
});

describe('EntryList', () => {
  it('shows a move only once when news of it comes before its answer', async () => {
    let ids = 'abcd';
    fakeServer({
      'GET /api/v1/playlists/1/tracks': () =>
        json(200, { items: [...ids].map((id) => ({ id, track: { id } })), total: ids.length }),
    });
    const entries = new EntryList('1');
    const load = () => entries.need(0, 3);
    const shown = () => [0, 1, 2, 3].map((at) => entries.at(at)?.id).join('');
    load();
    await vi.waitFor(() => expect(shown()).toBe('abcd'));
    let answer = (_done: boolean) => {};
    const sent = entries.move({ from: 0, to: 2 }, 0, () => new Promise((r) => (answer = r)));
    expect(shown()).toBe('bcad');
    await Promise.resolve();
    ids = 'bcad';
    entries.reload(); // The server tells that the playlist changed.
    load();
    await new Promise((done) => setTimeout(done, 20));
    expect(shown()).toBe('bcad');
    answer(true);
    await sent;
    load();
    await new Promise((done) => setTimeout(done, 20));
    expect(shown()).toBe('bcad');
  });
});

describe('a playlist', () => {
  let ids = 'abc';
  const remove = vi.fn((body: unknown) => {
    const { entryIds } = body as { entryIds: string[] };
    ids = [...ids].filter((id) => !entryIds.includes(id)).join('');
    return none();
  });

  async function show(id: string, more = {}) {
    ids = 'abc';
    remove.mockClear();
    fakeServer({
      [`GET /api/v1/playlists/${id}`]: () => json(200, list(id, 'Evening', more)),
      [`GET /api/v1/playlists/${id}/tracks`]: () =>
        json(200, {
          items: [...ids].map((id) => ({ id, track: { id: `t${id}`, title: id, artist: 'Ann' } })),
          total: ids.length,
        }),
      [`POST /api/v1/playlists/${id}/remove`]: remove,
    });
    render(Playlist, { params: { id } });
    await screen.findByRole('button', { name: 'More for a' });
  }

  it('removes one song when someone taps twice', async () => {
    await show('11');
    const cross = screen.getByRole('button', { name: 'Remove a' });
    await fireEvent.click(cross);
    await fireEvent.click(cross);
    expect(remove).toHaveBeenCalledOnce();
  });

  it("can't be changed if it's automatic", async () => {
    await show('recently-played', { automatic: true });
    expect(screen.queryByRole('button', { name: 'Remove a' })).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'More for Evening' }));
    const labels = screen.getAllByRole('menuitem').map((item) => item.textContent);
    expect(labels).toEqual(['Play next', 'Add to queue', 'Add to playlist', 'Duplicate', 'Export']);
  });

  it('offers to remove missing songs only if there are some', async () => {
    await show('12', { missingCount: 2 });
    await fireEvent.click(screen.getByRole('button', { name: 'More for Evening' }));
    expect(screen.getByRole('menuitem', { name: 'Remove missing songs' })).toBeVisible();
  });
});

it('leaves people on the page that they opened during an import', async () => {
  let answer = (_: Response) => {};
  vi.stubGlobal('fetch', () => new Promise((resolve) => (answer = resolve)));
  const { unmount } = render(ImportButton);
  // Vitest can't send the files of jsdom.
  await fireEvent.change(document.querySelector('input')!, { target: { files: [{ name: 'x.m3u', size: 7 }] } });
  await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Importing…' })).toBeVisible());
  unmount();
  const found = { playlist: list('7', 'Evening'), found: 9, notFound: [], notFoundTotal: 2, stations: [], stationsTotal: 1 };
  answer(json(200, found));
  await vi.waitFor(() => expect(toasts.items.at(-1)?.text).toBe('Evening imported, 3 entries left out'));
  expect(router.path).toBe('/');
  toasts.items.at(-1)?.action?.run();
  expect(router.path).toBe('/playlists/7');
  router.go('/', { replace: true });
});

it('reports what an import left out', () => {
  const entry = { line: 4, location: 'A/b.mp3', title: 'A - B' };
  const found = {
    found: 0,
    notFound: [entry],
    notFoundTotal: 501,
    stations: [{ line: 9, location: 'http://radio.example/live' }],
    stationsTotal: 1,
  };
  render(ImportReport, { found, onopen() {}, onclose() {} });
  expect(screen.getByRole('dialog', { name: 'No songs found' })).toHaveTextContent('Not found (501)');
  expect(screen.getByText('500 more')).toBeVisible();
  expect(screen.getByText('Stations left out (1)')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Open playlist' })).toBeNull();
  expect(router.path).toBe('/');
});
