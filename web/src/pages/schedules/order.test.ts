import { expect, it } from 'vitest';
import type { Schedule } from '$lib/api/types';
import { inOrder, planned } from './order';

const now = '2026-12-30T12:00'; // A Wednesday
const one = (id: string, more: Partial<Schedule>): Schedule => ({
  id,
  name: id,
  enabled: true,
  start: '07:00',
  itemName: '',
  running: false,
  ...more,
});

it('knows when a schedule that is off would start', () => {
  const off = (more: Partial<Schedule>) => planned(one('a', { enabled: false, ...more }), now);
  expect(off({ weekdays: ['wednesday'] })).toBe('2027-01-06T07:00');
  expect(off({ weekdays: ['wednesday'], start: '12:01' })).toBe('2026-12-30T12:01');
  expect(off({ weekdays: ['monday', 'thursday'] })).toBe('2026-12-31T07:00');
  expect(off({ date: '2026-12-30', start: '11:00' })).toBe('');
});

it('keeps the place of a schedule that is turned off or left out once', () => {
  const thursday = one('thursday', { weekdays: ['thursday'], next: '2026-12-31T07:00:00Z' });
  const friday = one('friday', { weekdays: ['friday'], next: '2027-01-01T07:00:00Z' });
  const over = one('a', { date: '2026-12-01' });
  const names = (...all: Schedule[]) => inOrder(all, now).map(({ id }) => id);
  expect(names(over, friday, thursday)).toEqual(['thursday', 'friday', 'a']);
  expect(names(friday, { ...thursday, enabled: false, next: undefined })).toEqual(['thursday', 'friday']);
  const skipped = { ...thursday, skipped: thursday.next, next: '2027-01-07T07:00:00Z' };
  expect(names(friday, skipped)).toEqual(['thursday', 'friday']);
  expect(names(thursday, { ...friday, running: true })).toEqual(['friday', 'thursday']);
});
