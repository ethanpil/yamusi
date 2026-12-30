import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { household, receiver, stream, zone } from '../test/house';
import { Clock } from './clock.svelte';
import { House } from './house.svelte';
import { Player } from './player.svelte';
import { Selection } from './selection.svelte';

let house: House;

beforeEach(() => {
  house = new House();
  house.update(household());
});

const says = (id: string) => {
  const found = house.zone(id);
  return found && house.says(found).join('');
};

describe('House', () => {
  it('says what a zone plays and with whom', () => {
    expect(says('a.main')).toBe('Harbour Lights, with Kitchen');
    expect(says('a.zone3')).toBe('Not playing');
    expect(says('b.zone2')).toBe('Off');
    house.update(household({ streams: [stream('s1', ['a.main'], { state: 'paused' })] }));
    expect(says('a.main')).toBe('Paused: Harbour Lights');
    expect(house.says(house.zone('a.main')!)).toEqual(['Paused: ', 'Harbour Lights']); // Names are apart.
  });

  it('adds the receiver to names that several zones have', () => {
    house.update(
      household({
        receivers: [
          receiver('a', 'Cabinet', [zone('a.main', 'Main'), zone('a.zone2', 'Kitchen')]),
          receiver('b', 'Shed', [zone('b.main', 'Main')]),
        ],
      }),
    );
    expect(house.names(['a.main', 'a.zone2'])).toBe('Main (Cabinet) + Kitchen');
  });

  it('moves the position only while music plays', () => {
    const positionAt = new Date(Date.now() - 10_000).toISOString();
    const at = (more: object) => house.position(stream('s', [], { position: 5, positionAt, ...more }));
    expect(at({})).toBeCloseTo(15, 0);
    expect(at({ state: 'paused' })).toBe(5);
    expect(at({ now: { kind: 'track', title: '', duration: 12 } })).toBe(12);
  });
});

describe('Player', () => {
  function select(...ids: string[]) {
    const selection = new Selection(house);
    selection.set(ids);
    return new Player(house, selection);
  }

  it('knows the music, its volume, and who could join', () => {
    const player = select('a.main', 'a.zone2', 'a.zone3', 'b.zone2');
    expect(player.stream?.id).toBe('s1');
    expect(player.silent).toEqual(['a.zone3', 'b.zone2']);
    expect(player.volume).toBe(46); // The loudest. Office is off.
    expect(player.playing).toBe(true);
  });

  it('has no single stream when zones play different things', () => {
    house.update(
      household({ streams: [stream('s1', ['a.main', 'a.zone2']), stream('s2', ['b.main'])] }),
    );
    const player = select('a.main', 'b.main');
    expect(player.streams).toHaveLength(2);
    expect(player.stream).toBeNull();
  });

  it('has no volume while all zones are off', () => {
    expect(select('b.zone2').volume).toBeNull();
  });

  it('offers the latest music that gave way in the selected zones', () => {
    const now = { kind: 'track' as const, title: 'x' };
    const resumable = [
      { id: 'old', zoneIds: ['b.main'], now, at: '2026-01-01T00:00:00Z', reason: '' },
      { id: 'new', zoneIds: ['b.main'], now, at: '2026-01-02T00:00:00Z', reason: '' },
      { id: 'other', zoneIds: ['a.main'], now, at: '2026-01-03T00:00:00Z', reason: '' },
    ];
    house.update(household({ resumable }));
    expect(select('b.main').resumable?.id).toBe('new');
  });
});

describe('Clock', () => {
  beforeEach(() => vi.useFakeTimers({ now: 1_000_000_000_000 }));
  afterEach(() => vi.useRealTimers());

  it('learns how far the clock of the server is ahead', () => {
    const clock = new Clock();
    const ahead = 90_250;
    for (let i = 0; i < 40; i++) {
      vi.advanceTimersByTime(333);
      const now = Date.now();
      const header = new Date(now + ahead).toUTCString(); // Full seconds only.
      clock.observe(header, now - 20, now + 20);
    }
    expect(Math.abs(clock.now - Date.now() - ahead)).toBeLessThan(100);
  });

  it('starts over when someone sets a clock, and ignores a missing header', () => {
    const clock = new Clock();
    const now = Date.now();
    clock.observe(new Date(now + 60_000).toUTCString(), now, now);
    clock.observe(new Date(now).toUTCString(), now, now);
    clock.observe(null, now, now);
    expect(Math.abs(clock.now - now)).toBeLessThan(1000);
  });
});
