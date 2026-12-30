<script lang="ts">
  import type { LiveStatus } from '$lib/live.svelte';

  let { status }: { status: LiveStatus } = $props();

  // Short drops, such as when a phone changes networks, fix themselves before anyone notices.
  const patienceMs = 1500;
  let shown = $state(false);
  const lost = $derived(status === 'lost');
  $effect(() => {
    if (!lost) return;
    const timer = setTimeout(() => (shown = true), patienceMs);
    return () => {
      clearTimeout(timer);
      shown = false;
    };
  });
</script>

<div role="status">
  {#if shown}
    <p>Reconnecting…</p>
  {/if}
</div>

<style>
  p {
    padding: 10px 18px;
    background: var(--invert);
    color: var(--on-invert);
    font-weight: var(--bold);
    text-align: center;
  }
</style>
