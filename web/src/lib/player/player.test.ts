import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, receiver, stream, zone } from '../../test/house';
import { house } from '../house.svelte';
import QueueChoice from '../../pages/queue/QueueChoice.svelte';
import { isolated } from '../bidi';
import { router } from '../router.svelte';
import { selection } from '../selection.svelte';
import EntryRow from '../zones/EntryRow.svelte';
import ZoneRow from '../zones/ZoneRow.svelte';
import ZonesLabel from '../zones/ZonesLabel.svelte';
import InputGrid from './InputGrid.svelte';
import NowPlaying from './NowPlaying.svelte';
import PlayerBar from './PlayerBar.svelte';
import SleepDialog from './SleepDialog.svelte';
import { playerView } from './view.svelte';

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
  playerView.open = true;
  render(NowPlaying, { onclose: vi.fn() });
  await userEvent.click(await screen.findByRole(role, { name }));
  expect(playerView.open).toBe(false);
  expect(router.path).toBe(path);
  expect(history.length).toBe(length);
  stop();
});

it('closes with Open tuner in the inputs, also on that page', async () => {
  const inputs = [{ id: 'tuner', name: 'Tuner', network: false, linkable: false }, { id: 'net_radio', name: 'Net Radio', network: true, linkable: true }];
  const main = zone('a.main', 'Living room', { inputs });
  house.update(household({ receivers: [receiver('a', 'RX-A6A', [main])], streams: [] }));
  fakeServer({
    'GET /api/v1/receivers/a/tuner': () => json(200, { bands: [], presets: [], presetCount: 40 }),
    'GET /api/v1/receivers/a/presets': () => json(200, { items: [], count: 40 }),
  });
  router.go('/radio/tuner?receiver=a');
  playerView.open = true;
  render(NowPlaying, { onclose: vi.fn() });
  await userEvent.click(screen.getByRole('button', { name: 'Inputs' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Open tuner' }));
  expect(playerView.open).toBe(false);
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

it('offers to move only music of yamusi, and only if there is another zone', async () => {
  const now = { kind: 'track' as const, title: 'One' };
  const button = () => screen.queryByRole('button', { name: 'Move' });
  render(NowPlaying, { onclose: vi.fn() });
  expect(button()).not.toBeNull();
  const all = house.zones.map((zone) => zone.id);
  for (const other of [
    stream('s1', ['a.main'], { now, owned: false }),
    stream('s1', ['a.main'], { now: { kind: 'announcement', title: 'Dinner' } }),
    stream('s1', all, { now }),
  ]) {
    house.update(household({ streams: [other] }));
    await vi.waitFor(() => expect(button()).toBeNull());
  }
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

/** The texts whose first letter decides the direction, once each. */
const running = (container: HTMLElement) =>
  [...new Set([...container.querySelectorAll('[dir=auto]')].map((element) => element.textContent.trim()))].sort();

it('lets only a name alone run right to left, and not a sentence that starts with one', () => {
  const [salon, kitchen] = ['\u05e1\u05dc\u05d5\u05df', '\u05de\u05d8\u05d1\u05d7'];
  const zones = [zone('a.main', salon), zone('a.zone2', kitchen)];
  const now = { kind: 'track' as const, title: 'One', artist: salon };
  const error = `${isolated(salon)} doesn't answer`;
  const show = (more: object = {}, ids = ['a.main', 'a.zone2']) => {
    const playing = stream('s1', ['a.main', 'a.zone2'], { now, ...more });
    house.update(household({ groups: [], receivers: [receiver('a', 'RX', [...zones, zone('a.zone3', 'Den')])], streams: [playing] }));
    selection.set(ids);
    return playing;
  };
  const queue = show();
  const bar = render(PlayerBar, { compact: false, openZones: vi.fn() });
  expect(running(bar.container)).toEqual(['One', salon]);
  const list = render(QueueChoice, { stream: queue });
  expect(running(list.container)).toEqual(['One']);
  const label = render(ZonesLabel, { selection });
  expect(running(label.container)).toEqual([kitchen, salon]);
  bar.unmount();

  show({ error });
  const broken = render(PlayerBar, { compact: false, openZones: vi.fn() });
  expect(running(broken.container)).toEqual(['One']);
  expect(broken.container).toHaveTextContent(error);
  broken.unmount();

  show({}, ['a.main']);
  const one = render(PlayerBar, { compact: false, openZones: vi.fn() });
  expect(one.container.querySelector('.target strong')).toHaveAttribute('dir', 'auto');
});

it('does the same for several streams, and for zones that share a name', () => {
  const [salon, one, two] = ['\u05e1\u05dc\u05d5\u05df', '\u05d0\u05d7\u05d3', '\u05e9\u05ea\u05d9\u05d9\u05dd'];
  const both = [zone('a.main', salon, { streamId: 's1' }), zone('b.main', salon, { streamId: 's2' })];
  house.update(
    household({
      groups: [],
      receivers: [
        receiver('a', 'RX', [both[0]!, zone('a.zone2', 'Den', { streamId: 's1' })]),
        receiver('b', 'TX', [both[1]!, zone('b.zone2', 'Attic', { streamId: 's1' })]),
        receiver('c', 'Spare', [zone('c.main', 'Porch')]),
      ],
      streams: [
        stream('s1', ['a.main', 'a.zone2', 'b.zone2'], { now: { kind: 'track', title: one } }),
        stream('s2', ['b.main'], { now: { kind: 'track', title: two } }),
      ],
    }),
  );
  selection.set(['a.main', 'b.main']);

  const bar = render(PlayerBar, { compact: false, openZones: vi.fn() });
  expect(running(bar.container)).toEqual(['2 things playing', one, two]);
  bar.unmount();

  const player = render(NowPlaying, { onclose: vi.fn() });
  expect(running(player.container)).toEqual(['2 things playing', one, two]);
  expect(player.container).toHaveTextContent(`${isolated(one)} \u00b7 ${isolated(two)}`);
  player.unmount();

  const den = render(ZoneRow, { zone: house.zone('a.zone2')!, selection, volume: false });
  expect(running(den.container)).toEqual(['Den', one]);
  expect(den.container).toHaveTextContent(`${isolated(salon)} (RX)`);

  const receiverRow = render(EntryRow, { entry: house.receiverEntries[0]!, selection });
  expect(receiverRow.container).toHaveTextContent(`${isolated(salon)} + Den`);
});

it('shows the album, time, place in the queue, and format in the bar', async () => {
  const now = { kind: 'track' as const, title: 'One', artist: 'Ann', album: 'X', trackId: '1', duration: 222 };
  const queue = { length: 12, index: 2, version: 1, shuffle: false, repeat: 'off' as const };
  const show = (more: object) =>
    house.update(household({ streams: [stream('s1', ['a.main'], { state: 'paused', position: 67, now, queue, ...more })] }));
  show({});
  const { container } = render(PlayerBar, { compact: false, openZones: vi.fn() });
  const bar = () => container.querySelector('.open')?.textContent.replace(/[\u2068\u2069]/g, '').replace(/\s+/g, ' ');
  expect(bar()).toContain('Ann · X');
  expect(bar()).toContain('1:07 / 3:42');
  await vi.waitFor(() => expect(bar()).toContain('3 of 12 · FLAC'));
  expect(screen.getByRole('button', { name: /3 minutes 42 seconds, song 3 of 12, FLAC ?, open player$/ })).toBeVisible();

  show({ now: { kind: 'station', title: 'Night Jazz', artist: 'Late Night Quartet' }, queue: undefined });
  await vi.waitFor(() => expect(bar()).toContain('Late Night Quartet'));
  expect(bar()).not.toMatch(/\d:\d\d| of |FLAC/);
});

it('waits for the end of a song, and remembers that for timed choices', async () => {
  const set = vi.fn((_body: unknown) => new Response(null, { status: 204 }));
  fakeServer({ 'PUT /api/v1/zones/sleep': set });
  const choose = async (name: string) => {
    const { unmount } = render(SleepDialog, { onclose: vi.fn() });
    await userEvent.click(screen.getByRole('button', { name }));
    unmount();
    return set.mock.lastCall?.[0];
  };
  expect(await choose('15 min')).toEqual({ zoneIds: ['a.main'], minutes: 15, finishSong: false });
  expect(await choose('End of song')).toEqual({ zoneIds: ['a.main'], minutes: 0, finishSong: true });
  const { unmount } = render(SleepDialog, { onclose: vi.fn() });
  await userEvent.click(screen.getByRole('switch', { name: 'Finish the song' }));
  unmount();
  expect(localStorage.getItem('yamusi-finish-song')).toBe('yes');
  expect(await choose('15 min')).toEqual({ zoneIds: ['a.main'], minutes: 15, finishSong: true });
  localStorage.clear();
});

it('offers no end of a song for a station', () => {
  const now = { kind: 'station' as const, title: 'Night Jazz', stationId: '1' };
  house.update(household({ streams: [stream('s1', ['a.main'], { now })] }));
  render(SleepDialog, { onclose: vi.fn() });
  expect(screen.queryByRole('button', { name: 'End of song' })).toBeNull();
});

it.each([
  [-60, true, 'Off after song'],
  [20 * 60, true, 'Off in 20 min'],
  [20 * 60, undefined, 'Off in 20 min'],
])('shows a sleep timer that ends in %s seconds', (seconds, sleepAfterSong, label) => {
  const sleepAt = new Date(Date.now() + seconds * 1000).toISOString();
  const main = zone('a.main', 'Living room', { sleepAt, sleepAfterSong });
  house.update(household({ receivers: [receiver('a', 'RX-A6A', [main])], streams: [] }));
  render(NowPlaying, { onclose: vi.fn() });
  expect(screen.getByRole('button', { name: label })).toBeInTheDocument();
});
