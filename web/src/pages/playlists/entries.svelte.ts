import { api, call } from '$lib/api/client';
import { MovableList } from '$lib/sorting/movable.svelte';
import type { Shift } from '$lib/sorting/order';

/** The songs of a playlist. */
export class EntryList extends MovableList {
  #sending = 0;

  constructor(readonly playlistId: string) {
    super((query) => {
      const params = { path: { id: playlistId }, query };
      return call(api.GET('/api/v1/playlists/{id}/tracks', { params }));
    });
  }

  /**
   * Waits for moves that are on their way. The server tells that a playlist changed, but not whether by
   * our own move, so a page that loads meanwhile could have the move already or not.
   */
  override reload(): void {
    if (!this.#sending) super.reload();
  }

  override async move(shift: Shift, version: number, send: () => Promise<boolean>): Promise<void> {
    this.#sending++;
    await super.move(shift, version, send);
    this.#sending--;
    this.reload();
  }
}

let kept: EntryList | null = null;

/** The list of a playlist. The last one is kept, so that Back shows it at once. */
export function entriesOf(playlistId: string): EntryList {
  if (kept?.playlistId === playlistId) kept.reload();
  else kept = new EntryList(playlistId);
  return kept;
}
