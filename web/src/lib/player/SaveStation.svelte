<script lang="ts">
  // Saves a station that a search found, or takes it off the saved ones again.
  import { deleteStation, saveStation } from '$lib/stations';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  interface Props {
    name: string;
    /** What the search calls it. */
    foundId: string;
    /** What it is saved as, if it is. */
    savedId?: string;
  }

  let { name, foundId, savedId }: Props = $props();
  let busy = $state(false);

  async function flip() {
    if (busy) return;
    busy = true;
    await (savedId ? deleteStation(savedId) : saveStation(foundId));
    busy = false;
  }
</script>

<IconButton
  label={`${savedId ? 'Remove' : 'Save'} ${name}`}
  icon={savedId ? glyphs.check : glyphs.plus}
  aria-busy={busy || undefined}
  onclick={flip}
/>
