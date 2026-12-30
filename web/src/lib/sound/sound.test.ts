import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import SoundControls from './SoundControls.svelte';
import { spoken } from './words';

const control = { min: 0, max: 0, step: 0, options: [], disabled: false };

function sound(bass = 0, enhancer = false) {
  return {
    controls: [
      { ...control, id: 'enhancer', name: 'Enhancer', kind: 'switch', value: enhancer },
      { ...control, id: 'bass', name: 'Bass', kind: 'slider', value: bass, min: -12, max: 12, step: 1 },
      {
        ...control,
        id: 'decoder',
        name: 'Surround decoder',
        kind: 'choice',
        value: 'auto',
        options: [{ id: 'auto', name: 'Auto' }],
        disabled: true,
      },
    ],
  };
}

it('shows each kind of control, and changes one', async () => {
  let on = false;
  const put = vi.fn((body: unknown) => {
    on = (body as { value: boolean }).value;
    return new Response(null, { status: 204 });
  });
  fakeServer({
    'GET /api/v1/zones/a.main/sound': () => json(200, sound(3, on)),
    'PUT /api/v1/zones/a.main/sound/enhancer': put,
  });
  render(SoundControls, { zoneId: 'a.main', version: 1 });
  expect(await screen.findByRole('slider', { name: 'Bass' })).toHaveAttribute('aria-valuetext', '+3');
  expect(screen.getByRole('combobox', { name: 'Surround decoder' })).toBeDisabled();
  await userEvent.click(screen.getByRole('switch', { name: 'Enhancer' }));
  await vi.waitFor(() => expect(put).toHaveBeenCalledWith({ value: true }));
  await vi.waitFor(() => expect(screen.getByRole('switch', { name: 'Enhancer' })).toBeChecked());
});

it('goes back to what the receiver says when a change fails', async () => {
  fakeServer({ 'GET /api/v1/zones/a.main/sound': () => json(200, sound()) });
  render(SoundControls, { zoneId: 'a.main', version: 1 });
  await userEvent.click(await screen.findByRole('switch', { name: 'Enhancer' }));
  await vi.waitFor(() => expect(screen.getByRole('switch', { name: 'Enhancer' })).not.toBeChecked());
});

it('loads again when somebody else changes the sound', async () => {
  let bass = 0;
  fakeServer({ 'GET /api/v1/zones/a.main/sound': () => json(200, sound(bass)) });
  const { rerender } = render(SoundControls, { zoneId: 'a.main', version: 1 });
  const slider = await screen.findByRole('slider', { name: 'Bass' });
  bass = -4;
  await rerender({ version: 2 });
  await vi.waitFor(() => expect(slider).toHaveValue('-4'));
});

it('says the values of sliders in words', () => {
  expect(spoken({ id: 'bass', min: -12 }, 3)).toBe('+3');
  expect(spoken({ id: 'bass', min: -12 }, -3)).toBe('−3');
  expect(spoken({ id: 'dialogue_level', min: 0 }, 3)).toBe('3');
  expect(spoken({ id: 'balance', min: -10 }, 0)).toBe('Center');
  expect(spoken({ id: 'balance', min: -10 }, -2)).toBe('2 left');
});
