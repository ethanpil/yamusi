<script lang="ts">
  // Brings the music to the selected zones that don't hear it yet.
  import { actions } from '$lib/actions.svelte';
  import { isolated } from '$lib/bidi';
  import { house } from '$lib/house.svelte';
  import { player } from '$lib/player.svelte';
  import Button from '$lib/ui/Button.svelte';
  import { now } from './now.svelte';

  const { stream, silent } = $derived(player);
</script>

{#if stream && silent.length && !now.starting}
  <Button variant="outline" onclick={() => actions.join(stream, silent)}>
    Add {silent.length === 1 ? isolated(house.names(silent)) : `${silent.length} more zones`}
  </Button>
{/if}
