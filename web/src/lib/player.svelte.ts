import type { Resumable, Stream, Zone } from './api/types';
import { house, isPlaying, type House } from './house.svelte';
import { selection, type Selection } from './selection.svelte';

/** What the selected zones play. */
export class Player {
  #house: House;
  #selection: Selection;

  zones: Zone[] = $derived.by(() =>
    this.#selection.ids.flatMap((id) => this.#house.zone(id) ?? []),
  );
  /** Everything that at least one selected zone hears. */
  streams: Stream[] = $derived.by(() =>
    this.#house.streams.filter(
      (stream) =>
        stream.now.kind !== 'none' && stream.zoneIds.some((id) => this.#selection.has(id)),
    ),
  );
  /** The music, if the selected zones that hear something hear the same. */
  stream: Stream | null = $derived(this.streams.length === 1 ? (this.streams[0] ?? null) : null);
  playing: boolean = $derived(this.streams.some(isPlaying));
  /** Selected zones that don't hear the music, but could. */
  silent: string[] = $derived.by(() =>
    this.stream && this.stream.now.kind !== 'announcement'
      ? this.#selection.musicIds.filter(
          (id) => !this.stream?.zoneIds.includes(id) && this.#house.online(id),
        )
      : [],
  );
  /** Whether the music can go on in other zones. Yamusi can only move its own. */
  movable: boolean = $derived.by(() => {
    const { stream } = this;
    if (!stream?.owned || stream.now.kind === 'announcement') return false;
    return this.#house.zones.some(
      ({ id, music }) => music && this.#house.online(id) && !stream.zoneIds.includes(id),
    );
  });
  /** The latest music that gave way to something else in one of the selected zones. */
  resumable: Resumable | null = $derived.by(() => {
    const mine = this.#house.resumable.filter((item) =>
      item.zoneIds.some((id) => this.#selection.has(id)),
    );
    return mine.reduce<Resumable | null>(
      (latest, item) => (!latest || Date.parse(item.at) > Date.parse(latest.at) ? item : latest),
      null,
    );
  });

  #audible = $derived.by(() =>
    this.zones.filter((zone) => zone.power && this.#house.online(zone.id)),
  );
  /** The volume of the loudest zone, which stands for all. Null if there is none to change. */
  volume: number | null = $derived.by(() => {
    const volumes = this.#audible
      .filter((zone) => zone.features.includes('volume'))
      .map((zone) => zone.volume);
    return volumes.length ? Math.max(...volumes) : null;
  });
  /** Selected zones that can be muted now. */
  mutable: string[] = $derived(
    this.#audible.filter((zone) => zone.features.includes('mute')).map((zone) => zone.id),
  );
  muted: boolean = $derived.by(
    () => this.mutable.length > 0 && this.mutable.every((id) => this.#house.zone(id)?.muted),
  );
  /** Whether a selected zone is on. */
  on: boolean = $derived(this.#audible.length > 0);
  /** The first sleep timer of the selected zones. */
  #sleep = $derived.by(() =>
    this.zones
      .flatMap(({ sleepAt, sleepAfterSong = false }) =>
        sleepAt ? { at: Date.parse(sleepAt), afterSong: sleepAfterSong } : [],
      )
      .reduce<{ at: number; afterSong: boolean } | null>(
        (first, timer) => (!first || timer.at < first.at ? timer : first),
        null,
      ),
  );
  /** When it ends. */
  sleepAt: number | null = $derived(this.#sleep?.at ?? null);
  /** Whether the song that plays then goes on to its end. */
  sleepAfterSong: boolean = $derived(this.#sleep?.afterSong ?? false);

  constructor(home: House, chosen: Selection) {
    this.#house = home;
    this.#selection = chosen;
  }
}

export const player = new Player(house, selection);
