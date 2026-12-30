// Messages for things that happened by themselves, such as a song that was skipped or music that
// gave way to the TV.
import { actions } from './actions.svelte';
import type { State } from './api/types';
import { live } from './live.svelte';
import { testPage } from './receiverTest';
import { router } from './router.svelte';
import { toasts } from './toasts.svelte';

const resumeMs = 30_000;

/**
 * Shows what is new since the last state. The first state only shows what is there: messages from
 * the past night belong on the start page. Returns a function to stop.
 */
export function watchNotices(): () => void {
  let known: Set<string> | null = null;
  /** What came during a receiver test. */
  const waiting = new Set<string>();
  return live.on<State>('state', ({ notices, resumable, test }) => {
    const before = known;
    // Nobody can resume music during a receiver test, so that waits until it ends.
    const early = resumable.filter((item) => test && before && !before.has(item.id));
    for (const { id } of early) waiting.add(id);
    const shown = resumable.filter((item) => !early.includes(item));
    known = new Set([...notices, ...shown].map((item) => item.id));
    if (!before) return;
    for (const item of notices) {
      if (before.has(item.id)) continue;
      toasts.show(item.text, { tone: item.level === 'error' ? 'error' : 'info' });
    }
    for (const item of shown) {
      if (before.has(item.id)) continue;
      // The page of the test offers what the test stopped.
      if (waiting.delete(item.id) && router.path === testPage) continue;
      const run = () => void actions.resume(item);
      toasts.show(item.reason, { action: { label: 'Resume', run }, ms: resumeMs });
    }
  });
}
