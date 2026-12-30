import { expect, it } from 'vitest';
import { found, playlist, song } from '../../test/search';
import { pages } from '../index';
import { countIn, isCut, isScope, scopeOf } from './scopes';

it('takes the scope from the page', () => {
  const of = (scope: string) => pages.map(({ path }) => path).filter((path) => scopeOf(path) === scope);
  expect(of('library')).toEqual([
    '/library/albums',
    '/library/artists',
    '/library/songs',
    '/library/genres',
    '/library/folders',
    '/albums/:id',
    '/artists/:id',
    '/genres/:id',
    '/folders/:id',
  ]);
  expect(of('playlists')).toEqual(['/playlists']);
  expect(of('radio')).toEqual(['/radio', '/radio/search', '/radio/tuner']);
  for (const scope of ['inputs', 'scenes', 'schedules', 'announcements']) expect(of(scope)).toEqual([`/${scope}`]);
  expect(of('everything').filter((path) => !path.startsWith('/settings'))).toEqual([
    '/',
    '/search',
    '/playlists/:id',
    '/queue',
  ]);
});

it('knows only its own scopes', () => {
  expect(isScope('radio')).toBe(true);
  for (const text of [null, '', 'queue', 'toString']) expect(isScope(text)).toBe(false);
});

it("adds up the server's counts, which can be higher than the lists", () => {
  const counts = { tracks: { total: 1000, more: true }, albums: { total: 2, more: false }, playlists: { total: 31, more: false } };
  const result = found({ tracks: [song('One')], playlists: [playlist('Evening')], counts });
  expect(countIn(result, 'library')).toBe('1002+');
  expect(countIn(result, 'playlists')).toBe('31');
  expect(countIn(result, 'radio')).toBe('');
  expect(isCut(result, 'playlists')).toBe(true);
  expect(isCut(result, 'radio')).toBe(false);
});
