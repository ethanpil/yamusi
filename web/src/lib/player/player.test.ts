import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, receiver, stream, zone } from '../../test/house';
import { house } from '../house.svelte';
import { router } from '../router.svelte';
import { selection } from '../selection.svelte';
import InputGrid from './InputGrid.svelte';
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

it('sends shuffle and repeat to receivers that play by themselves', async () => {
  const now = { kind: 'track' as const, title: 'One', input: 'spotify' };
  const own = stream('a.spotify', ['a.main'], { owned: false, now, shuffle: 'songs', repeat: 'one' });
  house.update(household({ streams: [own] }));
  const control = vi.fn((_body: unknown) => json(200, { failed: [], late: [] }));
  fakeServer({ 'POST /api/v1/control': control });
  render(NowPlaying, { onclose: vi.fn() });
  expect(screen.getByRole('button', { name: 'Shuffle' })).toHaveAttribute('aria-pressed', 'true');
  await userEvent.click(screen.getByRole('button', { name: 'Repeat one' }));
  expect(control.mock.lastCall?.[0]).toMatchObject({ command: 'repeat' });
});

it('shows a station without a place to seek to', () => {
  const now = { kind: 'station' as const, title: 'Night Jazz', artist: 'Late Night Quartet', stationId: '1' };
  house.update(household({ streams: [stream('s1', ['a.main'], { now, canSeek: false })] }));
  render(NowPlaying, { onclose: vi.fn() });
  expect(screen.getByText('Late Night Quartet')).toBeInTheDocument();
  expect(screen.queryByRole('slider', { name: 'Position' })).toBeNull();
});

it('says that a station connects', () => {
  const now = { kind: 'station' as const, title: 'Night Jazz', stationId: '1' };
  house.update(household({ streams: [stream('s1', ['a.main'], { now, state: 'loading' })] }));
  render(NowPlaying, { onclose: vi.fn() });
  expect(screen.getByText('Connecting…')).toBeInTheDocument();
});

it('says why there are no inputs', () => {
  house.update({ ...household(), receivers: [receiver('a', 'RX-A6A', [zone('a.main', 'Living room')], false)] });
  const { unmount } = render(InputGrid);
  expect(screen.getByText('RX-A6A is offline')).toBeInTheDocument();
  unmount();
  house.update({ ...household(), receivers: [receiver('a', 'RX-A6A', [zone('a.main', 'Living room')])] });
  render(InputGrid);
  expect(screen.getByText('No inputs here')).toBeInTheDocument();
});
