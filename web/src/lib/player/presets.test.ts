import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, stream } from '../../test/house';
import { house } from '../house.svelte';
import { selection } from '../selection.svelte';
import Presets from './Presets.svelte';

const weak = { band: 'fm' as const, frequency: 88700, tuned: false, searching: false, stereo: false };

function hear(tuner: typeof weak) {
  const now = { kind: 'station' as const, title: 'FM 88.70 MHz', input: 'tuner' };
  house.update(household({ streams: [stream('a.tuner', ['a.main'], { owned: false, now, tuner })] }));
  fakeServer({
    'GET /api/v1/receivers/a/tuner': () => json(200, { bands: [], presets: [], presetCount: 40 }),
  });
  render(Presets, { receiverId: 'a', tuner: true });
}

it('saves a weak station, too', async () => {
  hear(weak);
  expect(await screen.findByRole('button', { name: 'Save preset' })).toBeInTheDocument();
});

it('waits until the search has found something', async () => {
  hear({ ...weak, searching: true });
  await screen.findByRole('heading', { name: 'Presets' });
  expect(screen.queryByRole('button', { name: 'Save preset' })).toBeNull();
});

describe('with the tuner in one zone and the network in another', () => {
  const save = vi.fn((_body: unknown) => new Response(null, { status: 204 }));

  async function open(...zones: string[]) {
    const fm = { ...weak, tuned: true };
    const radio = { kind: 'station' as const, title: 'FM 88.70 MHz', input: 'tuner' };
    const jazz = { kind: 'station' as const, title: 'Night Jazz', input: 'net_radio' };
    house.update(
      household({
        streams: [
          stream('a.tuner', ['a.main'], { owned: false, now: radio, tuner: fm }),
          stream('a.net_radio', ['a.zone2'], { owned: false, now: jazz }),
        ],
      }),
    );
    selection.set(zones);
    save.mockClear();
    fakeServer({
      'GET /api/v1/receivers/a/tuner': () => json(200, { bands: [], presets: [], presetCount: 40 }),
      'GET /api/v1/receivers/a/presets': () =>
        json(200, { items: [{ id: 'a:1', number: 1, name: 'Pop', input: 'net_radio' }], count: 40 }),
      'PUT /api/v1/receivers/a/presets/2': save,
    });
    render(Presets, { receiverId: 'a', tuner: true, network: true });
    await screen.findByRole('button', { name: /^Pop/ });
    await userEvent.click(await screen.findByRole('button', { name: 'Save preset' }));
    return within(screen.getByRole('dialog', { name: 'Save preset' }));
  }

  it('saves what the selected zone hears', async () => {
    const dialog = await open('a.zone2');
    expect(dialog.getByText('Night Jazz')).toBeInTheDocument();
    expect(dialog.queryByRole('combobox', { name: 'Station' })).toBeNull();
    await userEvent.click(dialog.getByRole('button', { name: 'Save preset' }));
    expect(save).toHaveBeenCalledOnce();
  });

  it.each([[['a.main', 'a.zone2']], [['a.zone3']]])('lets people choose with %j selected', async (zones) => {
    const dialog = await open(...zones);
    const station = dialog.getByRole('combobox', { name: 'Station' });
    expect(station).toHaveDisplayValue('FM 88.70 MHz · Tuner');
    await userEvent.selectOptions(station, 'Night Jazz');
    expect(dialog.getByRole('combobox', { name: 'Number' })).toHaveDisplayValue('2 · Empty');
    await userEvent.click(dialog.getByRole('button', { name: 'Save preset' }));
    expect(save).toHaveBeenCalledOnce();
  });

  it('stays closed when a station that stopped plays again', async () => {
    await open('a.zone2');
    const { streams } = house;
    house.update(household());
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    house.update(household({ streams }));
    await screen.findByRole('button', { name: 'Save preset' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
