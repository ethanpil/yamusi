import '@testing-library/jest-dom/vitest';
import { beforeEach } from 'vitest';

// jsdom has no modal dialogs. This covers what Modal uses; the browser does the focus and the
// backdrop.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
  this.querySelector<HTMLElement>('button, input, [tabindex="0"]')?.focus();
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

/** The width that media queries see. */
export const viewport = { width: 1280 };

window.matchMedia = (query: string) => {
  const min = Number(/min-width: (\d+)px/.exec(query)?.[1] ?? 0);
  return Object.assign(new EventTarget(), {
    matches: viewport.width >= min,
    media: query,
    onchange: null,
    addListener() {},
    removeListener() {},
  });
};

beforeEach(() => {
  viewport.width = 1280;
});

// jsdom hides popovers, but can't show them.
HTMLElement.prototype.showPopover = function () {
  this.removeAttribute('popover');
};

// jsdom lays nothing out, so it can't scroll either.
HTMLElement.prototype.scrollIntoView = function () {};
