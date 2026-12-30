export interface ToastOptions {
  action?: { label: string; run: () => void };
  tone?: 'info' | 'error';
  /** How long it stays, unless someone points at it or focuses it. */
  ms?: number;
}

export interface ToastItem extends ToastOptions {
  id: number;
  text: string;
  tone: 'info' | 'error';
  ms: number;
}

const maxToasts = 3;

/** Short messages above the player bar. */
export class Toasts {
  items = $state<ToastItem[]>([]);
  /** The lists that could show them, in the order they opened. See ToastList. */
  places = $state.raw<object[]>([]);
  #next = 1;

  /** Shows a message and returns its ID. The oldest one makes room if there are too many. */
  show(text: string, { action, tone = 'info', ms = 10_000 }: ToastOptions = {}): number {
    const id = this.#next++;
    // The same problem twice is news, but not two messages.
    const others = this.items.filter((toast) => toast.action || action || toast.text !== text);
    this.items = [...others, { id, text, action, tone, ms }].slice(-maxToasts);
    return id;
  }

  /** Shows why something failed. Errors from the API client are written for people. */
  error(cause: unknown): number {
    return this.show(cause instanceof Error ? cause.message : String(cause), { tone: 'error' });
  }

  /** The ID of the latest message. */
  get latest(): number {
    return this.#next - 1;
  }

  /** Adds a list. Returns a function to remove it. */
  place(list: object): () => void {
    this.places = [...this.places, list];
    return () => (this.places = this.places.filter((other) => other !== list));
  }

  clear(): void {
    this.items = [];
  }

  dismiss(id: number): void {
    this.items = this.items.filter((item) => item.id !== id);
  }
}

export const toasts = new Toasts();
