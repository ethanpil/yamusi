<script lang="ts">
  // Plays a saved announcement at a volume for this time only.
  import { untrack } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import type { Announcement } from '$lib/api/types';
  import { isolated } from '$lib/bidi';
  import { house } from '$lib/house.svelte';
  import { selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Volume, { usualVolume } from './Volume.svelte';

  let { announcement, onclose }: { announcement: Announcement; onclose: () => void } = $props();
  let volume = $state(untrack(usualVolume));

  function play() {
    onclose();
    void actions.announce(announcement, { volume });
  }
</script>

<Dialog open title={`Play ${isolated(announcement.name ?? '')}`} {onclose}>
  <Volume bind:volume />
  {#snippet actions()}
    <Button variant="primary" onclick={play}>
      {selection.musicIds.length ? `Play in ${isolated(house.title(selection.musicIds))}` : 'Play'}
    </Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>
