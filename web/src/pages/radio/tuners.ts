import type { Receiver } from '$lib/api/types';

const tuner = 'tuner';

/** The receivers with a tuner that people can hear in one of these zones, or in any. */
export function tunersOf(receivers: Receiver[], zoneIds: string[] = []): Receiver[] {
  return receivers.filter((receiver) =>
    receiver.zones.some(
      (zone) =>
        (zoneIds.length ? zoneIds.includes(zone.id) : zone.music) &&
        zone.inputs.some((input) => input.id === tuner),
    ),
  );
}
