import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SearchResult, Settings } from '$lib/api/types';
import { preview } from '$lib/announce/preview.svelte';
import { house } from '$lib/house.svelte';
import { router } from '$lib/router.svelte';
import { selection } from '$lib/selection.svelte';
import { session } from '$lib/session.svelte';
import App from '../../App.svelte';
import { FakeEventSource, json } from '../../test/fakes';
import { household } from '../../test/house';
import { announcement, folder, found, foundInput, genre, playlist, song } from '../../test/search';
import { viewport } from '../../test/setup';
import { Finder, finder } from './finder.svelte';

/** Answers each search when the test says so. */
function slowServer() {
  const waiting = new Map<string, (result: SearchResult) => void>();
  vi.stubGlobal(
    'fetch',
    vi.fn(
      (request: Request) =>
        new Promise<Response>((resolve, reject) => {
          const q = new URL(request.url).searchParams.get('q') ?? '';
          waiting.set(q, (result) => resolve(json(200, result)));
          request.signal.addEventListener('abort', () => reject(new DOMException('', 'AbortError')));
        }),
    ),
  );
  return waiting;
}

describe('Finder', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it('shows only the answer to the latest text', async () => {
    const waiting = slowServer();
    const finder = new Finder();
    finder.find('p');
    await vi.advanceTimersByTimeAsync(0);
    finder.find(' paper ');
    await vi.advanceTimersByTimeAsync(200);
    waiting.get('p')?.(found({ tracks: [song('Old')] }));
    waiting.get('paper')?.(found({ tracks: [song('Paper Moons')] }));
    await vi.advanceTimersByTimeAsync(0);
    expect(finder.result?.tracks[0]?.title).toBe('Paper Moons');
    expect(finder.problem).toBe('');

    finder.find('paper x');
    expect(finder.words).toBe('paper'); // Nothing flickers.
    expect(finder.result).not.toBeNull();
    finder.find('');
    expect(finder.result).toBeNull();
  });

  it('knows when more letters can find more', async () => {
    const waiting = slowServer();
    const finder = new Finder();
    async function answered(text: string) {
      finder.find(text);
      await vi.advanceTimersByTimeAsync(200);
      waiting.get(text)?.(found());
      await vi.advanceTimersByTimeAsync(0);
      expect(finder.covers(` ${text} `)).toBe(true);
    }
    for (const [text, same, more] of [
      ['mi', 'mid', 'm'],
      ['ער', 'ערב', 'ע'],
      ['ע', 'ע', 'ער'], // Finds "הערב".
      ['יום ע', 'יום ע', 'יום ער'],
      ['하', '하', '한'],
      ['하', '하', '하나'],
      ['the', 'then', 'the b'],
      ['t', 'the', 'the b'],
      ['(', '(', '(a'],
      ['the b', 'the b c', 'the'],
    ] as const) {
      await answered(text);
      expect(finder.covers(same), `${text}, ${same}`).toBe(true);
      expect(finder.covers(more), `${text}, ${more}`).toBe(false);
    }
  });

  it('keeps the answer for a return to the same words only', async () => {
    const waiting = slowServer();
    const finder = new Finder();
    finder.find('p');
    await vi.advanceTimersByTimeAsync(0);
    waiting.get('p')?.(found());
    await vi.advanceTimersByTimeAsync(0);
    finder.leave();
    finder.find('p');
    expect(finder.result).not.toBeNull();
    finder.leave();
    finder.find('q');
    expect(finder.result).toBeNull();
  });
});

