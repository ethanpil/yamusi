import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { household, stream } from '../../test/house';
import { house } from '../house.svelte';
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
