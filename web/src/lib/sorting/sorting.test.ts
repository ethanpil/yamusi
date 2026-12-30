import { describe, expect, it, vi } from 'vitest';
import { Dragging, pull } from './dragging.svelte';
import type { SongEntry } from './movable.svelte';
import { goal, origin } from './order';

const moved = (shift: { from: number; to: number }) =>
  [0, 1, 2, 3, 4].map((at) => origin(at, shift)).join('');

describe('a shift', () => {
  it('makes room for the row', () => {
    expect(moved({ from: 1, to: 3 })).toBe('02314');
    expect(moved({ from: 3, to: 1 })).toBe('03124');
    expect(moved({ from: 2, to: 2 })).toBe('01234');
  });

  it('knows where each row goes', () => {
    for (const shift of [{ from: 1, to: 3 }, { from: 4, to: 0 }]) {
      for (const at of [0, 1, 2, 3, 4]) expect(origin(goal(at, shift), shift)).toBe(at);
    }
  });
});

it('scrolls faster the closer the pointer is to the edge', () => {
  expect(pull(300, 0, 600)).toBe(0);
  expect(pull(0, 0, 600)).toBe(-1);
  expect(pull(564, 0, 600)).toBe(0.5);
  expect(pull(900, 0, 600)).toBe(1);
});

it('drops a row where it is after the page scrolled without a movement', () => {
  const page = document.body.appendChild(document.createElement('main'));
  const box = page.appendChild(document.createElement('div'));
  Object.assign(box, { setPointerCapture() {}, hasPointerCapture: () => false });
  const ondrop = vi.fn();
  const dragging = new Dragging({ rowHeight: 50, total: () => 100, ondrop });
  const at = (clientY: number) => Object.assign(new MouseEvent('x', { clientY }), { pointerId: 1 }) as PointerEvent;
  dragging.start(at(10), box, box, { id: 'a' } as SongEntry, 0);
  dragging.move(at(110));
  expect(dragging.now?.to).toBe(2);
  page.scrollTop = 500;
  dragging.drop(at(110));
  expect(ondrop).toHaveBeenCalledWith(expect.objectContaining({ from: 0, to: 12 }));
  page.remove();
});
