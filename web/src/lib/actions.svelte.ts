// Everything that people can do with zones and music. Each action asks what it must ask, shows
// what went wrong, and offers Undo, so pages only call it:
//
//   actions.play({ kind: 'album', id: album.id, title: album.title });
//
// None of them throws. They return whether it was done.
import { isolated } from './bidi';
import { SvelteMap } from 'svelte/reactivity';
import { api, call, withConflicts, type Conflict } from './api/client';
import type {
  Announcement,
  Input,
  Outcome,
  PlayItem,
  PlayMode,
  QueueItem,
  Resumable,
  Scene,
  Schedule,
  Stream,
  Track,
} from './api/types';
import { chooser } from './chooser.svelte';
import { house, sameZones, titleOf } from './house.svelte';
import { latest } from './latest';
import { live } from './live.svelte';
import { player } from './player.svelte';
import { tuning } from './player/tuner';
import { questions } from './questions.svelte';
import { selection } from './selection.svelte';
import { toasts, type ToastOptions } from './toasts.svelte';

/** The server can undo for a little longer. */
const undoMs = 30_000;

/** Something to play, with the name that questions and messages use. */
export interface Playable extends PlayItem {
  title: string;
  /** The receiver that has it, such as for a preset. If no zone is selected, only its zones are offered. */
  receiverId?: string;
}

/** What a song belongs to on the page where someone taps it. The rest of it plays afterward. */
export type Context = Pick<PlayItem, 'kind' | 'id'>;

type Command = 'pause' | 'resume' | 'next' | 'previous' | 'seek' | 'jump' | 'shuffle' | 'repeat';

export type TunerStep = 'up' | 'down' | 'search_up' | 'search_down' | 'stop';

interface Told {
  /** What happened, such as "Kitchen stopped". Empty to say nothing. */
  text: string;
  /** What Undo selects again. */
  before?: string[];
  /** The stream whose songs Undo puts back, if nothing else changed. */
  queue?: string;
  /** A button for what can't be undone. */
  action?: ToastOptions['action'];
}

interface AnnounceOptions {
  /** In percent, for all zones. Without it, each zone uses its announcement volume. */
  volume?: number;
  /** Where to play it. Without zones, those that are selected. */
  zoneIds?: string[];
  /** A button in the message that it plays. */
  action?: ToastOptions['action'];
}

class Actions {
  /** What is about to play and where. Waking and linking receivers can take seconds. */
  starting = $state.raw<{ title: string; zoneIds: string[] } | null>(null);

  /** The message with Undo. queue is the stream whose songs it would put back. */
  #undo: { toast: number; queue?: string } | null = null;
  /** The answers to questions about queue changes, by stream. The server says when to ask again. */
  #agreed = new Map<string, string>();
  /** The hearts that people tapped. Each counts for the songs that loaded before the news after it. */
  #hearts = new SvelteMap<string, { on: boolean; until: number }>();
  /** How often the server said that favorites changed. */
  #news = 0;
  /** The news that each song on the screen had when it loaded. */
  #loaded = new WeakMap<Track, number>();
  #volume = latest();
  /** The message with the latest button other than Undo. The next one replaces it. */
  #offered = 0;
  /** The announcements that are about to play. */
  #announcing = new Set<string>();

  constructor() {
    live.onChanged(['favorites'], () => this.#news++);
  }

  /**
   * Plays something in the selected zones, or asks where if none is selected. "next" and "end" add
   * songs to the queue there.
   */
  async play({ title, receiverId, ...item }: Playable, mode: PlayMode = 'replace'): Promise<boolean> {
    const before = selection.ids;
    const among = receiverId ? reach(receiverId) : null;
    const zoneIds = selection.musicIds.length ? selection.musicIds : await chooser.ask(title, among);
    if (!zoneIds?.length) return false;
    selection.set(zoneIds);
    const starting = { title, zoneIds };
    // Adding to a queue where nothing plays starts it.
    if (mode === 'replace' || !player.streams.length) this.starting = starting;
    const added = mode === 'next' ? `${isolated(title)} plays next` : 'Added to queue';
    try {
      return await this.#act(
        (ids, resolve) =>
          item.kind === 'tuner'
            ? tuneTo(item.id, ids, resolve)
            : call(api.POST('/api/v1/play', { body: { zoneIds: ids, item, mode, resolve } })),
        zoneIds,
        (ids, outcome) => ({
          text: outcome.added ? added : isPlaying(title, ids),
          before,
          queue: outcome.added ? outcome.streamId : undefined,
        }),
      );
    } finally {
      if (this.starting === starting) this.starting = null;
    }
  }

