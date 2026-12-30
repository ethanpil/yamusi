import { api, call } from '$lib/api/client';
import type { ScanProgress } from '$lib/api/types';
import { live } from '$lib/live.svelte';

/** How the scan of the library is going. */
class Scan {
  progress = $state.raw<ScanProgress | null>(null);

  constructor() {
    live.on<ScanProgress>('library', (progress) => (this.progress = progress));
  }

  /** Asks once. Live updates tell the rest. */
  async load(): Promise<void> {
    try {
      const progress = await call(api.GET('/api/v1/library/scan'));
      this.progress ??= progress;
    } catch {
      // It only adds to what the page says.
    }
  }
}

export const scan = new Scan();
