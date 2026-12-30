<script lang="ts">
  import { onMount } from 'svelte';
  import { session } from '$lib/session.svelte';
  import Button from '$lib/ui/Button.svelte';

  const retryMs = 5000;
  let busy = $state(false);

  async function retry() {
    if (busy) return;
    busy = true;
    await session.refresh();
    busy = false;
  }

  onMount(() => {
    const timer = setInterval(retry, retryMs);
    return () => clearInterval(timer);
  });
</script>

<svelte:head><title>Yamusi</title></svelte:head>

<main>
  {#if session.refusal}
    <h1>Can't open yamusi</h1>
    <p>{session.refusal}</p>
  {:else}
    <h1>Can't reach yamusi</h1>
    <p>Check that the server is on and you're on your home network.</p>
  {/if}
  <Button variant="primary" onclick={retry}>Try again</Button>
</main>

<style>
  main {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    justify-content: center;
    gap: 14px;
    max-width: 480px;
    min-height: 100dvh;
    margin: 0 auto;
    padding: 24px 16px;
  }
</style>
