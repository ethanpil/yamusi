import { readFileSync } from 'node:fs';
import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Announcement, Scene, Schedule } from '$lib/api/types';
import { automation } from '$lib/automation.svelte';
import { house } from '$lib/house.svelte';
import { questions } from '$lib/questions.svelte';
import { router } from '$lib/router.svelte';
import { selection } from '$lib/selection.svelte';
import { toasts } from '$lib/toasts.svelte';
import { fakeServer, json } from '../../test/fakes';
import { household } from '../../test/house';
import { announcement, folder, found, foundInput, genre } from '../../test/search';
import SceneTile from '../scenes/SceneTile.svelte';
import Schedules from '../schedules/Schedules.svelte';
import ContentPicker from './ContentPicker.svelte';
import Editors from './Editors.svelte';
import ZonesDialog from './ZonesDialog.svelte';
import { misfit, zonesFor } from './kinds';
import { announcementRow } from './rows';
import { check, draftOf, limitsOf, placeOf, planOf } from './plan';

const radio: Schedule = {
  id: 's1',
  name: 'Breakfast radio',
  enabled: true,
  weekdays: ['monday', 'tuesday'],
  start: '07:00',
  end: '08:00',
  item: { kind: 'station', id: '3' },
  itemName: 'Harbor FM',
  zoneIds: ['a.main', 'gone.main'],
  volume: 40,
  fadeIn: 5,
  next: '2027-01-04T07:00:00Z',
  running: false,
};
const dinner: Scene = {
  id: 'd',
  name: 'Dinner',
  icon: 'Dining',
  zones: [{ zoneId: 'a.main', volume: 22 }, { zoneId: 'b.main', off: true }],
  item: { kind: 'album', id: '31' },
  itemName: 'Hours',
};
const hdmi = { id: 'hdmi1', name: 'TV', network: false, linkable: false };

const press = (name: string | RegExp) => userEvent.click(screen.getByRole('button', { name }));
const lists = (schedules: Schedule[] = [], scenes: Scene[] = [dinner]) => ({
  'GET /api/v1/schedules': () => json(200, { items: schedules, now: '2026-12-30T12:00:00Z' }),
  'GET /api/v1/scenes': () => json(200, { items: scenes }),
});

beforeEach(() => {
  house.update(household());
  selection.clear();
  toasts.clear();
  automation.schedule = automation.scene = automation.entry = null;
  while (questions.current) questions.answer(null);
});

