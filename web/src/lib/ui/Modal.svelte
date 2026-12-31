<script lang="ts">
  // The base of Dialog and Sheet. A native modal dialog keeps the focus inside, makes the rest of
  // the page inert, and sits above everything else.
  import type { Snippet } from 'svelte';
  import type { Attachment } from 'svelte/attachments';

  interface Props {
    label: string;
    /** Runs when the person asks to close it with Escape, the Back gesture, or the backdrop. */
    onclose: () => void;
    class?: string;
    children: Snippet;
  }

  let { label, onclose, class: extra, children }: Props = $props();

  /** The second tap of a double tap must not press anything here. See .arriving in app.css. */
  const settleMs = 300;
  let shownAt = 0;

  function show(dialog: HTMLDialogElement) {
    dialog.showModal();
    shownAt = performance.now();
  }

  const modal: Attachment<HTMLDialogElement> = (dialog) => {
    const before = document.activeElement;
    show(dialog);
    // Removing a dialog doesn't give the focus back, so do it here.
    return () => {
      dialog.close();
      if (before instanceof HTMLElement && before.isConnected) before.focus();
    };
  };

  function keydown(event: KeyboardEvent) {
    // Something inside can use the key first, such as a search field to clear itself.
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    event.stopPropagation();
    onclose();
  }

  function cancel(event: Event) {
    if (event.target !== event.currentTarget) return; // A file picker inside sends it too.
    if (!event.cancelable) return; // The browser closes it in any case. See closed.
    event.preventDefault();
    onclose();
  }

  /**
   * After several Back presses in a row, Chrome closes a dialog without asking the page. It opens again before
   * onclose, so that a question comes above it, and a form that people keep is still there.
   */
  function closed({ currentTarget: dialog }: Event & { currentTarget: HTMLDialogElement }) {
    if (!dialog.isConnected || dialog.open) return;
    show(dialog);
    onclose();
  }

  // Only a press that starts on the backdrop closes it, not a drag that ends there. It closes when
  // the press ends: if it were gone earlier, a tap would go on to press what is behind it.
  let onBackdrop = false;

  function press(event: PointerEvent) {
    onBackdrop =
      event.target === event.currentTarget && performance.now() - shownAt >= settleMs;
  }

  function click(event: MouseEvent) {
    if (onBackdrop && event.target === event.currentTarget) onclose();
  }
</script>

<dialog
  class={extra}
  aria-label={label}
  onkeydown={keydown}
  oncancel={cancel}
  onclose={closed}
  onpointerdown={press}
  onclick={click}
  {@attach modal}
>
  <!-- Fills the dialog, so a press on the dialog itself is a press on the backdrop. -->
  <div class="content arriving">{@render children()}</div>
</dialog>

<style>
  dialog {
    max-width: none;
    max-height: none;
    padding: 0;
    border: 0;
    color: var(--text);
    background: var(--bg);
  }

  dialog::backdrop {
    background: var(--backdrop);
  }

  .content {
    display: flex;
    flex-direction: column;
    max-height: inherit;
  }
</style>