  /** Plays a song and then the rest of what it belongs to: its album, unless you say otherwise. */
  playSong(track: Track, context?: Context): Promise<boolean> {
    const from = context ?? (track.albumId ? { kind: 'album' as const, id: track.albumId } : null);
    return from
      ? this.play({ ...from, startTrackId: track.id, title: track.title })
      : this.play({ kind: 'track', id: track.id, title: track.title });
  }

  /** Puts a song after the current one, or at the end of the queue. */
  queueSong(track: Track, mode: 'next' | 'end'): Promise<boolean> {
    return this.play({ kind: 'track', id: track.id, title: track.title }, mode);
  }

  /**
   * Interrupts the zones with an announcement, or asks where to play it if none is selected. The music
   * goes on afterward.
   */
  async announce(
    { id, name }: Pick<Announcement, 'id' | 'name'>,
    { volume, zoneIds = [], action }: AnnounceOptions = {},
  ): Promise<boolean> {
    // The second tap of a double tap would play it twice.
    if (this.#announcing.has(id)) return false;
    this.#announcing.add(id);
    const title = name || 'Announcement';
    let starting: typeof this.starting = null;
    try {
      const known = zoneIds.length ? zoneIds : selection.musicIds;
      const chosen = known.length ? known : await chooser.ask(name || 'your announcement');
      if (!chosen?.length) return false;
      if (!known.length) selection.set(chosen);
      this.starting = starting = { title, zoneIds: chosen };
      const skipped: string[] = [];
      const done = await this.#act(
        async (ids, resolve) => {
          const params = { path: { id } };
          const body = { zoneIds: ids, volume, resolve };
          const outcome = await call(api.POST('/api/v1/announcements/{id}/play', { params, body }));
          skipped.push(...outcome.skipped);
          return outcome;
        },
        chosen,
        (ids, outcome) => ({
          text:
            'queued' in outcome && outcome.queued
              ? `${isolated(title)} waits for another one`
              : isPlaying(title, ids.filter((zone) => !skipped.includes(zone))),
          action,
        }),
      );
      if (skipped.length) toasts.show(`${isolated(house.names(skipped))} skipped: do not disturb`);
      return done;
    } finally {
      this.#announcing.delete(id);
      if (this.starting === starting) this.starting = null;
    }
  }

