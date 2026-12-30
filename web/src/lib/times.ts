// Days and times of schedules. They are on the server's clock, so they stay texts such as "07:30" and
// "2026-12-31T07:30", and never become the browser's local time.
import type { Weekday } from './api/types';

/** What people in the browser's region are used to. The words stay English, like the rest of the app. */
export interface Habits {
  hour12: boolean;
  /** 0 is Sunday. */
  firstDay: number;
  /** For Intl, such as en-IT: English words in the usual order there. */
  locale: string;
}

type WeekInfo = { firstDay: number };
type LocaleWithWeek = Intl.Locale & { getWeekInfo?: () => WeekInfo; weekInfo?: WeekInfo };

/** The largest regions whose week starts on Sunday, for browsers that don't tell. */
const sundayRegions = ['US', 'CA', 'MX', 'BR', 'IL', 'JP', 'KR', 'TW', 'IN', 'ZA', 'AR', 'CO', 'PE', 'VE'];

export function habitsOf(locale?: string): Habits {
  const used = new Intl.DateTimeFormat(locale, { hour: 'numeric' }).resolvedOptions();
  const full = new Intl.Locale(used.locale).maximize() as LocaleWithWeek;
  const week = full.getWeekInfo?.() ?? full.weekInfo;
  const region = full.region ?? 'US';
  return {
    hour12: used.hour12 ?? false,
    firstDay: week ? week.firstDay % 7 : sundayRegions.includes(region) ? 0 : 1,
    locale: `en-${region}`,
  };
}

export const habits = habitsOf();

/** Such as "07:30" or "7:30 AM". It takes the time from "07:30" and from "2026-12-31T07:30:00Z". */
export function timeText(at: string, { hour12 }: Habits = habits): string {
  const time = at.slice(at.indexOf('T') + 1).slice(0, 5);
  if (!hour12) return time;
  const hour = Number(time.slice(0, 2));
  return `${hour % 12 || 12}${time.slice(2)} ${hour < 12 ? 'AM' : 'PM'}`;
}

/** Such as "07:30–08:00" or "7:30–8:00 AM". It stays on one line. */
export function rangeText(start: string, end: string, habit: Habits = habits): string {
  const [from, to] = [timeText(start, habit), timeText(end, habit)];
  // From 8 AM to 7 AM takes almost a day, and "8:00–7:00 AM" looks like a mistake.
  const half = from.slice(-3);
  const short = habit.hour12 && start < end && to.endsWith(half) ? from.slice(0, -3) : from;
  return `${short}–\u2060${to}`.replaceAll(' ', '\u00a0');
}

/** The time some minutes later, such as "00:15" for 45 minutes after "23:30". */
export function addMinutes(time: string, count: number): string {
  const minutes = Number(time.slice(0, 2)) * 60 + Number(time.slice(3, 5)) + count;
  return clockAt((minutes % (24 * 60)) * 60_000, 0).slice(11);
}

const days: Weekday[] = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];

/** The days of a week as people there count them. */
export function week({ firstDay }: Habits = habits): Weekday[] {
  return days.map((_, i) => days[(firstDay + i) % 7] as Weekday);
}

/** Such as "Monday". */
export const dayName = (day: Weekday): string => day.charAt(0).toUpperCase() + day.slice(1);
/** Such as "Mon". */
export const shortDay = (day: Weekday): string => dayName(day).slice(0, 3);

/** Such as "Every day", "Mon–Fri", or "Mon, Wed". */
export function daysText(chosen: readonly Weekday[], habit: Habits = habits): string {
  if (chosen.length === 7) return 'Every day';
  const all = week(habit);
  const at = all.flatMap((day, i) => (chosen.includes(day) ? [i] : []));
  const [first = 0, last = 0] = [at[0], at.at(-1)];
  const name = (i: number) => shortDay(all[i] as Weekday);
  if (at.length > 2 && last - first === at.length - 1) return `${name(first)}–${name(last)}`;
  return at.map(name).join(', ');
}

/** Minutes that a time zone is ahead of UTC, from a time such as 2026-12-31T07:30:00+01:00. */
export function offsetOf(at: string): number {
  const [, sign, hours, minutes] = /([+-])(\d\d):(\d\d)$/.exec(at) ?? [];
  if (!sign) return 0;
  return (sign === '-' ? -1 : 1) * (Number(hours) * 60 + Number(minutes));
}

/** What a clock shows that is so many minutes ahead of UTC, such as "2026-12-31T07:30". */
export function clockAt(ms: number, offset: number): string {
  return new Date(ms + offset * 60_000).toISOString().slice(0, 16);
}

/** The date some days later. Both are like "2026-12-31". */
export function addDays(date: string, count: number): string {
  const day = new Date(`${date}T00:00:00Z`);
  day.setUTCDate(day.getUTCDate() + count);
  return day.toISOString().slice(0, 10);
}

/** The day of a date, such as "monday". */
export const weekdayOf = (date: string): Weekday =>
  days[new Date(`${date}T00:00:00Z`).getUTCDay()] as Weekday;

/** Such as "Today", "Fri", or "Thu, Dec 31". Takes dates, and times that start with one. */
export function dateText(at: string, now: string, { locale }: Habits = habits): string {
  const [date, today] = [at.slice(0, 10), now.slice(0, 10)];
  if (date === today) return 'Today';
  if (date === addDays(today, 1)) return 'Tomorrow';
  if (date > today && date < addDays(today, 7)) return shortDay(weekdayOf(date));
  const year = date.slice(0, 4) === today.slice(0, 4) ? undefined : 'numeric';
  const shown = { weekday: 'short', day: 'numeric', month: 'short', year, timeZone: 'UTC' } as const;
  return new Intl.DateTimeFormat(locale, shown).format(new Date(`${date}T00:00:00Z`));
}

/** Such as "Tomorrow 07:30". */
export function momentText(at: string, now: string, habit: Habits = habits): string {
  return `${dateText(at, now, habit)} ${timeText(at, habit)}`;
}
