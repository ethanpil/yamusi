import { habits } from '$lib/times';

/** The size of a file, such as "840 KB" or "1.2 MB". */
export function fileSize(bytes: number): string {
  const units = ['KB', 'MB', 'GB'];
  let size = Math.max(bytes / 1000, 1);
  let unit = 0;
  while (size >= 999.5 && unit < units.length - 1) {
    size /= 1000;
    unit++;
  }
  return `${unit && size < 9.95 ? size.toFixed(1) : Math.round(size)} ${units[unit]}`;
}

const format = new Intl.DateTimeFormat(habits.locale, {
  dateStyle: 'medium',
  timeStyle: 'short',
  hour12: habits.hour12,
});

/** A date and time in this browser's time zone, such as "Dec 30, 2026, 7:05 PM". */
export function moment(time: string): string {
  return format.format(new Date(time));
}