  /** Plays a stream in more zones. */
  join(stream: Stream, zoneIds: string[]): Promise<boolean> {
    const heard = selection.ids.filter((id) => stream.zoneIds.includes(id));
    return this.#act(
      (ids, resolve) =>
        call(
          api.POST('/api/v1/streams/{id}/zones', {
            params: { path: { id: stream.id } },
            body: { zoneIds: ids, resolve },
          }),
        ),
      zoneIds,
      (ids) => ({ text: isPlaying(titleOf(stream.now), [...heard, ...ids]) }),
      (ids) => [...heard, ...ids],
    );
  }

  /** Ends the music in zones, by default the selected ones. */
  stop(zoneIds = selection.ids): Promise<boolean> {
    return this.#act(
      (ids, resolve) => call(api.POST('/api/v1/zones/stop', { body: { zoneIds: ids, resolve } })),
      zoneIds,
      (ids) => ({ text: `${isolated(house.title(ids))} stopped` }),
      null,
    );
  }

  /** Pauses if something plays in the selected zones, else resumes. */
  toggle(): Promise<boolean> {
    return this.control(player.playing ? 'pause' : 'resume');
  }

  next = (): Promise<boolean> => this.control('next');
  previous = (): Promise<boolean> => this.control('previous');

  seek(position: number): Promise<boolean> {
    return this.control('seek', { position });
  }

  /** Plays another entry of the queue. */
  jump(entry: QueueItem): Promise<boolean> {
    return this.control('jump', { entryId: entry.id });
  }

  async control(
    command: Command,
    extra: { position?: number; entryId?: string } = {},
  ): Promise<boolean> {
    if (!selection.ids.length) return false;
    return this.#act(
      (ids, resolve) =>
        call(api.POST('/api/v1/control', { body: { zoneIds: ids, command, ...extra, resolve } })),
      selection.ids,
      null,
      null,
    );
  }

  /**
   * Moves the tuner that plays in the selected zones to another frequency. For a certain station, play
   * an item of the kind tuner.
   */
  async tune(stream: Stream, step: TunerStep): Promise<boolean> {
    // The stream of what a receiver plays by itself is named after the receiver.
    const params = { path: { id: stream.id.split('.')[0] ?? '' } };
    return this.#edit(stream, (body) =>
      call(api.POST('/api/v1/receivers/{id}/tuner/tune', { params, body: { ...body, step } })),
    );
  }

  /** Asks where to move music, and lets it go on there. The selected zones that aren't chosen stop. */
  async move(stream: Stream): Promise<boolean> {
    const before = selection.ids;
    const title = titleOf(stream.now);
    const toZoneIds = await chooser.ask(title, null, 'move');
    if (!toZoneIds?.length || sameZones(toZoneIds, stream.zoneIds)) return false;
    const params = { path: { id: stream.id } };
    const zoneIds = before.filter((id) => stream.zoneIds.includes(id));
    selection.set(toZoneIds);
    const starting = { title, zoneIds: toZoneIds };
    this.starting = starting;
    const moved = await this.#act(
      (_, resolve) =>
        call(api.POST('/api/v1/streams/{id}/move', { params, body: { zoneIds, toZoneIds, resolve } })),
      toZoneIds,
      (ids) => ({ text: `${isolated(title)} moved to ${isolated(house.title(ids))}`, before }),
    );
    if (this.starting === starting) this.starting = null;
    // It still plays where it was.
    if (!moved && selection.is(toZoneIds)) selection.set(before);
    return moved;
  }

  /** Goes on with music that gave way to something else, in the zones it had. */
  resume(item: Resumable): Promise<boolean> {
    return this.#act(
      (ids, resolve) =>
        call(
          api.POST('/api/v1/resumable/{id}/resume', {
            params: { path: { id: item.id } },
            body: { zoneIds: ids, resolve },
          }),
        ),
      house.sort(item.zoneIds),
      (ids) => ({ text: isPlaying(titleOf(item.now), ids) }),
      null,
    );
  }

  /** Does what a scene says, in its own zones. The selection stays. */
  runScene({ id, name, zones }: Pick<Scene, 'id' | 'name' | 'zones'>): Promise<boolean> {
    const params = { path: { id } };
    return this.#act(
      (_, resolve) => call(api.POST('/api/v1/scenes/{id}/run', { params, body: { resolve } })),
      house.sort(zones.map((zone) => zone.zoneId)),
      () => ({ text: `${isolated(name)} started` }),
      null,
    );
  }

  /** Starts a schedule before its time, in its own zones. The selection stays. */
  runSchedule({ id, name }: Pick<Schedule, 'id' | 'name'>): Promise<boolean> {
    const params = { path: { id } };
    return this.#act(
      (_, resolve) => call(api.POST('/api/v1/schedules/{id}/run', { params, body: { resolve } })),
      [],
      (_, { failed, streamId }) => ({ text: failed.length && !streamId ? '' : `${isolated(name)} started` }),
      null,
    );
  }

  dismissResumable(id: string): Promise<boolean> {
    return this.#send(() =>
      call(api.DELETE('/api/v1/resumable/{id}', { params: { path: { id } } })),
    );
  }

  dismissNotice(id: string): Promise<boolean> {
    return this.#send(() => call(api.DELETE('/api/v1/notices/{id}', { params: { path: { id } } })));
  }

  power(on: boolean, zoneIds = selection.ids): Promise<boolean> {
    return this.#act(
      (ids, resolve) =>
        call(api.PUT('/api/v1/zones/power', { body: { zoneIds: ids, on, resolve } })),
      zoneIds,
      (ids) => ({ text: on ? '' : `${isolated(house.title(ids))} turned off` }),
      null,
    );
  }

  allOff(): Promise<boolean> {
    return this.#act(
      () => call(api.POST('/api/v1/zones/all-off')),
      [],
      () => ({ text: 'Everything turned off' }),
      null,
    );
  }

  /**
   * Plays an input of a receiver in the selected zones. If none is selected, it asks which zones of
   * that receiver, because another one has its own input with the same ID.
   */
  async input(input: Input, receiverId: string): Promise<boolean> {
    const before = selection.ids;
    const zoneIds = before.length ? before : await chooser.ask(input.name, reach(receiverId));
    if (!zoneIds?.length) return false;
    selection.set(zoneIds);
    return this.#act(
      (ids, resolve) =>
        call(
          api.PUT('/api/v1/zones/input', {
            body: { zoneIds: ids, input: input.id, receiverId, resolve },
          }),
        ),
      zoneIds,
      (ids) => ({ text: isPlaying(input.name, ids), before }),
    );
  }

  /** Call it for every step of a slider. For several zones, it keeps the balance between them. */
  volume(zoneIds: string[], volume: number): void {
    this.#volume(zoneIds.join(), () =>
      this.#send(() => call(api.PUT('/api/v1/zones/volume', { body: { zoneIds, volume } }))),
    );
  }

  mute(muted: boolean, zoneIds: string[]): Promise<boolean> {
    return this.#send(() => call(api.PUT('/api/v1/zones/mute', { body: { zoneIds, muted } })));
  }

  /**
   * Turns the selected zones off after a while. 0 ends the timer. With finishSong, the song that plays then goes on to
   * its end, and 0 means the one that plays now.
   */
  sleep(minutes: number, finishSong = false, zoneIds = selection.ids): Promise<boolean> {
    const body = { zoneIds, minutes, finishSong };
    return this.#send(() => call(api.PUT('/api/v1/zones/sleep', { body })));
  }

  /** Sets shuffle or repeat. */
  async order(stream: Stream, order: { shuffle?: boolean; repeat?: 'off' | 'all' | 'one' }) {
    const done = await this.#edit(stream, (body, path) =>
      call(api.PATCH('/api/v1/streams/{id}/queue', { params: { path }, body: { ...body, ...order } })),
    );
    if (done && order.shuffle !== undefined) this.#withdraw(stream);
    return done;
  }

  /** Moves a queue entry before another one, or to the end. It shows, so there is no message. */
  async moveInQueue(stream: Stream, entryId: string, before?: string): Promise<boolean> {
    const done = await this.#edit(stream, (body, path) =>
      call(
        api.POST('/api/v1/streams/{id}/queue/move', {
          params: { path },
          body: { ...body, entryId, before },
        }),
      ),
    );
    if (done) this.#withdraw(stream);
    return done;
  }

  removeFromQueue(stream: Stream, entryIds: string[]): Promise<boolean> {
    return this.#edit(stream, (body, path) =>
      call(
        api.POST('/api/v1/streams/{id}/queue/remove', {
          params: { path },
          body: { ...body, entryIds },
        }),
      ),
      'Removed from queue',
    );
  }

  /** Removes everything but the current song. */
  clearQueue(stream: Stream): Promise<boolean> {
    return this.#edit(stream, (body, path) =>
      call(api.POST('/api/v1/streams/{id}/queue/clear', { params: { path }, body })),
      'Queue cleared',
    );
  }

  /** Whether a song is a favorite, also right after a tap while the page still has the old list. */
  isFavorite(track: Track): boolean {
    const loaded = this.#loaded.get(track) ?? this.#news;
    this.#loaded.set(track, loaded);
    const heart = this.#hearts.get(track.id);
    return heart && loaded <= heart.until ? heart.on : track.favorite;
  }

  async favorite(track: Track, on: boolean): Promise<boolean> {
    const heart = { on, until: Infinity };
    this.#hearts.set(track.id, heart);
    const params = { path: { id: track.id } };
    const path = '/api/v1/library/tracks/{id}/favorite';
    const done = await this.#send(() =>
      call(on ? api.PUT(path, { params }) : api.DELETE(path, { params })),
    );
    heart.until = this.#news;
    if (!done && this.#hearts.get(track.id) === heart) this.#hearts.delete(track.id);
    return done;
  }

  /** Takes back the offer to undo an earlier change of a queue. After a later one, the server would refuse. */
  #withdraw(stream: Stream): void {
    if (this.#undo?.queue !== stream.id) return;
    toasts.dismiss(this.#undo.toast);
    this.#undo = null;
  }

  /**
   * Sends a change of the queue or the tuner for the selected zones that hear it. With a text, it says that it's done,
   * and offers Undo.
   */
  async #edit(
    stream: Stream,
    send: (body: { zoneIds: string[]; resolve?: string }, path: { id: string }) => Promise<Outcome | void>,
    text = '',
  ): Promise<boolean> {
    const zoneIds = selection.ids.filter((id) => stream.zoneIds.includes(id));
    if (!zoneIds.length) return false;
    const { id } = stream;
    return this.#send(async () => {
      const result = await withConflicts((resolve) => {
        if (resolve) this.#agreed.set(id, resolve);
        return send({ zoneIds, resolve: this.#agreed.get(id) }, { id });
      }, questions.ask);
      if (result.done && text) this.#tell({ text, queue: id }, result.value?.undoId);
      return result.done;
    });
  }

  /** Sends something that changes what zones hear, then tells how it went. */
  async #act(
    send: (zoneIds: string[], resolve?: string) => Promise<Outcome>,
    zoneIds: string[],
    tell: ((zoneIds: string[], outcome: Outcome) => Told) | null,
    /** The selection afterward. If a question adds or leaves out zones, it follows. */
    select: ((zoneIds: string[]) => string[]) | null = (ids) => ids,
  ): Promise<boolean> {
    let zones = zoneIds;
    const ask = async (conflict: Conflict) => {
      const choice = await questions.ask(conflict);
      zones = conflict.options.find((option) => option.id === choice)?.zoneIds ?? zones;
      return choice;
    };
    const selected = selection.ids;
    return this.#send(async () => {
      const result = await withConflicts((resolve) => send(zoneIds, resolve), ask);
      if (!result.done || result.value.superseded) return false;
      const outcome = result.value;
      const failed = new Set(outcome.failed.map((zone) => zone.zoneId));
      const done = house.sort(zones).filter((id) => !failed.has(id));
      // Unless the person has gone on to other zones meanwhile.
      if (select && selection.is(selected)) selection.set(select(house.sort(zones)));
      if (outcome.failed.length) {
        toasts.error(outcome.failed.map((zone) => zone.text).join(' '));
      }
      if (outcome.late.length) toasts.show(`Still connecting: ${isolated(house.names(outcome.late))}`);
      const told = tell?.(done, outcome);
      if (told?.text && (done.length || !zoneIds.length)) this.#tell(told, outcome.undoId);
      return true;
    });
  }

  #tell({ text, before, queue, action }: Told, undoId?: string): void {
    // The server undoes one thing after another only as long as nobody changed the zones since.
    if (this.#undo) toasts.dismiss(this.#undo.toast);
    this.#undo = null;
    if (action) {
      if (this.#offered) toasts.dismiss(this.#offered);
      this.#offered = toasts.show(text, { action, ms: undoMs });
      return;
    }
    if (!undoId) {
      toasts.show(text);
      return;
    }
    const after = selection.ids;
    const run = () => {
      void this.#act(
        () => call(api.POST('/api/v1/undo/{id}', { params: { path: { id: undoId } } })),
        [],
        null,
        null,
      ).then((done) => {
        if (done && before && selection.is(after)) selection.set(before);
      });
    };
    this.#undo = { toast: toasts.show(text, { action: { label: 'Undo', run }, ms: undoMs }), queue };
  }

  /** Runs a request and shows why it failed. A request that returns false wasn't done. */
  async #send(request: () => Promise<unknown>): Promise<boolean> {
    try {
      return (await request()) !== false;
    } catch (error) {
      toasts.error(error);
      return false;
    }
  }
}

/** The zones that can play inputs of a receiver. Those without an input of their own follow Main. */
function reach(receiverId: string): string[] {
  const zones = house.receiver(receiverId)?.zones ?? [];
  return zones.filter((zone) => zone.music).map((zone) => zone.id);
}

/** Zones that hear the tuner already keep hearing it together, also those that only follow its receiver. */
function tuneTo(item: string, zoneIds: string[], resolve?: string): Promise<Outcome> {
  const { receiverId, ...to } = tuning(item);
  const params = { path: { id: receiverId } };
  return call(
    api.POST('/api/v1/receivers/{id}/tuner/tune', { params, body: { zoneIds, ...to, resolve } }),
  );
}

function isPlaying(title: string, zoneIds: string[]): string {
  return `${isolated(title)} is playing in ${isolated(house.title(zoneIds))}`;
}

export const actions = new Actions();
