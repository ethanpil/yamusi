import type { Attachment } from 'svelte/attachments';

const doubleMs = 500;
const samePlace = 24;

/**
 * Selecting a zone closes the volume of the one before, so the rows below move up. The second tap of
 * a double tap would then hit another zone. This drops it.
 */
export const steady: Attachment<HTMLElement> = (list) => {
  let last: { at: number; x: number; y: number; button: Element; top: number } | null = null;

  function click(event: MouseEvent) {
    const button = event.target instanceof Element ? event.target.closest('button') : null;
    if (!button || event.detail === 0) return; // From the keyboard or a screen reader.
    const { timeStamp: at, clientX: x, clientY: y } = event;
    const again =
      last && at - last.at < doubleMs && Math.hypot(x - last.x, y - last.y) < samePlace;
    if (again && last && last.button !== button && topOf(last.button) !== last.top) {
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    last = { at, x, y, button, top: topOf(button) };
  }

  list.addEventListener('click', click, true);
  return () => list.removeEventListener('click', click, true);
};

const topOf = (element: Element) => element.getBoundingClientRect().top;
