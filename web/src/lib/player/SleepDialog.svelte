<script lang="ts">
  import { actions as run } from '$lib/actions.svelte';
  import { length } from '$lib/format';
  import { player } from '$lib/player.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';

  let { onclose }: { onclose: () => void } = $props();

  const choices = [15, 30, 45, 60, 90, 120, 180, 360, 720];

  function set(minutes: number) {
    onclose();
    void run.sleep(minutes);
  }
</script>

<Dialog open title="Sleep timer" {onclose}>
  <div>
    {#each choices as minutes (minutes)}
      <Button onclick={() => set(minutes)}>{length(minutes * 60)}</Button>
    {/each}
  </div>
  {#snippet actions()}
    {#if player.sleepAt}
      <Button variant="primary" onclick={() => set(0)}>Turn off timer</Button>
    {/if}
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  div {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 8px;
  }

  div :global(.button) {
    padding: 6px 4px;
  }
</style>