describe('the plan of a schedule', () => {
  const plan = (more: Partial<Schedule>) => {
    const draft = draftOf({ from: { ...radio, ...more }, id: 's1' });
    return planOf(draft, draft.content?.item, { enabled: true, date: '2026-12-31' });
  };

  it('comes back from the form as it was', () => {
    const { id: _i, itemName: _n, next: _x, running: _r, ...saved } = radio;
    expect(JSON.parse(JSON.stringify(plan({})))).toEqual(saved);
  });

  it('leaves out what has no effect', () => {
    const scene = plan({ item: undefined, zoneIds: undefined, sceneId: 'd' });
    expect(scene).not.toHaveProperty('zoneIds');
    expect(scene).not.toHaveProperty('volume');
    const bell = plan({ item: { kind: 'announcement', id: '1' } });
    expect(bell).not.toHaveProperty('end');
    expect(bell).not.toHaveProperty('volume');
    expect(plan({ repeat: 'all' })).not.toHaveProperty('repeat');
  });

  it('gives an end to what has none', () => {
    const draft = draftOf({ content: { item: { kind: 'station', id: '3' }, title: 'Harbor FM' } });
    expect(limitsOf(draft, draft.content?.item)).toMatchObject({ endless: true, ends: 'length' });
    expect(planOf(draft, draft.content?.item, { enabled: true, date: '' }).length).toBe(60);
    const album = { kind: 'album', id: '1' } as const;
    expect(limitsOf({ ...draft, repeat: 'off' }, album).ends).toBe('music');
    expect(limitsOf({ ...draft, content: { item: album, title: '' }, repeat: 'one' }, album).ends).toBe('length');
  });

  it('repeats one song instead of all if there is only one', () => {
    const draft = draftOf({ content: { item: { kind: 'track', id: '1' }, title: 'First Light' } });
    for (const [chosen, repeat] of [['all', 'one'], ['one', 'one'], ['off', undefined]] as const) {
      const plan = planOf({ ...draft, repeat: chosen }, draft.content?.item, { enabled: true, date: '' });
      expect(plan.repeat).toBe(repeat);
    }
  });

  it('finds the first problem from the top', () => {
    const draft = draftOf({});
    expect(check(draft, undefined)?.field).toBe('content');
    const content = { item: { kind: 'album', id: '1' } as const, title: 'Hours' };
    expect(check({ ...draft, content }, content.item)?.field).toBe('zones');
    const zoneIds = ['a.main'];
    expect(check({ ...draft, content, zoneIds }, content.item)?.field).toBe('day');
    expect(check({ ...draft, content, zoneIds, once: true }, content.item)?.field).toBe('name');
  });

  it('knows where each answer of the server belongs', () => {
    const source = readFileSync('../internal/schedule/check.go', 'utf8');
    const texts = [...source.matchAll(/invalid\("([^"]+)"/g)].map(([, text = '']) => text);
    expect(texts.length).toBeGreaterThan(15);
    const lost = texts
      .map((text) => text.charAt(0).toUpperCase() + text.slice(1))
      .filter((text) => placeOf(text) === 'other');
    // The form can't send these.
    expect(lost).toEqual(['Choose a fade-in of at most %d minutes', 'Volume must be from 0 to 100']);
    expect(placeOf('This overlaps with Zone schedule name. Choose another time or other zones.')).toBe('time');
    // From internal/player/current.go. An input can have any name.
    for (const name of ['TV', 'Choose a start', 'This overlaps', 'What this plays', 'Weekend time or a length']) {
      expect(placeOf(`${name} only plays on Living room. Choose other zones.`)).toBe('zones');
    }
  });
});

it('explains an input that stays on its receiver', () => {
  const state = household();
  for (const zone of state.receivers[0]?.zones ?? []) zone.inputs = [hdmi];
  house.update(state);
  const item = { item: { kind: 'input', id: 'a.hdmi1' } as const, title: 'TV' };
  expect(misfit(item, ['a.main', 'a.zone2', 'a.zone4'])).toBe('');
  expect(misfit(item, ['a.main', 'b.main'])).toBe('TV only plays on RX-A6A. Choose other zones.');
});

it('keeps stations and presets on receivers that cannot send them', () => {
  const load = (tuner: boolean, radio: boolean, usb: boolean) => {
    const state = household();
    for (const zone of state.receivers[0]?.zones ?? []) {
      zone.inputs = [
        { id: 'tuner', name: 'Tuner', network: false, linkable: tuner },
        { id: 'net_radio', name: 'Net Radio', network: true, linkable: radio },
        { id: 'usb', name: 'USB', network: true, linkable: usb },
      ];
    }
    house.update(state);
  };
  const station = { item: { kind: 'tuner', id: 'a:fm:93900' } as const, title: 'FM 93.90 MHz' };
  const saved = { item: { kind: 'preset', id: 'a:3' } as const, title: 'Harbor FM' };
  const picked = { ...saved, input: 'net_radio' };
  const own = ['a.main', 'a.zone2', 'a.zone3'];
  load(false, false, true);
  expect(zonesFor(station)).toEqual(own);
  expect(zonesFor(picked)).toEqual(own);
  expect(zonesFor(saved)).toBeNull(); // It could be on USB.
  expect(misfit(picked, ['b.main'])).toBe('Harbor FM only plays on RX-A6A. Choose other zones.');
  load(true, false, false);
  expect(zonesFor(station)).toBeNull();
  expect(zonesFor(saved)).toEqual(own);
  load(true, true, false);
  expect(zonesFor(picked)).toBeNull();
  // Its receiver sends it, so one of its zones must be on.
  expect(misfit(picked, ['b.main'])).toBe('Harbor FM needs a zone of RX-A6A. Choose one, too.');
  expect(misfit(picked, ['a.main', 'b.main'])).toBe('');
});

it('tells short announcements apart', () => {
  const rows = [4, 50].map((duration) => announcementRow({ ...announcement('Bell'), duration } as Announcement));
  expect(rows.map((row) => row.detail)).toEqual(['0:04', '0:50']);
});

it('starts only with zones that it offers', async () => {
  const onpick = vi.fn();
  render(ZonesDialog, { zoneIds: ['a.main', 'b.main'], among: ['a.main', 'a.zone2'], onpick, onclose: () => {} });
  await press('Done');
  expect(onpick).toHaveBeenCalledWith(['a.main']);
});

describe('the form of a schedule', () => {
  it('shows an overlap next to the times, and keeps what was entered', async () => {
    const text = 'This overlaps with Dinner. Choose another time or other zones.';
    const put = vi.fn((_: unknown) => json(422, { detail: text }));
    fakeServer({ ...lists(), 'PUT /api/v1/schedules/s1': put });
    render(Editors);
    automation.editSchedule(radio);
    await screen.findByRole('dialog', { name: 'Edit schedule' });
    await press('Wednesday');
    await press('Save schedule');
    expect(await screen.findByText(text)).toBeVisible();
    expect(screen.getByRole('group', { name: 'Time' })).toHaveAccessibleDescription(text);
    expect(put.mock.calls[0]?.[0]).toMatchObject({
      weekdays: ['monday', 'tuesday', 'wednesday'],
      zoneIds: ['a.main', 'gone.main'],
    });
    expect(screen.getByRole('button', { name: 'Wednesday', pressed: true })).toBeVisible();
  });

  it('keeps what happened to the schedule meanwhile', async () => {
    const saved = { ...radio };
    const put = vi.fn((_: unknown) => json(200, radio));
    const get = vi.fn(() => json(200, { items: [saved], now: '2026-12-30T12:00:00Z' }));
    fakeServer({
      ...lists(),
      'GET /api/v1/schedules': get,
      'PUT /api/v1/schedules/s1': put,
    });
    saved.enabled = false; // In another tab, after this one got its list.
    render(Editors);
    automation.editSchedule(radio);
    await screen.findByRole('dialog', { name: 'Edit schedule' });
    await vi.waitFor(() => expect(get).toHaveBeenCalled());
    await press('Save schedule');
    await expect.poll(() => automation.schedule).toBeNull();
    expect(put.mock.calls[0]?.[0]).toMatchObject({ enabled: false });
  });

  it('plays one again that is over, if it gets a new time', async () => {
    const over = { ...radio, enabled: false, weekdays: undefined, next: undefined, date: '2026-12-01' };
    const put = vi.fn((_: unknown) => json(200, radio));
    fakeServer({ ...lists([over]), 'PUT /api/v1/schedules/s1': put });
    vi.useFakeTimers({ now: Date.parse('2026-12-30T12:00:00Z'), toFake: ['Date'] });
    const save = async (from: Schedule, date?: string) => {
      put.mockClear();
      const { unmount } = render(Editors);
      automation.editSchedule(from);
      await screen.findByRole('dialog', { name: 'Edit schedule' });
      if (date) await fireEvent.change(screen.getByLabelText('Date'), { target: { value: date } });
      await press('Save schedule');
      await expect.poll(() => automation.schedule).toBeNull();
      unmount();
      return put.mock.calls[0]?.[0];
    };
    expect(await save(over, '2027-01-05')).toMatchObject({ enabled: true, date: '2027-01-05' });
    expect(await save(over)).toMatchObject({ enabled: false, date: '2026-12-01' });
    const off = { ...over, date: '2027-01-04' };
    fakeServer({ ...lists([off]), 'PUT /api/v1/schedules/s1': put });
    expect(await save(off, '2027-01-05')).toMatchObject({ enabled: false });
    vi.useRealTimers();
  });

  it('changes one whose zones are all gone at the moment', async () => {
    const put = vi.fn((_: unknown) => json(200, {}));
    fakeServer({ ...lists([radio]), 'PUT /api/v1/schedules/s1': put, 'PUT /api/v1/scenes/d': put });
    render(Editors);
    automation.editSchedule({ ...radio, zoneIds: ['gone.main'] });
    await screen.findByRole('dialog', { name: 'Edit schedule' });
    await press('Save schedule');
    await expect.poll(() => automation.schedule).toBeNull();
    expect(put.mock.lastCall?.[0]).toMatchObject({ zoneIds: ['gone.main'] });
    const zones = [{ zoneId: 'gone.main', volume: 20 }];
    automation.editScene({ ...dinner, zones });
    await screen.findByRole('dialog', { name: 'Edit scene' });
    await press('Save scene');
    await expect.poll(() => automation.scene).toBeNull();
    expect(put.mock.lastCall?.[0]).toMatchObject({ zones });
  });

  it('keeps zones that are gone when people choose others', async () => {
    const put = vi.fn((_: unknown) => json(200, radio));
    fakeServer({ ...lists([radio]), 'PUT /api/v1/schedules/s1': put });
    render(Editors);
    automation.editSchedule(radio);
    await screen.findByRole('dialog', { name: 'Edit schedule' });
    await press('Living room');
    await press(/^Den/);
    await press('Done');
    await press('Save schedule');
    await expect.poll(() => automation.schedule).toBeNull();
    expect(put.mock.calls[0]?.[0]).toMatchObject({ zoneIds: ['b.main', 'gone.main'] });
  });

  it('keeps zones without music in a scene when people choose others', async () => {
    const put = vi.fn((_: unknown) => json(200, {}));
    fakeServer({ ...lists(), 'PUT /api/v1/scenes/d': put });
    render(Editors);
    const zones = [{ zoneId: 'a.main', off: true }, { zoneId: 'a.zone4', off: true }];
    automation.editScene({ id: 'd', name: 'Good night', icon: 'Bedroom', zones } as Scene);
    await screen.findByRole('dialog', { name: 'Edit scene' });
    await press('Living room + Projector');
    await press('Done');
    await press('Save scene');
    await expect.poll(() => automation.scene).toBeNull();
    expect(put.mock.calls[0]?.[0]).toMatchObject({ zones });
  });

  it('never sends the form from the search of the picker', async () => {
    fakeServer(lists());
    render(Editors);
    for (const open of [() => automation.addSchedule(), () => automation.addScene()]) {
      open();
      await userEvent.click(await screen.findByRole('button', { name: /^(Choose what to play|Nothing)$/ }));
      const search = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search' });
      expect(search.form).toBeNull();
      automation.schedule = automation.scene = null;
      await expect.poll(() => screen.queryByRole('dialog')).toBeNull();
    }
  });

  it('says why it waits if the scenes did not load', async () => {
    const { 'GET /api/v1/scenes': _, ...rest } = lists();
    fakeServer(rest);
    render(Editors);
    automation.addSchedule({ sceneId: 'd', title: 'Dinner' });
    expect(await screen.findByText(/^Can't reach yamusi/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Save schedule' })).toBeDisabled();
    fakeServer(lists());
    await press('Try again');
    await expect.poll(() => screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Save schedule' })).toBeEnabled();
  });

  it('saves a schedule that somebody deleted meanwhile', async () => {
    const post = vi.fn((_: unknown) => json(201, radio));
    fakeServer({
      ...lists(),
      'PUT /api/v1/schedules/s1': () => json(404, { detail: 'This was deleted. Reload the page.' }),
      'POST /api/v1/schedules': post,
    });
    render(Editors);
    automation.editSchedule(radio);
    await screen.findByRole('dialog', { name: 'Edit schedule' });
    await press('Save schedule');
    await expect.poll(() => automation.schedule).toBeNull();
    expect(post.mock.calls[0]?.[0]).toMatchObject({ name: 'Breakfast radio', start: '07:00' });
  });

  it('asks before it forgets changes', async () => {
    fakeServer(lists());
    render(Editors);
    automation.addSchedule({ sceneId: 'd', title: 'Dinner' });
    const dialog = await screen.findByRole('dialog', { name: 'New schedule' });
    // A scene has its own zones and volumes.
    expect(screen.queryByRole('button', { name: 'Choose zones' })).toBeNull();
    expect(screen.queryByRole('switch', { name: 'Set volume' })).toBeNull();
    await press('Friday');
    dialog.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(questions.current?.title).toBe('Discard changes?');
    questions.answer(null);
    await expect.poll(() => automation.schedule).not.toBeNull();
    dialog.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    questions.answer('discard');
    await expect.poll(() => automation.schedule).toBeNull();
  });
});

describe('Back behind a form', () => {
  it('closes it, but asks first if something would be lost', async () => {
    fakeServer(lists());
    render(Editors);
    const back = () => window.dispatchEvent(new PopStateEvent('popstate'));
    const stop = router.start();
    automation.addSchedule();
    automation.entry = {};
    await screen.findByRole('dialog', { name: 'New schedule' });
    back();
    await expect.poll(() => screen.queryByRole('dialog')).toBeNull();
    expect(questions.current).toBeNull();

    automation.addSchedule();
    await screen.findByRole('dialog', { name: 'New schedule' });
    await press('Friday');
    for (let presses = 0; presses < 2; presses++) {
      back();
      await expect.poll(() => questions.current?.title).toBe('Discard changes?');
      questions.answer(null);
    }
    const leaving = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(leaving);
    expect(leaving.defaultPrevented).toBe(true);
    expect(screen.getByRole('button', { name: 'Friday', pressed: true })).toBeVisible();
    stop();
  });
});

describe('the search of the picker', () => {
  const scenes = Array.from({ length: 40 }, (_, i) => ({ ...dinner, id: `d${i}`, name: `הערב ${i}` }));
  const search = vi.fn();
  /** Finds other spellings, as the server does. */
  function server() {
    search.mockClear();
    vi.stubGlobal('fetch', async (request: Request) => {
      const { pathname, searchParams } = new URL(request.url);
      if (pathname === '/api/v1/search') {
        search();
        const limit = Number(searchParams.get('limit'));
        return json(200, found({
          inputs: [foundInput('Café', 'a', 'RX-A6A')],
          scenes: scenes.slice(0, limit),
          announcements: [announcement('Olá')],
          schedules: [radio],
          genres: [genre('Olá Jazz')],
          folders: [folder('Olá', 'Rio')],
          counts: { scenes: { total: scenes.length, more: false } },
        }));
      }
      if (pathname === '/api/v1/receivers/a/presets') {
        return json(200, { count: 2, items: [{ id: 'a:1', number: 1, name: 'Rádio Olá', input: 'net_radio', inputName: 'Net Radio' }, { id: 'a:2', number: 2, name: 'גלי צה״ל', input: 'net_radio', inputName: 'Net Radio' }] });
      }
      return json(404, {});
    });
  }
  const titles = () => screen.queryAllByRole('heading', { level: 3 }).map((heading) => heading.textContent);

  it('takes inputs, scenes, and announcements from the server', async () => {
    server();
    const state = household();
    state.receivers[0]!.zones[0]!.inputs = [{ id: 'net_radio', name: 'Net Radio', network: true, linkable: true }];
    house.update(state);
    const onpick = vi.fn();
    const { rerender } = render(ContentPicker, { all: true, onpick, onclose: () => {} });
    await userEvent.type(screen.getByRole('textbox', { name: 'Search' }), 'ola');
    await screen.findByRole('list', { name: 'Scenes' });
    expect(titles()).toEqual(['Scenes', 'Announcements', 'Inputs and presets', 'Genres', 'Folders']);
    await press(/^Olá Rio/);
    expect(onpick).toHaveBeenLastCalledWith({ item: { kind: 'folder', id: 'Rio/Olá' }, title: 'Olá' });
    await press(/^Olá Jazz/);
    expect(onpick).toHaveBeenLastCalledWith({ item: { kind: 'genre', id: 'Olá Jazz' }, title: 'Olá Jazz' });
    await press(/^Olá 0:04/);
    expect(onpick).toHaveBeenLastCalledWith({ item: { kind: 'announcement', id: 'Olá' }, title: 'Olá' });
    await press(/^Rádio Olá/);
    expect(onpick.mock.lastCall?.[0].item).toEqual({ kind: 'preset', id: 'a:1' });
    await press(/^Café/);
    expect(onpick).toHaveBeenLastCalledWith({ item: { kind: 'input', id: 'a.hdmi1' }, title: 'Café' });
    expect(screen.getByRole('button', { name: /^Café/ })).toHaveTextContent('RX-A6A');

    await press('Show all scenes');
    const list = screen.getByRole('list', { name: 'Scenes' });
    await expect.poll(() => list.children.length).toBe(40);
    expect(list.children[4]?.querySelector('button')).toHaveFocus();

    const field = screen.getByRole('textbox', { name: 'Search' });
    await userEvent.clear(field);
    await userEvent.type(field, 'צה"ל');
    expect(await screen.findByRole('button', { name: /^גלי צה״ל/ })).toBeVisible();

    await rerender({ all: false }); // A scene can't start scenes or announcements.
    expect(titles()).toEqual(['Inputs and presets', 'Genres', 'Folders']);
  });
});

describe('scenes', () => {
  it('saves what the zones do now', async () => {
    const post = vi.fn((_: unknown) => json(201, dinner));
    fakeServer({
      ...lists(),
      'POST /api/v1/scenes/capture': () => json(200, { zones: dinner.zones, item: dinner.item, itemName: 'Hours' }),
      'POST /api/v1/scenes': post,
    });
    render(Editors);
    await automation.captureScene(['a.main', 'b.main']);
    await screen.findByRole('dialog', { name: 'New scene' });
    expect(screen.getByRole('combobox', { name: 'Den' })).toHaveValue('off');
    expect(screen.getByRole('slider', { name: 'Volume of Living room' })).toHaveValue('22');
    await press('Save scene');
    expect(await screen.findByText('Enter a name.')).toBeVisible();
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'Dinner');
    await press('Save scene');
    await expect.poll(() => automation.scene).toBeNull();
    expect(post.mock.calls[0]?.[0]).toEqual({
      name: 'Dinner',
      icon: 'Living',
      zones: dinner.zones,
      item: dinner.item,
    });
  });

  it('run with one tap, ask about other zones, and offer Undo', async () => {
    const undo = vi.fn(() => json(200, { failed: [], late: [] }));
    const run = vi.fn((body: unknown) =>
      (body as { resolve?: string }).resolve
        ? json(200, { failed: [], late: [], undoId: 'u' })
        : json(409, {
            kind: 'shared',
            title: 'Change more zones?',
            body: 'This also affects Kitchen.',
            options: [{ id: 'yes', label: 'Play there too', zoneIds: ['a.main', 'a.zone2'] }],
          }),
    );
    fakeServer({ 'POST /api/v1/scenes/d/run': run, 'POST /api/v1/undo/u': undo });
    selection.pick(['b.zone2']);
    render(SceneTile, { scene: dinner });
    await press('Dinner');
    await press('Dinner'); // It waits for the answer.
    await expect.poll(() => questions.current?.title).toBe('Change more zones?');
    questions.answer('yes');
    await expect.poll(() => toasts.items.map((toast) => toast.text)).toEqual(['Dinner started']);
    expect(run).toHaveBeenCalledTimes(2);
    expect(selection.ids).toEqual(['b.zone2']);
    toasts.items[0]?.action?.run();
    await vi.waitFor(() => expect(undo).toHaveBeenCalled());
  });
});

