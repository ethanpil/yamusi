// Messages for things that happened by themselves, such as a song that was skipped or music that
// gave way to the TV.
import { actions } from './actions.svelte';
import type { State } from './api/types';
import { live } from './live.svelte';
import { toasts } from './toasts.svelte';

const resumeMs = 30_000;

/**
 * Shows what is new since the last state. The first state only shows what is there: messages from
 * the past night belong on the start page. Returns a function to stop.
 */
export function watchNotices(): () => void {
  let known: Set<string> | null = null;
  return live.on<State>('state', ({ notices, resumable }) => {
    const before = known;
    known = new Set([...notices, ...resumable].map((item) => item.id));
    if (!before) return;
    for (const item of notices) {
      if (before.has(item.id)) continue;
      toasts.show(item.text, { tone: item.level === 'error' ? 'error' : 'info' });
    }
    for (const item of resumable) {
      if (before.has(item.id)) continue;
      const run = () => void actions.resume(item);
      toasts.show(item.reason, { action: { label: 'Resume', run }, ms: resumeMs });
    }
  });
}
