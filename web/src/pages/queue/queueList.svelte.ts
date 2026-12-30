import { api, call } from '$lib/api/client';
import type { Stream } from '$lib/api/types';
import { MovableList } from '$lib/sorting/movable.svelte';

/** The songs of a stream. The live state tells when its version changes. */
export class QueueList extends MovableList {
  #loaded = 0;

  constructor(readonly streamId: string) {
    super(async (query) => {
      const params = { path: { id: streamId }, query };
      const page = await call(api.GET('/api/v1/streams/{id}/queue', { params }));
      return { ...page, version: page.info.version };
    });
  }

  /** Where the current song is, also while a move is on its way. */
  current(queue: { index: number; version: number }): number {
    return this.after(queue.index, queue.version);
  }

  /** Loads the queue again if this version is new. */
  follow(version: number): void {
    if (this.#loaded && this.#loaded !== version) this.reload();
    this.#loaded = version;
  }
}

let kept: QueueList | null = null;

/** The list of a stream. The last one is kept, so that Back shows it at once. */
export function queueOf(stream: Stream): QueueList {
  if (kept?.streamId === stream.id) return kept;
  kept = new QueueList(stream.id);
  return kept;
}
