import type { PageOf, Track } from '../api/types';
import { Paged } from '../paged.svelte';
import { goal, origin, type Shift } from './order';

/** A song at a place in a queue or playlist. The same song can be there twice. */
export interface SongEntry {
  id: string;
  track: Track;
}

export interface MovableRow extends SongEntry {
  /** The version of the list that this row comes from. 0 if the server counts none. */
  version: number;
  /** How many of our moves were done before the server was asked for it. */
  settled: number;
}

/** Moves to remember. at() skips those that a page has already. */
const maxMoves = 100;
/** How far to look for a row that isn't where it was. */
const nearby = 1000;

interface Move extends Shift {
  number: number;
  /** What moves, if it was loaded. */
  row: MovableRow | undefined;
  /** The version that the list gets by this move, if nobody else changes it. */
  version: number;
}

type Range = { offset: number; limit: number };
type Load = (range: Range) => Promise<PageOf<SongEntry> & { version?: number }>;

/**
 * Songs that people can move. A row stays where it was dropped while the server and the pages catch
 * up. Otherwise it would jump back for a moment.
 */
export class MovableList extends Paged<MovableRow> {
  #loadRows: Load;
  #moves = $state.raw<Move[]>([]);
  #sent = 0;
  #settled = 0;
  #sending: Promise<unknown> = Promise.resolve();

  constructor(load: Load) {
    super(async (range) => {
      const settled = this.#settled;
      const { items, total, version = 0 } = await load(range);
      return { items: items.map((item) => ({ ...item, version, settled })), total };
    });
    this.#loadRows = load;
  }

  /**
   * Pages load one by one, so some have a move already and others don't. A page only tells what is at a
   * place if it has exactly the moves that the place is counted with. So this goes back move by move
   * until one fits. Undefined if none does.
   */
  override at(index: number): MovableRow | undefined {
    let from = index;
    let undone: Move | undefined;
    for (const move of this.#moves.toReversed()) {
      const row = super.at(from);
      if (row && has(row, move) && !(undone && has(row, undone))) return row;
      if (from === move.to && move.row) return move.row;
      from = origin(from, move);
      undone = move;
    }
    const row = super.at(from);
    return row && undone && has(row, undone) ? undefined : row;
  }

  /** Where a row is now, looking around the place where it was. -1 if it's gone. */
  find(id: string, near: number): number {
    for (let away = 0; away <= nearby; away++) {
      if (this.at(near - away)?.id === id) return near - away;
      if (this.at(near + away)?.id === id) return near + away;
    }
    return -1;
  }

  /**
   * The ID of the entry at a place on the server. While a move is sent, the server has all moves before
   * it, but at() shows it already, so the moved row itself can be at that place there.
   */
  async idAt(index: number): Promise<string | undefined> {
    return (await this.#loadRows({ offset: index, limit: 1 })).items[0]?.id;
  }

  /** Where a row is after our moves that this version doesn't have yet. */
  after(index: number, version: number): number {
    return this.#moves
      .filter((move) => move.version > version)
      .reduce((at, move) => goal(at, move), index);
  }

  /** The newest version that the rows on the screen can show. */
  get version(): number {
    return this.#moves.at(-1)?.version ?? 0;
  }

  /** Shows a move at once and sends it, after those before it. */
  async move(shift: Shift, version: number, send: () => Promise<boolean>): Promise<void> {
    const number = ++this.#sent;
    const last = Math.max(version, this.version);
    // Old moves stay for a while, because pages can be older than what the live state says.
    const move = { ...shift, number, row: this.at(shift.from), version: last + 1 };
    this.#moves = [...this.#moves, move].slice(-maxMoves);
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

/** Whether the page of this row has the move already, and so all moves before it. */
function has(row: MovableRow, move: Move): boolean {
  return row.settled >= move.number || row.version >= move.version;
}
