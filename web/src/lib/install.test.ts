import { afterEach, expect, it, vi } from 'vitest';
import { Install } from './install.svelte';

const properties = ['standalone', 'maxTouchPoints'];

function browser(values: Record<string, unknown>) {
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(navigator, name, { value, configurable: true });
  }
}

afterEach(() => {
  for (const name of properties) Reflect.deleteProperty(navigator, name);
});

it('asks once per offer of the browser', async () => {
  const install = new Install();
  install.start();
  expect(install.possible).toBe(false);
  const prompt = vi.fn(() => Promise.resolve({ outcome: 'dismissed' }));
  const offer = Object.assign(new Event('beforeinstallprompt', { cancelable: true }), { prompt });
  window.dispatchEvent(offer);
  expect(offer.defaultPrevented).toBe(true);
  expect(install.possible).toBe(true);
  await install.ask();
  await install.ask();
  expect(prompt).toHaveBeenCalledOnce();
  expect(install.possible).toBe(false);
});

it('explains it on iPhones, but not in the installed app or on a Mac', () => {
  browser({ standalone: false, maxTouchPoints: 5 });
  expect(new Install()).toMatchObject({ byHand: true, possible: true });
  browser({ standalone: true });
  expect(new Install().possible).toBe(false);
  browser({ standalone: false, maxTouchPoints: 0 });
  expect(new Install().possible).toBe(false);
});
