import { createSubscriber } from 'svelte/reactivity';

const tickMs = 500;

/**
 * The server's time. Positions and timers in the live state are in it, and the clock of a phone or
 * a computer can be minutes off. Every answer from the server narrows down the difference.
 */
export class Clock {
  /** The server's clock is ahead by at least #least and at most #most milliseconds. */
  #least = -Infinity;
  #most = Infinity;
  #ticks = createSubscriber((update) => {
    const timer = setInterval(update, tickMs);
    return () => clearInterval(timer);
  });

  /** Milliseconds since 1970. In a component, it updates twice a second. */
  get now(): number {
    this.#ticks();
    return Date.now() + this.#ahead;
  }

  get #ahead(): number {
    return Number.isFinite(this.#least) ? (this.#least + this.#most) / 2 : 0;
  }

  /** Learns from the Date header of an answer, which is in full seconds. */
  observe(header: string | null, sentAt: number, receivedAt: number): void {
    const date = header ? Date.parse(header) : NaN;
    if (Number.isNaN(date)) return;
    const least = date - receivedAt;
    const most = date + 1000 - sentAt;
    const fits = least <= this.#most && most >= this.#least;
    // If it doesn't fit, someone has set one of the clocks.
    this.#least = fits ? Math.max(this.#least, least) : least;
    this.#most = fits ? Math.min(this.#most, most) : most;
  }
}

export const clock = new Clock();
