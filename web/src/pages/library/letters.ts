import type { Letter } from '$lib/api/types';

/** The smallest height of a letter that people can still read, in pixels. */
const letterHeight = 14;

/** What to write on the rail: all letters, or every second one and so on if there is little room. */
export function labels(letters: Letter[], height: number): string[] {
  const step = Math.max(1, Math.ceil((letters.length * letterHeight) / Math.max(1, height)));
  return letters.map(({ letter }, i) => (i % step ? '·' : letter));
}

/** The letter at this height of the rail, also for a finger that slid past its ends. */
export function letterAt(letters: Letter[], y: number, height: number): number {
  const at = Math.floor((y / Math.max(1, height)) * letters.length);
  return Math.max(0, Math.min(at, letters.length - 1));
}

/** The letter that an item of the list belongs to. */
export function letterOf(letters: Letter[], index: number): number {
  return Math.max(0, letters.findLastIndex(({ offset }) => offset <= index));
}

/** The letter to go to for a key, or null if the key does nothing. */
export function letterFor(letters: Letter[], at: number, key: string): number | null {
  const last = letters.length - 1;
  const goals: Record<string, number> = {
    ArrowDown: at + 1,
    ArrowRight: at + 1,
    ArrowUp: at - 1,
    ArrowLeft: at - 1,
    PageDown: at + 5,
    PageUp: at - 5,
    Home: 0,
    End: last,
  };
  // The server writes Georgian letters as they are, although they have capitals.
  const goal = goals[key] ?? letters.findIndex(({ letter }) => letter === key || letter === key.toUpperCase());
  if (goal < 0 && !(key in goals)) return null;
  return Math.max(0, Math.min(goal, last));
}
