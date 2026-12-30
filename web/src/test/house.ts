import type { Receiver, State, Stream, Zone } from '../lib/api/types';

/** A zone with the short ID "receiver.key", such as "a.main". */
export function zone(id: string, name: string, more: Partial<Zone> = {}): Zone {
  const [receiverId = '', key = ''] = id.split('.');
  return {
    id,
    receiverId,
    key,
    name,
    music: true,
    followsMain: false,
    power: true,
    volume: 30,
    maxVolume: 100,
    announceVolume: 30,
    doNotDisturb: false,
    muted: false,
    soundVersion: 0,
    input: 'server',
    inputs: [],
    features: ['power', 'volume', 'mute'],
    ...more,
  };
}

export function receiver(id: string, name: string, zones: Zone[], online = true): Receiver {
  return { id, name, model: name, host: '', firmware: '', icon: 'Receiver', online, zones };
}

export function stream(id: string, zoneIds: string[], more: Partial<Stream> = {}): Stream {
  return {
    id,
    zoneIds,
    owned: true,
    state: 'playing',
    now: { kind: 'track', title: 'Harbour Lights', artist: 'The Long Pier', duration: 200 },
    position: 0,
    positionAt: new Date().toISOString(),
    canSeek: true,
    canSkip: true,
    canPause: true,
    ...more,
  };
}

/** The household of the mockup, plus a zone that can't play music. */
export function household(more: Partial<State> = {}): State {
  return {
    receivers: [
      receiver('a', 'RX-A6A', [
        zone('a.main', 'Living room', { streamId: 's1', volume: 46 }),
        zone('a.zone2', 'Kitchen', { streamId: 's1', volume: 32 }),
        zone('a.zone3', 'Patio'),
        zone('a.zone4', 'Projector', { music: false }),
      ]),
      receiver('b', 'RX-S602', [
        zone('b.main', 'Den'),
        zone('b.zone2', 'Office', { power: false }),
      ]),
    ],
    groups: [{ id: 'g', name: 'Cooking', icon: 'Kitchen', zoneIds: ['a.main', 'a.zone2'] }],
    streams: [stream('s1', ['a.main', 'a.zone2'])],
    resumable: [],
    notices: [],
    ...more,
  };
}
