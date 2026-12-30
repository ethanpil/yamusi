import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { match, Router } from './router.svelte';

describe('match', () => {
  it.each([
    ['/albums/:id', '/albums/42', { id: '42' }],
    ['/albums/:id', '/albums/42/', { id: '42' }],
    ['/search/:text', '/search/AC%2FDC%20live', { text: 'AC/DC live' }],
    ['/', '/', {}],
    ['/albums/:id', '/albums', null],
    ['/albums/:id', '/artists/42', null],
    ['/albums/:id', '/albums/%zz', null],
  ])('%s with %s', (pattern, path, want) => {
    expect(match(pattern, path)).toEqual(want);
  });
});

describe('Router', () => {
  let router: Router;
  let stop: () => void;

  beforeEach(() => {
    history.replaceState(null, '', '/start');
    router = new Router();
    stop = router.start();
  });

  afterEach(() => {
    stop();
    document.body.innerHTML = '';
  });

  /** Clicks a link and says whether the router took it instead of the browser. */
  function click(html: string, init: MouseEventInit = {}): boolean {
    document.body.innerHTML = html;
    const event = new MouseEvent('click', { bubbles: true, cancelable: true, ...init });
    document.querySelector('a > b')?.dispatchEvent(event);
    const taken = event.defaultPrevented;
    return taken;
  }

  it('follows links inside the app', () => {
    expect(click('<a href="/albums/1?sort=year"><b>x</b></a>')).toBe(true);
    expect(router.path).toBe('/albums/1');
    expect(router.query.get('sort')).toBe('year');
    expect(location.pathname).toBe('/albums/1');
  });

  it.each([
    ['another site', '<a href="https://example.com/"><b>x</b></a>', {}],
    ['a new tab', '<a href="/a" target="_blank"><b>x</b></a>', {}],
    ['a download', '<a href="/a" download><b>x</b></a>', {}],
    ['the server', '<a href="/api/v1/backup"><b>x</b></a>', {}],
    ['a modified click', '<a href="/a"><b>x</b></a>', { ctrlKey: true }],
  ])('leaves %s to the browser', (_, html, init) => {
    // jsdom can't navigate, so stop it once the router has had its turn.
    const block = (event: Event) => {
      taken = event.defaultPrevented;
      event.preventDefault();
    };
    let taken = false;
    window.addEventListener('click', block);
    click(html, init);
    window.removeEventListener('click', block);
    expect(taken).toBe(false);
    expect(router.path).toBe('/start');
  });

  it('follows Back', async () => {
    router.go('/one');
    router.go('/two');
    history.back();
    await expect.poll(() => router.path).toBe('/one');
  });

  it('goes back to the page before, but never out of the app', async () => {
    router.go('/one');
    router.go('/two');
    router.go('/two?q=a', { replace: true });
    new Router(); // A reload keeps the history.
    router.back();
    await expect.poll(() => router.path).toBe('/one');
    router.back();
    await expect.poll(() => router.path).toBe('/start');
    router.back();
    expect(router.path).toBe('/');
  });

  it('counts when someone goes somewhere, also to the page on the screen', async () => {
    router.go('/one');
    router.go('/one');
    expect(router.visits).toBe(2);
    router.go('/one?q=a', { replace: true }); // Only the page changed its address.
    expect(router.visits).toBe(2);
    history.back();
    await expect.poll(() => router.visits).toBe(3);
  });

  it('adds nothing to the history for the page on the screen', () => {
    router.go('/one?q=a');
    const { length } = history;
    router.go('/one?q=a');
    expect(click('<a href="/one?q=a"><b>x</b></a>')).toBe(true);
    expect(history.length).toBe(length);
  });

  it('remembers how far pages were scrolled, also after a reload', () => {
    router.scrolled = 500;
    window.dispatchEvent(new Event('pagehide'));
    expect(new Router().scrolled).toBe(500);
    router.go('/other');
    expect(new Router().scrolled).toBe(0);
  });

  it('skips replaced addresses', async () => {
    router.go('/one');
    router.go('/two', { replace: true });
    history.back();
    await expect.poll(() => router.path).toBe('/start');
  });
});
