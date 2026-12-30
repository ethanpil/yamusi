import { expect, it } from 'vitest';
import { parseFrequency, ranges, reception, tunedTo, tuning, type BandRange } from './tuner';

const america: BandRange[] = [
  { id: 'am', name: 'AM', min: 530, max: 1710, step: 10 },
  { id: 'fm', name: 'FM', min: 87500, max: 107900, step: 200 },
  { id: 'dab', name: 'DAB' },
];

it.each([
  ['93.9', { band: 'fm', frequency: 93900 }],
  ['93,9 MHz', { band: 'fm', frequency: 93900 }],
  ['FM 107.9', { band: 'fm', frequency: 107900 }],
  ['93900', { band: 'fm', frequency: 93900 }],
  ['93.95', { band: 'fm', frequency: 93900 }],
  ['107.89', { band: 'fm', frequency: 107900 }],
  ['1010', { band: 'am', frequency: 1010 }],
  ['1.01', { band: 'am', frequency: 1010 }],
  ['200', null],
  ['', null],
  ['jazz', null],
])('reads "%s"', (text, expected) => {
  expect(parseFrequency(text, america)).toEqual(expected);
});

it('says what people can enter', () => {
  expect(ranges(america)).toBe('AM 530–1710 or FM 87.5–107.9');
});

it('writes frequencies like the display of a tuner', () => {
  expect(tunedTo({ band: 'fm', frequency: 93900 })).toBe('FM 93.90 MHz');
  expect(tunedTo({ band: 'am', frequency: 1010 })).toBe('AM 1010 kHz');
  expect(tunedTo({ band: 'dab', frequency: 0 })).toBe('DAB');
});

it('says how well a station comes in', () => {
  const tuner = { band: 'fm', frequency: 93900, tuned: true, searching: false, stereo: true } as const;
  expect(reception({ ...tuner, genre: 'Pop' })).toBe('Pop · Stereo');
  expect(reception({ ...tuner, tuned: false })).toBe('No signal');
  expect(reception({ ...tuner, searching: true })).toBe('Searching…');
});

it('takes the IDs of play items apart', () => {
  expect(tuning('a:fm:93900')).toEqual({ receiverId: 'a', band: 'fm', frequency: 93900 });
  expect(tuning('a:am')).toEqual({ receiverId: 'a', band: 'am', frequency: undefined });
  expect(tuning('a:preset:3')).toEqual({ receiverId: 'a', preset: 3, band: undefined });
  expect(tuning('a:preset:3:fm')).toEqual({ receiverId: 'a', preset: 3, band: 'fm' });
});
