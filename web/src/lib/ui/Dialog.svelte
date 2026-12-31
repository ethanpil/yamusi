<script lang="ts">
  import type { Snippet } from 'svelte';
  import Modal from './Modal.svelte';

  interface Props {
    open: boolean;
    title: string;
    onclose: () => void;
    /** What it says below the title, if that isn't all. */
    children?: Snippet;
    /** Buttons below the content. They stay in view while the content scrolls. */
    actions?: Snippet;
  }

  let { open, title, onclose, children, actions }: Props = $props();
</script>

{#if open}
  <Modal label={title} {onclose} class="dialog light">
    <!-- svelte-ignore a11y_autofocus (the first button would have the focus, and a second Enter would press it) -->
    <h2 class={{ alone: !children }} tabindex="-1" autofocus={!children}>{title}</h2>
    {#if children}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboards must reach it to scroll) -->
      <div class="body" tabindex="0" role="group" aria-label={title}>{@render children()}</div>
    {/if}
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </Modal>
{/if}

<style>
  :global(dialog.dialog) {
    width: calc(100% - 32px);
    max-width: 400px;
    max-height: calc(100dvh - 32px);
    border-radius: var(--radius-l);
    /* Light in both themes, so that a question stands out. */
    --primary: var(--strong);
    --on-primary: var(--on-strong);
  }

  h2 {
    padding: 22px 22px 0;
    overflow-wrap: anywhere; /* Names can be one long word. */
  }

  h2.alone {
    padding-bottom: 18px;
  }

  h2:focus {
    outline: none;
  }

  .body {
    min-height: 0;
    padding: 10px 22px 12px;
    overflow-y: auto;
  }

  /* The dialog would cut it off outside. */
  .body:focus-visible {
    outline-offset: -3px;
  }

  .body:last-child {
    padding-bottom: 22px;
  }

  .actions :global(.button) {
    min-height: 48px;
    border-radius: 24px;
  }

  .actions {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 0 22px 18px;
  }
</style>
