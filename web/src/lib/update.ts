/** How often to look whether someone is still busy. */
const lookMs = 2000;

/** Whether a reload would take something from people: a form, a recording, or what they type. */
function busy(): boolean {
  // On a wall tablet, the player and the zones can stay open for days.
  if (document.querySelector('dialog[open]:not(.player-view, .sheet)')) return true;
  return !!document.activeElement?.matches('input:not([type=range], [type=checkbox], [type=radio]), textarea');
}

/** Runs something once a reload takes nothing from people. Returns a function to stop. */
export function whenIdle(run: () => void): () => void {
  const timer = setInterval(() => {
    if (busy()) return;
    clearInterval(timer);
    run();
  }, lookMs);
  return () => clearInterval(timer);
}