describe('the list of schedules', () => {
  it('turns one off, and says why if the server refuses', async () => {
    const patch = vi.fn((_: unknown) => json(422, { detail: 'This overlaps with Dinner.' }));
    fakeServer({ ...lists([{ ...radio, enabled: false, next: undefined }]), 'PATCH /api/v1/schedules/s1': patch });
    render(Schedules);
    const toggle = await screen.findByRole('switch', { name: 'Breakfast radio' });
    expect(toggle).not.toBeChecked();
    await userEvent.click(toggle);
    expect(patch).toHaveBeenCalledWith({ enabled: true });
    await expect.poll(() => toasts.items[0]?.text).toBe('This overlaps with Dinner.');
    await expect.poll(() => (toggle as HTMLInputElement).checked).toBe(false);
  });

  it('says what one that runs once does during its time and afterward', async () => {
    const once = { ...radio, enabled: false, weekdays: undefined, next: undefined, date: '2026-01-02' };
    const show = (more: Partial<Schedule>) => {
      fakeServer(lists([{ ...once, ...more }]));
      return render(Schedules);
    };
    const { unmount } = show({ running: true, endsAt: '2026-01-02T08:00:00Z' });
    expect(await screen.findByText(/^Playing until/)).toBeVisible();
    expect(screen.queryByText('Finished')).toBeNull();
    expect(screen.queryByText('Off')).toBeNull();
    unmount();
    show({});
    expect(await screen.findByText('Finished')).toBeVisible();
  });

  it('skips the next time, and takes it back', async () => {
    let skipped: string | undefined;
    const answer = () => json(200, radio);
    fakeServer({
      ...lists(),
      'GET /api/v1/schedules': () =>
        json(200, { items: [{ ...radio, skipped }], now: '2026-12-30T12:00:00Z' }),
      'POST /api/v1/schedules/s1/skip': () => ((skipped = '2026-12-31T07:00:00Z'), answer()),
      'DELETE /api/v1/schedules/s1/skip': () => ((skipped = undefined), answer()),
    });
    render(Schedules);
    await screen.findByText(/Mon, Tue/);
    await press('More for Breakfast radio');
    await userEvent.click(screen.getByRole('menuitem', { name: 'Skip next time' }));
    await screen.findByText(/^Skips/);
    await press('More for Breakfast radio');
    await userEvent.click(screen.getByRole('menuitem', { name: "Don't skip" }));
    await expect.poll(() => screen.queryByText(/^Skips/)).toBeNull();
  });
});
