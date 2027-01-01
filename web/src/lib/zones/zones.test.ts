import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { tick } from 'svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { household, zone } from '../../test/house';
import { actions } from '../actions.svelte';
import { Chooser } from '../chooser.svelte';
import { house } from '../house.svelte';
import { icons } from '../icons';
import StorePreset from '../player/StorePreset.svelte';
import { questions } from '../questions.svelte';
import { selection } from '../selection.svelte';
import SoundSheet from '../sound/SoundSheet.svelte';
import ChooserDialog from './ChooserDialog.svelte';
import ZoneList from './ZoneList.svelte';

beforeEach(() => {
  house.update(household());
  selection.clear();
});

const press = (name: string | RegExp) => userEvent.click(screen.getByRole('button', { name }));

describe('ZoneList', () => {
  it('selects one zone, then adds another', async () => {
    render(ZoneList);
    expect(screen.queryByRole('button', { name: 'Add Den' })).toBeNull();
    await press(/^Kitchen/);
    expect(screen.getByRole('slider', { name: 'Volume of Kitchen' })).toHaveValue('32');
    await press('Add Den');
    expect(selection.title).toBe('Kitchen + Den');
    expect(screen.getByRole('button', { name: 'Save as group' })).toBeVisible();
    await press('Remove Kitchen');
    expect(selection.title).toBe('Den');
    expect(screen.queryByRole('button', { name: 'Save as group' })).toBeNull();
  });

  it('asks before it selects everything', async () => {
    render(ZoneList);
    await press(/^Everywhere/);
    expect(questions.current?.title).toBe('Play to every zone on all devices?');
    questions.answer(null);
    expect(selection.ids).toEqual([]);
    await press(/^Everywhere/);
    questions.answer('all');
    await expect.poll(() => selection.title).toBe('Everywhere');
    await press(/^Everywhere/);
    expect(questions.current).toBeNull();
    expect(selection.ids).toEqual([]);
  });

  it('asks before it turns everything off', async () => {
    const allOff = vi.spyOn(actions, 'allOff').mockResolvedValue(true);
    render(ZoneList);
    await press('Turn everything off');
    expect(questions.current?.title).toBe('Turn everything off?');
    questions.answer(null);
    await tick();
    expect(allOff).not.toHaveBeenCalled();
    await press('Turn everything off');
    questions.answer('off');
    await expect.poll(() => allOff).toHaveBeenCalledOnce();
  });

  it('plays everywhere without another tap after "Yes"', async () => {
    const chooser = new Chooser();
    render(ChooserDialog, { chooser });
    for (const [answer, zoneIds] of [
      [null, null],
      ['all', house.everywhere.zoneIds],
    ] as const) {
      const asked = chooser.ask('your announcement');
      await userEvent.click(await screen.findByRole('button', { name: /^Everywhere/ }));
      questions.answer(answer);
      if (!answer) await press('Cancel');
      expect(await asked).toEqual(zoneIds);
      expect(selection.ids).toEqual([]);
    }
  });

  it('asks where to move music', async () => {
    const chooser = new Chooser();
    render(ChooserDialog, { chooser });
    const asked = chooser.ask('Rain', null, 'move');
    await screen.findByRole('heading', { name: /^Move .*Rain.* to…$/ });
    await userEvent.click(screen.getByRole('button', { name: /^Patio/ }));
    await userEvent.click(screen.getByRole('button', { name: /^Move to .*Patio/ }));
    expect(await asked).toEqual([house.zones.find((zone) => zone.name === 'Patio')?.id]);
  });

  it('never changes its order', async () => {
    render(ZoneList);
    const names = () => screen.getAllByRole('button', { pressed: false }).length;
    const order = () => [...document.querySelectorAll('strong')].map((node) => node.textContent);
    const before = order();
    expect(names()).toBeGreaterThan(5);
    await press(/^Patio/);
    house.update(household({ streams: [] }));
    expect(order()).toEqual(before);
  });

  it('ignores a second tap that would hit another zone because the list moved', async () => {
    render(ZoneList);
    const [patio, den] = [/^Patio/, /^Den/].map((name) => screen.getByRole('button', { name }));
    let top = 200;
    vi.spyOn(patio!, 'getBoundingClientRect').mockImplementation(() => new DOMRect(0, top, 300, 52));
    await fireEvent.click(patio!, { detail: 1, clientX: 50, clientY: 220 });
    top = 100;
    await fireEvent.click(den!, { detail: 2, clientX: 52, clientY: 221 });
    expect(selection.title).toBe('Patio');
    await fireEvent.click(den!, { detail: 1, clientX: 52, clientY: 320 });
    expect(selection.title).toBe('Den');
  });

  it('keeps the brackets of names at their places', () => {
    const salon = '\u05e1\u05dc\u05d5\u05df (2)';
    const state = household({ resumable: [] });
    const [first] = state.receivers;
    house.update({
      ...state,
      receivers: [{ ...first!, name: 'A', zones: [zone('a.main', salon, { power: false, soundVersion: 1 })] }],
      groups: [{ id: 'g', name: 'Party', icon: 'Party', zoneIds: ['a.main'] }],
    });
    render(ZoneList);
    // The name of the zone, and what the group and the receiver hold.
    const alone = screen.getAllByText(salon);
    expect(alone).toHaveLength(3);
    for (const name of alone) expect(name).toHaveAttribute('dir', 'auto');
    render(SoundSheet, { zoneIds: ['a.main'], onclose() {} });
    expect(screen.getByRole('button', { name: `Turn on \u2068${salon}\u2069` })).toBeVisible();
    const sources = [{ id: 'tuner' as const, title: salon, count: 1, taken: [{ number: 1, name: salon }] }];
    render(StorePreset, { receiverId: 'a', sources, onclose() {} });
    expect(screen.getByRole('option')).toHaveTextContent(`1 · \u2068${salon}\u2069`);
  });

  it('explains a receiver that is offline', () => {
    const state = household();
    const problem = "This receiver doesn't answer. Check its power and network.";
    house.update({
      ...state,
      receivers: state.receivers.map((r) => (r.id === 'b' ? { ...r, online: false, problem } : r)),
    });
    render(ZoneList);
    expect(screen.getByText(problem)).toBeVisible();
    expect(screen.getByRole('button', { name: /^Den/ })).toBeDisabled();
  });
});

it('has a drawing for each icon that the server knows', () => {
  const source = readFileSync('../internal/model/icons.go', 'utf8');
  const list = /Icons = \[\]string\{([^}]*)\}/.exec(source)?.[1] ?? '';
  const names = [...list.matchAll(/"([^"]+)"/g)].map(([, name]) => name);
  expect(names).toHaveLength(24);
  expect(Object.keys(icons)).toEqual([...names, 'Receiver']);
});
