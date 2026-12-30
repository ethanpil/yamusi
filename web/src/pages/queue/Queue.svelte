<script lang="ts">
  import { house } from '$lib/house.svelte';
  import { player } from '$lib/player.svelte';
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import QueueChoice from './QueueChoice.svelte';
  import QueueView from './QueueView.svelte';

  const mine = $derived(player.streams.filter((stream) => stream.queue));
  /** The queues to choose from: those of the selected zones, or all if these have none. */
  const choices = $derived(mine.length ? mine : house.streams.filter((stream) => stream.queue));
  const only = $derived(mine.length === 1 ? mine[0] : undefined);
</script>

{#if only}
  {#key only.id}<QueueView stream={only} />{/key}
{:else}
  <PageHeader title="Queue" />
  {#if choices.length}
    <ul>
      {#each choices as stream (stream.id)}
        <li><QueueChoice {stream} /></li>
      {/each}
    </ul>
  {:else if house.loaded}
    <EmptyState text="The queue is empty">
      <Button onclick={() => router.go('/library')}>Choose music</Button>
    </EmptyState>
  {/if}
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
