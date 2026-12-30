/** Hebrew, Arabic, and their relatives. */
const rightToLeft = /[\u0590-\u08ff\ufb1d-\ufdff\ufe70-\ufefe\u{10800}-\u{10fff}\u{1e800}-\u{1efff}]/u;

/**
 * Prepares a name for a sentence. A name in Hebrew or Arabic would otherwise pull the numbers, brackets, and
 * names beside it to its other side. Other names stay as they are. The server does the same in its messages.
 */
export function isolated(name: string): string {
  return rightToLeft.test(name) ? `\u2068${name}\u2069` : name;
}

/** Whether a text joins names, one of which was isolated. Such a text needs no direction of its own. */
export const hasIsolated = (text: string): boolean => text.includes('\u2068');

/** Undoes isolated, for a name that gets an element of its own. */
export function plain(text: string): string {
  return text.replace(/^\u2068([^\u2068\u2069]*)\u2069$/, '$1');
}

/**
 * What dir an element with this text needs. A name alone runs in its own direction. A sentence or a list of names, which
 * has them isolated, always runs left to right, also if it starts with one in Hebrew.
 */
export function direction(text: string): 'auto' | undefined {
  return text.includes('\u2068') ? undefined : 'auto';
}

/** The same as isolated for a path, whose folders would otherwise change places. */
export function isolatedPath(path: string): string {
  return rightToLeft.test(path) ? path.split(/([/\\])/).map(isolated).join('') : path;
}

/** Shortens a name without splitting an accent from its letter, or an emoji. */
export function cut(name: string, max: number): string {
  let end = 0;
  for (const { index, segment } of new Intl.Segmenter().segment(name)) {
    if (index + segment.length > max) return name.slice(0, end);
    end = index + segment.length;
  }
  return name;
}
