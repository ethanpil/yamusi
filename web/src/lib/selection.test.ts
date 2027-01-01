import { flushSync } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { household, stream } from '../test/house';
import { House } from './house.svelte';
import { Selection } from './selection.svelte';

const minute = 60_000;
let house: House;
let selection: Selection;

const everywhere = ['a.main', 'a.zone2', 'a.zone3', 'b.main', 'b.zone2'];
const cooking = ['a.main', 'a.zone2'];

beforeEach(() => {
  sessionStorage.clear();
  house = new House();
  house.update(household());
  selection = new Selection(house);
});

describe('picking', () => {
  it('starts empty', () => {
    expect(selection.ids).toEqual([]);
    expect(selection.title).toBe('');
    expect(selection.is([])).toBe(false);
  });

  it('selects only the tapped entry', () => {
    selection.pick(['b.main']);
    selection.pick(['a.zone2']);
    expect(selection.ids).toEqual(['a.zone2']);
  });

  it('counts the zones only where the title is a long list of them', () => {
    selection.pick(['a.main', 'a.zone3', 'b.main']);
    expect(selection.listed).toBe(3);
    selection.pick(everywhere);
    expect(selection.listed).toBe(0);
    selection.pick(['a.main', 'b.main']);
    expect(selection.listed).toBe(0);
  });

  it('clears when the only selected entry is tapped again', () => {
    selection.pick(['a.zone2']);
    selection.pick(['a.zone2']);
    expect(selection.ids).toEqual([]);
    selection.pick(cooking);
    selection.pick(['a.zone2', 'a.main']); // The order doesn't matter.
    expect(selection.ids).toEqual([]);
  });

  it('keeps one zone of several when its name is tapped', () => {
    selection.pick(cooking);
    selection.pick(['a.zone2']);
    expect(selection.ids).toEqual(['a.zone2']);
  });

  it('adds and removes with + and the check mark, in the order of the list', () => {
    selection.pick(['b.main']);
    selection.toggle('a.zone2');
    expect(selection.ids).toEqual(['a.zone2', 'b.main']);
    expect(selection.title).toBe('Kitchen + Den');
    selection.toggle('b.main');
    selection.toggle('a.zone2');
    expect(selection.ids).toEqual([]);
  });

  it('has no + while nothing is selected', () => {
    expect(selection.canToggle('a.main')).toBe(false);
    selection.toggle('a.main');
    expect(selection.ids).toEqual([]);
  });
});

describe('groups, receivers, and Everywhere', () => {
  it('names what is selected', () => {
    selection.pick(cooking);
    expect(selection.title).toBe('Cooking');
    selection.toggle('a.zone3');
    expect(selection.title).toBe('All of RX-A6A');
    selection.pick(everywhere);
    expect(selection.title).toBe('Everywhere');
    selection.toggle('b.zone2');
    expect(selection.title).toBe('Living room + Kitchen + Patio + Den');
  });

  it('tells apart selected, partly selected, and not selected', () => {
    selection.pick(cooking);
    expect(selection.pressed(cooking)).toBe(true);
    expect(selection.pressed(everywhere)).toBe('mixed');
    expect(selection.pressed(['b.main', 'b.zone2'])).toBe(false);
    selection.toggle('b.main');
    expect(selection.pressed(cooking)).toBe('mixed');
  });

  it('follows a group that forms by adding zones', () => {
    selection.pick(['a.main']);
    selection.toggle('a.zone2');
    expect(selection.is(cooking)).toBe(true);
  });
});

describe('zones that cannot play music', () => {
  it('are left out of Everywhere and their receiver', () => {
    expect(house.everywhere.zoneIds).toEqual(everywhere);
    expect(house.receiverEntries[0]?.zoneIds).not.toContain('a.zone4');
  });

  it('are only selected alone', () => {
    selection.pick(['a.main']);
    expect(selection.canToggle('a.zone4')).toBe(false);
    selection.pick(['a.zone4']);
    expect(selection.ids).toEqual(['a.zone4']);
    expect(selection.musicIds).toEqual([]);
    expect(selection.canToggle('a.main')).toBe(false);
    selection.pick(['a.main']);
    expect(selection.ids).toEqual(['a.main']);
  });
});

describe('receivers that are offline', () => {
  function unplug() {
    const state = household();
    house.update({
      ...state,
      receivers: state.receivers.map((r) => (r.id === 'b' ? { ...r, online: false } : r)),
    });
  }

  it('stay selected, but nobody can select them', () => {
    selection.pick(['a.main']);
    selection.toggle('b.main');
    unplug();
    expect(selection.ids).toEqual(['a.main', 'b.main']);
    selection.toggle('b.main');
    expect(selection.ids).toEqual(['a.main']);
    expect(selection.canToggle('b.main')).toBe(false);
    expect(selection.canPick(['b.main'])).toBe(false);
    expect(selection.canPick(['b.main', 'b.zone2'])).toBe(false);
  });

  it('can be cleared while they are the whole selection', () => {
    selection.pick(['b.main']);
    unplug();
    expect(selection.canPick(['b.main'])).toBe(true);
    selection.pick(['b.main']);
    expect(selection.ids).toEqual([]);
  });

  it('do not stop Everywhere', () => {
    unplug();
    expect(selection.canPick(everywhere)).toBe(true);
    selection.pick(everywhere);
    expect(selection.title).toBe('Everywhere');
  });
});

