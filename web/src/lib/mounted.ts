import { onDestroy } from 'svelte';

/**
 * Tells whether the component is still there, such as after a slow request. What closes a dialog or goes to a page
 * must ask first, or it closes the next dialog, or takes people away from another page. Call it while the component
 * starts.
 */
export function mounted(): () => boolean {
  let here = true;
  onDestroy(() => (here = false));
  return () => here;
}
