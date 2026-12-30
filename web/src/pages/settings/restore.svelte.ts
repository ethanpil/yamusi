import type { RestoreResult } from '$lib/api/types';
import { toasts } from '$lib/toasts.svelte';

/** The restore of a backup. It goes on, and says how it went, also after people left the page. RestoreDialog shows it. */
class Restore {
  /** How much of the file is sent, from 0 to 1, while a restore runs. */
  sent = $state<number | null>(null);
  /** What the last one couldn't restore. */
  warnings = $state.raw<string[]>([]);
  #request: AbortController | null = null;

  async run(send: (signal: AbortSignal) => Promise<RestoreResult>): Promise<void> {
    if (this.sent !== null) return;
    const { signal } = (this.#request = new AbortController());
    this.sent = 0;
    this.warnings = [];
    try {
      this.warnings = (await send(signal)).warnings;
      if (!this.warnings.length) toasts.show('Backup restored');
    } catch (error) {
      if (!signal.aborted) toasts.error(error);
    } finally {
      this.sent = null;
    }
  }

  /** Once the server has the file, it finishes what it began. */
  cancel(): void {
    if (this.sent !== null && this.sent < 1) this.#request?.abort();
  }
}

export const restore = new Restore();
