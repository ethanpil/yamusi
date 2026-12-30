import type { Shift } from './order';
import type { SongEntry } from './movable.svelte';

/** How close to the edge of the page a drag makes it scroll, and how fast at most. */
const edge = 72;
const pixelsPerSecond = 1400;

export interface Drag<Row = SongEntry> extends Shift {
  row: Row;
  /** Where the floating row is on the screen. */
  left: number;
  top: number;
  width: number;
}

interface Options<Row> {
  rowHeight: number;
  /** How many rows there are. */
  total: () => number;
  /** Runs when the person drops the row in another place. */
  ondrop: (drag: Drag<Row>) => void;
}

/** Drags a row of a list whose rows come and go while it scrolls, with a mouse, pen, or finger. */
export class Dragging<Row = SongEntry> {
  now = $state.raw<Drag<Row> | null>(null);

  #options: Options<Row>;
  #box: HTMLElement | null = null;
  #page: HTMLElement | null = null;
  #pointer = 0;
  #y = 0;
  /** From the pointer to the top of the row. */
  #grip = 0;
  /** From the top of the scrolled page to the first row. */
  #start = 0;
  #frame = 0;
  #last = 0;

  constructor(options: Options<Row>) {
    this.#options = options;
  }

  /** Picks up the row at this place. The box must stay on the page while its rows come and go. */
  start(event: PointerEvent, box: HTMLElement, element: HTMLElement, row: Row, index: number) {
    if (this.now || event.button !== 0) return;
    const page = box.closest('main');
    if (!page) return;
    event.preventDefault(); // No text gets selected.
    const at = element.getBoundingClientRect();
    this.#box = box;
    this.#page = page;
    this.#pointer = event.pointerId;
    this.#y = event.clientY;
    this.#grip = event.clientY - at.top;
    this.#start = at.top + page.scrollTop - index * this.#options.rowHeight;
    this.now = { row, from: index, to: index, left: at.left, top: at.top, width: at.width };
    box.setPointerCapture(event.pointerId);
    window.addEventListener('keydown', this.#key, true);
    this.#last = performance.now();
    this.#frame = requestAnimationFrame(this.#tick);
  }

  move = (event: PointerEvent): void => {
    if (!this.now || event.pointerId !== this.#pointer) return;
    this.#y = event.clientY;
    this.#place();
  };

  drop = (event: PointerEvent): void => {
    if (event.pointerId !== this.#pointer) return;
    this.move(event); // The page may have scrolled since the last movement.
    const drag = this.now;
    this.cancel();
    if (drag && drag.from !== drag.to) this.#options.ondrop(drag);
  };

  cancel = (): void => {
    if (!this.now) return;
    cancelAnimationFrame(this.#frame);
    window.removeEventListener('keydown', this.#key, true);
    this.now = null;
    if (this.#box?.hasPointerCapture(this.#pointer)) {
      this.#box.releasePointerCapture(this.#pointer);
    }
  };

  #key = (event: KeyboardEvent): void => {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    event.stopPropagation();
    this.cancel();
  };

  #place(): void {
    if (!this.now || !this.#page) return;
    const { rowHeight, total } = this.#options;
    const top = this.#y - this.#grip;
    const place = Math.round((top + this.#page.scrollTop - this.#start) / rowHeight);
    const to = Math.min(Math.max(place, 0), total() - 1);
    if (top !== this.now.top || to !== this.now.to) this.now = { ...this.now, top, to };
  }

  /** Scrolls while the pointer is near the top or the bottom of the page. */
  #tick = (time: number): void => {
    if (!this.#page) return;
    const seconds = Math.min(time - this.#last, 50) / 1000;
    this.#last = time;
    const at = this.#page.getBoundingClientRect();
    const speed = pull(this.#y, at.top, at.bottom);
    if (speed) this.#page.scrollTop += speed * pixelsPerSecond * seconds;
    this.#place(); // In every frame, because a wheel scrolls, too.
    this.#frame = requestAnimationFrame(this.#tick);
  };
}

/** From -1, full speed up, to 1, full speed down. 0 away from the edges. */
export function pull(y: number, top: number, bottom: number): number {
  const up = top + edge - y;
  const down = y - (bottom - edge);
  if (up > 0) return -Math.min(up / edge, 1);
  if (down > 0) return Math.min(down / edge, 1);
  return 0;
}
