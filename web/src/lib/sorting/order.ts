/** A row that goes from one place in a list to another. The rows between make room. */
export interface Shift {
  from: number;
  to: number;
}

/** Which row is at this place after the shift. */
export function origin(index: number, { from, to }: Shift): number {
  if (index === to) return from;
  if (from <= index && index < to) return index + 1;
  if (to < index && index <= from) return index - 1;
  return index;
}

/** Where the row at this place goes. */
export function goal(index: number, { from, to }: Shift): number {
  return origin(index, { from: to, to: from });
}
