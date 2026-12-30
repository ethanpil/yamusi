import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import { fakeServer, json } from '../../test/fakes';
import { questions } from '../questions.svelte';
import SaveStation from './SaveStation.svelte';

const station = { name: 'Night Jazz', foundId: 'rb-1' };
const save = vi.fn((_body: unknown) => json(201, { id: '1', name: 'Night Jazz' }));
const remove = vi.fn((_body: unknown) => new Response(null, { status: 204 }));

beforeEach(() => {
  vi.clearAllMocks();
  fakeServer({ 'POST /api/v1/stations': save, 'DELETE /api/v1/stations/1': remove });
});

it('saves a station once when someone taps twice', async () => {
  const { rerender } = render(SaveStation, station);
  const button = screen.getByRole('button', { name: 'Save Night Jazz' });
  await fireEvent.click(button);
  await vi.waitFor(() => expect(button).not.toHaveAttribute('aria-busy'));
  await rerender({ savedId: '1' });
  await fireEvent.click(button);
  expect(questions.current).toBeNull();
  expect(save).toHaveBeenCalledOnce();
  expect(remove).not.toHaveBeenCalled();
});

it('asks before it deletes a saved station', async () => {
  render(SaveStation, { ...station, savedId: '1' });
  const button = screen.getByRole('button', { name: 'Delete Night Jazz' });
  await fireEvent.click(button);
  expect(questions.current?.title).toBe('Delete Night Jazz?');
  questions.answer(null);
  await vi.waitFor(() => expect(button).not.toHaveAttribute('aria-busy'));
  expect(remove).not.toHaveBeenCalled();
  await new Promise((done) => setTimeout(done, 450));
  await fireEvent.click(button);
  questions.answer('delete');
  await vi.waitFor(() => expect(remove).toHaveBeenCalledOnce());
});
