import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { whenIdle } from './update';

beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  document.body.replaceChildren();
});

it.each([
  ['a form', '<dialog open class="editor"></dialog>', false],
  ['the player', '<dialog open class="player-view"></dialog>', true],
  ['a field with the focus', '<main><input type="text"></main>', false],
  ['the search above the page', '<header><input type="text"></header><main></main>', false],
  ['a slider with the focus', '<main><input type="range"></main>', true],
  ['a choice with the focus', '<main><input type="radio"></main>', true],
])('knows whether a reload may interrupt %s', (_, page, idle) => {
  const reload = vi.fn();
  document.body.innerHTML = page;
  document.querySelector('input')?.focus();
  whenIdle(reload);
  vi.advanceTimersByTime(60_000);
  expect(reload).toHaveBeenCalledTimes(idle ? 1 : 0);
  document.body.replaceChildren();
  vi.advanceTimersByTime(60_000);
  expect(reload).toHaveBeenCalledOnce();
});
