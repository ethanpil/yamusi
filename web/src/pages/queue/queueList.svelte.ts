import { api, call } from '$lib/api/client';
import type { QueueItem, Stream } from '$lib/api/types';
import { Paged } from '$lib/paged.svelte';
import { goal, origin, type Shift } from './order';

export interface QueueRow extends QueueItem {
  /** The version of the queue that this row comes from. */
  version: number;
  /** How many of our moves were done before the server was asked for it. */
  settled: number;
}

/** Moves to remember. at() skips those that a page has already. */
const maxMoves = 100;

interface Move extends Shift {
  number: number;
  /** The version that the queue gets by this move, if nobody else changes it. */
  version: number;
}

/**
 * The songs of a stream. A row that someone moves stays where it was dropped while the server and
 * the pages catch up. Otherwise it would jump back for a moment.
 */
export class QueueList extends Paged<QueueRow> {
  #moves = $state.raw<Move[]>([]);
  #sent = 0;
  #settled = 0;
  #sending: Promise<unknown> = Promise.resolve();
  #loaded = 0;

  constructor(readonly streamId: string) {
    super(async (query) => {
      const settled = this.#settled;
      const page = await call(
        api.GET('/api/v1/streams/{id}/queue', { params: { path: { id: streamId }, query } }),
      );
      const { version } = page.info;
      return { items: page.items.map((item) => ({ ...item, version, settled })), total: page.total };
    });
  }

  override at(index: number): QueueRow | undefined {
    const row = super.at(index);
    let from = index;
    for (const move of this.#moves.toReversed()) {
      const included = row && (row.settled >= move.number || row.version >= move.version);
      if (!included) from = origin(from, move);
    }
    return super.at(from);
  }

  /** Where the current song is, also while a move is on its way. */
  current(queue: { index: number; version: number }): number {
    return this.#moves
      .filter((move) => move.version > queue.version)
      .reduce((index, move) => goal(index, move), queue.index);
  }

  /** The newest version that the rows on the screen can show. */
  get version(): number {
    return this.#moves.at(-1)?.version ?? 0;
  }

  /** Loads the queue again if this version is new. */
  follow(version: number): void {
    if (this.#loaded && this.#loaded !== version) this.reload();
    this.#loaded = version;
  }

  /** Shows a move at once and sends it, after those before it. */
  async move(shift: Shift, version: number, send: () => Promise<boolean>): Promise<void> {
    const number = ++this.#sent;
    const last = Math.max(version, this.version);
    // Old moves stay for a while, because pages can be older than what the live state says.
    this.#moves = [...this.#moves, { ...shift, number, version: last + 1 }].slice(-maxMoves);
    const done = this.#sending.then(send);
    this.#sending = done;
    if (!(await done)) this.#undo(number);
    this.#settled = number;
    if (!(await done)) this.reload();
  }

  #undo(number: number): void {
    this.#moves = this.#moves
      .filter((move) => move.number > number)
      .map((move) => ({ ...move, version: move.version - 1 }));
  }
}

let kept: QueueList | null = null;

/** The list of a stream. The last one is kept, so that Back shows it at once. */
export function queueOf(stream: Stream): QueueList {
  if (kept?.streamId === stream.id) return kept;
  kept = new QueueList(stream.id);
  return kept;
}
