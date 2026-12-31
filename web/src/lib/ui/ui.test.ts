import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { html } from '../../test/snippets';
import { facts } from '../format';
import { Toasts } from '../toasts.svelte';
import Button from './Button.svelte';
import ConnectionBanner from './ConnectionBanner.svelte';
import Dialog from './Dialog.svelte';
import Line from './Line.svelte';
import Menu from './Menu.svelte';
import Select from './Select.svelte';
import Slider from './Slider.svelte';
import Toast from './Toast.svelte';

describe('Line', () => {
  it('gives each fact its own direction', async () => {
    const [artist, album] = ['\u05e0\u05d5\u05e2\u05d4', 'Citt\u00e0 (1)'];
    const { container, rerender } = render(Line, { text: facts(artist, album) });
    expect(container).toHaveTextContent(`${artist} · ${album}`);
    for (const fact of [artist, album]) expect(screen.getByText(fact)).toHaveAttribute('dir', 'auto');
    await rerender({ text: artist });
    expect(screen.getByText(artist)).toHaveAttribute('dir', 'auto');
  });
});

describe('Button', () => {
  it('ignores clicks while busy but keeps the focus', async () => {
    const onclick = vi.fn();
    const props = { onclick, children: html('<span>Save</span>') };
    const { rerender } = render(Button, props);
    const button = screen.getByRole('button', { name: 'Save' });
    await userEvent.click(button);
    await rerender({ busy: true });
    await userEvent.click(button);
    expect(onclick).toHaveBeenCalledOnce();
    expect(button).toHaveFocus();
  });
});

describe('Select', () => {
  it('returns to the old value if the change fails', async () => {
    const options = [
      { value: 'daily', label: 'Every day' },
      { value: 'weekly', label: 'Every week' },
    ];
    let fail = () => {};
    const onchange = () => new Promise<void>((resolve) => (fail = resolve)); // Shows its own error.
    render(Select, { label: 'Scan', value: 'daily', options, onchange });
    const field = screen.getByLabelText('Scan');
    await userEvent.selectOptions(field, 'weekly');
    expect(field).toHaveValue('weekly');
    fail();
    await vi.waitFor(() => expect(field).toHaveValue('daily'));
  });
});

describe('Dialog', () => {
  const children = html('<button>Inside</button>');

  it('closes with Escape and on the backdrop, not on its content', async () => {
    const onclose = vi.fn();
    render(Dialog, { open: true, title: 'Where to?', onclose, children });
    const dialog = screen.getByRole('dialog', { name: 'Where to?' });
    await userEvent.click(screen.getByText('Inside'));
    // A drag from the content to the backdrop ends in a click on the dialog.
    await fireEvent.pointerDown(screen.getByText('Inside'));
    await fireEvent.click(dialog);
    expect(onclose).not.toHaveBeenCalled();
    await userEvent.keyboard('{Escape}');
    expect(onclose).toHaveBeenCalledTimes(1);
    // The second tap of a double tap that opened the dialog.
    await fireEvent.pointerDown(dialog);
    await fireEvent.click(dialog);
    expect(onclose).toHaveBeenCalledTimes(1);
    await new Promise((done) => setTimeout(done, 320));
    // Closing before the press ends would let a tap go on to what is behind the dialog.
    await fireEvent.pointerDown(dialog);
    expect(onclose).toHaveBeenCalledTimes(1);
    await fireEvent.click(dialog);
    expect(onclose).toHaveBeenCalledTimes(2);
  });

  it('stays until the page closes it, also if the browser closes it', () => {
    const onclose = vi.fn();
    render(Dialog, { open: true, title: 'T', onclose, children });
    const dialog = screen.getByRole<HTMLDialogElement>('dialog');
    // After several Back presses, a page can't prevent it.
    dialog.dispatchEvent(new Event('cancel'));
    expect(onclose).not.toHaveBeenCalled(); // A question would open below the dialog.
    dialog.open = false;
    onclose.mockImplementation(() => expect(dialog.open).toBe(true));
    dialog.dispatchEvent(new Event('close'));
    expect(onclose).toHaveBeenCalledOnce();
  });

  it('gives the focus back', async () => {
    const opener = document.body.appendChild(document.createElement('button'));
    opener.focus();
    const { rerender } = render(Dialog, { open: true, title: 'T', onclose() {}, children });
    expect(opener).not.toHaveFocus();
    await rerender({ open: false });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(opener).toHaveFocus();
    opener.remove();
  });
});

