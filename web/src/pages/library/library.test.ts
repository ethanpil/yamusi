import { fireEvent, render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Track } from '$lib/api/types';
import { router } from '$lib/router.svelte';
import { fakeServer, json } from '../../test/fakes';
import { commonQuality, discs } from './discs';
import { labels, letterAt, letterFor, letterOf } from './letters';
import LibraryEmpty from './LibraryEmpty.svelte';
import Shelf from './Shelf.svelte';
import { Sort } from './sorts.svelte';

const letters = [
  { letter: '#', offset: 0 },
  { letter: 'A', offset: 3 },
  { letter: 'C', offset: 10 },
  { letter: '…', offset: 50 },
];

describe('letters', () => {
  it('finds the letter of an item', () => {
    expect([0, 2, 3, 49, 50, 999].map((index) => letterOf(letters, index))).toEqual([0, 0, 1, 2, 3, 3]);
    expect(letterOf([], 5)).toBe(0);
  });

  it('finds the letter under a finger, also past the ends', () => {
    expect([-20, 0, 99, 100, 399, 500].map((y) => letterAt(letters, y, 400))).toEqual([0, 0, 0, 1, 3, 3]);
  });

  it('leaves out letters that have no room', () => {
    expect(labels(letters, 400)).toEqual(['#', 'A', 'C', '…']);
    expect(labels(letters, 30)).toEqual(['#', '·', 'C', '·']);
  });

  it('moves with keys and stays within the list', () => {
    const go = (at: number, key: string) => letterFor(letters, at, key);
    expect(go(1, 'ArrowDown')).toBe(2);
    expect(go(0, 'ArrowUp')).toBe(0);
    expect(go(1, 'PageDown')).toBe(3);
    expect(go(1, 'End')).toBe(3);
    expect(go(0, 'c')).toBe(2);
    expect(go(0, 'b')).toBeNull();
    expect(go(0, 'Tab')).toBeNull();
  });
});

describe('albums', () => {
  const song = (id: string, disc?: number, more = {}) =>
    ({ id, disc, format: 'flac', bitDepth: 16, sampleRate: 44100, ...more }) as Track;

  it('puts songs on their discs', () => {
    const all = discs([song('1', 1), song('2', 1), song('3', 2)]);
    expect(all.map((disc) => [disc.number, disc.tracks.length])).toEqual([[1, 2], [2, 1]]);
    expect(discs([song('1')])).toHaveLength(1);
    expect(discs([])).toEqual([]);
  });

  it('tells the quality that all songs share', () => {
    expect(commonQuality([song('1'), song('2')])).toBe('FLAC · 16 bit · 44.1 kHz');
    expect(commonQuality([song('1'), song('2', 1, { bitDepth: 24 })])).toBe('FLAC');
    expect(commonQuality([song('1'), song('2', 1, { format: 'mp3' })])).toBe('');
    expect(commonQuality([])).toBe('');
  });
});

describe('Sort', () => {
  beforeEach(() => {
    localStorage.clear();
    router.go('/library/albums', { replace: true });
  });

  it('remembers the order', () => {
    const sort = new Sort('x', ['title', 'year']);
    expect(sort.key).toBe('title');
    sort.key = 'year';
    expect(new Sort('x', ['title', 'year']).key).toBe('year');
    expect(new Sort('x', ['title', 'artist']).key).toBe('title');
  });

  it('follows a link until someone chooses an order', () => {
    const sort = new Sort('x', ['title', 'added']);
    router.go('/library/albums?sort=added');
    expect(sort.key).toBe('added');
    sort.key = 'title';
    expect(sort.key).toBe('title');
    expect(location.search).toBe('');
  });
});

describe('LibraryEmpty', () => {
  const idle = { running: false, checked: 0, total: 0, added: 0, updated: 0, removed: 0 };

  it('leads to the music folders if there are none', async () => {
    fakeServer({
      'GET /api/v1/library/sources': () => json(200, { items: [] }),
      'GET /api/v1/library/scan': () => json(200, idle),
    });
    render(LibraryEmpty);
    await fireEvent.click(await screen.findByRole('button', { name: 'Add music folder' }));
    expect(router.path).toBe('/settings/folders');
  });

  it('says why a folder is empty', async () => {
    const problem = "Can't read /music. Check its permissions.";
    fakeServer({
      'GET /api/v1/library/sources': () => json(200, { items: [{ id: '1', problem }] }),
      'GET /api/v1/library/scan': () => json(200, idle),
    });
    render(LibraryEmpty);
    expect(await screen.findByText(problem)).toBeVisible();
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Music folders' })).toBeVisible());
  });
});

it('shows the arrows of a shelf when more cards arrive', async () => {
  const children = createRawSnippet(() => ({ render: () => '<li>One</li>' }));
  render(Shelf, { title: 'Albums', children });
  const row = screen.getByRole('list', { name: 'Albums' });
  Object.defineProperties(row, {
    clientWidth: { value: 300 },
    scrollWidth: { get: () => row.children.length * 200 },
  });
  expect(screen.queryByRole('button', { name: 'More of Albums' })).toBeNull();
  row.append(document.createElement('li'));
  expect(await screen.findByRole('button', { name: 'More of Albums' })).toBeEnabled();
});
