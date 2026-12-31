const units = [
  { name: 'day', seconds: 86_400 },
  { name: 'hour', seconds: 3600 },
  { name: 'minute', seconds: 60 },
] as const;
const words = new Intl.RelativeTimeFormat('en', { numeric: 'always' });

/**
 * How long ago something was, such as "3 hours ago". It counts whole days and not dates, so it never says
 * "yesterday". Both are in milliseconds.
 */
export function ago(then: number, now: number): string {
  const seconds = Math.max(0, (now - then) / 1000);
  const unit = units.find((unit) => seconds >= unit.seconds);
  return unit ? words.format(-Math.floor(seconds / unit.seconds), unit.name) : 'just now';
}
