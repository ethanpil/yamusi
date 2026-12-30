import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { household, stream } from '../../test/house';
import { house } from '../house.svelte';
import { router } from '../router.svelte';
import { selection } from '../selection.svelte';
import PlayerBar from './PlayerBar.svelte';

const queue = { length: 2, index: 0, version: 1, shuffle: false, repeat: 'off' as const };
const now = { kind: 'track' as const, title: 'One' };
const button = () => screen.queryByRole('button', { name: 'Queue' });
let stop: () => void;

beforeEach(() => {
  history.replaceState(null, '', '/radio');
  stop = router.start();
  window.dispatchEvent(new PopStateEvent('popstate'));
  house.update(household({ streams: [stream('s1', ['a.main'], { now, queue })] }));
});

afterEach(() => stop());

describe.each([
  ['desktop', false],
  ['phone', true],
])('The queue button on a %s', (_, compact) => {
  const show = (ids: string[]) => {
    selection.set(ids);
    render(PlayerBar, { compact, openZones: vi.fn() });
  };

  it.each([
    ['a selected zone', ['a.main']],
    ['no selected zone', []],
  ])('opens the queue and goes back, with %s', async (_, ids) => {
    show(ids);
    expect(screen.getAllByRole('button', { name: 'Queue' })).toHaveLength(1);
    expect(button()).toHaveAttribute('aria-pressed', 'false');
    await userEvent.dblClick(button()!);
    expect(router.path).toBe('/queue');
    expect(button()).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(button()!);
    await expect.poll(() => router.path).toBe('/radio');
  });

  it('is only there if a queue exists, or to close the page', async () => {
    house.update(household({ streams: [stream('s1', ['a.main'], { now })] }));
    show(['a.main']);
    expect(button()).toBeNull();
    router.go('/queue');
    await expect.poll(button).not.toBeNull();
  });
});