describe('the search', () => {
  /** What the server finds for each text. */
  let answers: Record<string, SearchResult>;
  let settings: Partial<Settings>;
  let asked: URL[];
  let sent: { path: string; body: unknown }[];
  const paths = () => asked.map(({ pathname }) => pathname);

  beforeEach(() => {
    answers = {};
    settings = { radioSearch: true };
    asked = [];
    sent = [];
    session.status = 'loading';
    selection.clear();
    finder.find('');
    FakeEventSource.install();
    vi.stubGlobal('fetch', async (request: Request) => {
      const url = new URL(request.url);
      asked.push(url);
      if (request.method !== 'GET') {
        sent.push({ path: url.pathname, body: await request.json() });
        return json(409, { title: 'Conflict', detail: "Den can't hear Blu-ray." });
      }
      const q = url.searchParams.get('q') ?? '';
      const routes: Record<string, unknown> = {
        '/api/v1/session': { passwordSet: false, authenticated: false, version: '0.1.0' },
        '/api/v1/search': answers[q] ?? found(),
        '/api/v1/settings': settings,
        '/api/v1/stations/search': { items: [{ id: 'rb-1', name: `${q || 'Popular'} FM`, tags: [] }], more: false },
        '/api/v1/schedules': { items: [], now: '2026-12-30T12:00:00Z' },
      };
      if (/playlists\/[^/]+$/.test(url.pathname)) return json(200, playlist(url.pathname.split('/').at(-1) ?? ''));
      return json(200, routes[url.pathname] ?? { items: [], total: 0 });
    });
  });

  async function open(path: string) {
    router.go(path, { replace: true });
    const { unmount } = render(App);
    await screen.findByRole('main');
    FakeEventSource.last.send('state', household());
    return unmount;
  }

  const field = () => screen.getByRole('textbox', { name: 'Search' });
  const scope = () => screen.getByRole('button', { name: /^Search in/ }).textContent;
  const button = (name: string | RegExp) => screen.getByRole('button', { name });
  const settled = (q: string) => waitFor(() => expect(finder.words).toBe(q));
  async function choose(name: RegExp) {
    await userEvent.click(button(/^Search in/));
    await userEvent.click(screen.getByRole('menuitemradio', { name }));
  }
  async function visit(path: string) {
    router.go(path);
    await waitFor(() => expect(router.path).toBe(path));
  }

  it('starts with the scope of the page, and a choice holds until the next page', async () => {
    await open('/playlists');
    expect(scope()).toBe('Playlists');
    await choose(/^Radio/);
    expect(scope()).toBe('Radio');
    expect(router.path).toBe('/playlists');
    expect(field()).toHaveFocus();
    await userEvent.keyboard('jazz');
    expect(router.search).toBe('?q=jazz&in=radio');
    expect(field()).toHaveFocus();
    await visit('/scenes');
    expect(scope()).toBe('Scenes');
    expect(field()).toHaveValue('');
    await visit('/playlists/7');
    expect(scope()).toBe('Everything');
  });

  it('shows what else there is, with the counts of the server', async () => {
    answers.mid = found({
      tracks: [song('Midnight')],
      playlists: [playlist('Midnight drive')],
      counts: { playlists: { total: 1000, more: true } },
    });
    await open('/library/songs');
    await userEvent.type(field(), 'mid');
    await screen.findByRole('button', { name: /^Midnight/ });
    expect(screen.queryByRole('link', { name: 'Midnight drive' })).toBeNull();
    expect(screen.queryByRole('navigation')?.querySelector('[aria-current]')).toBeNull();
    const requests = asked.length;
    await userEvent.click(button(/^Playlists\s*1000\+/));
    expect(scope()).toBe('Playlists');
    expect(await screen.findByRole('link', { name: 'Midnight drive' })).toBeVisible();
    expect(screen.queryByRole('button', { name: /^Midnight/ })).toBeNull();
    expect(asked).toHaveLength(requests);
    await userEvent.click(button('Search everything'));
    expect(screen.getByRole('button', { name: /^Midnight/ })).toBeVisible();
    expect(screen.getByRole('link', { name: 'Midnight drive' })).toBeVisible();
    expect(screen.queryByText('More results')).toBeNull();
  });

  it('shows matches elsewhere at once if the scope has none', async () => {
    answers.mid = found({ tracks: [song('Midnight')] });
    await open('/playlists');
    await userEvent.type(field(), 'mid');
    expect(await screen.findByText('No matches in Playlists.')).toBeVisible();
    expect(screen.getByRole('button', { name: /^Midnight/ })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Find stations online' })).toBeNull();
    answers.dri = found({ playlists: [playlist('Drive')] });
    await visit('/scenes');
    await userEvent.type(field(), 'dri');
    expect(await screen.findByText('No matches in Scenes.')).toBeVisible();
    expect(await screen.findByRole('heading', { name: 'Playlists' })).toBeVisible();
    await choose(/^Playlists/);
    expect(screen.queryByRole('heading', { name: 'Playlists' })).toBeNull();
  });

  it('says that there are no matches only for the words on the screen', async () => {
    answers.mid = found({ tracks: [song('Midnight')] });
    await open('/search?q=midx&in=library');
    expect(await screen.findByText('No matches')).toBeVisible();
    await userEvent.type(field(), 'y');
    expect(screen.getByText('No matches')).toBeVisible();
    await userEvent.type(field(), '{Backspace}{Backspace}');
    expect(screen.queryByText('No matches')).toBeNull();
    expect(await screen.findByRole('button', { name: /^Midnight/ })).toBeVisible();
  });

  it('never says that the scope has no matches because of an older answer', async () => {
    answers.midn = found({ tracks: [song('Midnight')] });
    await open('/search?q=midn&in=playlists');
    const sentence = 'No matches in Playlists.';
    expect(await screen.findByText(sentence)).toBeVisible();
    await userEvent.type(field(), 'i');
    expect(screen.getByText(sentence)).toBeVisible();
    answers.mid = found({ tracks: [song('Midnight')], playlists: [playlist('Midsummer')] });
    await userEvent.type(field(), '{Backspace}{Backspace}');
    expect(finder.words).toBe('midn');
    expect(screen.queryByText(sentence)).toBeNull();
    expect(screen.getByRole('button', { name: /^Midnight/ })).toBeVisible(); // Nothing flickers.
    expect(await screen.findByRole('link', { name: 'Midsummer' })).toBeVisible();
    expect(screen.queryByText(sentence)).toBeNull();
  });

  it('stops an announcement on this device when its row goes away', async () => {
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue();
    vi.spyOn(HTMLMediaElement.prototype, 'pause').mockReturnValue();
    vi.spyOn(HTMLMediaElement.prototype, 'load').mockReturnValue();
    answers.o = found({ announcements: [announcement('Dinner'), announcement('Door')], tracks: [song('One')] });
    await open('/search?q=o&in=announcements');
    const listen = async () => {
      await userEvent.click(await screen.findByRole('button', { name: /^Listen to .*Dinner/ }));
      expect(preview.id).toBe('Dinner');
    };
    await listen();
    answers.o = found({ announcements: [announcement('Dinner')], tracks: [song('One')] });
    FakeEventSource.last.send('changed', { topic: 'announcements' });
    await waitFor(() => expect(screen.queryByRole('button', { name: /Door/ })).toBeNull());
    expect(preview.id).toBe('Dinner'); // Its row is still there.
    await choose(/^Library/);
    await waitFor(() => expect(preview.id).toBe(''));
    await choose(/^Announcements/);
    await listen();
    await visit('/scenes');
    await waitFor(() => expect(preview.id).toBe(''));
  });

  it('returns to the page before when the field is cleared, and keeps the scope', async () => {
    await open('/');
    await visit('/playlists');
    await userEvent.type(field(), 'mid');
    await choose(/^Radio/);
    expect(router.search).toBe('?q=mid&in=radio');
    await userEvent.click(button('Clear'));
    await waitFor(() => expect(router.path).toBe('/playlists'));
    expect(field()).toHaveValue('');
    expect(field()).toHaveFocus();
    expect(scope()).toBe('Radio');
  });

  it('keeps letters that are typed on the way back to the page before', async () => {
    await open('/');
    await visit('/playlists');
    await userEvent.type(field(), 'mid');
    const input = field() as HTMLInputElement;
    for (const value of ['', 'j', 'ja']) {
      input.value = value;
      input.dispatchEvent(new InputEvent('input', { bubbles: true }));
    }
    await waitFor(() => expect(router.search).toBe('?q=ja&in=playlists'));
    expect(field()).toHaveValue('ja');
    await userEvent.type(field(), 'zz');
    expect(router.search).toBe('?q=jazz&in=playlists');
    await userEvent.click(button('Clear'));
    await waitFor(() => expect(router.path).toBe('/playlists'));
    expect(field()).toHaveValue('');
  });

  it('stays on the page after a space alone', async () => {
    await open('/playlists');
    await userEvent.type(field(), ' ');
    expect(router.path).toBe('/playlists');
    await userEvent.type(field(), 'm');
    expect(router.path).toBe('/search');
    expect(field()).toHaveValue(' m');
  });

  it('tells screen readers how much it found, also when the answer takes long', async () => {
    answers.mid = found({ tracks: [song('Midnight')], playlists: [playlist('Midnight drive')] });
    await open('/search?q=mid&in=playlists');
    expect(await screen.findByText('1 match')).toBeInTheDocument();
    await choose(/^Everything/);
    expect(screen.getByText('2 matches').closest('[role=status]')).not.toBeNull();
    vi.stubGlobal('fetch', () => new Promise(() => {}));
    await userEvent.clear(field());
    await visit('/scenes');
    await userEvent.type(field(), 'x');
    expect(await screen.findByText('Loading…', {}, { timeout: 2000 })).toBeInTheDocument();
  });

  it('never loses the focus when a result is gone', async () => {
    answers.o = found({ playlists: [playlist('Old')] });
    await open('/playlists');
    await userEvent.type(field(), 'o');
    (await screen.findByRole('link', { name: 'Old' })).focus();
    answers.o = found();
    FakeEventSource.last.send('changed', { topic: 'playlists' });
    await screen.findByText('No matches');
    await waitFor(() => expect(screen.getByRole('main')).toHaveFocus());
  });

  it('shows the words, the scope, and the results again after Back', async () => {
    answers.o = found({ playlists: [playlist('Old')] });
    await open('/');
    await userEvent.type(field(), 'o');
    await choose(/^Playlists/);
    const link = await screen.findByRole('link', { name: 'Old' });
    await userEvent.click(link);
    expect(router.path).toBe('/playlists/Old');
    answers.o = found({ playlists: [playlist('New')] });
    history.back();
    expect(await screen.findByRole('link', { name: 'Old' })).toBeVisible(); // At once
    expect(await screen.findByRole('link', { name: 'New' })).toBeVisible();
    expect(field()).toHaveValue('o');
    expect(scope()).toBe('Playlists');
  });

  it('focuses the field with a slash, but not while someone types or answers', async () => {
    await open('/radio/tuner');
    await userEvent.keyboard('/');
    expect(field()).toHaveFocus();
    expect(field()).toHaveValue('');
    await userEvent.keyboard('/');
    expect(router.search).toBe('?q=%2F&in=radio');
    field().blur();
    const dialog = document.body.appendChild(document.createElement('dialog'));
    dialog.open = true;
    await userEvent.keyboard('/');
    expect(field()).not.toHaveFocus();
    dialog.remove();
    await userEvent.keyboard('{Control>}/{/Control}');
    expect(field()).not.toHaveFocus();
    const other = document.body.appendChild(document.createElement('input'));
    other.focus();
    await userEvent.keyboard('/');
    expect(other).toHaveValue('/');
    other.remove();
  });

  it('moves from the field through the results and back', async () => {
    answers.o = found({ tracks: [song('One'), song('Two')] });
    await open('/');
    await userEvent.type(field(), 'o');
    const one = await screen.findByRole('button', { name: /^One/ });
    await userEvent.keyboard('{Enter}');
    expect(one).toHaveFocus();
    await userEvent.keyboard('{ArrowDown}');
    expect(screen.getByRole('button', { name: /^Two/ })).toHaveFocus();
    await userEvent.keyboard('{Alt>}{ArrowLeft}{/Alt}'); // Back in the browser
    expect(screen.getByRole('button', { name: /^Two/ })).toHaveFocus();
    await userEvent.keyboard('{ArrowUp}{ArrowUp}');
    expect(field()).toHaveFocus();
    await userEvent.keyboard('{ArrowDown}{Escape}');
    expect(field()).toHaveFocus();
  });

  it('loads more songs, and says how many there are', async () => {
    const songs = Array.from({ length: 100 }, (_, i) => song(`Song ${i}`));
    const counts = { tracks: { total: 1000, more: true } };
    answers.s = found({ tracks: songs.slice(0, 30), counts });
    await open('/library/songs');
    await userEvent.type(field(), 's');
    const list = await screen.findByRole('list', { name: 'Songs' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(4);
    answers.s = found({ tracks: songs, counts });
    await userEvent.click(button('Show more songs'));
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(100));
    expect(asked.at(-1)?.searchParams.get('limit')).toBe('100');
    expect(screen.getByText('First 100 of 1000+')).toBeVisible();
    await waitFor(() => expect(screen.getByRole('button', { name: /^Song 4 / })).toHaveFocus());

    await visit('/scenes');
    history.back(); // To the same place, so everything must be there again.
    expect(within(await screen.findByRole('list', { name: 'Songs' })).getAllByRole('listitem')).toHaveLength(100);
    await waitFor(() => expect(asked.filter(({ pathname }) => pathname === '/api/v1/search')).toHaveLength(3));
    expect(asked.at(-1)?.searchParams.get('limit')).toBe('100');
  });

  it('shows genres and folders below the rest, with the folder around those of the same name', async () => {
    answers.cd = found({
      tracks: [song('CD')],
      playlists: [playlist('CDs')],
      genres: [genre('CD Rock')],
      folders: [folder('CD 1', 'Quiet Signals'), folder('cd 1', 'מכתב מהים'), folder('CD 2', 'Quiet Signals')],
    });
    await open('/');
    await userEvent.type(field(), 'cd');
    const list = await screen.findByRole('list', { name: 'Folders' });
    const rows = within(list).getAllByRole('link');
    expect(rows.map((row) => row.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
      'CD 1 Quiet Signals · 2 songs',
      'cd 1 מכתב מהים · 2 songs',
      'CD 2 2 songs',
    ]);
    expect(rows[0]).toHaveAttribute('href', '/folders/Quiet Signals/CD 1');
    expect(screen.getByRole('link', { name: /^CD Rock/ })).toHaveAttribute('href', '/genres/CD Rock');
    const headings = within(screen.getByRole('main')).getAllByRole('heading', { level: 2 }).map((heading) => heading.textContent?.trim());
    expect(headings).toEqual(['Songs', 'Playlists', 'Genres', 'Folders']);
    await userEvent.click(button('More for CD 2'));
    expect(screen.getByRole('menuitem', { name: 'Add to queue' })).toBeVisible();
  });

  it('opens only the list that people want more of', async () => {
    const songs = Array.from({ length: 30 }, (_, i) => song(`Song ${i}`));
    const folders = Array.from({ length: 60 }, (_, i) => folder(`Folder ${i}`, 'Music'));
    const counts = { folders: { total: 60, more: false }, tracks: { total: 30, more: false } };
    answers.s = found({ tracks: songs, folders: folders.slice(0, 30), counts });
    await open('/library/songs');
    await userEvent.type(field(), 's');
    const rows = (name: string) => within(screen.getByRole('list', { name })).getAllByRole('listitem');
    await screen.findByRole('list', { name: 'Folders' });
    expect([rows('Songs').length, rows('Folders').length]).toEqual([4, 4]);
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull(); // Each list has its own.
    answers.s = found({ tracks: songs, folders, counts });
    await userEvent.click(button('Show all folders'));
    await waitFor(() => expect(rows('Folders')).toHaveLength(60));
    expect(rows('Songs')).toHaveLength(4);
    await waitFor(() => expect(screen.getByRole('link', { name: /^Folder 4 / })).toHaveFocus());
    const searches = asked.length;
    await userEvent.click(button('Show all songs'));
    await waitFor(() => expect(rows('Songs')).toHaveLength(30));
    expect(asked).toHaveLength(searches); // They were here already.
  });

  it('names the receivers of inputs that several have, and says why one can’t play', async () => {
    answers.b = found({
      inputs: [
        foundInput('Blu-ray', 'a', 'RX-A6A'),
        foundInput('blu-ray', 'b', 'RX-S602'),
        foundInput('Bluetooth', 'b', 'RX-S602', 'bluetooth'),
      ],
    });
    await open('/inputs');
    await waitFor(() => expect(house.loaded).toBe(true));
    selection.set(['b.main']);
    await userEvent.type(field(), 'b');
    const list = await screen.findByRole('list', { name: 'Inputs' });
    const names = within(list).getAllByRole('button').map((one) => one.textContent?.replace(/\s+/g, ' ').trim());
    expect(names).toEqual(['Blu-ray RX-A6A', 'blu-ray RX-S602', 'Bluetooth']);
    await userEvent.click(within(list).getByRole('button', { name: /RX-A6A/ }));
    expect(sent[0]).toMatchObject({
      path: '/api/v1/zones/input',
      body: { zoneIds: ['b.main'], input: 'hdmi1', receiverId: 'a' },
    });
    expect(await screen.findByText("Den can't hear Blu-ray.")).toBeVisible();
  });

  it('searches again when inputs change, but not for other news', async () => {
    await open('/search?q=tv&in=inputs');
    await settled('tv');
    const searches = () => paths().filter((path) => path === '/api/v1/search').length;
    const before = searches();
    const louder = household();
    louder.receivers[0]!.zones[0]!.volume = 3;
    FakeEventSource.last.send('state', louder);
    await new Promise((done) => setTimeout(done, 20));
    expect(searches()).toBe(before);
    louder.receivers = structuredClone(louder.receivers);
    louder.receivers[0]!.zones[0]!.inputs = [{ id: 'tv', name: 'TV', network: false, linkable: false }];
    FakeEventSource.last.send('state', louder);
    await waitFor(() => expect(searches()).toBe(before + 1));
  });

  describe('of online stations', () => {
    const online = () => paths().filter((path) => /^\/api\/v1\/stations\/(search|countries|tags)$/.test(path));

    it('starts only with the button', async () => {
      await open('/radio');
      await userEvent.type(field(), 'jazz');
      await settled('jazz');
      const find = await screen.findByRole('button', { name: 'Find stations online' });
      expect(online()).toEqual([]);
      await userEvent.click(find);
      expect(router.path + router.search).toBe('/radio/search?q=jazz');
      expect(await screen.findByText('jazz FM')).toBeVisible();
      expect(screen.getByText('1 station').closest('[role=status]')).not.toBeNull();
      expect(scope()).toBe('Online stations');
      expect(field()).toHaveValue('jazz');
    });

    it('is not offered when it is turned off', async () => {
      settings.radioSearch = false;
      await open('/radio');
      await userEvent.type(field(), 'jazz');
      expect(await screen.findByText('No matches')).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Find stations online' })).toBeNull();
      await visit('/radio/search');
      await screen.findByText('Station search is off');
      await waitFor(() => expect(scope()).toBe('Radio'));
      expect(online()).toEqual([]);
    });

    it('takes over the field on its page only', async () => {
      await open('/radio/search?country=IT');
      await screen.findByText('Popular FM');
      expect(scope()).toBe('Online stations');
      expect(screen.getAllByRole('textbox')).toHaveLength(1);
      await userEvent.type(field(), 'roma');
      expect(router.path + router.search).toBe('/radio/search?q=roma&country=IT');
      expect(await screen.findByText('roma FM')).toBeVisible();
      expect(online().length).toBeLessThan(6); // It waits for a pause in the typing.
      await userEvent.click(button('Clear'));
      expect(router.path + router.search).toBe('/radio/search?country=IT');
      await screen.findByText('Popular FM');

      await visit('/radio');
      expect(scope()).toBe('Radio');
      const before = online().length;
      await userEvent.type(field(), 'roma');
      await settled('roma');
      expect(router.path).toBe('/search');
      expect(online()).toHaveLength(before);
    });

    it('lets people choose another scope and return', async () => {
      await open('/radio/search');
      await choose(/^Library/);
      expect(scope()).toBe('Library');
      await choose(/^Online stations/);
      expect(scope()).toBe('Online stations');
      await userEvent.keyboard('roma');
      expect(router.path).toBe('/radio/search');
      await choose(/^Library/);
      expect(router.path + router.search).toBe('/search?q=roma&in=library');
      await userEvent.click(button(/^Search in/));
      expect(screen.queryByRole('menuitemradio', { name: 'Online stations' })).toBeNull();
    });

    it('never gets words for another scope after a return to its page', async () => {
      await open('/');
      await visit('/radio/search');
      await waitFor(() => expect(scope()).toBe('Online stations'));
      await userEvent.type(field(), 'jazz');
      await screen.findByText('jazz FM');
      await choose(/^Library/);
      expect(router.search).toBe('?q=jazz&in=library');
      await userEvent.click(button('Clear'));
      await waitFor(() => expect(router.path).toBe('/radio/search'));
      await screen.findByText('jazz FM');
      expect(scope()).toBe('Library');
      expect(field()).toHaveValue('');
      await userEvent.type(field(), 'secret');
      expect(router.path + router.search).toBe('/search?q=secret&in=library');
      await settled('secret');
      const words = asked.filter(({ pathname }) => pathname.startsWith('/api/v1/stations/search'));
      expect(words.map(({ searchParams }) => searchParams.get('q') ?? '').join()).not.toContain('s');

      // Also letters that are typed on the way back.
      const input = field() as HTMLInputElement;
      for (const value of ['', 's']) {
        input.value = value;
        input.dispatchEvent(new InputEvent('input', { bubbles: true }));
      }
      await waitFor(() => expect(router.search).toBe('?q=s&in=library'));
      await userEvent.click(button('Clear'));
      await waitFor(() => expect(router.path).toBe('/radio/search'));
      await choose(/^Online stations/);
      expect(field()).toHaveValue('jazz');
    });
  });

  describe('on a phone', () => {
    beforeEach(() => void (viewport.width = 390));
    const magnifier = () => screen.getByRole('link', { name: 'Search' });

    it('has a page with the scope of the page before, also after a reload', async () => {
      const close = await open('/playlists');
      expect(screen.queryByRole('textbox')).toBeNull();
      await userEvent.click(magnifier());
      await waitFor(() => expect(router.search).toBe('?in=playlists'));
      await waitFor(() => expect(field()).toHaveFocus());
      expect(scope()).toBe('Playlists');
      close();
      await open(router.path + router.search);
      expect(scope()).toBe('Playlists');
    });

    it('keeps the words when the magnifier is tapped, and stays when they are cleared', async () => {
      answers.o = found({ tracks: [song('One')] });
      await open('/library/songs');
      await userEvent.click(magnifier());
      await userEvent.type(field(), 'o');
      await screen.findByRole('button', { name: /^One/ });
      const main = screen.getByRole('main');
      main.scrollTop = 300;
      await userEvent.click(magnifier());
      expect(field()).toHaveValue('o');
      expect(main.scrollTop).toBe(0);
      await userEvent.click(button('Clear'));
      expect(router.path + router.search).toBe('/search?in=library');
      await waitFor(() => expect(screen.queryByRole('button', { name: /^One/ })).toBeNull());
    });

    it('has a field on the page for online stations', async () => {
      await open('/radio/search');
      await userEvent.type(await screen.findByRole('textbox', { name: 'Search online stations' }), 'roma');
      expect(router.search).toBe('?q=roma');
      expect(await screen.findByText('roma FM')).toBeVisible();
    });
  });
});
