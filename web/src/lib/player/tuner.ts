import type { TunerState } from '../api/types';
import { facts } from '../format';

type Band = TunerState['band'];

/** What the server says that a tuner can do in a band. DAB has no frequencies. */
export interface BandRange {
  id: Band;
  name: string;
  min?: number;
  max?: number;
  step?: number;
}

/** Takes the ID of a play item of the kind tuner apart, such as "<receiver>:fm:93900" or "<receiver>:preset:3". */
export function tuning(id: string) {
  const [receiverId = '', what, number, band] = id.split(':');
  if (what === 'preset') return { receiverId, preset: Number(number), band: band as Band | undefined };
  return { receiverId, band: what as Band, frequency: number ? Number(number) : undefined };
}

/** Such as "93.90 MHz" or "1010 kHz". */
export function frequency(band: Band, kHz: number): string {
  return band === 'am' ? `${kHz} kHz` : `${(kHz / 1000).toFixed(2)} MHz`;
}

/** What people read on the display of a tuner, such as "FM 93.90 MHz". */
export function tunedTo({ band, frequency: kHz }: Pick<TunerState, 'band' | 'frequency'>): string {
  return kHz ? `${band.toUpperCase()} ${frequency(band, kHz)}` : band.toUpperCase();
}

/** How well it comes in, such as "Pop · Stereo". */
export function reception(tuner: TunerState): string {
  if (tuner.searching) return 'Searching…';
  if (!tuner.tuned) return 'No signal';
  return facts(tuner.genre, tuner.stereo && 'Stereo');
}

/**
 * Reads what people type, such as "93.9", "93,9 MHz", or "1010". The bands don't overlap, so the number
 * says which one is meant. It returns the nearest frequency that the tuner has, or null.
 */
export function parseFrequency(
  text: string,
  bands: BandRange[],
): { band: Band; frequency: number } | null {
  const value = Number.parseFloat(text.replace(/[^\d.,]/g, '').replace(',', '.'));
  if (!Number.isFinite(value)) return null;
  for (const { id, min, max, step } of bands) {
    if (!min || !max || !step) continue;
    const kHz = [value * 1000, value].find((kHz) => kHz >= min && kHz <= max);
    if (kHz === undefined) continue;
    const steps = Math.min(Math.round((kHz - min) / step), Math.floor((max - min) / step));
    return { band: id, frequency: min + steps * step };
  }
  return null;
}

/** What people can enter, such as "AM 530–1710 or FM 87.5–107.9". */
export function ranges(bands: BandRange[]): string {
  return bands
    .flatMap(({ id, name, min, max }) => {
      if (!min || !max) return [];
      const unit = id === 'am' ? 1 : 1000;
      return `${name} ${min / unit}–${max / unit}`;
    })
    .join(' or ');
}
