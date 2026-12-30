import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, stream } from '../../test/house';
import { house } from '../house.svelte';
import { router } from '../router.svelte';
import { selection } from '../selection.svelte';
import NowPlaying from './NowPlaying.svelte';

beforeEach(() => {
  const now = { kind: 'track' as const, title: 'One', artist: 'Ann', album: 'X', albumId: '5', trackId: '1' };
  const queue = { length: 2, index: 0, version: 1, shuffle: false, repeat: 'off' as const };
  house.update(household({ streams: [stream('s1', ['a.main', 'a.zone2'], { now, queue })] }));
  selection.set(['a.main']);
  fakeServer({ 'GET /api/v1/library/tracks/1': () => json(200, { id: '1', artistId: '7', title: 'One', format: 'flac' }) });
});

it.each([
  ['button', 'Queue', '/queue'],
  ['link', 'Ann', '/artists/7'],
  ['link', 'X', '/albums/5'],
])('closes with the %s %s, also on that page', async (role, name, path) => {
  const stop = router.start();
  router.go(path);
  const { length } = history;
  const onclose = vi.fn();
  render(NowPlaying, { onclose });
  await userEvent.click(await screen.findByRole(role, { name }));
  expect(onclose).toHaveBeenCalledOnce();
  expect(router.path).toBe(path);
  expect(history.length).toBe(length);
  stop();
});
