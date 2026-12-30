<script lang="ts">
  import type { Snippet } from 'svelte';
  import Modal from './Modal.svelte';

  interface Props {
    open: boolean;
    title: string;
    onclose: () => void;
    children: Snippet;
    /** Buttons below the content. They stay in view while the content scrolls. */
    actions?: Snippet;
  }

  let { open, title, onclose, children, actions }: Props = $props();
</script>

{#if open}
  <Modal label={title} {onclose} class="dialog">
    <h2>{title}</h2>
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboards must reach it to scroll) -->
    <div class="body" tabindex="0" role="group" aria-label={title}>{@render children()}</div>
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </Modal>
{/if}

<style>
  :global(dialog.dialog) {
    width: calc(100% - 32px);
    max-width: 400px;
    max-height: calc(100dvh - 32px);
    border: 1px solid var(--line);
    border-radius: var(--radius-l);
  }

  h2 {
    padding: 18px 18px 0;
  }

  .body {
    min-height: 0;
    padding: 12px 18px;
    overflow-y: auto;
  }

  .body:last-child {
    padding-bottom: 18px;
  }

  .actions {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 0 18px 18px;
  }
</style>
