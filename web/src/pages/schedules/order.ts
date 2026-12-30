import type { Schedule, SchedulePlan } from '$lib/api/types';
import { isolated } from '$lib/bidi';
import { facts } from '$lib/format';
import { house } from '$lib/house.svelte';
import { addDays, addMinutes, dateText, daysText, rangeText, timeText, weekdayOf } from '$lib/times';

/**
 * When a schedule would start next, on the server's clock, such as "2026-12-31T07:30". It also counts for one
 * that is off or left out once, so that a row stays in its place when someone taps its switch.
 */
export function planned(
  { date, weekdays, start, skipped, next }: SchedulePlan & Partial<Schedule>,
  now: string,
): string {
  const known = skipped ?? next;
  if (known) return known.slice(0, 16);
  if (date) return `${date}T${start}` > now ? `${date}T${start}` : '';
  const today = now.slice(0, 10);
  for (let i = 0; i <= 7; i++) {
    const day = addDays(today, i);
    if (weekdays?.includes(weekdayOf(day)) && `${day}T${start}` > now) return `${day}T${start}`;
  }
  return '';
}

/** Those that play now, then the others by when they start. What never starts again comes last. */
export function inOrder(schedules: Schedule[], now: string): Schedule[] {
  const never = '9';
  const place = (one: Schedule) => (one.running ? '0' : planned(one, now) || never) + one.name;
  const places = new Map(schedules.map((one) => [one.id, place(one)]));
  return schedules.toSorted((a, b) => ((places.get(a.id) ?? '') < (places.get(b.id) ?? '') ? -1 : 1));
}

/** Its days and times, such as "Weekdays · 06:45 – 07:45". */
export function whenText({ date, weekdays = [], start, length, ...one }: Schedule, now: string): string {
  const end = one.end ?? (length && addMinutes(start, length));
  const times = end ? rangeText(start, end) : timeText(start);
  return facts(date ? dateText(date, now) : daysText(weekdays), times);
}

/** What it plays and where, such as "Evening · Kitchen". */
export function whatText({ name, itemName, sceneId, zoneIds = [] }: Schedule): string {
  return facts(itemName !== name && itemName, sceneId ? 'Scene' : isolated(house.title(zoneIds)));
}
