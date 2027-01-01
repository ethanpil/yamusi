import { readFileSync } from 'node:fs';
import { afterEach, expect, it } from 'vitest';
import { schemes, theme } from '$lib/theme.svelte';

const read = (path: string) => readFileSync(path, 'utf8');
const styles = (path: string) => read(path).replace(/\/\*[^]*?\*\//g, '');
const css = `${styles('src/app.css')}\n${styles('src/schemes.css')}`;
const offline = styles('public/offline.css');
const sides = ['light', 'dark'] as const;
type Side = (typeof sides)[number];
type Tokens = Map<string, string>;

afterEach(() => {
  theme.set('system');
  theme.setScheme('magenta');
  document.head.innerHTML = '';
});

/** The variables in all rules with one of these selectors. Later ones win. */
function tokens(source: string, selectors: string[]): Tokens {
  const found: Tokens = new Map();
  for (const [, selector = '', body = ''] of source.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!selector.split(',').some((one) => selectors.includes(one.trim()))) continue;
    for (const [, name = '', value = ''] of body.matchAll(/--([\w-]+):\s*([^;]+);/g)) found.set(name, value);
  }
  return found;
}

/** A token as #rrggbb. */
function color(of: Tokens, name: string, side: Side): string {
  let value = of.get(name) ?? '';
  for (let depth = 0; depth < 5 && !value.startsWith('#'); depth++) {
    const pair = /^light-dark\((.+?), (.+)\)$/.exec(value);
    if (pair) value = pair[side === 'light' ? 1 : 2] ?? '';
    value = value.replace(/^var\(--([\w-]+)\)$/, (_, other: string) => of.get(other) ?? '');
  }
  expect(value, `--${name}`).toMatch(/^#[\da-f]{6}$/);
  return value;
}

function luminance(hex: string): number {
  const [r = 0, g = 0, b = 0] = [1, 3, 5].map((at) => {
    const part = parseInt(hex.slice(at, at + 2), 16) / 255;
    return part <= 0.04045 ? part / 12.92 : ((part + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [low = 0, high = 0] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

const of = (scheme: string) => tokens(css, [':root', `[data-scheme='${scheme}']`, '[data-scheme]']);

/** What is written on what. docs/ui-text.md asks for 4.5:1. */
const texts: Record<string, string[]> = {
  text: ['bg', 'panel', 'card', 'raised'],
  muted: ['bg', 'panel', 'card', 'raised'],
  'accent-text': ['bg', 'panel', 'card'],
  danger: ['bg', 'panel', 'card'],
  'on-accent': ['accent'],
  'on-invert': ['invert'],
  'invert-accent': ['invert'],
  'on-strong': ['strong'],
  'on-picked': ['picked'],
  'on-knob': ['knob'],
};

it.each(schemes)('$label is easy to read in both themes', ({ value }) => {
  const scheme = of(value);
  for (const side of sides) {
    for (const [front, backs] of Object.entries(texts)) {
      for (const back of backs) {
        const ratio = contrast(color(scheme, front, side), color(scheme, back, side));
        expect(ratio, `--${front} on --${back}, ${side}`).toBeGreaterThanOrEqual(4.5);
      }
    }
    // Borders, and how far the song is.
    for (const [front, back] of [['line', 'bg'], ['played', 'accent']] as const) {
      const ratio = contrast(color(scheme, front, side), color(scheme, back, side));
      expect(ratio, `--${front} on --${back}, ${side}`).toBeGreaterThanOrEqual(3);
    }
  }
});

it('has every token of the first scheme in the others, and no scheme without a name', () => {
  const own = (scheme: string) => [...tokens(css, [`[data-scheme='${scheme}']`]).keys()].sort();
  for (const { value } of schemes) expect(own(value), value).toEqual(own('magenta'));
  const styled = new Set([...css.matchAll(/\[data-scheme='(\w+)'\]/g)].map(([, name]) => name));
  expect([...styled].sort()).toEqual(schemes.map(({ value }) => value).sort());
});

it.each(schemes)('$label has the same colors before the app starts, and offline', ({ value }) => {
  document.head.innerHTML = ['dark', 'light']
    .map((side) => `<meta name="theme-color" media="(prefers-color-scheme: ${side})" content="none">`)
    .join('');
  const bars = () => [...document.querySelectorAll('meta')].map((bar) => bar.content);
  const scheme = of(value);
  const [dark, light] = [color(scheme, 'panel', 'dark'), color(scheme, 'panel', 'light')];

  theme.setScheme(value);
  expect(bars()).toEqual([dark, light]);
  theme.set('dark');
  expect(bars()).toEqual([dark, dark]);

  // As after a reload.
  for (const bar of document.querySelectorAll('meta')) bar.content = 'none';
  const { dataset } = document.documentElement;
  const before = { ...dataset };
  delete dataset.theme;
  delete dataset.scheme;
  new Function(read('public/theme.js'))();
  expect({ ...dataset }).toEqual(before);
  expect(bars()).toEqual([dark, dark]);

  const page = tokens(offline, [':root', `:root[data-scheme='${value}']`]);
  expect([page.get('day'), page.get('night')]).toEqual([color(scheme, 'bg', 'light'), color(scheme, 'bg', 'dark')]);
  expect([page.get('ink'), page.get('pale')]).toEqual([scheme.get('ink'), scheme.get('pale')]);
});

it('ignores a saved scheme that it does not know', () => {
  localStorage.setItem('yamusi-scheme', 'toString');
  new Function(read('public/theme.js'))();
  expect(document.documentElement).not.toHaveAttribute('data-scheme');
});