describe('Menu', () => {
  const play = vi.fn();
  const items = [
    { label: 'Play next', run: play },
    { label: 'Add to queue', run() {}, disabled: true },
    { label: 'Delete', run() {}, danger: true },
  ];

  async function open() {
    render(Menu, { label: 'More', items });
    const button = screen.getByRole('button', { name: 'More' });
    button.focus();
    await userEvent.keyboard('{ArrowDown}');
    return button;
  }

  it('moves with the arrow keys and skips disabled items', async () => {
    await open();
    const next = screen.getByRole('menuitem', { name: 'Play next' });
    const last = screen.getByRole('menuitem', { name: 'Delete' });
    expect(next).toHaveFocus();
    await userEvent.keyboard('{ArrowDown}');
    expect(last).toHaveFocus();
    await userEvent.keyboard('{ArrowDown}');
    expect(next).toHaveFocus();
    await userEvent.keyboard('{End}');
    expect(last).toHaveFocus();
  });

  it('runs the chosen item and closes', async () => {
    const button = await open();
    await userEvent.keyboard('{Enter}');
    expect(play).toHaveBeenCalledOnce();
    expect(screen.queryByRole('menu')).toBeNull();
    expect(button).toHaveFocus();
  });

  it('closes with Escape without closing what is around it', async () => {
    const outer = vi.fn();
    document.body.addEventListener('keydown', outer);
    const button = await open();
    outer.mockClear();
    await userEvent.keyboard('{Escape}');
    document.body.removeEventListener('keydown', outer);
    expect(screen.queryByRole('menu')).toBeNull();
    expect(button).toHaveFocus();
    expect(outer).not.toHaveBeenCalled();
  });

  it('closes when someone presses elsewhere or the page scrolls', async () => {
    const button = await open();
    await userEvent.click(screen.getByRole('presentation'));
    expect(screen.queryByRole('menu')).toBeNull();
    await userEvent.click(button);
    await fireEvent.scroll(screen.getByRole('menu'));
    expect(screen.getByRole('menu')).toBeVisible();
    await fireEvent.scroll(document.body);
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('with timers', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  describe('Slider', () => {
    it('ignores late updates while someone moves it and shortly after', async () => {
      const oninput = vi.fn();
      const onchange = vi.fn();
      const { rerender } = render(Slider, { label: 'Volume', value: 20, oninput, onchange });
      const slider = screen.getByRole<HTMLInputElement>('slider', { name: 'Volume' });

      await fireEvent.input(slider, { target: { value: '60' } });
      expect(oninput).toHaveBeenLastCalledWith(60);
      expect(onchange).not.toHaveBeenCalled();
      await rerender({ value: 35 });
      await vi.advanceTimersByTimeAsync(10_000);
      expect(slider.value).toBe('60');

      await fireEvent.change(slider);
      expect(onchange).toHaveBeenCalledExactlyOnceWith(60);
      await vi.advanceTimersByTimeAsync(1000);
      expect(slider.value).toBe('60');
      await vi.advanceTimersByTimeAsync(600);
      expect(slider.value).toBe('35');
    });

    function show() {
      const onchange = vi.fn();
      const view = render(Slider, { label: 'Volume', value: 20, onchange });
      const slider = screen.getByRole<HTMLInputElement>('slider', { name: 'Volume' });
      const input = (value: number) => fireEvent.input(slider, { target: { value: `${value}` } });
      return { ...view, slider, onchange, input };
    }

    // Browsers send no change event when a drag ends where it began.
    it.each(['pointerUp', 'pointerCancel', 'blur', 'keyUp'] as const)(
      'lets go and commits once after %s without a change event',
      async (end) => {
        const { slider, onchange, input, rerender } = show();
        await input(60);
        await input(20);
        await fireEvent[end](slider);
        await rerender({ value: 35 });
        await vi.advanceTimersByTimeAsync(1000);
        expect(slider.value).toBe('20');
        await vi.advanceTimersByTimeAsync(600);
        expect(slider.value).toBe('35');
        expect(onchange).toHaveBeenCalledExactlyOnceWith(20);
      },
    );

    it('changes nothing when a touch turns into a scroll', async () => {
      const oninput = vi.fn();
      const { slider, onchange, input, rerender } = show();
      await rerender({ oninput });
      const finger = { pointerType: 'touch', pointerId: 5, clientX: 90, clientY: 100 };
      await fireEvent.pointerDown(slider, finger);
      await input(80);
      await fireEvent.pointerMove(slider, { ...finger, clientX: 95, clientY: 120 });
      expect(oninput).not.toHaveBeenCalled();
      await fireEvent.pointerCancel(slider, finger);
      await fireEvent.change(slider);
      await vi.advanceTimersByTimeAsync(2000);
      expect(slider.value).toBe('20');
      expect(oninput).not.toHaveBeenCalled();
      expect(onchange).not.toHaveBeenCalled();
    });

    it('follows a finger that moves sideways, and a tap', async () => {
      const oninput = vi.fn();
      const { slider, onchange, input, rerender } = show();
      await rerender({ oninput });
      const finger = { pointerType: 'touch', pointerId: 5, clientX: 90, clientY: 100 };
      await fireEvent.pointerDown(slider, finger);
      await input(40);
      await fireEvent.pointerMove(slider, { ...finger, clientX: 110 });
      expect(oninput).toHaveBeenCalledExactlyOnceWith(40);
      await input(45);
      expect(oninput).toHaveBeenLastCalledWith(45);
      await fireEvent.pointerUp(slider, finger);
      await fireEvent.change(slider);
      await fireEvent.pointerDown(slider, finger);
      await input(60);
      expect(oninput).toHaveBeenCalledTimes(2);
      await fireEvent.pointerUp(slider, finger);
      await vi.advanceTimersByTimeAsync(100);
      expect(onchange).toHaveBeenLastCalledWith(60);
    });

    it('lets go when the drag ends outside of it', async () => {
      const { slider, onchange, input, rerender } = show();
      await fireEvent.pointerDown(slider);
      await input(60);
      await input(20);
      await fireEvent.pointerUp(document.body);
      await rerender({ value: 35 });
      await vi.advanceTimersByTimeAsync(1600);
      expect(slider.value).toBe('35');
      expect(onchange).toHaveBeenCalledExactlyOnceWith(20);
    });

    it.each([0, 200])('commits once when a change event comes %i ms after the end', async (ms) => {
      const { slider, onchange, input } = show();
      await fireEvent.pointerDown(slider);
      await input(60);
      await fireEvent.pointerUp(slider);
      await vi.advanceTimersByTimeAsync(ms);
      await fireEvent.change(slider);
      await fireEvent.blur(slider);
      await vi.advanceTimersByTimeAsync(5000);
      expect(onchange).toHaveBeenCalledExactlyOnceWith(60);
    });

    it('commits the last value when a movement follows the end', async () => {
      const { slider, onchange, input } = show();
      await fireEvent.pointerDown(slider);
      await input(60);
      await fireEvent.pointerUp(slider);
      await input(61);
      await fireEvent.change(slider);
      await vi.advanceTimersByTimeAsync(5000);
      expect(onchange).toHaveBeenCalledExactlyOnceWith(61);
    });

    it('commits the same value again in a new drag', async () => {
      const { slider, onchange, input } = show();
      for (let i = 0; i < 2; i++) {
        await input(60);
        await fireEvent.change(slider);
      }
      expect(onchange).toHaveBeenCalledTimes(2);
    });

    it('holds on when a key or another finger lifts during a drag', async () => {
      const { slider, onchange, input, rerender } = show();
      await fireEvent.pointerDown(slider, { pointerId: 1 });
      await input(60);
      await fireEvent.keyUp(slider, { key: 'Shift' });
      await fireEvent.pointerUp(document.body, { pointerId: 2 });
      await rerender({ value: 35 });
      await vi.advanceTimersByTimeAsync(5000);
      expect(slider.value).toBe('60');
      expect(onchange).not.toHaveBeenCalled();
    });

    it('commits when it goes away right after a drag', async () => {
      const { slider, onchange, input, unmount } = show();
      await input(60);
      await fireEvent.pointerUp(slider);
      unmount();
      await vi.advanceTimersByTimeAsync(5000);
      expect(onchange).toHaveBeenCalledExactlyOnceWith(60);
    });
  });

  describe('Toast', () => {
    function show(action?: { label: string; run: () => void }) {
      const toasts = new Toasts();
      toasts.show('Playing in Kitchen', { action, ms: 5000 });
      const onclose = vi.fn();
      render(Toast, { toast: toasts.items[0]!, onclose });
      return onclose;
    }

    it('goes away, but not while someone points at it', async () => {
      const onclose = show();
      const toast = screen.getByText('Playing in Kitchen').parentElement!;
      await fireEvent.pointerEnter(toast);
      await vi.advanceTimersByTimeAsync(20_000);
      expect(onclose).not.toHaveBeenCalled();
      await fireEvent.pointerLeave(toast);
      await vi.advanceTimersByTimeAsync(5000);
      expect(onclose).toHaveBeenCalledOnce();
    });

    it('tells screen readers which message the button dismisses', () => {
      show();
      const button = screen.getByRole('button', { name: 'Dismiss' });
      expect(button).toHaveAccessibleDescription('Playing in Kitchen');
    });

    it('runs its action and closes', async () => {
      const run = vi.fn();
      const onclose = show({ label: 'Undo', run });
      await fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
      expect(run).toHaveBeenCalledOnce();
      expect(onclose).toHaveBeenCalledOnce();
    });
  });

  describe('ConnectionBanner', () => {
    it('shows only after a moment and goes when the connection returns', async () => {
      const { rerender } = render(ConnectionBanner, { status: 'lost' as const });
      const banner = screen.getByRole('status');
      expect(banner).toBeEmptyDOMElement();
      await vi.advanceTimersByTimeAsync(1500);
      expect(banner).toHaveTextContent('Reconnecting…');
      await rerender({ status: 'open' as const });
      expect(banner).toBeEmptyDOMElement();
    });
  });
});
