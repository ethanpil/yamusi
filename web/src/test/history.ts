import { vi } from 'vitest';

/** Refuses what Safari refuses: more than 100 changes in 30 seconds. Returns how many it refused. */
export function limitHistory(): () => number {
  let refused = 0;
  let times: number[] = [];
  for (const name of ['pushState', 'replaceState'] as const) {
    const real = history[name].bind(history);
    vi.spyOn(history, name).mockImplementation((...args) => {
      const now = performance.now();
      times = times.filter((time) => now - time < 30_000);
      if (times.length >= 100) {
        refused++;
        throw new DOMException(`Attempt to use history.${name}() more than 100 times`, 'SecurityError');
      }
      times.push(now);
      real(...args);
    });
  }
  return () => refused;
}
