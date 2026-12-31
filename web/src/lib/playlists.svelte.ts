// Puts songs into playlists. Every menu with "Add to playlist" only calls add, and the dialog that App
// shows asks for the rest.
import { cut, isolated } from './bidi';
import type { Playable } from './actions.svelte';
import { api, call } from './api/client';
import type { Playlist, PlayItem, Stream } from './api/types';
import { router } from './router.svelte';
import { toasts } from './toasts.svelte';

/** What the dialog asks about. */
export interface Asking {
  songs: { items?: PlayItem[]; streamId?: string };
  /** The playlists to choose from, the latest one first. If there are none, it asks for a name. */
  among: Playlist[];
  /** What a new playlist could be called. */
  name: string;
}

export class Playlists {
  asking = $state.raw<Asking | null>(null);
  #round = 0;

  /** Asks for a playlist to put something into, which can be a new one. */
  add({ title, ...item }: Playable): Promise<void> {
    // A single song is hardly the name of a playlist.
    return this.#ask({ items: [item] }, item.kind === 'track' ? '' : title, (playlist) =>
      item.kind !== 'playlist' || item.id !== playlist.id,
    );
  }

  /** Makes a playlist of a queue, played songs included. */
  saveQueue(stream: Stream): Promise<void> {
    return this.#ask({ streamId: stream.id }, stream.queue?.from ?? '', () => false);
  }

  /** Makes an empty playlist and opens it. */
  create(): Promise<void> {
    return this.#ask({}, '', () => false);
  }

  async #ask(songs: Asking['songs'], name: string, offer: (playlist: Playlist) => boolean) {
    const round = ++this.#round;
    try {
      const { items } = await call(api.GET('/api/v1/playlists'));
      if (round !== this.#round) return;
      const among = items.filter((playlist) => !playlist.automatic && offer(playlist)).sort(newest);
      // Two playlists with the same name would be hard to tell apart.
      const taken = items.some((playlist) => playlist.name === name);
      this.asking = { songs, among, name: taken ? '' : cut(name, maxName) };
    } catch (error) {
      toasts.error(error);
    }
  }

  /** Puts the songs into a playlist. */
  async choose({ id, name }: Playlist): Promise<void> {
    const asking = this.asking;
    if (!asking) return;
    try {
      const params = { path: { id } };
      const added = call(api.POST('/api/v1/playlists/{id}/tracks', { params, body: asking.songs }));
      // The second tap of a double tap must not reach a song behind the dialog.
      await Promise.all([added, new Promise((done) => setTimeout(done, settleMs))]);
      toasts.show(`Added to ${isolated(name)}`);
    } catch (error) {
      toasts.error(error);
    }
    if (this.asking === asking) this.close();
  }

  /** Puts the songs into a new playlist. Throws if that fails, so that the dialog can show why. */
  async save(name: string): Promise<void> {
    const asking = this.asking;
    if (!asking) return;
    const { songs } = asking;
    const { id } = await call(api.POST('/api/v1/playlists', { body: { name, ...songs } }));
    const here = this.asking === asking; // Or someone canceled meanwhile, and can be anywhere.
    if (here) this.close();
    if (songs.items) toasts.show(`Added to ${isolated(name)}`);
    else if (songs.streamId) toasts.show('Playlist saved');
    else if (here) router.go(`/playlists/${id}`);
  }

  close(): void {
    this.#round++;
    this.asking = null;
  }
}

/** As long as the server allows. */
export const maxName = 100;
const settleMs = 300;

/** The one that changed last comes first, because people often add several songs to the same one. */
export function newest(a: Playlist, b: Playlist): number {
  return Date.parse(b.updatedAt ?? '') - Date.parse(a.updatedAt ?? '');
}

export const playlists = new Playlists();