describe('zones that disappear', () => {
  const without = (id: string) => {
    const state = household();
    house.update({ ...state, receivers: state.receivers.filter((r) => r.id !== id) });
  };

  it('leave the selection, and come back with their receiver', () => {
    selection.pick(['a.main']);
    selection.toggle('b.main');
    without('b');
    expect(selection.ids).toEqual(['a.main']);
    expect(selection.is(['a.main'])).toBe(true);
    house.update(household());
    expect(selection.ids).toEqual(['a.main', 'b.main']);
  });

  it('are forgotten once the selection changes', () => {
    selection.pick(['a.main']);
    selection.toggle('b.main');
    without('b');
    selection.toggle('a.zone2');
    house.update(household());
    expect(selection.ids).toEqual(cooking);
  });

  it('do not break groups that name them', () => {
    without('a');
    expect(house.groupEntries).toEqual([]);
    expect(house.names(['a.main', 'b.main', 'nobody'])).toBe('Den');
  });

  it('never grows when zones are added', () => {
    without('b');
    selection.pick(house.everywhere.zoneIds);
    house.update(household());
    expect(selection.title).toBe('All of RX-A6A');
  });
});

describe('timeout', () => {
  let stop = () => {};

  beforeEach(() => {
    vi.useFakeTimers();
    house.update(household({ streams: [] }));
    selection = new Selection(house);
    stop = selection.watch();
    selection.pick(['a.main']);
  });

  afterEach(() => {
    stop();
    vi.useRealTimers();
  });

  it('clears after 10 minutes without use', () => {
    vi.advanceTimersByTime(9 * minute);
    expect(selection.ids).toEqual(['a.main']);
    vi.advanceTimersByTime(1.5 * minute);
    expect(selection.ids).toEqual([]);
  });

  it.each(['pointerdown', 'keydown', 'wheel', 'touchmove'])('counts %s as use', (event) => {
    vi.advanceTimersByTime(9 * minute);
    window.dispatchEvent(new Event(event));
    vi.advanceTimersByTime(9 * minute);
    expect(selection.ids).toEqual(['a.main']);
  });

  it('does not count a moving mouse or news from the server', () => {
    vi.advanceTimersByTime(9 * minute);
    window.dispatchEvent(new Event('pointermove'));
    house.update(household({ streams: [] }));
    vi.advanceTimersByTime(1.5 * minute);
    expect(selection.ids).toEqual([]);
  });

  it('clears before the first tap after a phone wakes up', () => {
    // Timers don't run while the phone sleeps.
    vi.setSystemTime(Date.now() + 11 * minute);
    window.dispatchEvent(new Event('pointerdown'));
    expect(selection.ids).toEqual([]);
  });

  it('clears when the page shows again', () => {
    vi.setSystemTime(Date.now() + 11 * minute);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(selection.ids).toEqual([]);
  });

  it('starts over with a new selection', () => {
    vi.advanceTimersByTime(9 * minute);
    selection.pick(['b.main']);
    vi.advanceTimersByTime(9 * minute);
    expect(selection.ids).toEqual(['b.main']);
  });

  const plays = (state: 'playing' | 'paused', zoneId = 'a.main') =>
    house.update(household({ streams: [stream('s1', [zoneId], { state })] }));

  it('waits while music plays in a selected zone, and starts when it ends', () => {
    plays('playing');
    vi.advanceTimersByTime(60 * minute);
    expect(selection.ids).toEqual(['a.main']);
    plays('paused');
    vi.advanceTimersByTime(9 * minute);
    expect(selection.ids).toEqual(['a.main']);
    vi.advanceTimersByTime(1.5 * minute);
    expect(selection.ids).toEqual([]);
  });

  it('does not wait for music elsewhere', () => {
    plays('playing', 'b.main');
    vi.advanceTimersByTime(10.5 * minute);
    expect(selection.ids).toEqual([]);
  });

  it.each([
    ['keeps it', 'playing', ['a.main']],
    ['clears it', 'paused', []],
  ] as const)('%s after a sleep if the next state says %s', (_, state, ids) => {
    plays('playing');
    flushSync();
    house.fresh = false; // The connection ends while the page is hidden.
    vi.setSystemTime(Date.now() + 60 * minute);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(selection.ids).toEqual(['a.main']);
    plays(state);
    flushSync();
    expect(selection.ids).toEqual(ids);
  });
});

describe('a reload', () => {
  let stop = () => {};

  /** Leaves the page, and opens it again after a while. */
  function reload(minutes = 0) {
    window.dispatchEvent(new Event('pagehide'));
    stop();
    vi.setSystemTime(Date.now() + minutes * minute);
    house = new House();
    selection = new Selection(house);
    stop = selection.watch();
  }

  beforeEach(() => {
    vi.useFakeTimers();
    stop = selection.watch();
    selection.pick(cooking);
  });

  afterEach(() => {
    stop();
    vi.useRealTimers();
  });

  it('keeps the selection', () => {
    reload();
    expect(selection.ids).toEqual([]); // Nobody knows the zones yet.
    house.update(household());
    expect(selection.title).toBe('Cooking');
  });

  it.each([
    ['clears', [], []],
    ['keeps', [stream('s1', ['a.main'])], cooking],
  ])('%s an old selection, depending on the music', (_, streams, ids) => {
    reload(30);
    house.update(household({ streams }));
    flushSync();
    expect(selection.ids).toEqual(ids);
  });

  it('does not bring back what someone cleared', () => {
    selection.clear();
    reload();
    house.update(household());
    expect(selection.ids).toEqual([]);
  });

  it.each(['nonsense', 'null', '{"picked":"a.main","usedAt":1}', '{"picked":[1],"usedAt":1}'])(
    'ignores %s in the storage',
    (text) => {
      sessionStorage.setItem('selected', text);
      selection = new Selection(house);
      expect(selection.ids).toEqual([]);
    },
  );
});
