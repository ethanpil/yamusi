import type { IconName, NowPlaying, Receiver, State, Stream, Zone } from './api/types';
import { isolated } from './bidi';
import { clock } from './clock.svelte';
import { live } from './live.svelte';

/** A row of the zone list that stands for several zones. */
export interface Entry {
  kind: 'everywhere' | 'group' | 'receiver';
  id: string;
  name: string;
  icon: IconName | 'Home';
  /** Only zones that exist and can play music, in the order of the list. */
  zoneIds: string[];
}

const nothing: State = { receivers: [], groups: [], streams: [], resumable: [], notices: [] };

/** What the server says about receivers, groups, and music. Nothing here is ever a guess. */
export class House {
  #state = $state.raw<State>(nothing);
  /** False until the first state arrives. */
  loaded = $state(false);
  /** Whether the state is from now. False before the first one, and while there is no connection. */
  fresh = $state(false);

  receivers = $derived(this.#state.receivers);
  groups = $derived(this.#state.groups);
  streams = $derived(this.#state.streams);
  resumable = $derived(this.#state.resumable);
  notices = $derived(this.#state.notices);
  /** Only there while receivers are tested. */
  test = $derived(this.#state.test);

  /** Every zone, in the order of the list. */
  zones: Zone[] = $derived(this.receivers.flatMap((receiver) => receiver.zones));
  #zones = $derived(new Map(this.zones.map((zone) => [zone.id, zone])));
  #receivers = $derived(new Map(this.receivers.map((receiver) => [receiver.id, receiver])));
  #streams = $derived(new Map(this.streams.map((stream) => [stream.id, stream])));
  #shared = $derived(repeated(this.zones.map((zone) => zone.name)));

  everywhere: Entry = $derived({
    kind: 'everywhere',
    id: 'everywhere',
    name: 'Everywhere',
    icon: 'Home',
    zoneIds: this.zones.filter((zone) => zone.music).map((zone) => zone.id),
  });

  /** Saved groups that have a zone at the moment. */
  groupEntries: Entry[] = $derived(
    this.groups
      .map((group) => ({
        kind: 'group' as const,
        id: group.id,
        name: group.name,
        icon: group.icon as IconName,
        zoneIds: this.music(group.zoneIds),
      }))
      .filter((entry) => entry.zoneIds.length),
  );

  /** One entry for each receiver, also for one without zones. */
  receiverEntries: Entry[] = $derived(
    this.receivers.map((receiver) => ({
      kind: 'receiver' as const,
      id: receiver.id,
      name: receiver.name,
      icon: receiver.icon as IconName,
      zoneIds: receiver.zones.filter((zone) => zone.music).map((zone) => zone.id),
    })),
  );

  update(state: State): void {
    this.#state = state;
    this.loaded = true;
    this.fresh = true;
  }

  zone(id: string): Zone | undefined {
    return this.#zones.get(id);
  }

  receiver(id: string): Receiver | undefined {
    return this.#receivers.get(id);
  }

  stream(id: string | undefined): Stream | undefined {
    return id === undefined ? undefined : this.#streams.get(id);
  }

  /** Whether the zone's receiver answers. */
  online(zoneId: string): boolean {
    const zone = this.zone(zoneId);
    return !!zone && !!this.receiver(zone.receiverId)?.online;
  }

  /** The IDs that exist, once each, in the order of the list. */
  sort(zoneIds: Iterable<string>): string[] {
    const wanted = new Set(zoneIds);
    return this.zones.filter((zone) => wanted.has(zone.id)).map((zone) => zone.id);
  }

  /** The same, without zones that can't play music. */
  music(zoneIds: Iterable<string>): string[] {
    return this.sort(zoneIds).filter((id) => this.zone(id)?.music);
  }

  /** The zone's name, with its receiver if another zone has the same name. */
  name(zoneId: string): string {
    const zone = this.zone(zoneId);
    if (!zone) return '';
    if (!this.#shared.has(zone.name)) return zone.name;
    return `${isolated(zone.name)} (${isolated(this.receiver(zone.receiverId)?.name ?? '')})`;
  }

  /** Such as "Kitchen + Patio". */
  names(zoneIds: Iterable<string>): string {
    const names = this.sort(zoneIds).map((id) => this.name(id));
    return names.length > 1 ? names.map(isolated).join(' + ') : (names[0] ?? '');
  }

  /** What to call a selection: Everywhere, a group, a whole receiver, or its zones. */
  title(zoneIds: string[]): string {
    const ids = this.sort(zoneIds);
    const group = this.groupEntries.find((entry) => sameZones(entry.zoneIds, ids));
    if (ids.length < 2) return group?.name ?? this.names(ids);
    if (sameZones(this.everywhere.zoneIds, ids)) return this.everywhere.name;
    if (group) return group.name;
    const receiver = this.receiverEntries.find((entry) => sameZones(entry.zoneIds, ids));
    return receiver ? `All of ${isolated(receiver.name)}` : this.names(ids);
  }

  /**
   * What a zone plays, and with whom, in pieces: ["", "Paper Moons", ", with ", "Kitchen"]. Every second one is a
   * name, which must be an element of its own. Otherwise, a name in Hebrew loses its start if there is no room.
   */
  says(zone: Zone): string[] {
    if (!this.online(zone.id)) return ['Offline'];
    if (!zone.power) return ['Off'];
    const stream = this.stream(zone.streamId);
    if (!stream || stream.now.kind === 'none') return ['Not playing'];
    const others = this.names(stream.zoneIds.filter((id) => id !== zone.id));
    const what = [isPlaying(stream) ? '' : 'Paused: ', titleOf(stream.now)];
    return others ? [...what, ', with ', others] : what;
  }

  /** How far the music is, in seconds. In a component, it moves on while the music plays. */
  position(stream: Stream): number {
    let at = stream.position;
    if (stream.state === 'playing') at += (clock.now - Date.parse(stream.positionAt)) / 1000;
    return Math.min(Math.max(at, 0), stream.now.duration ?? Infinity);
  }
}

/** Whether music plays, or is about to. */
export function isPlaying(stream: Stream): boolean {
  return stream.state === 'playing' || stream.state === 'loading';
}

export function titleOf(now: NowPlaying): string {
  return now.title || now.artist || now.input || 'Music';
}

/** The second line, such as the artist. Empty if there is nothing to add. */
export function detailOf(now: NowPlaying): string {
  const detail = now.artist || now.album || '';
  return detail === titleOf(now) ? '' : detail;
}

/** Whether both hold the same zones. Neither may name a zone twice. */
export function sameZones(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((id) => b.includes(id));
}

function repeated(names: string[]): Set<string> {
  return new Set(names.filter((name, i) => names.indexOf(name) !== i));
}

export const house = new House();
live.on<State>('state', (state) => house.update(state));
live.onLost(() => (house.fresh = false));
