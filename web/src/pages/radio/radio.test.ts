import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Input } from '$lib/api/types';
import { questions } from '$lib/questions.svelte';
import { router } from '$lib/router.svelte';
import { toasts } from '$lib/toasts.svelte';
import { fakeServer, json } from '../../test/fakes';
import { receiver, zone } from '../../test/house';
import { countryName } from './countries';
import FindStations from './FindStations.svelte';
import { StationFinder } from './finder.svelte';
import StationDialog from './StationDialog.svelte';
import { tunersOf } from './tuners';

const wanted = { q: '', country: '', tag: '' };
const found = (id: string) => ({ id, name: id });

describe('the search', () => {
  it('adds the next page, without the stations that moved into it', async () => {
    const fetch = fakeServer({
      'GET /api/v1/stations/search': () => json(200, { items: [found('1'), found('2')], more: true }),
    });
    const finder = new StationFinder();
    finder.find(wanted);
    await vi.waitFor(() => expect(finder.items).toHaveLength(2));
    fetch.mockImplementationOnce(async (request) => {
      expect(new URL(request.url).searchParams.get('offset')).toBe('50');
      return json(200, { items: [found('2'), found('3')], more: false });
    });
    await finder.add();
    expect(finder.items?.map((station) => station.id)).toEqual(['1', '2', '3']);
    expect(finder.more).toBe(false);
  });

  it('keeps the stations when the next page fails', async () => {
    toasts.clear();
    fakeServer({ 'GET /api/v1/stations/search': () => json(200, { items: [found('1')], more: true }) });
    const finder = new StationFinder();
    finder.find(wanted);
    await vi.waitFor(() => expect(finder.items).toHaveLength(1));
    fakeServer({ 'GET /api/v1/stations/search': () => json(503, { detail: 'Try again later.' }) });
    await finder.add();
    expect(finder).toMatchObject({ problem: '', more: true, adding: false });
    expect(toasts.items[0]?.text).toBe('Try again later.');
  });

  it('says so when the old answer no longer fits and the new one is slow', async () => {
    let answer: (response: Response) => void = () => {};
    fakeServer({ 'GET /api/v1/stations/search': () => json(200, { items: [], more: false }) });
    const finder = new StationFinder();
    finder.find({ ...wanted, q: 'zebra' });
    await vi.waitFor(() => expect(finder.items).toEqual([]));
    vi.stubGlobal('fetch', () => new Promise((resolve) => (answer = resolve)));
    finder.find({ ...wanted, q: 'jazz' });
    expect(finder.slow).toBe(false);
    await vi.waitFor(() => expect(finder.slow).toBe(true), 2000);
    answer(json(200, { items: [found('1')], more: false }));
    await vi.waitFor(() => expect(finder.slow).toBe(false));
    expect(finder.items).toHaveLength(1);
  });

  describe('while a new text waits for its answer', () => {
    /** Finds "ja" with a next page, and then answers only when the test says so. Aborts work as in browsers. */
    async function setUp() {
      fakeServer({ 'GET /api/v1/stations/search': () => json(200, { items: [found('1')], more: true }) });
      const finder = new StationFinder();
      finder.find({ ...wanted, q: 'ja' });
      await vi.waitFor(() => expect(finder.items).toHaveLength(1));
      const asked: string[] = [];
      vi.stubGlobal(
        'fetch',
        (request: Request) =>
          new Promise((_, reject) => {
            const query = new URL(request.url).searchParams;
            asked.push(`${query.get('q')} ${query.get('offset')}`);
            request.signal.addEventListener('abort', () => reject(new DOMException('', 'AbortError')));
          }),
      );
      return { finder, asked };
    }

    it('says so, also when it ended another request', async () => {
      const { finder, asked } = await setUp();
      finder.find({ ...wanted, q: 'jaz' });
      await vi.waitFor(() => expect(asked).toEqual(['jaz 0']));
      finder.find({ ...wanted, q: 'jazz' });
      await vi.waitFor(() => expect(finder.slow).toBe(true), 2000);
      // Still true after the next text, because the stations are even older then.
      finder.find({ ...wanted, q: 'jazzy' });
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(finder.slow).toBe(true);
      finder.leave();
    });

    it("doesn't add its next page to the old stations", async () => {
      const { finder, asked } = await setUp();
      void finder.add();
      await vi.waitFor(() => expect(asked).toEqual(['ja 50']));
      expect(finder.adding).toBe(true);
      finder.find({ ...wanted, q: 'jazz' });
      expect(finder.adding).toBe(false);
      void finder.add();
      await vi.waitFor(() => expect(asked).toHaveLength(2));
      expect(asked).toEqual(['ja 50', 'jazz 0']);
      expect(finder.adding).toBe(false);
      finder.leave();
    });
  });

  it('says "No matches" only for the words in the field', async () => {
    fakeServer({
      'GET /api/v1/settings': () => json(200, { radioSearch: true }),
      'GET /api/v1/stations/search': () => json(200, { items: [], more: false }),
    });
    router.go('/radio/search?q=zebra');
    const { unmount } = render(FindStations);
    expect(await screen.findByText('No matches')).toBeVisible();
    router.go('/radio/search?q=z');
    await vi.waitFor(() => expect(screen.queryByText('No matches')).toBeNull());
    expect(await screen.findByText('No matches')).toBeVisible();
    unmount();
    router.go('/');
  });

  it('ignores the answer to an older text', async () => {
    const answers: ((response: Response) => void)[] = [];
    vi.stubGlobal('fetch', () => new Promise((resolve) => answers.push(resolve)));
    const finder = new StationFinder();
    finder.find({ ...wanted, q: 'ja' });
    await vi.waitFor(() => expect(answers).toHaveLength(1));
    finder.find({ ...wanted, q: 'jazz' });
    await vi.waitFor(() => expect(answers).toHaveLength(2));
    answers[1]?.(json(200, { items: [found('new')], more: false }));
    await vi.waitFor(() => expect(finder.items).toHaveLength(1));
    answers[0]?.(json(200, { items: [found('old')], more: false }));
    await new Promise((resolve) => setTimeout(resolve));
    expect(finder.items?.[0]?.id).toBe('new');
  });

  it('keeps the message until an answer comes', async () => {
    fakeServer({
      'GET /api/v1/stations/search': () => json(503, { detail: "Radio Browser doesn't answer." }),
    });
    const finder = new StationFinder();
    finder.find(wanted);
    await vi.waitFor(() => expect(finder.problem).toBe("Radio Browser doesn't answer."));
    fakeServer({ 'GET /api/v1/stations/search': () => json(200, { items: [], more: false }) });
    await finder.load();
    expect(finder.problem).toBe('');
  });
});

