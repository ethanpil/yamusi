<script lang="ts">
  import type { ToastItem } from '$lib/toasts.svelte';
  import { glyphs } from './glyphs';
  import IconButton from './IconButton.svelte';

  interface Props {
    toast: ToastItem;
    onclose: () => void;
  }

  let { toast, onclose }: Props = $props();
  const id = $props.id();

  // Someone who points at it or tabs into it is reading it or about to use its action.
  let hovered = $state(false);
  let focused = $state(false);
  $effect(() => {
    if (hovered || focused) return;
    const timer = setTimeout(onclose, toast.ms);
    return () => clearTimeout(timer);
  });

  function act() {
    onclose();
    toast.action?.run();
  }
</script>

<div
  class="toast"
  role={toast.tone === 'error' ? 'alert' : undefined}
  onpointerenter={() => (hovered = true)}
  onpointerleave={() => (hovered = false)}
  onfocusin={() => (focused = true)}
  onfocusout={() => (focused = false)}
>
  <span {id}>{toast.text}</span>
  {#if toast.action}<button type="button" onclick={act}>{toast.action.label}</button>{/if}
  <!-- A description, because a name with the text would make the live region say it twice. -->
  <IconButton
    label="Dismiss"
    aria-describedby={id}
    icon={glyphs.close}
    size={18}
    onclick={onclose}
  />
</div>

<style>
  .toast {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px 4px 18px;
    color: var(--on-invert);
    background: var(--invert);
    font-size: 15px;
    --focus: var(--on-invert);
  }

  .toast + :global(.toast) {
    border-top: 1px solid color-mix(in srgb, currentColor 25%, transparent);
  }

  span {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  button {
    flex: none;
    min-height: var(--tap);
    padding: 0 14px;
    border: 0;
    background: none;
    color: var(--invert-accent);
    font-weight: var(--heavy);
  }
</style>
