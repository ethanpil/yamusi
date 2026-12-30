import { describe, expect, it } from 'vitest';
import {
  addDays,
  addMinutes,
  clockAt,
  dateText,
  daysText,
  habitsOf,
  momentText,
  offsetOf,
  rangeText,
  timeText,
  week,
} from './times';

const us = habitsOf('en-US');
const italy = habitsOf('it-IT');
const israel = habitsOf('he-IL');

describe('habits', () => {
  it('follow the region, with English words', () => {
    expect(us).toEqual({ hour12: true, firstDay: 0, locale: 'en-US' });
    expect(italy).toEqual({ hour12: false, firstDay: 1, locale: 'en-IT' });
    expect(israel).toEqual({ hour12: false, firstDay: 0, locale: 'en-IL' });
    expect(week(italy)[0]).toBe('monday');
    expect(week(israel).at(-1)).toBe('saturday');
  });
});

it.each([
  ['00:05', '12:05 AM'],
  ['07:30', '7:30 AM'],
  ['12:00', '12:00 PM'],
  ['2026-12-31T19:45:00+01:00', '7:45 PM'],
])('writes the time %s', (at, want) => {
  expect(timeText(at, us)).toBe(want);
  expect(timeText(at, italy)).toBe(at.slice(at.indexOf('T') + 1).slice(0, 5));
});

it('writes from when to when on one line', () => {
  const text = (start: string, end: string, habit = us) =>
    rangeText(start, end, habit).replaceAll('\u00a0', ' ').replace('\u2060', '');
  expect(text('07:00', '08:00')).toBe('7:00–8:00 AM');
  expect(text('11:30', '12:15')).toBe('11:30 AM–12:15 PM');
  expect(text('08:00', '07:00')).toBe('8:00 AM–7:00 AM');
  expect(text('23:30', '00:30', italy)).toBe('23:30–00:30');
  expect(rangeText('07:00', '08:00', us)).not.toContain(' ');
});

it('shortens days in the order of the region', () => {
  expect(daysText(week(us), us)).toBe('Every day');
  expect(daysText(['friday', 'monday', 'tuesday', 'wednesday', 'thursday'], us)).toBe('Mon–Fri');
  expect(daysText(['sunday', 'monday', 'tuesday'], israel)).toBe('Sun–Tue');
  expect(daysText(['sunday', 'monday', 'tuesday'], italy)).toBe('Mon, Tue, Sun');
  expect(daysText(['saturday', 'sunday'], italy)).toBe('Sat, Sun');
});

it('says when something is on the clock of the server', () => {
  const now = '2026-12-30T23:50';
  expect(dateText('2026-12-30', now, us)).toBe('Today');
  expect(momentText('2026-12-31T07:30:00Z', now, italy)).toBe('Tomorrow 07:30');
  expect(dateText('2027-01-05', now, us)).toBe('Tue');
  expect(dateText('2027-01-06', now, us)).toBe('Wed, Jan 6, 2027');
  expect(dateText('2026-12-24', now, italy)).toBe('Thu, 24 Dec');
});

it('calculates across midnight, months, and time zones', () => {
  expect(addDays('2026-02-28', 1)).toBe('2026-03-01');
  expect(addMinutes('23:30', 45)).toBe('00:15');
  expect(addMinutes('07:00', 24 * 60)).toBe('07:00');
  expect(offsetOf('2026-12-30T12:00:00Z')).toBe(0);
  expect(offsetOf('2026-12-30T12:00:00-03:30')).toBe(-210);
  expect(clockAt(Date.parse('2026-12-31T23:30:00Z'), 60)).toBe('2027-01-01T00:30');
});
