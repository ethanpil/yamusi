import { fireEvent, render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Album as AlbumInfo, Artist as ArtistInfo, Track } from '$lib/api/types';
import { house } from '$lib/house.svelte';
import { router } from '$lib/router.svelte';
import { selection } from '$lib/selection.svelte';
import { fakeServer, json } from '../../test/fakes';
import { household } from '../../test/house';
import { commonQuality, discs } from './discs';
import Album from './Album.svelte';
import AlbumCard from './AlbumCard.svelte';
import ArtistCard from './ArtistCard.svelte';
import { albumMenu } from './collections';
import { labels, letterAt, letterFor, letterOf } from './letters';
import LetterRail from './LetterRail.svelte';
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
    expect(letterFor([{ letter: 'A', offset: 0 }, { letter: 'ა', offset: 2 }], 0, 'ა')).toBe(1);
  });

  it('jumps to the same letter again after someone scrolled', async () => {
    const onjump = vi.fn();
    const { rerender } = render(LetterRail, { letters, first: 0, onjump });
    const rail = screen.getByRole('slider', { name: 'Letter' });
    const jump = async (first: number) => {
      const jumped = fireEvent.keyDown(rail, { key: 'c' });
      await Promise.all([jumped, rerender({ first })]);
      expect(rail).toHaveAttribute('aria-valuetext', 'C');
    };
    await jump(8); // The end of the list is too short for its first item.
    await rerender({ first: 0 });
    expect(rail).toHaveAttribute('aria-valuetext', '#');
    await jump(8);
    expect(onjump).toHaveBeenCalledTimes(2);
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

it('does not call an album gone because of the one before', async () => {
  fakeServer({
    'GET /api/v1/library/albums/1': () => json(404, { detail: 'This is gone.' }),
    'GET /api/v1/library/albums/2': () => new Promise(() => {}) as never,
  });
  const { rerender } = render(Album, { params: { id: '1' } });
  expect(await screen.findByText('This album is gone')).toBeVisible();
  await rerender({ params: { id: '2' } });
  expect(screen.queryByText('This album is gone')).toBeNull();
});

describe('cards', () => {
  const album = { id: '5', title: 'Paper Moons', artist: 'Ann', artistId: '7', trackCount: 9 } as AlbumInfo;
  const artist = { id: '7', name: 'Ann', albumCount: 2, trackCount: 20 } as ArtistInfo;

  it.each([
    ['Shuffle', 'replace', { shuffle: true }],
    ['Play next', 'next', {}],
    ['Add to queue', 'end', {}],
  ])('offers %s for albums and artists', async (label, mode, more) => {
    house.update(household());
    selection.set(['a.main']);
    const play = vi.fn((_body: unknown) => json(200, { failed: [], late: [] }));
    fakeServer({ 'POST /api/v1/play': play });
    render(AlbumCard, { album });
    render(ArtistCard, { artist });
    for (const [name, kind, id] of [['Paper Moons', 'album', '5'], ['Ann', 'artist', '7']]) {
      await fireEvent.click(screen.getByRole('button', { name: `More for ${name}` }));
      await fireEvent.click(screen.getByRole('menuitem', { name: label }));
      await vi.waitFor(() =>
        expect(play.mock.lastCall?.[0]).toMatchObject({ zoneIds: ['a.main'], mode, item: { kind, id, ...more } }),
      );
    }
  });

  it('lead to the artist, but not from there', () => {
    const labels = () => albumMenu(album).map((item) => item.label);
    router.go('/library/albums');
    expect(labels()).toEqual(['Shuffle', 'Play next', 'Add to queue', 'Add to playlist', 'Go to artist']);
    router.go('/artists/7');
    expect(labels()).not.toContain('Go to artist');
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
    expect(router.search).toBe('');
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
