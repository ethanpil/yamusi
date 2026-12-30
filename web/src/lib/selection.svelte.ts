import { house, sameZones, type House } from './house.svelte';

const idleMs = 10 * 60_000;
const checkMs = 15_000;
/** What counts as use. Moving the mouse doesn't, because a bumped desk does that, too. */
const uses = ['pointerdown', 'keydown', 'wheel', 'touchmove'] as const;

/**
 * The zones that this tab controls. It starts empty, is never sent to the server as shared state,
 * and clears after 10 minutes without use.
 *
 * A zone that can't play music, such as an HDMI-only one, is only ever selected alone.
 */
export class Selection {
  #house: House;
  /** Can hold zones that are gone. They count again if they come back, such as after a restart. */
  #picked = $state.raw<string[]>([]);
  #usedAt = Date.now();

  /** The selected zones that exist, in the order of the list. */
  ids: string[] = $derived.by(() => this.#house.sort(this.#picked));
  /** The selected zones that can play music. */
  musicIds: string[] = $derived.by(() => this.#house.music(this.#picked));
  /** What to call it, such as "Kitchen + Patio". Empty if nothing is selected. */
  title: string = $derived.by(() => this.#house.title(this.ids));
  /**
   * How many zones the title lists, if they are so many that a narrow screen can hide some. 0 if it is
   * short or a name, such as a group's.
   */
  listed: number = $derived.by(() =>
    this.ids.length > 2 && this.title === this.#house.names(this.ids) ? this.ids.length : 0,
  );

  constructor(home: House) {
    this.#house = home;
  }

  has(zoneId: string): boolean {
    return this.ids.includes(zoneId);
  }

  /** Whether exactly these zones are selected. */
  is(zoneIds: string[]): boolean {
    return zoneIds.length > 0 && sameZones(this.#house.sort(zoneIds), this.ids);
  }

  /** For aria-pressed: "mixed" if only some of the zones are selected, or others, too. */
  pressed(zoneIds: string[]): boolean | 'mixed' {
    if (this.is(zoneIds)) return true;
    return zoneIds.some((id) => this.has(id)) ? 'mixed' : false;
  }

  /** Tapping a name selects only that entry. Tapping the only selected entry clears it. */
  pick(zoneIds: string[]): void {
    this.set(this.is(zoneIds) ? [] : zoneIds);
  }

  /** Whether pick would do something useful: at least one of the zones answers. */
  canPick(zoneIds: string[]): boolean {
    return this.is(zoneIds) || zoneIds.some((id) => this.#house.online(id));
  }

  /** Whether the zone has a + or a check mark. */
  canToggle(zoneId: string): boolean {
    if (this.musicIds.length === 0 || !this.#house.zone(zoneId)?.music) return false;
    return this.has(zoneId) || this.#house.online(zoneId);
  }

  /** What + and the check mark do. */
  toggle(zoneId: string): void {
    if (!this.canToggle(zoneId)) return;
    this.set(
      this.has(zoneId) ? this.ids.filter((id) => id !== zoneId) : [...this.musicIds, zoneId],
    );
  }

  set(zoneIds: string[]): void {
    this.#usedAt = Date.now();
    this.#picked = zoneIds;
  }

  clear(): void {
    this.set([]);
  }

  /** Clears it while nobody uses the tab. Returns a function to stop. */
  watch(): () => void {
    const timer = setInterval(this.#expire, checkMs);
    const options = { capture: true, passive: true };
    for (const event of uses) window.addEventListener(event, this.#use, options);
    // Timers sleep with the phone, so look again when it wakes up, before anyone can tap.
    document.addEventListener('visibilitychange', this.#expire);
    window.addEventListener('focus', this.#expire);
    return () => {
      clearInterval(timer);
      for (const event of uses) window.removeEventListener(event, this.#use, options);
      document.removeEventListener('visibilitychange', this.#expire);
      window.removeEventListener('focus', this.#expire);
    };
  }

  #expire = (): void => {
    if (this.#picked.length && Date.now() - this.#usedAt >= idleMs) this.clear();
  };

  #use = (): void => {
    this.#expire();
    this.#usedAt = Date.now();
  };
}

export const selection = new Selection(house);
