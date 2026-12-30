import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { createRawSnippet } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import { viewport } from '../../test/setup';
import { html } from '../../test/snippets';
import { Toasts } from '../toasts.svelte';
import { router } from '../router.svelte';
import Shell, { type PlayerSlot } from './Shell.svelte';

const player = createRawSnippet<[PlayerSlot]>((slot) => ({
  render: () => `<button>${slot().compact ? 'Choose zones' : 'Wide player'}</button>`,
  setup: (button) => button.addEventListener('click', () => slot().openZones()),
}));

function show(path = '/library') {
  return render(Shell, {
    nav: [
      { label: 'Library', href: '/library' },
      { label: 'Radio', href: '/radio' },
    ],
    path,
    connection: 'open',
    toasts: new Toasts(),
    children: html('<h1>Page</h1>'),
    zones: html('<ul><li>Kitchen</li></ul>'),
    player,
  });
}

describe('Shell', () => {
  it('shows zones beside the page on a wide screen', () => {
    show();
    const aside = screen.getByRole('complementary', { name: 'Zones' });
    expect(within(aside).getByText('Kitchen')).toBeVisible();
    expect(screen.getByText('Wide player')).toBeVisible();
  });

  it('opens zones in a sheet on a phone', async () => {
    viewport.width = 390;
    show();
    expect(screen.queryByText('Kitchen')).toBeNull();
    await userEvent.click(screen.getByText('Choose zones'));
    const sheet = screen.getByRole('dialog', { name: 'Zones' });
    expect(within(sheet).getByText('Kitchen')).toBeVisible();
    await userEvent.click(within(sheet).getByRole('button', { name: 'Done' }));
    expect(screen.queryByText('Kitchen')).toBeNull();
  });

  it('closes the zones when something in them leads to a page, also to the one behind them', async () => {
    viewport.width = 390;
    router.go('/settings/receivers');
    show('/settings/receivers');
    await userEvent.click(screen.getByText('Choose zones'));
    router.go('/settings/receivers');
    await vi.waitFor(() => expect(screen.queryByRole('dialog', { name: 'Zones' })).toBeNull());
  });

  it('marks the current page, including the pages below it', () => {
    show('/library/albums/1');
    expect(screen.getByRole('link', { name: 'Library' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('link', { name: 'Radio' })).not.toHaveAttribute('aria-current');
  });

  it('keeps some pages in a menu on a phone', async () => {
    viewport.width = 390;
    const nav = [
      { label: 'Library', href: '/library' },
      { label: 'Settings', href: '/settings', more: true },
    ];
    const { unmount } = render(Shell, {
      nav,
      path: '/library',
      connection: 'open',
      toasts: new Toasts(),
      children: html('<h1>Page</h1>'),
    });
    expect(screen.queryByText('Settings')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'More pages' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Settings' }));
    expect(location.pathname).toBe('/settings');
    unmount();
  });

  it('moves to the top of a new page', async () => {
    const { rerender } = show();
    const main = screen.getByRole('main');
    expect(main).not.toHaveFocus();
    main.scrollTop = 500;
    await rerender({ path: '/radio' });
    expect(main.scrollTop).toBe(0);
    expect(main).toHaveFocus();
  });
});
