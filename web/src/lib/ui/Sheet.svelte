<script lang="ts">
  import type { Snippet } from 'svelte';
  import Button from './Button.svelte';
  import Modal from './Modal.svelte';

  interface Props {
    open: boolean;
    title: string;
    hint?: string;
    onclose: () => void;
    children: Snippet;
  }

  let { open, title, hint, onclose, children }: Props = $props();
</script>

{#if open}
  <Modal label={title} {onclose} class="sheet">
    <header>
      <div>
        <h2>{title}</h2>
        {#if hint}<p>{hint}</p>{/if}
      </div>
      <Button onclick={onclose}>Done</Button>
    </header>
    <div class="body">{@render children()}</div>
  </Modal>
{/if}

<style>
  :global(dialog.sheet) {
    width: 100%;
    max-width: 640px;
    max-height: calc(100dvh - 20px);
    margin: auto auto 0;
    border-radius: 22px 22px 0 0;
    animation: rise 0.18s ease-out;
  }

  @keyframes -global-rise {
    from {
      transform: translateY(24px);
      opacity: 0;
    }
  }

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 14px 16px 10px;
  }

  h2 {
    font-size: 24px;
  }

  p {
    font-size: var(--size-s);
    color: var(--muted);
  }

  .body {
    min-height: 0;
    padding: 4px 16px calc(20px + env(safe-area-inset-bottom));
    overflow-y: auto;
  }
</style>
