/** What happens in the chosen zones: something starts there, or music moves there. */
export type Purpose = 'play' | 'move';

/** Asks where to play something. App shows the dialog. */
export class Chooser {
  /** What the person wants to play, or null if nothing is asked. */
  title = $state<string | null>(null);
  /** The only zones to offer, or null for all. */
  among = $state.raw<string[] | null>(null);
  purpose = $state<Purpose>('play');
  #answer: ((zoneIds: string[] | null) => void) | undefined;

  /** Returns the chosen zones, or null if the person cancels. A new question replaces an old one. */
  ask = (
    title: string,
    among: string[] | null = null,
    purpose: Purpose = 'play',
  ): Promise<string[] | null> => {
    this.#answer?.(null);
    this.among = among;
    this.purpose = purpose;
    this.title = title;
    return new Promise((answer) => (this.#answer = answer));
  };

  answer(zoneIds: string[] | null): void {
    this.title = null;
    this.#answer?.(zoneIds);
    this.#answer = undefined;
  }
}

export const chooser = new Chooser();
