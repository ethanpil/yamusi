import { expect, test } from 'vitest';
import { cut, isolated, isolatedPath } from './bidi';
import { facts, factsIn } from './format';

const hebrew = '\u05d2\u05dc\u05d9\u05dd (\u05d7\u05d9)'; // גלים (חי)
const arabic = '\u0628\u062d\u0631';

test('isolates only names that run right to left', () => {
  expect(isolated(hebrew)).toBe(`\u2068${hebrew}\u2069`);
  expect(isolated(`TV ${arabic}`)).toBe(`\u2068TV ${arabic}\u2069`);
  for (const name of ['Perch\u00e9 no', '\u6d77 \uac00 \u0e17', '\u0421\u043d\u0435\u0433', '']) {
    expect(isolated(name)).toBe(name);
  }
});

test('keeps facts in order, and takes them apart again', () => {
  const text = facts(2019, hebrew, 'Caff\u00e8', arabic);
  expect(text).toBe(`2019 · \u2068${hebrew}\u2069 · Caff\u00e8 · \u2068${arabic}\u2069`);
  expect(factsIn(text)).toEqual(['2019', hebrew, 'Caff\u00e8', arabic]);
  expect(facts(hebrew)).toBe(hebrew);
  expect(factsIn('Caff\u00e8 · Blu')).toEqual(['Caff\u00e8 · Blu']);
});

test('keeps the folders of a path in order', () => {
  expect(isolatedPath(`/music/${arabic}/a`)).toBe(`/music/\u2068${arabic}\u2069/a`);
  expect(isolatedPath('/music/a')).toBe('/music/a');
});

test('cuts names between characters', () => {
  expect(cut('ab', 2)).toBe('ab');
  expect(cut('a\u05d5\u05b9x', 2)).toBe('a');
  expect(cut('a\u{1f469}\u200d\u{1f680}', 4)).toBe('a');
});