describe('adding by address', () => {
  const silent = {
    kind: 'silent',
    title: "This station doesn't answer",
    body: 'Check the address, or save it and try again later.',
    options: [{ id: 'save', label: 'Save anyway', zoneIds: [] }],
  };
  const post = vi.fn((body: unknown) =>
    (body as { resolve?: string }).resolve ? json(201, { id: '1', name: 'X' }) : json(409, silent),
  );
  const onclose = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    fakeServer({ 'POST /api/v1/stations': post });
    render(StationDialog, { onclose });
  });

  const enter = async (address: string) => {
    if (address) await userEvent.type(screen.getByRole('textbox', { name: 'Address' }), address);
    await userEvent.click(screen.getByRole('button', { name: 'Save station' }));
  };

  it('needs an address', async () => {
    await enter('');
    expect(screen.getByText('Enter the address.')).toBeInTheDocument();
    expect(post).not.toHaveBeenCalled();
  });

  it('asks before it saves a silent station', async () => {
    await enter('radio.example/live');
    await vi.waitFor(() => expect(questions.current?.title).toBe(silent.title));
    questions.answer('save');
    await vi.waitFor(() => expect(onclose).toHaveBeenCalledOnce());
    expect(post.mock.lastCall?.[0]).toMatchObject({ url: 'radio.example/live', resolve: 'save' });
  });

  it('keeps the form when the person cancels the question', async () => {
    await enter('radio.example/live');
    await vi.waitFor(() => expect(questions.current?.title).toBe(silent.title));
    questions.answer(null);
    await vi.waitFor(() => expect(screen.queryByText('Connecting…')).toBeNull());
    expect(onclose).not.toHaveBeenCalled();
    expect(screen.getByRole('textbox', { name: 'Address' })).toHaveValue('radio.example/live');
  });
});

it('offers only the tuners that the selected zones can hear', () => {
  const inputs = [{ id: 'tuner', name: 'Tuner' } as Input];
  const a = receiver('a', 'A', [zone('a.main', 'Living room', { inputs }), zone('a.zone2', 'Kitchen')]);
  const b = receiver('b', 'B', [zone('b.main', 'Den', { inputs })]);
  const c = receiver('c', 'C', [zone('c.main', 'Bath')]);
  const names = (...ids: string[]) => tunersOf([a, b, c], ids).map(({ name }) => name);
  expect(names()).toEqual(['A', 'B']);
  expect(names('b.main')).toEqual(['B']);
  expect(names('a.zone2')).toEqual([]);
});

it('has short names for countries', () => {
  expect(countryName('US')).toBe('United States');
  expect(countryName('nowhere')).toBe('');
  expect(countryName(undefined)).toBe('');
});
