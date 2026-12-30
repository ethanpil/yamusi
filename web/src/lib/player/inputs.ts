import type { Input, Receiver } from '../api/types';
import { selection } from '../selection.svelte';
import { glyphs } from '../ui/glyphs';

const tv = 'M3 5h18v12H3zM8 21h8M12 17v4';
const cloud = 'M7 18a4 4 0 0 1-.5-8 6 6 0 0 1 11.5 1.5A3.3 3.3 0 0 1 17.5 18z';

const drawings: [RegExp, string][] = [
  [/^hdmi/, 'M3 8h18v5l-3 3H6l-3-3zM7 11.5h10'],
  [/^tv$/, tv],
  [/^(tuner|net_radio)$/, glyphs.radio],
  [/^phono$/, 'M3 4h18v16H3zM10 7a5 5 0 1 0 0 10 5 5 0 0 0 0-10M10 12v.1M18 7v6l-2 3'],
  [/^bluetooth$/, 'M7 7.5l10 9L12 21V3l5 4.5-10 9'],
  [/^usb/, 'M8 10h8v9a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2zM9.5 10V4h5v6M12 6.5v.1'],
  [/^airplay$/, 'M7 17H3V5h18v12h-4M12 14l5 6H7z'],
];

/** A drawing for an input. Receivers name their sockets alike, such as hdmi1 and audio2. */
export function inputIcon({ id, network }: Pick<Input, 'id' | 'network'>): string {
  const found = drawings.find(([pattern]) => pattern.test(id));
  return found?.[1] ?? (network ? cloud : glyphs.inputs);
}

/** Whether all selected zones of the receiver play it now. */
export function isOn(receiver: Receiver, input: Pick<Input, 'id'>): boolean {
  const zones = receiver.zones.filter((zone) => selection.has(zone.id));
  return zones.length > 0 && zones.every((zone) => zone.power && zone.input === input.id);
}
