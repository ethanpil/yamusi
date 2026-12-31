import { fireEvent, render } from '@testing-library/svelte';
import { tick } from 'svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { FakeEventSource } from '../../test/fakes';
import { live } from '../live.svelte';
import Cover from './Cover.svelte';

beforeEach(() => {
  FakeEventSource.install();
  live.start();
  FakeEventSource.last.onopen?.();
});
afterEach(() => live.stop());

const image = () => document.querySelector('img');

/** Shows a cover that doesn't load, and waits until it knows why. */
async function fail(src: string, answer: () => Promise<Response>) {
  const asked = vi.fn(answer);
  vi.stubGlobal('fetch', asked);
  render(Cover, { src, name: 'X' });
  await fireEvent.error(image()!);
  expect(image()).toBeNull();
  expect(asked).toHaveBeenCalledExactlyOnceWith(src, { method: 'HEAD' });
  await new Promise((done) => setTimeout(done));
}

async function reconnect() {
  window.dispatchEvent(new Event('online'));
  FakeEventSource.last.onopen?.();
  await tick();
}

it('tries again when the connection is back', async () => {
  await fail('/api/v1/art/album/1?v=1', async () => Promise.reject(new TypeError('Failed to fetch')));
  await reconnect();
  expect(image()).not.toBeNull();
});

it('asks only once for a picture that is not there', async () => {
  const src = '/api/v1/art/album/2?v=1';
  await fail(src, async () => new Response(null, { status: 404 }));
  await reconnect();
  expect(image()).toBeNull();
  render(Cover, { src, name: 'Y' });
  expect(image()).toBeNull();
});

it('tries again at once if the picture is there after all, but not forever', async () => {
  const src = '/api/v1/art/album/3?v=1';
  const asked = vi.fn(async () => new Response(null));
  vi.stubGlobal('fetch', asked);
  render(Cover, { src, name: 'X' });
  render(Cover, { src, name: 'X' });
  const images = () => [...document.querySelectorAll('img')];
  const failAll = () => Promise.all(images().map((image) => fireEvent.error(image)));
  await failAll();
  await vi.waitFor(() => expect(images()).toHaveLength(2));
  expect(asked).toHaveBeenCalledTimes(1);
  await failAll();
  await new Promise((done) => setTimeout(done));
  expect(images()).toHaveLength(0);
  await reconnect();
  expect(images()).toHaveLength(2);
});
