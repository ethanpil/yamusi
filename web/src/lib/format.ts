import type { Track } from './api/types';
import { isolated, plain } from './bidi';

/** A length or position, such as 3:07 or 1:02:45. */
export function clockTime(seconds: number): string {
  const all = Math.max(0, Math.floor(seconds));
  const rest = String(all % 60).padStart(2, '0');
  const minutes = Math.floor(all / 60);
  if (minutes < 60) return `${minutes}:${rest}`;
  return `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, '0')}:${rest}`;
}

/** The same to read aloud, such as "3 minutes 7 seconds". */
export function spokenTime(seconds: number): string {
  const all = Math.max(0, Math.floor(seconds));
  const parts: [number, string][] = [
    [Math.floor(all / 3600), 'hour'],
    [Math.floor(all / 60) % 60, 'minute'],
    [all % 60, 'second'],
  ];
  const said = parts.filter(([n]) => n > 0).map(([n, unit]) => count(n, unit));
  return said.join(' ') || '0 seconds';
}

/** A rounded length, such as "48 min" or "3 hr 5 min". */
export function length(seconds: number): string {
  const minutes = Math.max(1, Math.round(seconds / 60));
  if (minutes < 60) return `${minutes} min`;
  const rest = minutes % 60;
  return `${Math.floor(minutes / 60)} hr${rest ? ` ${rest} min` : ''}`;
}

/** Such as "1 song" or "12,345 songs". Give the plural if it isn't the word with an s. */
export function count(n: number, word: string, plural = `${word}s`): string {
  return `${n.toLocaleString('en-US')} ${n === 1 ? word : plural}`;
}

/** What stands between two facts. */
export const separator = ' · ';

/** Joins facts that exist, such as "2019 · 12 songs · 48 min". */
export function facts(...parts: (string | number | false | null | undefined)[]): string {
  const real = parts.filter(Boolean).map(String);
  return real.length > 1 ? real.map(isolated).join(separator) : (real[0] ?? '');
}

/** Takes apart what facts joined, or names with another sign. Text without names that need care stays in one piece. */
export function factsIn(text: string, between = separator): string[] {
  if (!text.includes('\u2068')) return [text];
  const parts = [''];
  let depth = 0; // Within a name, the sign is a part of it.
  for (const piece of text.split(/([\u2068\u2069])/)) {
    if (piece === '\u2068') depth++;
    if (piece === '\u2069') depth--;
    const [first = '', ...more] = depth ? [piece] : piece.split(between);
    parts[parts.length - 1] += first;
    parts.push(...more);
  }
  return parts.map(plain);
}

/** What the file holds, such as "FLAC · 24 bit · 96 kHz" or "MP3 · 320 kbit/s". */
export function quality(track: Track): string {
  const { format, bitDepth, sampleRate, bitrate } = track;
  if (!bitDepth) return facts(format.toUpperCase(), bitrate && `${bitrate} kbit/s`);
  return facts(
    format.toUpperCase(),
    `${bitDepth} bit`,
    sampleRate && `${sampleRate / 1000} kHz`,
  );
}
