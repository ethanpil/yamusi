import type { components } from '../api/schema';
import type { Stream } from '../api/types';
import { house } from '../house.svelte';

export type TunerPreset = components['schemas']['TunerPreset'];
export type ReceiverPreset = components['schemas']['ReceiverPreset'];

/** What a receiver plays by itself, or undefined. Its stream is named after the receiver and the input. */
export function playedBy(receiverId: string, source: 'tuner' | 'network'): Stream | undefined {
  return house.streams.find((stream) => {
    if (stream.owned || !stream.id.startsWith(`${receiverId}.`)) return false;
    if (source === 'tuner') return !!stream.tuner;
    return !stream.tuner && ['station', 'service'].includes(stream.now.kind) && stream.state !== 'stopped';
  });
}

/** Some tuners count their presets in each band. Then the ID ends with the band. */
export function sameBand(preset: TunerPreset, band: string): boolean {
  return preset.id.split(':').length < 4 || preset.band === band;
}
