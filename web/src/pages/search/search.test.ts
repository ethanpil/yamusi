import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { router } from '$lib/router.svelte';
import { json } from '../../test/fakes';
import { Finder, finder } from './finder.svelte';
import Search from './Search.svelte';

const answer = (...titles: string[]) => ({
  artists: [],
  albums: [],
  playlists: [],
  stations: [],
  tracks: titles.map((title, i) => ({ id: `${i}`, title, artist: 'Ann', album: 'X', duration: 9 })),
});

/** Answers each search when the test says so. */
function slowServer() {
  const waiting = new Map<string, (titles: string[]) => void>();
  vi.stubGlobal(
    'fetch',
    vi.fn(
      (request: Request) =>
        new Promise<Response>((resolve, reject) => {
          const q = new URL(request.url).searchParams.get('q') ?? '';
          waiting.set(q, (titles) => resolve(json(200, answer(...titles))));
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
    const found = new Finder();
    found.find('p');
    await vi.advanceTimersByTimeAsync(0);
    found.find(' paper ');
    await vi.advanceTimersByTimeAsync(200);
    waiting.get('p')?.(['Old']);
    waiting.get('paper')?.(['Paper Moons']);
    await vi.advanceTimersByTimeAsync(0);
    expect(found.result?.tracks[0]?.title).toBe('Paper Moons');
    expect(found.problem).toBe('');

    found.find('paper x');
    expect(found.result).not.toBeNull(); // Nothing flickers.
    await vi.advanceTimersByTimeAsync(200);
    waiting.get('paper x')?.([]);
    await vi.advanceTimersByTimeAsync(0);
    expect(found.empty).toBe(true);

    found.find('');
    expect(found.result).toBeNull();
  });
});

describe('Search', () => {
  it('moves from the field through the results and back', async () => {
    vi.stubGlobal('fetch', async () => json(200, answer('One', 'Two')));
    router.go('/search', { replace: true });
    finder.find('');
    render(Search);
    const field = screen.getByRole('textbox', { name: 'Search' });
    await userEvent.type(field, 'o');
    expect(router.query.get('q')).toBe('o');
    const one = await screen.findByRole('button', { name: /^One/ });
    await userEvent.keyboard('{Enter}');
    expect(one).toHaveFocus();
    await userEvent.keyboard('{ArrowDown}');
    expect(screen.getByRole('button', { name: /^Two/ })).toHaveFocus();
    await userEvent.keyboard('{ArrowUp}{ArrowUp}');
    expect(field).toHaveFocus();
    await userEvent.keyboard('{Escape}');
    expect(field).toHaveValue('');
    expect(router.search).toBe('');
  });

  it('shows the last results on return, and loads them again', async () => {
    let title = 'Old';
    vi.stubGlobal('fetch', async () => json(200, answer(title)));
    router.go('/search?q=o', { replace: true });
    const { unmount } = render(Search);
    await screen.findByRole('button', { name: /^Old/ });
    unmount();
    title = 'New';
    render(Search);
    expect(screen.getByRole('button', { name: /^Old/ })).toBeVisible();
    await screen.findByRole('button', { name: /^New/ });
    expect(screen.queryByRole('button', { name: /^Old/ })).toBeNull();
  });

  it('starts empty after a search on an earlier visit', async () => {
    vi.stubGlobal('fetch', async () => json(200, answer('One')));
    router.go('/search?q=o', { replace: true });
    const { unmount } = render(Search);
    await screen.findByRole('button', { name: /^One/ });
    unmount();
    router.go('/search', { replace: true });
    render(Search);
    await vi.waitFor(() => expect(screen.queryByRole('button', { name: /^One/ })).toBeNull());
  });
});
